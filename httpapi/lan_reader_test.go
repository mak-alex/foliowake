package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		path := "/api/v1/books/" + catalog.ID(id, "file:"+name)
		call(request("GET", path), 404)
		call(request("GET", path+"/cover"), 404)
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
		{"POST", "/api/v1/imports/books"}, {"GET", "/api/v1/annotations"},
		{"GET", "/api/v1/annotations/" + strings.Repeat("0", 32)}, {"PUT", "/api/v1/settings"}, {"GET", "/api/v1/jobs"},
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

func TestLANReaderRepairsVisibleEmbeddedMetadataAndEvictedCover(t *testing.T) {
	var requests atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer provider.Close()
	root := t.TempDir()
	settings, err := config.Open(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = settings.Update(func(c *config.Config) error {
		c.Network.AllowRemoteMetadata = true
		c.Network.MetadataEndpoint = provider.URL
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	app, err := service.New(t.Context(), service.Options{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const address = "192.168.45.20:17410"
	const peer = "192.168.45.21:60000"
	const member = "123.fb2"
	const title = "Название из архива"
	const annotation = "Встроенная аннотация"
	rootBooks := t.TempDir()
	archive := filepath.Join(rootBooks, "books.zip")
	var imageFile, zipFile bytes.Buffer
	if err = png.Encode(&imageFile, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(&zipFile)
	file, err := zw.Create(member)
	if err != nil {
		t.Fatal(err)
	}
	raw := `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
<description><title-info><book-title>` + title + `</book-title>
<author><first-name>Иван</first-name><last-name>Примеров</last-name></author>
<annotation><p>` + annotation + `</p></annotation><coverpage><image l:href="#cover"/></coverpage><lang>ru</lang></title-info>
<publish-info><isbn>978-0-00-000000-0</isbn></publish-info></description>
<body><section><p>Текст книги.</p></section></body>
<binary id="cover" content-type="image/png">` + base64.StdEncoding.EncodeToString(imageFile.Bytes()) + `</binary></FictionBook>`
	if _, err = file.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(archive, zipFile.Bytes(), 0444); err != nil {
		t.Fatal(err)
	}
	if _, err = app.SaveSource(source.Definition{ID: "shelf", Kind: "files", Path: rootBooks, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{
		SourceID: "shelf", Key: "zip:books.zip\x00" + member, Format: "fb2", Availability: "present",
		Location: source.Locator{Archive: archive, Member: member}, Metadata: book.Metadata{Title: "123", Language: "und"},
	}
	if err = app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(entry.SourceID, entry.Key)
	status := "finished"
	position := book.Position{Fraction: .75}
	if _, err = app.Catalog.PatchState(t.Context(), id, catalog.StatePatch{Status: &status, Position: &position}); err != nil {
		t.Fatal(err)
	}
	guest := NewLANReader(app, netip.MustParseAddrPort(address), netip.MustParsePrefix("192.168.45.0/24"), "")
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/books/"+id+path, nil).WithContext(t.Context())
		r.Host, r.RemoteAddr = address, peer
		w := httptest.NewRecorder()
		guest.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d: %s", path, w.Code, w.Body.String())
		}
		return w
	}
	if initial := get("/cover"); initial.Header().Get("X-LibreShelf-Metadata-State") != "basic" ||
		initial.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("первый запрос должен вернуть временную обложку: %v", initial.Header())
	}
	awaitCover := func(metadataState string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			cover := get("/cover")
			if cover.Header().Get("X-LibreShelf-Metadata-State") == metadataState &&
				cover.Header().Get("Content-Type") == "image/png" {
				if !bytes.Equal(cover.Body.Bytes(), imageFile.Bytes()) {
					t.Fatal("получена другая обложка")
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("не получена встроенная обложка: %v", cover.Header())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	awaitCover("enriched")
	var visible catalog.Record
	if err = json.Unmarshal(get("").Body.Bytes(), &visible); err != nil || visible.ID != id ||
		visible.Metadata.Title != title || visible.Metadata.Description != annotation ||
		visible.Metadata.Language != "ru" || strings.Join(visible.Metadata.Authors, ",") != "Иван Примеров" ||
		visible.State.Position.Fraction != 0 || visible.Location.Archive != "" {
		t.Fatalf("сведения гостя: %+v; %v", visible, err)
	}
	owner, err := app.Catalog.Get(t.Context(), id)
	if err != nil || owner.State.Status != status || owner.State.Position.Fraction != .75 {
		t.Fatalf("позиция владельца изменилась: %+v; %v", owner.State, err)
	}
	const correctedTitle = "Название, исправленное вручную"
	owner.Metadata.Title = correctedTitle
	if err = app.Catalog.SetMetadata(t.Context(), id, owner.Metadata, true); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(owner.CoverPath); err != nil {
		t.Fatal(err)
	}
	if evicted := get("/cover"); evicted.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatal("не воспроизведено вытеснение обложки")
	}
	awaitCover("manual")
	if current, err := app.Catalog.Get(t.Context(), id); err != nil || current.Metadata.Title != correctedTitle {
		t.Fatalf("изменилось ручное исправление: %v; %v", current.Metadata, err)
	}
	if err = app.Close(); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("гостевой запрос обратился к внешнему поставщику")
	}
	original, err := os.ReadFile(archive)
	if err != nil || !bytes.Equal(original, zipFile.Bytes()) {
		t.Fatalf("исходный архив изменился: %v", err)
	}
}
