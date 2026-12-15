package epub

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/format"
)

const firstCSS = `/* Первая таблица. */
body { margin: 0; }
.placed { position: absolute; left: 20px; top: 40px; width: 190px; padding: 2px; }
#placed { left: 100px; }`
const secondCSS = `.placed, #other { padding: 4px; }
div.placed { left: 90px; top: 234px; width: 290px; }
#placed { left: 120px; }`

func TestFixedLayoutLinkedCSSPreservesCascade(t *testing.T) {
	d, err := New(format.Options{}).Open(t.Context(), writeCSSLayout(t, "pre-paginated", "", firstCSS, secondCSS, true))
	if err != nil {
		t.Fatal(err)
	}
	page := d.Chapters[0]
	if page.FixedPage == nil || !page.FixedPage.InlineLayout || page.FixedPage.Width != 800 ||
		page.FixedPage.BodyStyle != "margin:0" {
		t.Fatalf("геометрия страницы не сохранена: %+v", page.FixedPage)
	}
	for _, want := range []string{
		`style="left:120px;padding:4px;position:absolute;top:234px;width:280px"`,
		`style="padding:4px"`,
	} {
		if !strings.Contains(page.HTML, want) {
			t.Fatalf("каскад потерял %s в %s", want, page.HTML)
		}
	}
	if strings.Contains(page.HTML, "link") || strings.Contains(page.HTML, "class=") ||
		strings.Contains(page.HTML, "<style") || len(d.Resources) != 0 {
		t.Fatalf("таблица или активные её атрибуты переданы клиенту: %s", page.HTML)
	}
}

func TestFixedLayoutLinkedCSSFallback(t *testing.T) {
	for _, test := range []struct {
		name, layout, link, css string
		declared                bool
	}{
		{"сетевая ссылка", "pre-paginated", `<link rel="stylesheet" href="https://styles.example.invalid/book.css"/>`, firstCSS, true},
		{"вне архива", "pre-paginated", `<link rel="stylesheet" href="../../base.css"/>`, firstCSS, true},
		{"нет в manifest", "pre-paginated", "", firstCSS, false},
		{"нет файла", "pre-paginated", `<link rel="stylesheet" href="../Styles/missing.css"/>`, firstCSS, true},
		{"условная таблица", "pre-paginated", `<link rel="stylesheet" href="../Styles/base.css" media="screen"/>`, firstCSS, true},
		{"импорт", "pre-paginated", "", `@import "chapter.css";` + firstCSS, true},
		{"URL в свойстве", "pre-paginated", "", `.placed { background: url("https://styles.example.invalid/art.png"); }`, true},
		{"неподдерживаемый селектор", "pre-paginated", "", `section .placed { top: 90px; }`, true},
		{"неподдерживаемая геометрия", "pre-paginated", "", `.placed{left:20%;}`, true},
		{"неподдерживаемый приоритет", "pre-paginated", "", `.placed{width:200px!important;}`, true},
		{"стили корня", "pre-paginated", "", `html { padding: 20px; }`, true},
		{"предел размера", "pre-paginated", "", strings.Repeat(" ", 32<<10) + firstCSS, true},
		{"потоковая страница", "reflowable", "", firstCSS, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, err := New(format.Options{}).Open(t.Context(), writeCSSLayout(t, test.layout, test.link, test.css, secondCSS, test.declared))
			if err != nil {
				t.Fatal(err)
			}
			chapter := d.Chapters[0]
			fixed := chapter.FixedPage
			if test.layout == "pre-paginated" && (fixed == nil || fixed.Width != 800 || fixed.InlineLayout) || test.layout == "reflowable" && fixed != nil {
				t.Fatalf("не выбран безопасный режим: %+v", fixed)
			}
			if !strings.Contains(chapter.HTML, "Текст страницы") || strings.Contains(chapter.HTML, "style=") ||
				strings.Contains(chapter.HTML, "<link") || strings.Contains(chapter.HTML, ".invalid") {
				t.Fatalf("изменилась безопасная разметка главы: %s", chapter.HTML)
			}
		})
	}
}

func writeCSSLayout(t *testing.T, layout, link, first, second string, declared bool) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "linked.epub")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	book := zip.NewWriter(file)
	manifest := ""
	if declared {
		manifest = `<item id="base" href="Styles/base.css" media-type="text/css"/>`
	}
	if link == "" {
		link = `<link rel="stylesheet" href="../Styles/base.css"/>`
	}
	parts := [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"OEBPS/package.opf", `<package version="3.0" unique-identifier="id" xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:identifier id="id">urn:foliowake:css-layout</dc:identifier><dc:title>CSS layout</dc:title><dc:language>ru</dc:language><meta property="dcterms:modified">2026-12-13T00:00:00Z</meta><meta property="rendition:layout">` + layout + `</meta></metadata><manifest>` + manifest + `<item id="other" href="Styles/chapter.css" media-type="text/css"/><item id="missing" href="Styles/missing.css" media-type="text/css"/><item id="page" href="Text/page.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="page"/></spine></package>`},
		{"OEBPS/Styles/base.css", first},
		{"OEBPS/Styles/chapter.css", second},
		{"OEBPS/Text/page.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Глава</title><meta name="viewport" content="width=800,height=1000"/>` + link + `<link rel="stylesheet" href="../Styles/chapter.css" type="text/css" media="all"/></head><body><div class="placed" id="placed" style="width:280px">Текст страницы</div><p id="other">Второй блок</p></body></html>`},
	}
	for _, part := range parts {
		entry, err := book.Create(part[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := book.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return filename
}
