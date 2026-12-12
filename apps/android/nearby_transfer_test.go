package main

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
)

var nearbyTestAddr = netip.MustParseAddr("127.0.0.1")

func nearbyTestBook(t *testing.T, sender *readerSession) (string, string) {
	t.Helper()
	content := "Проверочная книга\n\n" + strings.Repeat("Reading a local book over Wi-Fi.\n\n", 16500)
	path := filepath.Join(t.TempDir(), "Передача.txt")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := sender.importLocal(t.Context(), path, filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return id, content
}

func joinNearbyTest(ctx context.Context, peer *readerSession, link string, action nearbyBookAction) <-chan nearbyBookOutcome {
	done := make(chan nearbyBookOutcome, 1)
	go func() {
		result, err := peer.joinBookTransfer(ctx, link, action)
		done <- nearbyBookOutcome{Result: result, Err: err}
	}()
	return done
}

func TestNearbyBookTransferInBothRolesPreservesReadingPosition(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	sender := openCoverTestLibrary(t, t.TempDir())
	receiver := openCoverTestLibrary(t, t.TempDir())
	sourceID, content := nearbyTestBook(t, sender)
	var savedID string
	for _, receiverHosts := range []bool{false, true} {
		offerReady := make(chan nearbyBookOffer, 1)
		approve := make(chan struct{})
		progress := make(chan nearbyBookProgress, 16)
		var sent, received []nearbyBookProgress
		send := nearbyBookAction{SendBookID: sourceID, Progress: func(p nearbyBookProgress) {
			sent = append(sent, p)
			progress <- p
		}}
		receive := nearbyBookAction{Accept: func(ctx context.Context, offer nearbyBookOffer) bool {
			offerReady <- offer
			select {
			case <-approve:
				return true
			case <-ctx.Done():
				return false
			}
		}, Progress: func(p nearbyBookProgress) { received = append(received, p) }}
		host, peer, hostAction, peerAction := sender, receiver, send, receive
		if receiverHosts {
			host, peer, hostAction, peerAction = receiver, sender, receive, send
		}
		link, hostDone, err := host.hostBookTransfer(ctx, nearbyTestAddr, hostAction)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := host.hostBookTransfer(ctx, nearbyTestAddr, hostAction); !errors.Is(err, errNearbyBusy) {
			t.Fatalf("вторая передача на том же устройстве: %v", err)
		}
		peerDone := joinNearbyTest(ctx, peer, link, peerAction)
		select {
		case offer := <-offerReady:
			if offer.Title != "Передача" || offer.Format != "txt" || offer.Size != int64(len(content)) {
				t.Fatalf("неверное предложение: %+v", offer)
			}
		case <-ctx.Done():
			t.Fatal("получатель не увидел предложение")
		}
		select {
		case p := <-progress:
			t.Fatalf("байты отправлены до согласия: %+v", p)
		default:
		}
		close(approve)
		first, second := <-hostDone, <-peerDone
		if first.Err != nil || second.Err != nil {
			t.Fatalf("передача (получатель показывает QR=%t): %+v / %+v", receiverHosts, first, second)
		}
		outcome, source := second, first
		if receiverHosts {
			outcome, source = first, second
		}
		if source.Result.BookID != "" || outcome.Result.BookID == "" || outcome.Result.Duplicate != receiverHosts {
			t.Fatalf("неверное завершение передачи: %+v / %+v", source, outcome)
		}
		var expected []nearbyBookProgress
		total := int64(len(content))
		for count := int64(0); count < total; count += nearbyChunk {
			expected = append(expected, nearbyBookProgress{Acknowledged: count, Total: total})
		}
		expected = append(expected, nearbyBookProgress{Acknowledged: total, Total: total, Saving: true})
		if !slices.Equal(sent, expected) || !slices.Equal(received, expected) {
			t.Fatalf("подтверждённые байты: отправитель %+v, получатель %+v", sent, received)
		}
		id := outcome.Result.BookID
		if !receiverHosts {
			savedID = id
			rec := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPatch, receiver.androidOrigin()+"/api/v1/books/"+id+"/state",
				strings.NewReader(`{"position":{"fraction":0.42}}`))
			receiver.ServeHTTP(rec, request)
			if rec.Code != http.StatusOK {
				t.Fatalf("сохранение места чтения: HTTP %d %s", rec.Code, rec.Body)
			}
		} else if id != savedID {
			t.Fatalf("повторная передача создала дубль: %q вместо %q", id, savedID)
		}
		r := httptest.NewRecorder()
		receiver.ServeHTTP(r, httptest.NewRequest(http.MethodPost, receiver.androidOrigin()+"/api/v1/books/"+id+"/open", nil))
		var reader struct {
			Position book.Position `json:"position"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &reader); err != nil || r.Code != http.StatusOK || reader.Position.Fraction != .42 {
			t.Fatalf("читалка потеряла позицию: HTTP %d %s (%v)", r.Code, r.Body, err)
		}
		assertNearbyStagingClean(t, receiver)
	}
	for _, pair := range []struct {
		session *readerSession
		id      string
	}{{sender, sourceID}, {receiver, savedID}} {
		item, _ := pair.session.local.get(pair.id)
		data, err := os.ReadFile(pair.session.local.localPath(item))
		if err != nil || string(data) != content {
			t.Fatalf("содержимое книги повреждено: %v", err)
		}
	}
}

func TestNearbyInvitationPinSecretExpiryDeclineAndReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sender := openCoverTestLibrary(t, t.TempDir())
	receiver := openCoverTestLibrary(t, t.TempDir())
	id, _ := nearbyTestBook(t, sender)
	var offered int
	reject := nearbyBookAction{Accept: func(context.Context, nearbyBookOffer) bool {
		offered++
		return false
	}}
	link, done, err := sender.hostBookTransfer(ctx, nearbyTestAddr, nearbyBookAction{SendBookID: id})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := parseNearbyBookInvite(link, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []struct {
		update func(*nearbyBookInvite)
		want   error
	}{
		{func(i *nearbyBookInvite) { i.pin[0] ^= 0xff }, errNearbyTrust},
		{func(i *nearbyBookInvite) { i.secret[0] ^= 0xff }, errNearbyConnection},
		{func(i *nearbyBookInvite) { i.expires = time.Now().Add(-time.Second) }, errNearbyInvite},
		{func(i *nearbyBookInvite) { i.address = netip.MustParseAddrPort("203.0.113.1:80") }, errNearbyInvite},
	} {
		bad := invite
		mutation.update(&bad)
		if _, err := receiver.joinBookTransfer(ctx, bad.link(), reject); !errors.Is(err, mutation.want) {
			t.Fatalf("проверка приглашения: %v, ожидалось %v", err, mutation.want)
		}
	}
	if offered != 0 {
		t.Fatal("предложение раскрыто без доверенного соединения")
	}
	if _, err := receiver.joinBookTransfer(ctx, link, reject); !errors.Is(err, errNearbyDeclined) {
		t.Fatalf("отказ получателя: %v", err)
	}
	if host := <-done; !errors.Is(host.Err, errNearbyDeclined) || offered != 1 {
		t.Fatalf("отправитель не получил отказ: %+v", host)
	}
	if _, err := receiver.joinBookTransfer(ctx, link, reject); !errors.Is(err, errNearbyConnection) {
		t.Fatalf("одноразовое приглашение принято повторно: %v", err)
	}
	assertNearbyStagingClean(t, receiver)
}

func TestNearbyHostClosesExpiredInvitation(t *testing.T) {
	host := openCoverTestLibrary(t, t.TempDir())
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = host.acceptNearbyBook(ctx, listener, nearbyBookInvite{expires: time.Now().Add(-time.Second)}, tls.Certificate{}, nearbyBookAction{})
	if !errors.Is(err, errNearbyInvite) {
		t.Fatalf("просроченное приглашение не закрылось: %v", err)
	}
	conn, err := new(net.Dialer).DialContext(ctx, "tcp4", address)
	if err == nil {
		_ = conn.Close()
		t.Fatal("просроченное приглашение всё ещё принимает соединения")
	}
}

func TestNearbyBookCancelsDuringTransfer(t *testing.T) {
	for _, sendingCancels := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		sendCtx, sendCancel := context.WithCancel(ctx)
		receiveCtx, receiveCancel := context.WithCancel(ctx)
		sender := openCoverTestLibrary(t, t.TempDir())
		receiver := openCoverTestLibrary(t, t.TempDir())
		id, _ := nearbyTestBook(t, sender)
		send := nearbyBookAction{SendBookID: id, Progress: func(p nearbyBookProgress) {
			if sendingCancels && p.Acknowledged > 0 {
				sendCancel()
			}
		}}
		receive := nearbyBookAction{Accept: func(context.Context, nearbyBookOffer) bool { return true },
			Progress: func(p nearbyBookProgress) {
				if !sendingCancels && p.Acknowledged > 0 {
					receiveCancel()
				}
			},
		}
		link, done, err := sender.hostBookTransfer(sendCtx, nearbyTestAddr, send)
		if err != nil {
			sendCancel()
			receiveCancel()
			cancel()
			t.Fatal(err)
		}
		remote, joinErr := receiver.joinBookTransfer(receiveCtx, link, receive)
		host := <-done
		sendCancel()
		receiveCancel()
		cancel()
		localErr, otherErr := joinErr, host.Err
		if sendingCancels {
			localErr, otherErr = host.Err, joinErr
		}
		if !errors.Is(localErr, context.Canceled) || !errors.Is(otherErr, errNearbyConnection) || remote.BookID != "" {
			t.Fatalf("отмена (отправитель=%t): %+v %v | %+v", sendingCancels, remote, joinErr, host)
		}
		if len(receiver.local.books) != 0 {
			t.Fatal("неполученная книга добавлена в библиотеку")
		}
		assertNearbyStagingClean(t, receiver)
	}
}

func TestNearbyRecipientStopsWaitingWhenSenderCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	sending, stopSender := context.WithCancel(ctx)
	defer stopSender()
	sender := openCoverTestLibrary(t, t.TempDir())
	receiver := openCoverTestLibrary(t, t.TempDir())
	id, _ := nearbyTestBook(t, sender)
	link, hostDone, err := sender.hostBookTransfer(sending, nearbyTestAddr, nearbyBookAction{SendBookID: id})
	if err != nil {
		t.Fatal(err)
	}
	offered := make(chan struct{})
	receiverDone := joinNearbyTest(ctx, receiver, link, nearbyBookAction{Accept: func(ctx context.Context, _ nearbyBookOffer) bool {
		close(offered)
		<-ctx.Done()
		return false
	}})
	select {
	case <-offered:
	case <-ctx.Done():
		t.Fatal("предложение книги не появилось")
	}
	stopSender()
	select {
	case received := <-receiverDone:
		if !errors.Is(received.Err, errNearbyConnection) || received.Result.BookID != "" {
			t.Fatalf("ожидание согласия завершилось с неожиданным результатом: %+v", received)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("получатель продолжил ждать согласие после разрыва")
	}
	if sent := <-hostDone; !errors.Is(sent.Err, context.Canceled) {
		t.Fatalf("не получено подтверждение отмены отправителя: %+v", sent)
	}
	assertNearbyStagingClean(t, receiver)
}

func TestNearbyBookRejectsBadHashAndAllowsNewAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sender := openCoverTestLibrary(t, t.TempDir())
	receiver := openCoverTestLibrary(t, t.TempDir())
	id, content := nearbyTestBook(t, sender)
	item, _ := sender.local.get(id)
	localPath := sender.local.localPath(item)
	send := nearbyBookAction{SendBookID: id}
	var mutationErr error
	for _, corrupt := range []bool{true, false} {
		receive := nearbyBookAction{Accept: func(context.Context, nearbyBookOffer) bool {
			if corrupt {
				mutationErr = os.WriteFile(localPath, []byte("!"+content[1:]), 0600)
			}
			return mutationErr == nil
		}}
		link, done, err := sender.hostBookTransfer(ctx, nearbyTestAddr, send)
		if err != nil {
			t.Fatal(err)
		}
		result, joinErr := receiver.joinBookTransfer(ctx, link, receive)
		outcome := <-done
		if mutationErr != nil {
			t.Fatal(mutationErr)
		}
		if corrupt {
			if !errors.Is(joinErr, errNearbyHash) || !errors.Is(outcome.Err, errNearbyHash) || result.BookID != "" {
				t.Fatalf("искажённая книга принята: %+v %v | %+v", result, joinErr, outcome)
			}
			if err := os.WriteFile(localPath, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		} else if joinErr != nil || outcome.Err != nil || result.BookID == "" || result.Duplicate {
			t.Fatalf("новое приглашение не восстановило передачу: %+v %v | %+v", result, joinErr, outcome)
		}
		assertNearbyStagingClean(t, receiver)
	}
}

func TestNearbyBookRejectsOversizeBeforeConsent(t *testing.T) {
	receiver := openCoverTestLibrary(t, t.TempDir())
	peer, local := net.Pipe()
	defer peer.Close()
	defer local.Close()
	done := make(chan error, 1)
	go func() {
		_, err := receiver.receiveNearbyBook(t.Context(), nearbyWire{local}, nearbyBookAction{
			Accept: func(context.Context, nearbyBookOffer) bool {
				t.Error("слишком большая книга дошла до подтверждения")
				return false
			},
		})
		done <- err
	}()
	wire := nearbyWire{peer}
	data, err := json.Marshal(nearbyBookOffer{Name: "Книга.txt", Title: "Книга", Format: "txt",
		Size: offlineBookBytes + 1, SHA256: strings.Repeat("0", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.write(append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...)); err != nil {
		t.Fatal(err)
	}
	if err := wire.expectStatus(nearbyIdle); !errors.Is(err, errNearbyProtocol) {
		t.Fatalf("отправитель не получил отказ: %v", err)
	}
	if err := <-done; !errors.Is(err, errNearbyProtocol) {
		t.Fatalf("превышение размера не отклонено: %v", err)
	}
	assertNearbyStagingClean(t, receiver)
}

func assertNearbyStagingClean(t *testing.T, receiver *readerSession) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(receiver.local.deviceDir, ".pending-transfer-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("остались временные файлы передачи: %v (%v)", files, err)
	}
}
