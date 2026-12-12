package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type managedImportReply struct {
	catalog.Record
	Duplicate         bool                       `json:"duplicate"`
	AnchorEquivalence *service.AnchorEquivalence `json:"anchor_equivalence"`
}

func uploadManagedBook(t *testing.T, handler http.Handler, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, managedBookRequest(t, name, data))
	return out
}

func managedBookRequest(t *testing.T, name string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	upload := multipart.NewWriter(&body)
	part, err := upload.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := upload.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/imports/books", &body)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-LibreShelf-Client", "integration")
	req.Header.Set("Content-Type", upload.FormDataContentType())
	return req
}

func TestManualAndOPDSShareManagedBooksAndDeduplication(t *testing.T) {
	ctx := context.Background()
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	data := []byte("Книга для импорта\n\nЧитаемый текст из общей коллекции.")
	var first struct {
		Items []managedImportReply `json:"items"`
	}
	decodeResponse(t, uploadManagedBook(t, handler, "Первое имя.txt", data), &first)
	if len(first.Items) != 1 || first.Items[0].Duplicate || first.Items[0].Location.Archive == "" {
		t.Fatalf("нет сохранённого предпросмотра: %+v", first.Items)
	}
	archive := first.Items[0].Location.Archive
	var second struct {
		Items []managedImportReply `json:"items"`
	}
	decodeResponse(t, uploadManagedBook(t, handler, "Другая книга.txt", []byte("Вторая книга\n\nФайл с другим содержимым.")), &second)
	if len(second.Items) != 1 || second.Items[0].Location.Archive != archive {
		t.Fatalf("книги не попали в общий ZIP: %+v", second.Items)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		archive := zip.NewWriter(w)
		part, err := archive.Create("Совсем другое имя.txt")
		if err == nil {
			_, _ = part.Write(data)
		}
		_ = archive.Close()
	}))
	defer server.Close()
	def, err := app.SaveSource(source.Definition{ID: "feed-for-import", Kind: "opds", Name: "OPDS", URL: server.URL, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{Key: "one", Format: "txt", Location: source.Locator{URL: server.URL + "/book"}}
	var duplicate managedImportReply
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/"+def.ID+"/acquire", entry), &duplicate)
	if !duplicate.Duplicate || duplicate.ID != first.Items[0].ID || duplicate.Location.Archive != archive {
		t.Fatalf("совпадение по содержимому не найдено: %+v", duplicate)
	}
	for _, id := range []string{first.Items[0].ID, second.Items[0].ID} {
		if opened, err := app.OpenBook(ctx, id); err != nil || opened.ChapterCount == 0 {
			t.Fatalf("импортированная книга недоступна: %+v, %v", opened, err)
		}
	}
	zipfile, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zipfile.Close()
	if len(zipfile.File) != 2 || !strings.Contains(zipfile.File[0].Name, "/") {
		t.Fatalf("повтор добавил лишнюю запись или нет каталога авторов: %+v", zipfile.File)
	}
}

func TestManagedFB2ImportKeepsEditionWhenAuthorsAreReordered(t *testing.T) {
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	const firstAuthor = `<author><first-name>Анна</first-name><last-name>Лесная</last-name></author>`
	const secondAuthor = `<author><first-name>Борис</first-name><last-name>Речной</last-name></author>`
	const fixture = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info>` + firstAuthor + secondAuthor +
		`<book-title>Дорога к маяку</book-title><lang>ru</lang><translator><nickname>Первый переводчик</nickname></translator>` +
		`<sequence name="Побережье" number="1"/></title-info><document-info><id>test-fictionbook-85</id><version>1.0</version></document-info>` +
		`</description><body><section><title><p>Первая глава</p></title><p>Смотритель зажёг свет.</p></section></body></FictionBook>`
	importFile := func(name, data string) managedImportReply {
		t.Helper()
		var result struct{ Items []managedImportReply }
		decodeResponse(t, uploadManagedBook(t, handler, name, []byte(data)), &result)
		if len(result.Items) != 1 {
			t.Fatalf("ожидалась одна книга: %+v", result.Items)
		}
		return result.Items[0]
	}
	first := importFile("Маяк.fb2", fixture)
	opened, err := app.OpenBook(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	position := map[string]any{"content_id": opened.ContentID, "chapter": 0, "block": 1, "fraction": 0.5, "quote": "Смотритель зажёг свет."}
	path := "/api/v1/books/" + first.ID
	var read catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, path+"/state", map[string]any{"position": position, "favorite": true}), &read)
	var note catalog.Annotation
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/annotations", map[string]any{"kind": "note", "text": "Сохранённое примечание", "position": position}), &note)

	reordered := strings.Replace(fixture, firstAuthor+secondAuthor, secondAuthor+"\n"+firstAuthor, 1)
	duplicate := importFile("Соавторы в обратном порядке.fb2", reordered)
	if !duplicate.Duplicate || duplicate.ID != first.ID || duplicate.Location != first.Location || duplicate.State != read.State {
		t.Fatalf("перестановка соавторов создала новую книгу или изменила прогресс: %+v", duplicate)
	}
	var annotations struct{ Items []catalog.Annotation }
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, path+"/annotations", nil), &annotations)
	if len(annotations.Items) != 1 || annotations.Items[0].ID != note.ID || annotations.Items[0].Position != note.Position {
		t.Fatalf("исходная привязка заметки была изменена: %+v", annotations.Items)
	}
	for _, change := range [][2]string{{"number=\"1\"", "number=\"2\""}, {"1.0</version>", "2.0</version>"},
		{"Первый переводчик", "Другой переводчик"}, {"Смотритель зажёг свет.", "Герои искали маяк."},
		{"Смотритель зажёг свет.", "Смотритель  зажёг свет."}, {"test-fictionbook-85", ""}} {
		other := importFile("Другое издание.fb2", strings.Replace(reordered, change[0], change[1], 1))
		if other.Duplicate || other.ID == first.ID {
			t.Fatalf("отличие %q ошибочно объединено с первым изданием: %+v", change[0], other)
		}
	}
}

const managedEPUBCreatorA = `<dc:creator id="a">Alice Oak</dc:creator>`
const managedEPUBCreatorB = `<dc:creator id="b">Bruce Reed</dc:creator>`

func managedEPUB(t *testing.T, creators, identifier, language, seriesIndex, translator, sentence string) []byte {
	const container = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles><rootfile full-path="OPS/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	t.Helper()
	opf := `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0" unique-identifier="edition"><metadata><dc:identifier id="edition">` +
		identifier + `</dc:identifier><dc:title>Shore Marker</dc:title><dc:language>` + language + `</dc:language>` + creators +
		`<dc:contributor id="tra">` + translator + `</dc:contributor><meta refines="#tra" property="role" scheme="marc:relators">trl</meta><meta property="belongs-to-collection">Test Shore</meta><meta property="group-position">` +
		seriesIndex + `</meta><meta property="dcterms:modified">2020-01-01T00:00:00Z</meta></metadata><manifest><item id="ch" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`
	body := `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Chapter</title></head><body><h1>Chapter</h1><p>` + sentence + `</p></body></html>`
	parts := [][2]string{{"mimetype", "application/epub+zip"}, {"META-INF/container.xml", container}, {"OPS/package.opf", opf}, {"OPS/chapter.xhtml", body}}
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, part := range parts {
		out, err := z.CreateHeader(&zip.FileHeader{Name: part[0], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestManagedEPUBImportKeepsEditionWhenAuthorsAreReordered(t *testing.T) {
	app := newApp(t, t.TempDir())
	api := httpapi.New(app)
	upload := func(label string, data []byte) managedImportReply {
		t.Helper()
		var response struct{ Items []managedImportReply }
		decodeResponse(t, uploadManagedBook(t, api, label+".epub", data), &response)
		if len(response.Items) != 1 {
			t.Fatalf("ожидалась одна книга: %+v", response.Items)
		}
		return response.Items[0]
	}
	const sentence = "The keeper lit the lantern."
	base := managedEPUB(t, managedEPUBCreatorA+managedEPUBCreatorB, "urn:uuid:same-edition", "en", "1", "First Translator", sentence)
	reverse := managedEPUB(t, managedEPUBCreatorB+managedEPUBCreatorA, "urn:uuid:same-edition", "en", "1", "First Translator", sentence)
	if bytes.Equal(base, reverse) {
		t.Fatal("файлы должны отличаться порядком авторов")
	}
	first := upload("first", base)
	open, err := app.OpenBook(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/books/" + first.ID
	position := map[string]any{"content_id": open.ContentID, "chapter": 0, "block": 1, "fraction": 0.42, "quote": sentence}
	var previous catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, path+"/state", map[string]any{"position": position, "favorite": true}), &previous)
	var note catalog.Annotation
	decodeResponse(t, apiRequest(t, api, http.MethodPost, path+"/annotations", map[string]any{"kind": "note", "text": "Saved note", "position": position}), &note)
	exact := upload("exact-bytes-different-filename", base)
	if !exact.Duplicate || exact.ID != first.ID || exact.State != previous.State {
		t.Fatalf("побайтное совпадение не найдено: %+v", exact)
	}
	authors := []string{"Bruce Reed", "Alice Oak"}
	var edited catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, path+"/metadata", map[string]any{"authors": authors}), &edited)
	if !slices.Equal(edited.Metadata.Authors, authors) {
		t.Fatalf("не сохранился ручной порядок авторов: %v", edited.Metadata.Authors)
	}
	reordered := upload("reversed-creators", reverse)
	if !reordered.Duplicate || reordered.ID != first.ID || reordered.Location != first.Location || reordered.State != previous.State ||
		!slices.Equal(reordered.Metadata.Authors, authors) || reordered.AnchorEquivalence != nil {
		t.Fatalf("перестановка авторов заменила книгу или изменила прогресс: %+v", reordered)
	}
	archive, err := zip.OpenReader(first.Location.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if count := len(archive.File); count != 1 {
		t.Errorf("повторный импорт сохранил лишний оригинал: %d", count)
	}
	_ = archive.Close()
	for _, distinct := range []struct{ label, identifier, language, volume, translator, text string }{
		{"translator", "urn:uuid:same-edition", "en", "1", "Second Translator", sentence},
		{"volume", "urn:uuid:same-edition", "en", "2", "First Translator", sentence},
		{"edition-id", "urn:uuid:other-edition", "en", "1", "First Translator", sentence},
		{"language", "urn:uuid:same-edition", "fr", "1", "First Translator", sentence},
		{"chapter-text", "urn:uuid:same-edition", "en", "1", "First Translator", "The keeper blew out the lantern."},
	} {
		got := upload(distinct.label, managedEPUB(t, managedEPUBCreatorB+managedEPUBCreatorA, distinct.identifier, distinct.language, distinct.volume, distinct.translator, distinct.text))
		if got.Duplicate || got.ID == first.ID {
			t.Fatalf("другое издание ошибочно объединено: %s %+v", distinct.label, got)
		}
	}
	var old catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodGet, path, nil), &old)
	var notes struct{ Items []catalog.Annotation }
	decodeResponse(t, apiRequest(t, api, http.MethodGet, path+"/annotations", nil), &notes)
	if old.State != previous.State || len(notes.Items) != 1 || notes.Items[0].ID != note.ID || notes.Items[0].Position != note.Position {
		t.Fatalf("учёт чтения или заметки исходной книги изменились: %v %+v", old.State, notes.Items)
	}
	openedAgain, err := app.OpenBook(t.Context(), reordered.ID)
	if err != nil || open.ContentID != openedAgain.ContentID {
		t.Fatalf("изменился идентификатор исходного EPUB: %+v %v", openedAgain, err)
	}
}

func TestManagedEPUBAndroidRequiresAnchorCapability(t *testing.T) {
	const sentence = "The keeper lit the lantern."
	base := managedEPUB(t, managedEPUBCreatorA+managedEPUBCreatorB, "urn:uuid:same-edition", "en", "1", "First Translator", sentence)
	reverse := managedEPUB(t, managedEPUBCreatorB+managedEPUBCreatorA, "urn:uuid:same-edition", "en", "1", "First Translator", sentence)
	for _, tc := range []struct {
		name       string
		capability []string
		equivalent bool
	}{
		{name: "legacy"},
		{name: "unknown", capability: []string{"epub-creator-order-v2"}},
		{name: "ambiguous", capability: []string{service.EPUBCreatorOrderEquivalence, service.EPUBCreatorOrderEquivalence}},
		{name: "supported", capability: []string{service.EPUBCreatorOrderEquivalence}, equivalent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp(t, t.TempDir())
			api := httpapi.New(app)
			upload := func(data []byte) managedImportReply {
				t.Helper()
				req := managedBookRequest(t, "Shore Marker.epub", data)
				req.Header.Set("X-LibreShelf-Client", "android")
				for _, capability := range tc.capability {
					req.Header.Add("X-Foliowake-Anchor-Equivalence", capability)
				}
				out := httptest.NewRecorder()
				api.ServeHTTP(out, req)
				var response struct{ Items []managedImportReply }
				decodeResponse(t, out, &response)
				if len(response.Items) != 1 {
					t.Fatalf("ожидалась одна загруженная книга: %s", out.Body)
				}
				return response.Items[0]
			}
			first := upload(base)
			if first.Duplicate || first.AnchorEquivalence != nil {
				t.Fatalf("у новой книги не должно быть подтверждения: %+v", first)
			}
			exact := upload(base)
			if !exact.Duplicate || exact.ID != first.ID || exact.AnchorEquivalence != nil {
				t.Fatalf("побайтовый повтор ошибочно получил подтверждение другого издания: %+v", exact)
			}
			reordered := upload(reverse)
			if !tc.equivalent {
				if reordered.Duplicate || reordered.ID == first.ID || reordered.AnchorEquivalence != nil {
					t.Fatalf("устройство без поддержки получило другой оригинал: %+v", reordered)
				}
				return
			}
			want := service.AnchorEquivalence{
				Kind:              service.EPUBCreatorOrderEquivalence,
				UploadedContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(reverse)),
				RetainedContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(base)),
			}
			if !reordered.Duplicate || reordered.ID != first.ID || reordered.AnchorEquivalence == nil || *reordered.AnchorEquivalence != want {
				t.Fatalf("неверное подтверждение эквивалентности: %+v, ожидалось %+v", reordered.AnchorEquivalence, want)
			}
			changed := upload(managedEPUB(t, managedEPUBCreatorB+managedEPUBCreatorA, "urn:uuid:same-edition", "en", "2", "First Translator", sentence))
			if changed.Duplicate || changed.AnchorEquivalence != nil {
				t.Fatalf("другой том получил подтверждение: %+v", changed)
			}
		})
	}
}
