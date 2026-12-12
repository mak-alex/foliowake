package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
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
				t.Fatalf("не дождались шага %s: %+v", phase, status.Nearby)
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
	join := map[string]string{"action": "join", "link": invite.Link}
	post(receiver, join, false, http.StatusForbidden)
	post(receiver, join, true, http.StatusNoContent)
	offer := wait(receiver, "offered")
	receiver.local.mu.Lock()
	savedBeforeApproval := len(receiver.local.books)
	receiver.local.mu.Unlock()
	if offer.Sending || offer.Title != "Передача" || offer.Format != "txt" || offer.Total != int64(len(contents)) || offer.Bytes != 0 || savedBeforeApproval != 0 {
		t.Fatalf("предложение до согласия: %+v, сохранено %d", offer, savedBeforeApproval)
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
