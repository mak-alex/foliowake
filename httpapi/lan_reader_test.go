package httpapi

import (
	"encoding/json"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLANReaderOnlyReadsSharedLocalBooksWithoutOwnerState(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const address = "192.168.45.20:17410"
	const peer = "192.168.45.21:60000"
	const content = "Текст для проверки гостевого чтения без записи в личный профиль."
	directory := t.TempDir()
	name := filepath.Join(directory, "Book.txt")
	if err = os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	for _, def := range []source.Definition{
		{ID: "shelf", Kind: "files", Path: directory, Enabled: true},
		{ID: "disabled", Kind: "files", Path: directory},
		{ID: "managed-books", Kind: "files", Path: directory, Enabled: true},
	} {
		if _, err = app.SaveSource(def); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"shelf", "disabled", "managed-books", "unregistered"} {
		entry := source.Entry{SourceID: id, Key: "file:" + name, Format: "txt", Availability: "present",
			Location: source.Locator{Path: name}, Metadata: book.Metadata{Title: id, Language: id}}
		if err = app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 1); err != nil {
			t.Fatal(err)
		}
	}
	member := catalog.WithProfile(t.Context(), "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	private := source.Entry{SourceID: "shelf", Key: "private", Format: "txt", Metadata: book.Metadata{Title: "private"}, Location: source.Locator{Path: name}}
	if err = app.Catalog.UpsertBatch(member, []source.Entry{private}, 1); err != nil {
		t.Fatal(err)
	}
	bookID := catalog.ID("shelf", "file:"+name)
	position := book.Position{Fraction: .75}
	status := "finished"
	if _, err = app.Catalog.PatchState(t.Context(), bookID, catalog.StatePatch{Position: &position, Status: &status}); err != nil {
		t.Fatal(err)
	}
	handler := NewLANReader(app, netip.MustParseAddrPort(address), netip.MustParsePrefix("192.168.45.0/24"), "")
	request := func(method, path string) *http.Request {
		r := httptest.NewRequest(method, path, nil).WithContext(t.Context())
		r.Host, r.RemoteAddr = address, peer
		r.Header.Set("X-LibreShelf-Client", "web")
		return r
	}
	call := func(r *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d вместо %d: %s", r.Method, r.URL.Path, w.Code, want, w.Body.String())
		}
		return w
	}
	call(request("GET", "/"), 200)
	settings := call(request("GET", "/api/v1/settings"), 200)
	if settings.Header().Get("X-LibreShelf-Access") != "lan-reader" || settings.Header().Get("Content-Security-Policy") == "" ||
		strings.Contains(settings.Body.String(), directory) {
		t.Fatal("режим чтения не определился без учётной записи или выдал путь источника")
	}
	sources := call(request("GET", "/api/v1/sources"), 200)
	var published struct{ Items []source.Definition }
	if err = json.Unmarshal(sources.Body.Bytes(), &published); err != nil || len(published.Items) != 1 ||
		published.Items[0].Name != filepath.Base(directory) || strings.Contains(sources.Body.String(), directory) {
		t.Fatal("опубликован непроверенный источник или физический путь к нему", err)
	}
	books := call(request("GET", "/api/v1/books"), 200)
	var page catalog.Page[catalog.Record]
	if err = json.Unmarshal(books.Body.Bytes(), &page); err != nil || page.Total != 1 || len(page.Items) != 1 ||
		page.Items[0].ID != bookID || page.Items[0].State.Status != "unread" || strings.Contains(books.Body.String(), directory) {
		t.Fatal("каталог гостя вышел за пределы опубликованного источника", err)
	}
	facets := call(request("GET", "/api/v1/facets"), 200)
	var counts catalog.Facets
	if err = json.Unmarshal(facets.Body.Bytes(), &counts); err != nil || counts.Total != 1 || len(counts.Sources) != 1 || len(counts.Languages) != 1 {
		t.Fatal("фасеты включили закрытую часть каталога", err)
	}
	for _, id := range []string{"disabled", "managed-books", "unregistered"} {
		call(request("GET", "/api/v1/books/"+catalog.ID(id, "file:"+name)), 404)
	}
	call(request("GET", "/api/v1/books/"+catalog.ID("shelf", "private")), 404)
	call(request("GET", "/api/v1/books/"+bookID+"/cover"), 200)
	open := request("POST", "/api/v1/books/"+bookID+"/open")
	open.Header.Set("Origin", "http://"+address)
	opened := call(open, 200)
	var session service.ReadingSession
	if err = json.Unmarshal(opened.Body.Bytes(), &session); err != nil || session.ID == "" || session.Position.Fraction != 0 {
		t.Fatal("гость не открыл книгу с чистой позицией", err)
	}
	path := "/api/v1/reader/" + session.ID + "/chapters/0"
	if chapter := call(request("GET", path), 200); !strings.Contains(chapter.Body.String(), content) {
		t.Fatal("гость не получил текст книги")
	}
	otherPeer := request("GET", path)
	otherPeer.RemoteAddr = "192.168.45.22:60000"
	call(otherPeer, 400)
	call(request("DELETE", "/api/v1/reader/"+session.ID), 200)
	call(request("GET", path), 400)
	var unclosed service.ReadingSession
	if err = json.Unmarshal(call(open, 200).Body.Bytes(), &unclosed); err != nil {
		t.Fatal(err)
	}
	record, err := app.Catalog.Get(t.Context(), bookID)
	if err != nil || record.State.Status != status || record.State.Position.Fraction != .75 || record.Metadata.Title != "shelf" {
		t.Fatal("гостевое чтение изменило библиотеку владельца", err)
	}
	for _, route := range []struct{ method, path string }{
		{"PATCH", "/api/v1/books/" + bookID + "/state"}, {"GET", "/api/v1/books/" + bookID + "/download"},
		{"POST", "/api/v1/auth/login"}, {"POST", "/api/v1/auth/device-connect"}, {"GET", "/api/v1/auth/profile"},
		{"POST", "/api/v1/imports/books"}, {"GET", "/api/v1/annotations"}, {"PUT", "/api/v1/settings"}, {"GET", "/api/v1/jobs"},
	} {
		probe := request(route.method, route.path)
		probe.Header.Set("Authorization", "Bearer fixture-owner")
		call(probe, 403)
	}
	for _, modify := range []func(*http.Request){
		func(r *http.Request) { r.Host = "foreign.example:17410" },
		func(r *http.Request) { r.RemoteAddr = "192.168.46.21:60000" },
		func(r *http.Request) { r.Header.Set("Origin", "https://"+address) },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", peer) },
		func(r *http.Request) { r.Header.Set("Forwarded", "for="+peer) },
	} {
		probe := request("GET", "/")
		modify(probe)
		call(probe, 403)
	}
	if _, err = app.SaveSource(source.Definition{ID: "shelf", Kind: "files", Path: directory}); err != nil {
		t.Fatal(err)
	}
	call(request("GET", "/api/v1/books/"+bookID), 404)
	call(request("GET", "/api/v1/reader/"+unclosed.ID+"/chapters/0"), 400)
}
