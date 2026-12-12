package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestOPDSAcquisitionUsesServerOrPersistentDeviceQueue(t *testing.T) {
	const remoteID = "01020304050607080900112233445566"
	const token = "profile-token"
	const text = "Оригинал книги из OPDS.\n\nПродолжение."
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	member, err := archive.Create("books/original.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(member, text); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	var downloads, acquisitions, uploads atomic.Int32
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("внешний каталог получил данные авторизации домашнего сервера")
		}
		switch r.URL.Path {
		case "/opds":
			_, _ = io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Тестовый OPDS</title><entry><id>book:1</id><title>Книга OPDS</title><link rel="http://opds-spec.org/acquisition/open-access" type="text/plain" href="/book"/></entry></feed>`)
		case "/book":
			http.Redirect(w, r, "/book.zip", http.StatusFound)
		case "/book.zip":
			downloads.Add(1)
			_, _ = w.Write(packed.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer catalog.Close()

	var rejectAcquisition atomic.Bool
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "аккаунт не имеет доступа", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Pattern = r.Method + " " + r.URL.Path; r.Pattern {
		case "GET /api/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "test", "ready": true, "offline_writes": true})
		case "GET /api/v1/sources":
			// В семейном профиле источник известен по идентификатору, адрес приходит из корневой страницы.
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []source.Definition{{ID: "trusted", Name: "Тестовый OPDS", Kind: "opds", Enabled: true}}})
		case "GET /api/v1/sources/trusted/browse":
			_ = json.NewEncoder(w).Encode(source.Feed{Title: "Тестовый OPDS", URL: catalog.URL + "/opds"})
		case "POST /api/v1/sources/trusted/acquire":
			acquisitions.Add(1)
			if rejectAcquisition.Load() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":"источник отключён"}`)
				return
			}
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("запрос получения книги потерял формат JSON")
			}
			_ = json.NewEncoder(w).Encode(localRecord{ID: remoteID, Format: "txt"})
		case "POST /api/v1/imports/books":
			upload, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			part, err := upload.NextPart()
			if err != nil {
				t.Error(err)
				return
			}
			data, err := io.ReadAll(part)
			if err != nil || part.FormName() != "files" || part.FileName() != "Книга OPDS.txt" || string(data) != text {
				t.Errorf("передана не исходная книга: %s, %s, %v", part.FileName(), data, err)
			}
			uploads.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{{ID: remoteID, Format: "txt", State: recordState{Status: "unread"}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer home.Close()

	var homeAvailable atomic.Bool
	homeAvailable.Store(true)
	origin, err := url.Parse(home.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DisableKeepAlives: true}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !homeAvailable.Load() {
			return nil, errors.New("домашний сервер временно недоступен")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	client := &http.Client{Transport: transport}
	dir := t.TempDir()
	pair := pairing{origin: origin, token: token, accountID: "private-profile"}
	open := func(pair pairing) *readerSession {
		t.Helper()
		session, err := newOfflineSession(t.Context(), pair, client, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.close)
		return session
	}
	request := func(session *readerSession, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		session.ServeHTTP(w, httptest.NewRequest(method, session.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d, %s", method, path, w.Code, w.Body.String())
		}
		return w
	}

	session := open(pair)
	session.syncOffline()
	request(session, http.MethodGet, "/api/v1/sources", "", http.StatusOK)
	request(session, http.MethodGet, "/api/v1/sources/trusted/browse?url=", "", http.StatusOK)
	const path = "/api/v1/sources/trusted/acquire"
	payload, _ := json.Marshal(source.Entry{
		Location: source.Locator{URL: catalog.URL + "/book"},
		Format:   "txt",
		Metadata: book.Metadata{Title: "Книга OPDS", Description: "Аннотация каталога"},
	})
	serverResult := request(session, http.MethodPost, path, string(payload), http.StatusOK)
	if !strings.Contains(serverResult.Body.String(), remoteID) || acquisitions.Load() != 1 || downloads.Load() != 0 {
		t.Fatal("при доступном сервере приложение загружает файл самостоятельно")
	}
	rejectAcquisition.Store(true)
	request(session, http.MethodPost, path, string(payload), http.StatusForbidden)
	if downloads.Load() != 0 {
		t.Fatal("явный отказ сервера обходится запросом с устройства")
	}

	homeAvailable.Store(false)
	localResult := request(session, http.MethodPost, path, string(payload), http.StatusOK)
	var saved localRecord
	if err := json.Unmarshal(localResult.Body.Bytes(), &saved); err != nil || !saved.DeviceBook || saved.ID == remoteID ||
		saved.Metadata.Title != "Книга OPDS" || saved.Metadata.Description != "Аннотация каталога" {
		t.Fatalf("неверная локальная запись: %+v, %v", saved, err)
	}
	local, ok := session.local.get(saved.ID)
	if !ok {
		t.Fatal("нет локального оригинала")
	}
	original, err := os.ReadFile(session.local.localPath(local))
	if err != nil || string(original) != text || local.ImportTarget != session.local.profileKey || downloads.Load() != 1 || uploads.Load() != 0 {
		t.Fatalf("локальная копия или очередь: %+v, %q, %v", local, original, err)
	}
	session.close()
	session = open(pair)
	if w := request(session, http.MethodGet, "/android/status", "", http.StatusOK); !strings.Contains(w.Body.String(), `"opds_available":true`) {
		t.Fatal(w.Body.String())
	}
	if w := request(session, http.MethodGet, "/api/v1/sources/trusted/browse", "", http.StatusOK); !strings.Contains(w.Body.String(), "Книга OPDS") {
		t.Fatal(w.Body.String())
	}
	if w := request(session, http.MethodPost, path, string(payload), http.StatusOK); !strings.Contains(w.Body.String(), saved.ID) {
		t.Fatal("повторная загрузка создала копию на устройстве")
	}
	request(session, http.MethodPost, path, fmt.Sprintf(`{"location":{"url":"%s/book"},"format":"txt"}`, home.URL), http.StatusBadGateway)

	homeAvailable.Store(true)
	session.syncOffline()
	session.syncOffline()
	local, ok = session.local.get(saved.ID)
	if !ok || uploads.Load() != 1 || local.RemoteID != remoteID || local.ImportTarget != session.local.profileKey {
		t.Fatalf("оригинал не отправлен после перезапуска: отправок %d, книга %+v", uploads.Load(), local)
	}
	session.close()

	other := open(pairing{origin: origin, token: "unrelated", accountID: "other-profile"})
	if _, ok := other.local.get(saved.ID); ok {
		t.Fatal("устройство показало локальную книгу другому профилю")
	}
	if _, ok := other.local.opdsSource("trusted"); ok {
		t.Fatal("каталог устройства показан другому профилю")
	}
}
