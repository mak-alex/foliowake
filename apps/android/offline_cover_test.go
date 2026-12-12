package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
)

func TestLocalImportChecksContentBeforeCopying(t *testing.T) {
	data := t.TempDir()
	s := openCoverTestLibrary(t, data)
	path := writeCoverTestEPUB(t, "", "", nil)
	id, duplicate, err := s.importLocalBook(t.Context(), path, "Книга.epub", book.Metadata{}, false)
	if err != nil || duplicate || id == "" {
		t.Fatalf("первая книга не добавлена: %q, %t, %v", id, duplicate, err)
	}
	if found, duplicate, err := s.importLocalBook(t.Context(), path, "Копия.EPUB", book.Metadata{}, false); err != nil || !duplicate || found != id {
		t.Fatalf("оригинал и переименованная копия должны совпадать: %q, %t, %v", found, duplicate, err)
	}
	s.close()
	remote := newReaderSession(t.Context(), pairing{origin: &url.URL{Scheme: "https", Host: "192.168.1.2:7411"}}, nil)
	remote.local, err = openLocalLibrary(data, "test-device", false)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.close()
	defer remote.local.reader.Close()
	if found, duplicate, err := remote.importLocalBook(t.Context(), path, "Ещё одна копия.epub", book.Metadata{}, false); err != nil || !duplicate || found != id {
		t.Fatalf("подключение устройства не должно создавать копию его исходной книги: %q, %t, %v", found, duplicate, err)
	}
}

func TestOfflineEPUBCoverSurvivesImportAndRestart(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12, 16))); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	s := openCoverTestLibrary(t, data)
	p := writeCoverTestEPUB(t, `properties="cover-image"`, "", raster.Bytes())
	id, err := s.importLocal(t.Context(), p, "Книга.epub")
	if err != nil {
		t.Fatal(err)
	}
	if stored, ok := s.local.get(id); !ok || stored.CoverMIME != "image/png" || stored.Record.CoverSource != "embedded" {
		t.Fatalf("обложка не сохранена после импорта: MIME %q, источник %q", stored.CoverMIME, stored.Record.CoverSource)
	}
	s.close()
	s = openCoverTestLibrary(t, data)
	assertOfflineCover(t, s, id, raster.Bytes())
}

func TestOfflineEPUBRecoversCoverForExistingBook(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12, 16))); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	s := openCoverTestLibrary(t, data)
	p := writeCoverTestEPUB(t, "", `<meta name="cover" content="front"/>`, raster.Bytes())
	const id = "48876f90373748e75bd1615c66fd857f"
	input, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	size, err := atomicOfflineFile(s.local.deviceDir, localBookName(id, "epub"), input, offlineBookBytes)
	if err != nil {
		t.Fatal(err)
	}
	s.local.mu.Lock()
	err = s.local.setLocked(id, localBook{Bytes: size, Record: localRecord{ID: id, Format: "epub", DeviceBook: true, State: recordState{Status: "reading"}}})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	assertOfflineCover(t, s, id, raster.Bytes())
	s.close()
	s = openCoverTestLibrary(t, data)
	if stored, ok := s.local.get(id); !ok || stored.CoverMIME != "image/png" || stored.Record.State.Status != "reading" {
		t.Fatalf("обложка или статус книги не сохранены: %+v", stored)
	}
	assertOfflineCover(t, s, id, raster.Bytes())
}

func TestOfflineEPUBServesPlaceholderForInvalidCover(t *testing.T) {
	s := openCoverTestLibrary(t, t.TempDir())
	p := writeCoverTestEPUB(t, `properties="cover-image"`, "", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	id, err := s.importLocal(t.Context(), p, "Книга.epub")
	if err != nil {
		t.Fatal(err)
	}
	got := requestOfflineCover(s, id)
	want := book.Metadata{Title: "Книга"}
	var svg struct{ XMLName xml.Name }
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/svg+xml" || got.Header().Get("X-LibreShelf-Cover-State") != "fallback" || xml.Unmarshal(got.Body.Bytes(), &svg) != nil || svg.XMLName.Local != "svg" || !bytes.Equal(got.Body.Bytes(), book.PlaceholderCover(id, "epub", want)) {
		t.Fatalf("ответ должен содержать типографическую обложку: %d, MIME %q", got.Code, got.Header().Get("Content-Type"))
	}
}

func TestOfflineFB2CoverSurvivesImportAndRestart(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12, 16))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Книга.fb2")
	fixture := `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
	<description><title-info><book-title>Книга</book-title><coverpage><image l:href="#front"/></coverpage><lang>ru</lang></title-info></description>
	<body><section><p>Текст первой главы.</p></section></body><binary id="front" content-type="image/png">` +
		base64.StdEncoding.EncodeToString(raster.Bytes()) + `</binary></FictionBook>`
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	s := openCoverTestLibrary(t, data)
	id, err := s.importLocal(t.Context(), path, "Книга.fb2")
	if err != nil {
		t.Fatal(err)
	}
	s.close()
	s = openCoverTestLibrary(t, data)
	assertOfflineCover(t, s, id, raster.Bytes())
}

func openCoverTestLibrary(t *testing.T, data string) *readerSession {
	t.Helper()
	s, err := newOfflineSession(t.Context(), pairing{}, nil, data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

func requestOfflineCover(s *readerSession, id string) *httptest.ResponseRecorder {
	got := httptest.NewRecorder()
	s.ServeHTTP(got, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/books/"+id+"/cover", nil))
	return got
}

func assertOfflineCover(t *testing.T, s *readerSession, id string, want []byte) {
	t.Helper()
	got := requestOfflineCover(s, id)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" || got.Header().Get("X-LibreShelf-Cover-State") != "ready" || !bytes.Equal(want, got.Body.Bytes()) {
		t.Fatalf("ответ для обложки: статус %d, MIME %q, длина %d", got.Code, got.Header().Get("Content-Type"), got.Body.Len())
	}
}

func writeCoverTestEPUB(t *testing.T, attributes, metadata string, cover []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Книга.epub")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for name, data := range map[string][]byte{
		"META-INF/container.xml":     []byte(`<container><rootfiles><rootfile full-path="EPUB/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"EPUB/package.opf":           []byte(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Книга</dc:title><dc:language>ru</dc:language>` + metadata + `</metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/><item id="front" href="img/Обложка%20книги.png" media-type="image/png" ` + attributes + `/></manifest><spine><itemref idref="chapter"/></spine></package>`),
		"EPUB/chapter.xhtml":         []byte(`<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Серебристая птица расправила крылья.</p></body></html>`),
		"EPUB/img/Обложка книги.png": cover,
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}
