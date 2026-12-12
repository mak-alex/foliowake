package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"libreshelf/service"
	"libreshelf/source"
)

func TestDefaultOPDSIsAvailableOnceAndCanBeRemoved(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	initial := app.Config()
	api := New(app)
	items := func() []source.Definition {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/sources", nil)
		req.RemoteAddr = "127.0.0.1:4321"
		api.ServeHTTP(w, req)
		var reply struct{ Items []source.Definition }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatalf("источники: %d %s", w.Code, w.Body)
		}
		return reply.Items
	}
	def := source.DefaultOPDS()
	if list := items(); len(list) != 1 || list[0].ID != def.ID || list[0].URL != def.URL || !list[0].Enabled {
		t.Fatalf("источник по умолчанию отсутствует: %+v", list)
	}
	def.ID = "legacy-flibusta"
	def.URL += "/"
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	if list := items(); len(list) != 1 || list[0].ID != def.ID {
		t.Fatalf("прежний источник продублирован: %+v", list)
	}
	if err := app.DeleteSource(def.ID); err != nil {
		t.Fatal(err)
	}
	initial.Library.PageSize++
	data, err := json.Marshal(initial)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1/api/v1/settings", bytes.NewReader(data))
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-LibreShelf-Client", "test")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("сохранение настроек: %d %s", w.Code, w.Body)
	}
	if list := items(); len(list) != 0 {
		t.Fatalf("удалённый источник появился снова: %+v", list)
	}
}

func TestMobileOPDSSearchAndPrivateAcquisition(t *testing.T) {
	outsideRequests := atomic.Int64{}
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsideRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer outside.Close()
	feed := func(content string) string {
		return `<feed xmlns="http://www.w3.org/2005/Atom"><title>Сетевой каталог</title>` + content + `</feed>`
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/opds":
			io.WriteString(w, feed(`<link rel="search" href="/search?q={searchTerms}" type="application/atom+xml"/>`))
		case "/search":
			if r.URL.Query().Get("q") != "Сияние" {
				t.Errorf("неверный поисковый запрос: %q", r.URL.RawQuery)
			}
			io.WriteString(w, feed(`<entry><id>publication:1</id><title>Сияние</title><link rel="http://opds-spec.org/acquisition/open-access" href="/book.txt" type="text/plain"/></entry>`))
		case "/book.txt":
			io.WriteString(w, "Первая строка книги.\nВторая строка.")
		case "/redirect":
			http.Redirect(w, r, outside.URL, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	def, err := app.SaveSource(source.Definition{Kind: "opds", Name: "Проверочный каталог", URL: upstream.URL + "/opds", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := app.Catalog.CreateInvite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := app.Catalog.RegisterProfile(t.Context(), invite.Invite, "reader-opds", "reader@opds.test", "Publication test password")
	if err != nil {
		t.Fatal(err)
	}
	const owner = "owner-test-token-at-least-24-characters"
	server := httptest.NewTLSServer(NewMobile(app, owner))
	defer server.Close()
	request := func(method, path, token string, entry *source.Entry, status int, output any) {
		t.Helper()
		var stream io.Reader
		if entry != nil {
			data, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			stream = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, stream)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-LibreShelf-Client", "test")
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			body, _ := io.ReadAll(res.Body)
			t.Fatalf("%s %s: HTTP %d, %s", method, path, res.StatusCode, body)
		}
		if output != nil {
			if err := json.NewDecoder(res.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		}
	}
	prefix := "/api/v1/sources/" + def.ID
	var results source.Feed
	request(http.MethodGet, prefix+"/browse?q="+url.QueryEscape("Сияние"), profile.Token, nil, http.StatusOK, &results)
	if len(results.Entries) != 1 || results.Entries[0].Metadata.Title != "Сияние" {
		t.Fatalf("поиск: %+v", results)
	}
	var imported service.ImportedBook
	request(http.MethodPost, prefix+"/acquire", profile.Token, &results.Entries[0], http.StatusOK, &imported)
	var duplicate service.ImportedBook
	request(http.MethodPost, prefix+"/acquire", profile.Token, &results.Entries[0], http.StatusOK, &duplicate)
	if !duplicate.Duplicate || duplicate.ID != imported.ID || duplicate.Location.Archive != imported.Location.Archive {
		t.Fatal("повторная загрузка добавила новую запись или новый архив")
	}
	request(http.MethodGet, "/api/v1/books/"+imported.ID, owner, nil, http.StatusNotFound, nil)
	request(http.MethodGet, prefix+"/browse?url="+url.QueryEscape(outside.URL), profile.Token, nil, http.StatusBadRequest, nil)
	request(http.MethodGet, prefix+"/browse?url="+url.QueryEscape(upstream.URL+"/redirect"), profile.Token, nil, http.StatusBadRequest, nil)
	results.Entries[0].Location.URL = upstream.URL + "/redirect"
	request(http.MethodPost, prefix+"/acquire", profile.Token, &results.Entries[0], http.StatusBadRequest, nil)
	if outsideRequests.Load() != 0 {
		t.Fatal("запрос покинул пределы подключённого каталога")
	}
}
