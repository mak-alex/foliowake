package builtin_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"image"
	"image/color"
	"image/png"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/builtin"
	"libreshelf/format/epub"
	"libreshelf/format/fb2"
	"libreshelf/format/txt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), name)
	if e := os.WriteFile(filename, data, 0600); e != nil {
		t.Fatal(e)
	}
	return filename
}
func cover(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 12, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 12; x++ {
			img.Set(x, y, color.RGBA{R: uint8(10 * x), G: uint8(10 * y), B: 160, A: 255})
		}
	}
	var b bytes.Buffer
	if e := png.Encode(&b, img); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

type zipEntry struct {
	name string
	data []byte
}

func archive(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, entry := range entries {
		f, e := w.Create(entry.name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(entry.data); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func allText(d *book.Document) string {
	var b strings.Builder
	for _, ch := range d.Chapters {
		for _, block := range ch.Blocks {
			b.WriteString(block.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
func verifyBlockIDs(t *testing.T, d *book.Document) {
	t.Helper()
	for _, ch := range d.Chapters {
		root, e := html.Parse(strings.NewReader(ch.HTML))
		if e != nil {
			t.Fatal(e)
		}
		ids := make(map[string]bool)
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			for _, a := range n.Attr {
				if a.Key == "id" {
					ids[a.Val] = true
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(root)
		for _, b := range ch.Blocks {
			if !ids[b.ID] {
				t.Errorf("block %q has no matching HTML anchor: %s", b.ID, ch.HTML)
			}
		}
	}
}
func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func fb2Document(t *testing.T) []byte {
	t.Helper()
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
<description><title-info><genre>sf_fantasy</genre><author><first-name>Иван</first-name><last-name>Иванов</last-name></author><book-title>Тестовая книга</book-title><annotation><p>Настоящая аннотация <emphasis>книги</emphasis>.</p></annotation><coverpage><image l:href="#cover"/></coverpage><lang>ru</lang><sequence name="Тестовый цикл" number="2.5"/></title-info><publish-info><publisher>Издательство</publisher><year>2024</year><isbn>978-0-00-000000-0</isbn></publish-info></description>
<body><section id="one"><title><p>Первая глава</p></title><p>Привет, <strong>читатель</strong>! <a type="note" l:href="#n1">1</a></p><image l:href="#cover" title="Обложка"/><table><tr><td>А</td><td>Б</td></tr></table></section><section id="two"><title><p>Вторая глава</p></title><p>Продолжение истории.</p><p><a l:href="javascript:alert(1)">опасная ссылка</a></p></section></body>
<body name="notes"><section id="n1"><title><p>Сноска 1</p></title><p>Это настоящая сноска.</p></section></body>
<binary id="cover" content-type="image/png">` + base64.StdEncoding.EncodeToString(cover(t)) + `</binary></FictionBook>`)
}

func TestFB2MetadataChaptersNotesAndResources(t *testing.T) {
	raw := fb2Document(t)
	name := writeFile(t, "book.fb2", raw)
	h := fb2.New(format.Options{})
	meta, e := h.Inspect(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if meta.Title != "Тестовая книга" || len(meta.Authors) != 1 || meta.Authors[0] != "Иван Иванов" || meta.Language != "ru" || meta.Series != "Тестовый цикл" || meta.SeriesIndex != 2.5 || meta.Publisher != "Издательство" {
		t.Fatalf("metadata: %+v", meta)
	}
	if meta.Description != "Настоящая аннотация книги." {
		t.Fatalf("description: %q", meta.Description)
	}
	d, e := h.Open(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if len(d.Chapters) != 3 || len(d.TOC) != 3 {
		t.Fatalf("chapters/toc: %d %d", len(d.Chapters), len(d.TOC))
	}
	if d.ContentID != sha(raw) {
		t.Fatalf("content id: %s", d.ContentID)
	}
	if d.Metadata.CoverID == "" || len(d.Resources) != 1 {
		t.Fatalf("cover/resources: %+v", d.Metadata)
	}
	if !bytes.Equal(d.Resources[d.Metadata.CoverID].Data, cover(t)) {
		t.Fatal("image content changed")
	}
	if !strings.Contains(d.Chapters[0].HTML, "bookchapter://2#n1") || !strings.Contains(d.Chapters[0].HTML, "bookres://"+d.Metadata.CoverID) {
		t.Fatalf("local references: %s", d.Chapters[0].HTML)
	}
	if strings.Contains(d.Chapters[1].HTML, "javascript:") {
		t.Fatal("active URI retained")
	}
	if !strings.Contains(allText(d), "Это настоящая сноска") || !strings.Contains(allText(d), "Привет, читатель!") {
		t.Fatalf("text: %s", allText(d))
	}
	verifyBlockIDs(t, d)
}

func TestFB2BodyImagePreservesChapterPositions(t *testing.T) {
	ctx := context.Background()
	handler := fb2.New(format.Options{})
	raw := fb2Document(t)
	before, err := handler.Open(ctx, writeFile(t, "without-body-image.fb2", raw))
	if err != nil {
		t.Fatal(err)
	}
	withImage := bytes.Replace(raw, []byte(`<body><section`), []byte(`<body><image l:href="#cover" title="Заставка"/><section`), 1)
	after, err := handler.Open(ctx, writeFile(t, "with-body-image.fb2", withImage))
	if err != nil {
		t.Fatal(err)
	}
	markup := after.Chapters[0].HTML
	banner := strings.Index(markup, `alt="Заставка"`)
	if banner < 0 || banner > strings.Index(markup, "Первая глава") {
		t.Fatalf("Заставка должна предшествовать тексту первой главы: %s", markup)
	}
	if len(before.Chapters) != len(after.Chapters) || !slices.Equal(before.TOC, after.TOC) {
		t.Fatal("Заставка изменила номера глав или оглавление")
	}
	for index, chapter := range before.Chapters {
		if chapter.ID != after.Chapters[index].ID || !slices.Equal(chapter.Blocks, after.Chapters[index].Blocks) {
			t.Fatalf("Заставка изменила текстовые позиции главы %d", index)
		}
	}
}

func TestFB2EncodingsAndZIP(t *testing.T) {
	raw := fb2Document(t)
	cpSource := bytes.Replace(raw, []byte("UTF-8"), []byte("windows-1251"), 1)
	cp, _, e := transform.Bytes(charmap.Windows1251.NewEncoder(), cpSource)
	if e != nil {
		t.Fatal(e)
	}
	utfSource := bytes.Replace(raw, []byte("UTF-8"), []byte("UTF-16"), 1)
	utf16, _, e := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder(), utfSource)
	if e != nil {
		t.Fatal(e)
	}
	cases := []struct {
		name string
		raw  []byte
	}{{"utf8-bom.fb2", append([]byte{0xef, 0xbb, 0xbf}, raw...)}, {"cp1251.fb2", cp}, {"utf16.fb2", utf16}, {"one.fb2.zip", archive(t, []zipEntry{{"folder/book.fb2", raw}})}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := fb2.New(format.Options{})
			name := writeFile(t, tc.name, tc.raw)
			m, e := h.Inspect(context.Background(), name)
			if e != nil {
				t.Fatal(e)
			}
			if m.Title != "Тестовая книга" {
				t.Fatalf("title: %q", m.Title)
			}
			d, e := h.Open(context.Background(), name)
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(allText(d), "Продолжение истории.") {
				t.Fatal("text decoding failed")
			}
			if strings.HasSuffix(tc.name, ".zip") && d.ContentID != sha(raw) {
				t.Fatal("ZIP envelope must not change FB2 content identity")
			}
		})
	}
}

func TestFB2MalformedAndLimits(t *testing.T) {
	cases := []struct {
		name     string
		raw      []byte
		opts     format.Options
		sentinel error
	}{
		{"broken.fb2", []byte(`<FictionBook><body><section>`), format.Options{}, format.ErrMalformed},
		{"entity.fb2", []byte(`<!DOCTYPE FictionBook [<!ENTITY x SYSTEM "file:///etc/passwd">]><FictionBook><body><p>&x;</p></body></FictionBook>`), format.Options{}, format.ErrMalformed},
		{"traversal.fb2.zip", archive(t, []zipEntry{{"../bad.fb2", fb2Document(t)}}), format.Options{}, format.ErrMalformed},
		{"duplicate.fb2.zip", archive(t, []zipEntry{{"book.fb2", fb2Document(t)}, {"book.fb2", fb2Document(t)}}), format.Options{}, format.ErrMalformed},
		{"large.fb2", fb2Document(t), format.Options{MaxFileBytes: 64}, format.ErrLimit},
		{"chapters.fb2", fb2Document(t), format.Options{MaxChapters: 1}, format.ErrLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, e := fb2.New(tc.opts).Open(context.Background(), writeFile(t, tc.name, tc.raw))
			if !errors.Is(e, tc.sentinel) {
				t.Fatalf("want %v, got %v", tc.sentinel, e)
			}
		})
	}
}

func epubEntries(t *testing.T) []zipEntry {
	t.Helper()
	return []zipEntry{
		{"mimetype", []byte("application/epub+zip")},
		{"META-INF/container.xml", []byte(`<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)},
		{"OPS/package.opf", []byte(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>EPUB для чтения</dc:title><dc:creator>Автор EPUB</dc:creator><dc:language>ru</dc:language><dc:description>&lt;p&gt;Краткое описание.&lt;/p&gt;</dc:description><meta property="belongs-to-collection">Цикл EPUB</meta><meta property="group-position">3</meta></metadata><manifest><item id="second" href="Text/two.xhtml" media-type="application/xhtml+xml"/><item id="first" href="Text/one.xhtml" media-type="application/xhtml+xml"/><item id="notes" href="Notes/notes.xhtml" media-type="application/xhtml+xml"/><item id="cover" href="Images/cover.png" media-type="image/png" properties="cover-image"/><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/></manifest><spine><itemref idref="first"/><itemref idref="second"/></spine></package>`)},
		{"OPS/Text/one.xhtml", []byte(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Title</title><link rel="stylesheet" href="https://bad.invalid/a.css"/><style>@import url(https://bad.invalid);</style></head><body onload="steal()"><h1 id="one">Первая глава EPUB</h1><p onclick="steal()">Первый текст. <a href="two.xhtml#two">Далее</a> <a href="../Notes/notes.xhtml#note">Сноска</a></p><p><img src="../Images/cover.png" alt="Местная иллюстрация" onerror="steal()"/></p><script>FORBIDDEN_SCRIPT_TEXT</script><iframe src="https://bad.invalid">FORBIDDEN_IFRAME</iframe><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" id="raster" aria-label="Обложка"><image xlink:href="../Images/cover.png"/></svg><svg onload="steal()"><image href="../Images/cover.png"/><script>FORBIDDEN_SVG</script></svg><svg><image href="https://bad.invalid/svg-image"/></svg><p style="background:url(https://bad.invalid)"><a href="java&#x73;cript:alert(1)">Небезопасная ссылка</a><img src="https://bad.invalid/pixel" alt="Внешняя картинка"/><a href="../../../../etc/passwd">Путь</a></p>Свободный <em>текст</em> вне абзаца.</body></html>`)},
		{"OPS/Text/two.xhtml", []byte(`<html><body><h1 id="two">Вторая глава EPUB</h1><p>Второй текст.</p></body></html>`)},
		{"OPS/Notes/notes.xhtml", []byte(`<html><body><section id="note"><h1>Примечание</h1><p>Пояснение к первой главе.</p><a href="../Text/one.xhtml#one">Вернуться</a></section></body></html>`)},
		{"OPS/Images/cover.png", cover(t)},
		{"OPS/nav.xhtml", []byte(`<html xmlns:epub="http://www.idpf.org/2007/ops"><head><title/></head><body><nav epub:type="landmarks"><ol><li><a href="Text/two.xhtml#two">НЕ ОГЛАВЛЕНИЕ</a></li></ol></nav><nav epub:type="toc"><ol><li><a href="Text/one.xhtml#one">Первая глава EPUB</a><ol><li><a href="Notes/notes.xhtml#note">Примечание</a></li></ol></li><li><a href="Text/two.xhtml#two">Вторая глава EPUB</a></li></ol></nav></body></html>`)},
	}
}

func TestEPUBSpineNavigationSanitizationAndResources(t *testing.T) {
	raw := archive(t, epubEntries(t))
	name := writeFile(t, "book.epub", raw)
	h := epub.New(format.Options{})
	m, e := h.Inspect(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if m.Title != "EPUB для чтения" || m.Series != "Цикл EPUB" || m.SeriesIndex != 3 || m.Description != "Краткое описание." {
		t.Fatalf("metadata %+v", m)
	}
	d, e := h.Open(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if len(d.Chapters) != 3 || !strings.Contains(d.Chapters[0].HTML, "Первый текст") || !strings.Contains(d.Chapters[1].HTML, "Второй текст") {
		t.Fatalf("spine order: %+v", d.Chapters)
	}
	if len(d.TOC) != 3 || d.TOC[0].Title != "Первая глава EPUB" || d.TOC[1].Level != 1 || d.TOC[1].Chapter != 2 {
		t.Fatalf("TOC: %+v", d.TOC)
	}
	if d.ContentID != sha(raw) || len(d.Resources) != 1 || d.Metadata.CoverID == "" {
		t.Fatalf("resources/id %+v", d)
	}
	first := d.Chapters[0].HTML
	for _, bad := range []string{"<script", "onclick", "onerror", "onload", "javascript:", "https://bad.invalid", "FORBIDDEN_", "<svg", "<iframe", "style=", "/etc/passwd"} {
		if strings.Contains(first, bad) {
			t.Errorf("unsafe content %q: %s", bad, first)
		}
	}
	for _, good := range []string{"bookchapter://1#two", "bookchapter://2#note", "bookres://" + d.Metadata.CoverID} {
		if !strings.Contains(first, good) {
			t.Errorf("missing %s", good)
		}
	}
	if !strings.Contains(first, `<img id="raster" alt="Обложка" src="bookres://`) || strings.Count(first, "bookres://"+d.Metadata.CoverID) != 2 {
		t.Fatalf("ожидалась только локальная растровая иллюстрация из SVG: %s", first)
	}
	verifyBlockIDs(t, d)
}

func TestEPUBNCXAndMissingParts(t *testing.T) {
	entries := epubEntries(t)
	for i := range entries {
		if entries[i].name == "OPS/package.opf" {
			s := string(entries[i].data)
			s = strings.ReplaceAll(s, `properties="nav"`, "")
			s = strings.Replace(s, `</manifest>`, `<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/></manifest>`, 1)
			s = strings.Replace(s, `<spine>`, `<spine toc="ncx">`, 1)
			entries[i].data = []byte(s)
		}
	}
	entries = append(entries, zipEntry{"OPS/toc.ncx", []byte(`<?xml version="1.0"?><!DOCTYPE ncx PUBLIC "-//NISO//DTD ncx 2005-1//EN" "http://www.daisy.org/z3986/2005/ncx-2005-1.dtd"><ncx><navMap><navPoint id="np"><navLabel><text>Название из NCX</text></navLabel><content src="Text/one.xhtml#one"/></navPoint></navMap></ncx>`)})
	d, e := epub.New(format.Options{}).Open(context.Background(), writeFile(t, "ncx.epub", archive(t, entries)))
	if e != nil {
		t.Fatal(e)
	}
	if len(d.TOC) != 1 || d.TOC[0].Title != "Название из NCX" {
		t.Fatalf("NCX: %+v", d.TOC)
	}
	for _, tc := range []struct {
		name     string
		entries  []zipEntry
		options  format.Options
		sentinel error
	}{
		{"missing.epub", entries[:1], format.Options{}, format.ErrMalformed},
		{"traversal.epub", append(epubEntries(t), zipEntry{"../../outside.txt", []byte("bad")}), format.Options{}, format.ErrMalformed},
		{"duplicate.epub", append(epubEntries(t), zipEntry{"OPS/Text/one.xhtml", []byte("duplicate")}), format.Options{}, format.ErrMalformed},
		{"entries.epub", epubEntries(t), format.Options{MaxArchiveEntries: 2}, format.ErrLimit},
		{"chapters.epub", epubEntries(t), format.Options{MaxChapters: 1}, format.ErrLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := epub.New(tc.options).Open(context.Background(), writeFile(t, tc.name, archive(t, tc.entries)))
			if !errors.Is(e, tc.sentinel) {
				t.Fatalf("want %v got %v", tc.sentinel, e)
			}
		})
	}
}

func TestTXTEncodingsAndEscaping(t *testing.T) {
	original := "Привет, читатель!\nВторая строка.\n\n<script>alert(1)</script>"
	cp, _, e := transform.Bytes(charmap.Windows1251.NewEncoder(), []byte(original))
	if e != nil {
		t.Fatal(e)
	}
	le, _, e := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder(), []byte(original))
	if e != nil {
		t.Fatal(e)
	}
	be, _, e := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder(), []byte(original))
	if e != nil {
		t.Fatal(e)
	}
	cases := []struct {
		name, encoding string
		raw            []byte
	}{{"utf8", "", []byte(original)}, {"bom", "", append([]byte{0xef, 0xbb, 0xbf}, []byte(original)...)}, {"le", "", le}, {"be", "", be}, {"cp-auto", "", cp}, {"cp-explicit", "cp1251", cp}, {"utf16-explicit", "utf-16", le}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, e := txt.New(format.Options{TextEncoding: tc.encoding}).Open(context.Background(), writeFile(t, tc.name+".txt", tc.raw))
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(allText(d), "Привет, читатель!") || !strings.Contains(allText(d), "<script>alert(1)</script>") {
				t.Fatalf("decoded text %s", allText(d))
			}
			if strings.Contains(d.Chapters[0].HTML, "<script>") {
				t.Fatal("TXT became executable HTML")
			}
			if d.ContentID != sha(tc.raw) {
				t.Fatal("hash differs")
			}
			verifyBlockIDs(t, d)
		})
	}
}

func TestTXTMalformedAndCancelled(t *testing.T) {
	cases := []struct {
		encoding string
		raw      []byte
		sentinel error
	}{{"utf-8", []byte{0xff, 0xfe}, format.ErrMalformed}, {"utf-16le", []byte{0x61}, format.ErrMalformed}, {"unknown-encoding", []byte("abc"), format.ErrUnsupported}, {"", []byte{'a', 0, 'b'}, format.ErrMalformed}}
	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			_, e := txt.New(format.Options{TextEncoding: tc.encoding}).Open(context.Background(), writeFile(t, "bad.txt", tc.raw))
			if !errors.Is(e, tc.sentinel) {
				t.Fatalf("want %v got %v", tc.sentinel, e)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, handler := range builtin.New(format.Options{}).Handlers() {
		if _, e := handler.Open(ctx, "does-not-exist."+handler.ID()); !errors.Is(e, context.Canceled) {
			t.Fatalf("%s cancelled Open: %v", handler.ID(), e)
		}
		if _, e := handler.Inspect(ctx, "does-not-exist."+handler.ID()); !errors.Is(e, context.Canceled) {
			t.Fatalf("%s cancelled Inspect: %v", handler.ID(), e)
		}
	}
}

func TestExplicitRegistryAndLongestExtension(t *testing.T) {
	t.Setenv("FOLIOWAKE_DJVULIBRE_DIR", "")
	r := builtin.New(format.Options{})
	if len(r.Handlers()) != 11 {
		t.Fatal("wrong registry size")
	}
	for name, want := range map[string]string{"/books/BOOK.FB2": "fb2", "book.Fb2.ZIP": "fb2", "novel.EPUB": "epub", "book.MOBI": "mobi", "kindle.AZW": "mobi", "legacy.PRC": "mobi", "kindle.AZW3": "azw3", "kindle.KF8": "azw3", "notes.TxT": "txt", "paper.PDF": "pdf", "comic.CBR": "cbr", "comic.CBZ": "cbz", "part.MP3": "mp3", "recording.M4B": "m4b", "album.audiobook": "audiobook"} {
		h, e := r.ForPath(name)
		if e != nil || h.ID() != want {
			t.Fatalf("%s -> %v %v", name, h, e)
		}
	}
	if _, e := r.ForPath("archive.zip"); !errors.Is(e, format.ErrUnsupported) {
		t.Fatalf("generic ZIP is not one book: %v", e)
	}
	if _, e := r.ForPath("book.DJVU"); !errors.Is(e, format.ErrUnsupported) || !strings.Contains(e.Error(), "DjVuLibre") {
		t.Fatalf("отсутствующий декодер: %v", e)
	}
	if e := r.Register(txt.New(format.Options{})); e == nil {
		t.Fatal("duplicate registration accepted")
	}
	if h, e := r.ForFormat(" .EPUB "); e != nil || h.ID() != "epub" {
		t.Fatalf("format lookup: %v", e)
	}
}
