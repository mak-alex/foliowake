package httpapi

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/format"
	"libreshelf/format/txt"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
)

func TestOPDSDownloadRetainsActiveReaderWhenCacheIsBusy(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	library, err := catalog.Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	settings, err := config.Open(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	def := source.Definition{ID: "books", Kind: "files", Path: folder, Enabled: true}
	if err := settings.Update(func(value *config.Config) error {
		value.Sources = []source.Definition{def}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	registry := format.NewRegistry()
	if err := registry.Register(txt.New(format.Options{MaxFileBytes: 16})); err != nil {
		t.Fatal(err)
	}
	resolver := source.NewResolver(source.ResolveOptions{MaxBytes: 16})
	defer resolver.Close()
	manager, err := reader.New(registry, resolver, reader.Options{
		CacheDir: filepath.Join(root, "cache"), MaxFileBytes: 16, MaxCacheBytes: 16, MaxDocuments: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	active := filepath.Join(folder, "active.txt")
	download := filepath.Join(folder, "download.txt")
	for path, text := range map[string]string{active: "Active book", download: "Downloaded book"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	session, err := manager.Open(ctx, source.Locator{Path: active}, "txt")
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: def.ID, Key: "download", Location: source.Locator{Path: download},
		Format: "txt", Size: 15, Availability: "present", Metadata: book.Metadata{Title: "Downloaded book"}}
	if err := library.UpsertBatch(ctx, []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	const password = "synthetic-opds-password"
	_, _, key := opdsSourceRoot(def)
	if err := library.SaveOPDSPublication(ctx, catalog.OPDSPublication{
		PasswordHash: sha256.Sum256([]byte(password)), Sources: map[string]string{def.ID: key},
	}); err != nil {
		t.Fatal(err)
	}
	handler := NewMobile(&service.App{Catalog: library, Settings: settings, Reader: manager}, "synthetic-owner")
	id := catalog.ID(entry.SourceID, entry.Key)
	get := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "/opds/books/"+id+"/download/"+id+".txt", nil)
		request.Host = "127.0.0.1:7410"
		request.RemoteAddr = "127.0.0.1:50100"
		request.SetBasicAuth(opdsUsername, password)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	if blocked := get(); blocked.Code != http.StatusServiceUnavailable || blocked.Header().Get("Retry-After") == "" {
		t.Errorf("занятый кэш: HTTP %d, Retry-After=%q", blocked.Code, blocked.Header().Get("Retry-After"))
	}
	if _, err := manager.Get(session.ID); err != nil {
		t.Fatalf("скачивание вытеснило открытую книгу: %v", err)
	}
	if data, err := os.ReadFile(session.Path); err != nil || string(data) != "Active book" {
		t.Fatalf("активный файл изменился: %q %v", data, err)
	}
	manager.CloseSession(session.ID)
	if retry := get(); retry.Code != http.StatusOK || retry.Body.String() != "Downloaded book" {
		t.Fatalf("после освобождения кэша: HTTP %d %q", retry.Code, retry.Body.String())
	}
}

func TestOPDSPublicationSearchDownloadsAndRevocation(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	saveSource := func(name, folder, kind string) source.Definition {
		t.Helper()
		def, err := app.SaveSource(source.Definition{ID: name, Name: name, Kind: kind, Path: folder, Enabled: true, Recursive: true})
		if err != nil {
			t.Fatal(err)
		}
		return def
	}
	folder := t.TempDir()
	allowed := saveSource("books", folder, "files")
	excluded := saveSource("excluded", t.TempDir(), "files")
	txt := []byte("Тестовый оригинал")
	makeBook := func(def source.Definition, index int, title string) source.Entry {
		t.Helper()
		name := fmt.Sprintf("book-%02d.txt", index)
		filename := filepath.Join(def.Path, name)
		if err := os.WriteFile(filename, txt, 0600); err != nil {
			t.Fatal(err)
		}
		return source.Entry{SourceID: def.ID, Key: "file:" + name, Format: "txt", Size: int64(len(txt)),
			Location: source.Locator{Path: filename}, Availability: "present", Metadata: book.Metadata{Title: title}}
	}
	const title = "Лесной атлас & схемы"
	const embedded = "<FictionBook><body><section><p>Проба</p></section></body></FictionBook>"
	archivePath := filepath.Join(folder, "Проба.zip")
	var raw bytes.Buffer
	zipper := zip.NewWriter(&raw)
	member, err := zipper.Create("nested/атлас.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(member, embedded); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	archiveBook := source.Entry{SourceID: allowed.ID, Key: "archive-book", Format: "fb2", Availability: "present", Size: int64(len(embedded)),
		Metadata: book.Metadata{Title: title, Authors: []string{"Алёна Читатель"}, Language: "ru", Genres: []string{"sf_fantasy"}, Series: "Острова & снег", SeriesIndex: 2, Publisher: "Пример", Description: "Здесь был лес."}, Location: source.Locator{Archive: archivePath, Member: "nested/атлас.fb2"}}
	records := []source.Entry{archiveBook, makeBook(excluded, 0, "Чужая библиотека")}
	for i := range opdsPageSize {
		records = append(records, makeBook(allowed, i, fmt.Sprintf("Книга %02d", i)))
	}
	records[1].Metadata.Authors = []string{"Неопубликованный автор"}
	records[1].Metadata.Genres = []string{"excluded"}
	records[2].Availability = "unknown"
	missing := makeBook(allowed, 89, "Явно утраченная")
	missing.Availability = "unknown"
	if err := os.Remove(missing.Location.Path); err != nil {
		t.Fatal(err)
	}
	records = append(records, missing)
	if err := app.Catalog.UpsertBatch(ctx, records, 0); err != nil {
		t.Fatal(err)
	}
	var artwork bytes.Buffer
	if err := png.Encode(&artwork, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SetManualCover(ctx, catalog.ID(archiveBook.SourceID, archiveBook.Key), artwork.Bytes()); err != nil {
		t.Fatal(err)
	}
	memberProfile, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	private := makeBook(allowed, 71, "Личная книга")
	if err := app.Catalog.UpsertBatch(catalog.WithProfile(ctx, memberProfile.Profile.ID), []source.Entry{private}, 0); err != nil {
		t.Fatal(err)
	}

	const owner = "synthetic-opds-test-owner-token"
	server := httptest.NewTLSServer(NewMobile(app, owner))
	defer server.Close()
	request := func(method, path, body, bearer, password string, expected int) (http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-LibreShelf-Client", "web")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if password != "" {
			req.SetBasicAuth(opdsUsername, password)
		}
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != expected {
			t.Fatalf("%s %s: HTTP %d %q (ошибка %v, ожидали %d)", method, path, response.StatusCode, data, err, expected)
		}
		return response.Header, data
	}
	request("GET", opdsPath, "", "", "", http.StatusNotFound)
	request("GET", opds2Path, "", "", "", http.StatusNotFound)
	request("PUT", opdsPublicationPath, `{"selected":["books"]}`, memberProfile.Token, "", http.StatusForbidden)
	request("PUT", opdsPublicationPath, `{"selected":["unknown"]}`, owner, "", http.StatusBadRequest)
	create := func() string {
		t.Helper()
		_, body := request("PUT", opdsPublicationPath, `{"selected":["books"]}`, owner, "", http.StatusOK)
		var result struct {
			Enabled  bool
			Password string
		}
		if err := json.Unmarshal(body, &result); err != nil || !result.Enabled || result.Password == "" {
			t.Fatal("владелец не получил отдельный пароль OPDS")
		}
		return result.Password
	}
	password := create()
	if headers, _ := request("GET", opdsPath, "", "", "", http.StatusUnauthorized); !strings.HasPrefix(headers.Get("WWW-Authenticate"), "Basic ") {
		t.Fatal("нет запроса пароля Basic")
	}
	request("GET", opdsPath, "", owner, "", http.StatusUnauthorized)
	request("GET", opdsPath, "", "", owner, http.StatusUnauthorized)
	request("GET", "/api/v1/books", "", password, "", http.StatusUnauthorized)
	request("PUT", opdsPublicationPath, `{"selected":["excluded"]}`, "", password, http.StatusUnauthorized)
	_, status := request("GET", opdsPublicationPath, "", owner, "", http.StatusOK)
	if bytes.Contains(status, []byte(password)) || bytes.Contains(status, []byte(folder)) {
		t.Fatal("состояние публикации раскрыло пароль или локальный путь")
	}

	feedAt := func(path string) opdsFeedDocument {
		t.Helper()
		headers, data := request("GET", path, "", "", password, http.StatusOK)
		media, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
		if err != nil || media != "application/atom+xml" || params["profile"] != "opds-catalog" || params["kind"] != "acquisition" {
			t.Fatalf("неверный тип OPDS: %s", headers.Get("Content-Type"))
		}
		var feed opdsFeedDocument
		if err := xml.Unmarshal(data, &feed); err != nil {
			t.Fatal(err)
		}
		return feed
	}
	linkFor := func(links []opdsLink, rel string) string {
		t.Helper()
		for _, link := range links {
			if link.Rel == rel && strings.HasPrefix(link.Href, "/opds") {
				return link.Href
			}
		}
		t.Fatalf("нет относительной ссылки %s", rel)
		return ""
	}
	first := feedAt(opdsPath)
	next := linkFor(first.Links, "next")
	second := feedAt(next)
	if len(first.Entries) != opdsPageSize || len(second.Entries) != 1 || linkFor(second.Links, "self") != next || linkFor(second.Links, "previous") != opdsPath {
		t.Fatal("неверные страницы OPDS")
	}
	_, descriptor := request("GET", linkFor(first.Links, "search"), "", "", password, http.StatusOK)
	if !bytes.Contains(descriptor, []byte("/opds?q={searchTerms}")) {
		t.Fatal("неверный шаблон OpenSearch")
	}
	search := feedAt(opdsPath + "?q=" + url.QueryEscape("Лесной"))
	if len(search.Entries) != 1 || search.Entries[0].Title != title ||
		len(search.Entries[0].Authors) != 1 || search.Entries[0].Authors[0].Name != "Алёна Читатель" {
		t.Fatal("потерян поиск, заголовок или автор на кириллице")
	}
	entry := search.Entries[0]
	cover := linkFor(entry.Links, "http://opds-spec.org/image")
	download := linkFor(entry.Links, "http://opds-spec.org/acquisition/open-access")
	if header, body := request("GET", cover, "", "", password, http.StatusOK); header.Get("Content-Type") != "image/png" || !bytes.Equal(body, artwork.Bytes()) {
		t.Fatal("обложка OPDS недоступна")
	}
	if header, body := request("GET", download, "", "", password, http.StatusOK); header.Get("Content-Type") != opdsFormats["fb2"] || string(body) != embedded {
		t.Fatal("скачивается не оригинал FB2 из ZIP")
	}
	looseFeed := feedAt(opdsPath + "?q=" + url.QueryEscape("Книга 00"))
	if len(looseFeed.Entries) != 1 || len(feedAt(opdsPath+"?q="+url.QueryEscape("утраченная")).Entries) != 0 {
		t.Fatal("неверная выдача отдельных файлов INPX")
	}
	if _, body := request("GET", linkFor(looseFeed.Entries[0].Links, "http://opds-spec.org/acquisition/open-access"), "", "", password, http.StatusOK); !bytes.Equal(body, txt) {
		t.Fatal("скачивается не оригинал отдельного файла")
	}
	if !bytes.Contains(status, []byte(`"path_v2":"/opds/v2"`)) {
		t.Fatal("нет адреса JSON-каталога")
	}
	testOPDS2(t, request, owner, password, folder, title, embedded)
	testOPDS2RoundTrip(t, server, password, title, embedded)
	for _, id := range []string{catalog.ID(private.SourceID, private.Key), catalog.ID(records[1].SourceID, records[1].Key)} {
		request("GET", opdsPath+"/books/"+id+"/cover", "", "", password, http.StatusNotFound)
		request("GET", opds2Path+"/books/"+id, "", "", password, http.StatusNotFound)
		request("GET", opdsPath+"/books/"+id+"/download/"+id+".txt", "", "", password, http.StatusNotFound)
	}

	oldPassword := password
	password = create()
	request("GET", cover, "", "", oldPassword, http.StatusUnauthorized)
	request("GET", opds2Path, "", "", oldPassword, http.StatusUnauthorized)
	if rotated := feedAt(opdsPath); rotated.ID != first.ID {
		t.Fatal("смена пароля изменила идентификатор каталога")
	}
	if err := os.Rename(archivePath, archivePath+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(records[1].Location.Path, archivePath); err == nil {
		request("GET", download, "", "", password, http.StatusNotFound)
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	} else {
		t.Logf("символическая ссылка недоступна: %v", err)
	}
	for _, test := range []struct{ address, peer string }{
		{"http://192.168.1.10:7410", "192.168.1.20:40500"},
		{"https://192.168.1.10:7411", "203.0.113.5:40500"},
	} {
		req := httptest.NewRequest("GET", test.address+opdsPath, nil)
		req.RemoteAddr = test.peer
		req.SetBasicAuth(opdsUsername, password)
		result := httptest.NewRecorder()
		NewMobile(app, owner).ServeHTTP(result, req)
		if result.Code != http.StatusNotFound && result.Code != http.StatusForbidden {
			t.Fatalf("OPDS доступен в недопустимом транспорте: %s %s HTTP %d", test.address, test.peer, result.Code)
		}
	}
	rebound := allowed
	rebound.Path = excluded.Path
	if _, err := app.SaveSource(rebound); err != nil {
		t.Fatal(err)
	}
	if feed := feedAt(opdsPath); len(feed.Entries) != 0 {
		t.Fatal("перепривязка открыла новый источник старому паролю")
	}
	request("DELETE", opdsPublicationPath, "", owner, "", http.StatusOK)
	request("GET", opds2Path, "", "", password, http.StatusNotFound)
	request("GET", download, "", "", password, http.StatusNotFound)
	request("GET", cover, "", "", password, http.StatusNotFound)
	password = create()
	if reopened := feedAt(opdsPath); reopened.ID != first.ID {
		t.Fatal("отзыв и повторное включение изменили идентификатор каталога")
	}
}
