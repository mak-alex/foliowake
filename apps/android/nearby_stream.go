package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"libreshelf/book"
	"libreshelf/source"
)

const (
	nearbyChunk    = 256 << 10
	nearbyMaxOffer = 2048
	nearbyIdle     = 20 * time.Second
	nearbyConsent  = 60 * time.Second
	nearbyOK       = byte(1)
	nearbyDecline  = byte(2)
	nearbyInvalid  = byte(3)
	nearbyFailed   = byte(4)
	nearbyBadHash  = byte(5)
)

var (
	errNearbyProtocol   = errors.New("получены неверные данные передачи")
	errNearbyDeclined   = errors.New("получатель не принял книгу")
	errNearbySave       = errors.New("не удалось сохранить книгу на устройстве получателя")
	errNearbyHash       = errors.New("контрольная сумма полученной книги не совпала")
	errNearbyConnection = errors.New("соединение для передачи книги прервалось или не установлено")
	errNearbyNotLocal   = errors.New("книга ещё не сохранена на устройстве или превышает предел размера")
)

type nearbyBookOffer struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Format string `json:"format"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type nearbyBookProgress struct {
	Acknowledged int64
	Total        int64
	Saving       bool
}

func (a nearbyBookAction) report(sent, total int64) {
	if a.Progress != nil {
		a.Progress(nearbyBookProgress{Acknowledged: sent, Total: total, Saving: sent == total})
	}
}

type nearbyWire struct{ net.Conn }

func (w nearbyWire) read(data []byte, timeout time.Duration) error {
	if err := w.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	_, err := io.ReadFull(w.Conn, data)
	return err
}

func (w nearbyWire) write(data []byte) error {
	if err := w.SetWriteDeadline(time.Now().Add(nearbyIdle)); err != nil {
		return err
	}
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func (w nearbyWire) sendStatus(code byte) error {
	return w.write([]byte{code})
}

func (w nearbyWire) expectStatus(timeout time.Duration) error {
	var response [1]byte
	if err := w.read(response[:], timeout); err != nil {
		return err
	}
	switch response[0] {
	case nearbyOK:
		return nil
	case nearbyDecline:
		return errNearbyDeclined
	case nearbyFailed:
		return errNearbySave
	case nearbyBadHash:
		return errNearbyHash
	default:
		return errNearbyProtocol
	}
}

func readNearbyClaim(conn io.Reader, invite nearbyBookInvite) error {
	var claim [33]byte
	_, err := io.ReadFull(conn, claim[:])
	if err != nil || claim[0] != nearbySend+nearbyReceive-invite.role ||
		subtle.ConstantTimeCompare(claim[1:], invite.secret[:]) != 1 {
		return errNearbyInvite
	}
	return nil
}

func nearbyError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var network net.Error
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.As(err, &network) {
		return errNearbyConnection
	}
	return err
}

func (s *readerSession) runNearbyBook(ctx context.Context, wire nearbyWire, action nearbyBookAction) (nearbyBookResult, error) {
	if action.SendBookID != "" {
		err := s.sendNearbyBook(ctx, wire, action)
		return nearbyBookResult{}, nearbyError(ctx, err)
	}
	result, err := s.receiveNearbyBook(ctx, wire, action)
	return result, nearbyError(ctx, err)
}

func (s *readerSession) sendNearbyBook(ctx context.Context, wire nearbyWire, action nearbyBookAction) error {
	item, path, name := s.local.bookFileForSharing(action.SendBookID)
	if path == "" || item.Bytes <= 0 || item.Bytes > offlineBookBytes {
		return errNearbyNotLocal
	}
	file, err := os.Open(path)
	if err != nil {
		return errNearbyNotLocal
	}
	defer file.Close()
	digest := sha256.New()
	n, err := io.Copy(digest, source.LimitReadCloser(ctx, file, item.Bytes))
	if err != nil || n != item.Bytes {
		return errNearbyNotLocal
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return errNearbyNotLocal
	}
	title := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, item.Record.Metadata.Title))
	if title == "" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	titleRunes := []rune(title)
	offer := nearbyBookOffer{Name: name, Title: string(titleRunes[:min(100, len(titleRunes))]), Format: item.Record.Format,
		Size: item.Bytes, SHA256: hex.EncodeToString(digest.Sum(nil))}
	data, err := json.Marshal(offer)
	if err != nil || len(data) > nearbyMaxOffer {
		return errNearbyProtocol
	}
	if err := wire.write(append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...)); err != nil {
		return err
	}
	if action.Offered != nil {
		action.Offered()
	}
	if err := wire.expectStatus(nearbyConsent + nearbyHandshake); err != nil {
		return err
	}
	action.report(0, offer.Size)
	buffer := make([]byte, nearbyChunk)
	var ack [8]byte
	for sent := int64(0); sent < offer.Size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buffer[:min(int64(len(buffer)), offer.Size-sent)]
		if _, err := io.ReadFull(file, chunk); err != nil {
			return errNearbyNotLocal
		}
		if err := wire.write(chunk); err != nil {
			return err
		}
		if err := wire.read(ack[:], nearbyIdle); err != nil {
			return err
		}
		sent += int64(len(chunk))
		switch binary.BigEndian.Uint64(ack[:]) {
		case 0:
			return errNearbySave
		case uint64(sent):
			action.report(sent, offer.Size)
		default:
			return errNearbyProtocol
		}
	}
	return wire.expectStatus(nearbyConsent)
}

func (s *readerSession) receiveNearbyBook(ctx context.Context, wire nearbyWire, action nearbyBookAction) (nearbyBookResult, error) {
	offer, err := s.readNearbyOffer(wire)
	if err != nil {
		_ = wire.sendStatus(nearbyInvalid)
		return nearbyBookResult{}, err
	}
	if err := waitNearbyConsent(ctx, wire, action, offer); err != nil {
		return nearbyBookResult{}, err
	}
	file, err := os.CreateTemp(s.local.deviceDir, ".pending-transfer-*."+offer.Format)
	if err != nil {
		_ = wire.sendStatus(nearbyFailed)
		return nearbyBookResult{}, errNearbySave
	}
	defer os.Remove(file.Name())
	digest := sha256.New()
	err = stageNearbyBook(ctx, wire, action, io.MultiWriter(file, digest), offer.Size)
	closeErr := file.Close()
	if err != nil {
		return nearbyBookResult{}, err
	}
	if closeErr != nil {
		_ = wire.sendStatus(nearbyFailed)
		return nearbyBookResult{}, errNearbySave
	}
	if !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), offer.SHA256) {
		_ = wire.sendStatus(nearbyBadHash)
		return nearbyBookResult{}, errNearbyHash
	}
	id, duplicate, err := s.importLocalBook(ctx, file.Name(), offer.Name, book.Metadata{}, true)
	if err != nil {
		_ = wire.sendStatus(nearbyFailed)
		return nearbyBookResult{}, err
	}
	// При потере финального ответа получатель всё равно сохранил книгу.
	return nearbyBookResult{BookID: id, Duplicate: duplicate}, wire.sendStatus(nearbyOK)
}

func waitNearbyConsent(ctx context.Context, wire nearbyWire, action nearbyBookAction, offer nearbyBookOffer) error {
	if err := wire.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	consent, cancel := context.WithTimeout(ctx, nearbyConsent)
	defer cancel()
	peer := make(chan error, 1)
	go func() {
		// До согласия отправитель ждёт ответ, поэтому чтение отслеживает разрыв соединения.
		var extra [1]byte
		_, err := io.ReadFull(wire.Conn, extra[:])
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			peer <- nil
			return
		}
		if err == nil {
			err = errNearbyProtocol
		}
		peer <- err
		cancel()
	}()
	accepted := action.Accept(consent, offer)
	waitErr := consent.Err()
	if err := wire.SetReadDeadline(time.Now()); err != nil {
		_ = wire.Close()
	}
	// После решения следующую фазу читает только основной поток передачи.
	if err := <-peer; err != nil {
		return err
	}
	if !accepted || waitErr != nil {
		_ = wire.sendStatus(nearbyDecline)
		if waitErr != nil {
			return waitErr
		}
		return errNearbyDeclined
	}
	return ctx.Err()
}

func stageNearbyBook(ctx context.Context, wire nearbyWire, action nearbyBookAction, output io.Writer, total int64) error {
	if err := wire.sendStatus(nearbyOK); err != nil {
		return err
	}
	action.report(0, total)
	buffer := make([]byte, nearbyChunk)
	var ack [8]byte
	for received := int64(0); received < total; {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buffer[:min(int64(len(buffer)), total-received)]
		if err := wire.read(chunk, nearbyIdle); err != nil {
			return err
		}
		if _, err := output.Write(chunk); err != nil {
			_ = wire.write(make([]byte, len(ack)))
			return errNearbySave
		}
		received += int64(len(chunk))
		binary.BigEndian.PutUint64(ack[:], uint64(received))
		if err := wire.write(ack[:]); err != nil {
			return err
		}
		action.report(received, total)
	}
	return ctx.Err()
}

func (s *readerSession) readNearbyOffer(wire nearbyWire) (nearbyBookOffer, error) {
	var offer nearbyBookOffer
	var header [2]byte
	if err := wire.read(header[:], nearbyConsent); err != nil {
		return offer, err
	}
	size := binary.BigEndian.Uint16(header[:])
	if size == 0 || size > nearbyMaxOffer {
		return offer, errNearbyProtocol
	}
	data := make([]byte, size)
	if err := wire.read(data, nearbyIdle); err != nil {
		return offer, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&offer) != nil || decoder.Decode(new(any)) != io.EOF ||
		offer.Size <= 0 || offer.Size > offlineBookBytes || !validFingerprint(offer.SHA256) ||
		offer.Name == "" || offer.Title == "" || len(offer.Name) > 512 || len(offer.Title) > 512 ||
		strings.ContainsAny(offer.Name, "/\\") || strings.ContainsFunc(offer.Name+offer.Title, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) {
		return nearbyBookOffer{}, errNearbyProtocol
	}
	handler, err := s.local.formats.ForPath(offer.Name)
	if err != nil || handler.ID() != offer.Format {
		return nearbyBookOffer{}, errNearbyProtocol
	}
	return offer, nil
}
