package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/txt"
)

func TestNearbyIPv4AddressesKeepPrivateIPv4(t *testing.T) {
	prefixes := []string{"192.168.2.5/24", "10.0.2.16/24", "192.168.2.5/32", "8.8.8.8/24", "127.0.0.1/8", "fc00::2/64", "bad"}
	want := []netip.Addr{netip.MustParseAddr("10.0.2.16"), netip.MustParseAddr("192.168.2.5")}
	if got := nearbyIPv4Addresses(prefixes); !slices.Equal(got, want) {
		t.Fatalf("адреса для приглашения: %v, ожидаются %v", got, want)
	}
}

func TestNearbyAndroidJobApprovalAndOpen(t *testing.T) {
	sender := openCoverTestLibrary(t, t.TempDir())
	receiver := openCoverTestLibrary(t, t.TempDir())
	bookID, contents := nearbyTestBook(t, sender)
	request := func(s *readerSession, method, path string, body map[string]string, client bool) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, s.androidOrigin()+path, bytes.NewReader(data))
		if client {
			r.Header.Set("X-LibreShelf-Client", "android")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	wait := func(s *readerSession, phase string) nearbyJobView {
		t.Helper()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			w := request(s, http.MethodGet, "/android/status", nil, false)
			var status struct {
				Nearby *nearbyJobView `json:"nearby_transfer"`
			}
			if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &status) != nil {
				t.Fatalf("статус передачи: %d %s", w.Code, w.Body)
			}
			if status.Nearby != nil && status.Nearby.Phase == phase {
				return *status.Nearby
			}
			if status.Nearby != nil && !status.Nearby.active() {
				t.Fatalf("не дождались шага %s: %+v", phase, status.Nearby)
			}
			select {
			case <-tick.C:
			case <-deadline.C:
				var current string
				if status.Nearby != nil {
					current = status.Nearby.Phase
				}
				t.Fatalf("не дождались шага %s, текущее состояние %q", phase, current)
			}
		}
	}
	post := func(s *readerSession, body map[string]string, client bool, want int) {
		t.Helper()
		if w := request(s, http.MethodPost, "/android/nearby", body, client); w.Code != want {
			t.Fatalf("ответ на %s: %d %s", body["action"], w.Code, w.Body)
		}
	}
	post(sender, map[string]string{"action": "host", "book": bookID, "address": nearbyTestAddr.String()}, true, http.StatusBadRequest)
	if err := sender.startNearbyJob(bookID, nearbyTestAddr, ""); err != nil {
		t.Fatal(err)
	}
	invite := wait(sender, "waiting")
	if !invite.Sending || !strings.HasPrefix(invite.QR, "data:image/png;base64,") || invite.Link == "" {
		t.Fatalf("нет QR отправителя: %+v", invite)
	}
	var launched mobileApp
	launched.openAppURL(invite.Link)
	if launched.nearbyIncoming != invite.Link {
		t.Fatal("ссылка системного сканера не сохранена до открытия библиотеки")
	}
	mode, err := receiver.nearbyJobs.storeInvitation(launched.nearbyIncoming, time.Now())
	if err != nil || mode != "receive" || receiver.nearbyJobs.snapshot() != nil {
		t.Fatalf("внешнее приглашение не должно автоматически подключаться: %q, %v", mode, err)
	}
	getInvitation := func(path string, client bool) string {
		t.Helper()
		w := request(receiver, http.MethodGet, path, nil, client)
		var response struct{ Invitation string }
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatalf("приглашение: %d %s", w.Code, w.Body)
		}
		return response.Invitation
	}
	if getInvitation("/android/nearby", false) != "" || getInvitation("/android/nearby?book="+bookID, true) != "" ||
		getInvitation("/android/nearby?unknown=true", true) != "" || getInvitation("/android/nearby", true) != invite.Link {
		t.Fatal("приглашение должно быть доступно только доверенному диалогу своей роли")
	}
	join := map[string]string{"action": "join", "link": getInvitation("/android/nearby", true)}
	post(receiver, join, false, http.StatusForbidden)
	post(receiver, join, true, http.StatusNoContent)
	if getInvitation("/android/nearby", true) != "" {
		t.Fatal("использованное приглашение осталось в поле")
	}
	offer := wait(receiver, "offered")
	receiver.local.mu.Lock()
	savedBeforeApproval := len(receiver.local.books)
	receiver.local.mu.Unlock()
	if offer.Sending || offer.Title != "Передача" || offer.Format != "txt" || offer.Total != int64(len(contents)) || offer.Bytes != 0 || savedBeforeApproval != 0 {
		t.Fatalf("предложение до согласия: %+v, сохранено %d", offer, savedBeforeApproval)
	}
	waiting := wait(sender, "awaiting_consent")
	if waiting.ID != invite.ID || !waiting.Sending || waiting.QR != "" || waiting.Link != "" || waiting.Bytes != 0 || waiting.Total != offer.Total {
		t.Fatal("отправитель показывает использованное приглашение или неподтверждённые байты")
	}
	post(receiver, map[string]string{"action": "accept", "job": invite.ID}, true, http.StatusConflict)
	post(receiver, map[string]string{"action": "accept", "job": offer.ID}, true, http.StatusNoContent)
	received, sent := wait(receiver, "done"), wait(sender, "done")
	for _, job := range []nearbyJobView{received, sent} {
		if job.QR != "" || job.Link != "" || job.Error != "" || job.Bytes != int64(len(contents)) || job.Total != job.Bytes {
			t.Fatalf("итог передачи: %+v", job)
		}
	}
	if !validBookID(received.BookID) || sent.BookID != "" {
		t.Fatalf("идентификаторы переданной книги: %+v / %+v", sent, received)
	}
	path := "/api/v1/books/" + received.BookID
	for _, r := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, path + "?device=true"},
		{http.MethodPost, path + "/open?device=true"},
	} {
		w := request(receiver, r.method, r.path, nil, true)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), received.BookID) {
			t.Fatalf("чтение локальной копии по %s: %d %s", r.path, w.Code, w.Body)
		}
	}
}

func TestNearbyExternalInvitationKeepsRolesAndExpiry(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	invite := nearbyBookInvite{address: netip.MustParseAddrPort("192.168.1.2:43210"), role: nearbyReceive, expires: now.Add(nearbyInviteTTL)}
	var state nearbyJobState
	mode, err := state.storeInvitation(invite.link(), now)
	if err != nil || mode != "send" || state.snapshot() != nil || state.invitation(false, now) != "" || state.invitation(true, now) != invite.link() {
		t.Fatalf("приглашение получателя не стало доступно исключительно отправителю: %s, %v", mode, err)
	}
	if _, err := state.storeInvitation("https://example.com", now); !errors.Is(err, errNearbyInvite) || state.invitation(true, now) != invite.link() {
		t.Fatal("посторонняя ссылка не должна заменять приглашение")
	}
	if state.invitation(true, invite.expires) != "" || state.invitation(true, now) != "" {
		t.Fatal("истёкшее приглашение удаляется из памяти")
	}
	if _, err := state.storeInvitation(invite.link(), invite.expires); !errors.Is(err, errNearbyInvite) {
		t.Fatal("истёкшее приглашение не принято из системного сканера")
	}
}

type delayedNearbyInspector struct {
	format.Handler
	started chan struct{}
	finish  chan struct{}
}

func (f delayedNearbyInspector) Inspect(_ context.Context, _ string) (book.Metadata, error) {
	close(f.started)
	<-f.finish
	return book.Metadata{Title: "Книга, полученная перед переключением профиля"}, nil
}

func TestNearbyProfileSwitchWaitsForCancelledSave(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	data := t.TempDir()
	old := openCoverTestLibrary(t, data)
	original := filepath.Join(t.TempDir(), "Сохранённая книга.txt")
	if err := os.WriteFile(original, []byte("Книга, существовавшая до передачи."), 0600); err != nil {
		t.Fatal(err)
	}
	kept, err := old.importLocal(ctx, original, filepath.Base(original))
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(old.local.deviceDir, "library.json")
	before, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	delay := delayedNearbyInspector{Handler: txt.New(format.Options{}), started: make(chan struct{}), finish: make(chan struct{})}
	finish := sync.OnceFunc(func() { close(delay.finish) })
	defer finish()
	old.local.formats = format.NewRegistry()
	if err := old.local.formats.Register(delay); err != nil {
		t.Fatal(err)
	}
	sender := openCoverTestLibrary(t, t.TempDir())
	id, _ := nearbyTestBook(t, sender)
	link, host, err := sender.hostBookTransfer(ctx, nearbyTestAddr, nearbyBookAction{SendBookID: id})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.startNearbyJob("", netip.Addr{}, link); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if job := old.nearbyJobs.snapshot(); job != nil && job.Phase == "offered" {
			if !old.nearbyJobs.control(job.ID, "accept") {
				t.Fatal("не удалось подтвердить предложение")
			}
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("предложение книги не появилось")
		}
	}
	select {
	case <-delay.started:
	case <-ctx.Done():
		t.Fatal("сохранение книги не началось")
	}
	if state := old.nearbyJobs.snapshot(); state.Phase != "saving" {
		t.Fatalf("ожидалось сохранение файла: %+v", state)
	}
	closed := make(chan struct{})
	go func() {
		old.close()
		close(closed)
	}()
	select {
	case <-old.ctx.Done():
	case <-ctx.Done():
		t.Fatal("предыдущая сессия не отменила сохранение")
	}
	select {
	case <-closed:
		t.Fatal("следующий профиль может открыться до завершения записи")
	case <-time.After(100 * time.Millisecond):
	}
	finish()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("завершённая передача задерживает переключение")
	}
	if state := old.nearbyJobs.snapshot(); state.Phase != "cancelled" || state.BookID != "" {
		t.Fatalf("отменённая книга попала в итог передачи: %+v", state)
	}
	if sent := <-host; sent.Err == nil {
		t.Fatal("отправитель получил подтверждение отменённой записи")
	}
	next, err := openLocalLibrary(data, "next-profile", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.reader.Close)
	if _, ok := next.get(kept); !ok || len(next.books) != 1 {
		t.Fatalf("новый профиль получил неправильный список файлов: %+v", next.books)
	}
	after, err := os.ReadFile(manifest)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("отменённая загрузка изменила общий манифест: %v", err)
	}
	assertNearbyStagingClean(t, old)
}

func TestNearbyCancelledCopyLeavesPublishedFileUntouched(t *testing.T) {
	root := t.TempDir()
	const name = "library.json"
	if err := os.WriteFile(filepath.Join(root, name), []byte("исходный список"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() {
		_, err := atomicOfflineFileContext(ctx, root, name, r, 64)
		done <- err
	}()
	if _, err := io.WriteString(w, "новый список"); err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = w.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("копия опубликована после отмены: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || string(content) != "исходный список" {
		t.Fatalf("существующий манифест изменился: %q %v", content, err)
	}
}

func TestNativeNearbyJobMessagesUseScreenLanguage(t *testing.T) {
	for _, test := range []struct {
		err    error
		en, kk string
	}{
		{errNearbyInvite, "The transfer invitation is invalid or has expired", "Тасымалдау шақыруы жарамсыз немесе мерзімі аяқталған"},
		{errNearbyBusy, "A book transfer is already in progress", "Құрылғыда кітап тасымалданып жатыр"},
		{errNearbyTrust, "Could not verify the device key from the invitation", "Шақырудағы құрылғы кілтін тексеру мүмкін болмады"},
		{errNearbyRole, "Choose a sender and a receiver for the transfer", "Тасымалдау үшін жіберуші мен алушыны таңдаңыз"},
		{errNearbyProtocol, "Invalid transfer data received", "Тасымалдаудың жарамсыз деректері алынды"},
		{errNearbyDeclined, "The recipient did not accept the book", "Алушы кітапты қабылдамады"},
		{errNearbySave, "Could not save the book on the recipient's device", "Кітапты алушының құрылғысында сақтау мүмкін болмады"},
		{errNearbyHash, "The received book checksum did not match", "Алынған кітаптың бақылау сомасы сәйкес келмеді"},
		{errNearbyConnection, "The book transfer connection was interrupted or could not be established", "Кітапты тасымалдау байланысы үзілді немесе орнатылмады"},
		{errNearbyNotLocal, "The book is not saved on this device or exceeds the size limit", "Кітап құрылғыда сақталмаған немесе өлшем шегінен асып кеткен"},
		{context.DeadlineExceeded, "The transfer timed out. Start it again.", "Тасымалдаудың күту уақыты аяқталды. Оны қайта бастаңыз."},
		{errors.New("unknown"), "Could not transfer the book. Check the local network and free space on the device.", "Кітапты тасымалдау мүмкін болмады. Жергілікті желі мен құрылғыдағы бос орынды тексеріңіз."},
	} {
		cause := errors.Join(test.err, errors.New("diagnostic"))
		for language, want := range map[androidLanguage]string{"ru": nearbyJobError(cause), "en": test.en, "kk": test.kk} {
			if got := language.nearbyJobMessage(cause); got != want {
				t.Errorf("%s: %q: got %q, want %q", language, test.err, got, want)
			}
		}
	}
}
