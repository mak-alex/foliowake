package epub

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/format"
)

func TestFixedLayoutSpineAndViewport(t *testing.T) {
	for _, global := range []string{"pre-paginated", "reflowable"} {
		t.Run(global, func(t *testing.T) {
			d, err := New(format.Options{}).Open(t.Context(), writeLayoutFixture(t, global))
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Chapters) != 4 || d.Chapters[0].Title != "Right" || d.Chapters[1].Title != "Left" ||
				d.Chapters[2].Title != "Flow" || d.Chapters[3].Title != "Extra" {
				t.Fatalf("порядок EPUB: %+v", d.TOC)
			}
			right := d.Chapters[0].FixedPage
			if global == "pre-paginated" {
				want := book.FixedPage{Width: 1200, Height: 900, Direction: "rtl", Spread: "both", Placement: "right"}
				if right == nil || *right != want {
					t.Fatalf("геометрия правой страницы: %+v, нужна %+v", right, want)
				}
			} else if right != nil {
				t.Fatalf("viewport потокового раздела не задаёт фиксированную страницу: %+v", right)
			}
			left := d.Chapters[1].FixedPage
			want := book.FixedPage{Width: 600, Height: 900, Direction: "rtl", Spread: "none", Placement: "center", Auxiliary: true}
			if left == nil || *left != want || d.Chapters[2].FixedPage != nil || d.Chapters[3].FixedPage != nil {
				t.Fatalf("геометрия spine: %+v %+v %+v", left, d.Chapters[2].FixedPage, d.Chapters[3].FixedPage)
			}
			if d.Capabilities.PageRendering || !d.Capabilities.Text ||
				strings.Contains(d.Chapters[0].HTML, "<script") || strings.Contains(d.Chapters[0].HTML, "<style") ||
				strings.Contains(d.Chapters[0].HTML, "<form") || strings.Contains(d.Chapters[0].HTML, "https:") {
				t.Fatalf("изменилось безопасное представление: %+v %s", d.Capabilities, d.Chapters[0].HTML)
			}
		})
	}
}

func TestFixedLayoutPairsAdjacentSpinePages(t *testing.T) {
	for _, tc := range []struct{ direction, lead, tail string }{
		{"ltr", "left", "right"}, {"rtl", "right", "left"},
	} {
		t.Run(tc.direction, func(t *testing.T) {
			var chapters []book.Chapter
			for _, placement := range []string{"", tc.lead, tc.tail, "center", "", "", tc.tail, tc.tail, tc.lead, tc.tail, tc.lead, tc.tail} {
				chapters = append(chapters, book.Chapter{FixedPage: &book.FixedPage{InlineLayout: true, Placement: placement}})
			}
			chapters[8].FixedPage.Auxiliary = true
			chapters[11].FixedPage.Spread = "none"
			pairFixedPages(chapters, tc.direction)
			want := []int{0, 3, 2, 0, 6, 5, 0, 0, 0, 0, 0, 0}
			for i, c := range chapters {
				if c.FixedPage.SpreadPartner != want[i] {
					t.Fatalf("страница %d: соседняя %d, нужно %d", i+1, c.FixedPage.SpreadPartner, want[i])
				}
			}
			if chapters[4].FixedPage.Placement != tc.lead || chapters[5].FixedPage.Placement != tc.tail {
				t.Fatal("у разворота без явных сторон нарушено направление")
			}
		})
	}
}

func TestFixedLayoutIgnoresInvalidViewports(t *testing.T) {
	for _, markup := range []string{
		`<html><head/><body><meta name="viewport" content="width=900,height=600"/></body></html>`,
		`<html><head><meta name="viewport" content="width=99999,height=device-height"/></head></html>`,
	} {
		if w, h := xhtmlViewport(t.Context(), []byte(markup)); w > 0 && h > 0 {
			t.Fatalf("принят некорректный viewport %d×%d: %s", w, h, markup)
		}
	}
}

func writeLayoutFixture(t *testing.T, layout string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "layout.epub")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	parts := [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"package.opf", `<package version="3.0" unique-identifier="uid" xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:identifier id="uid">urn:uuid:d40860a9-3db8-47db-a846-3739e8546cd0</dc:identifier><dc:title>Layout fixture</dc:title><dc:language>en</dc:language><meta property="dcterms:modified">2026-12-13T00:00:00Z</meta><meta property="rendition:layout">` + layout + `</meta><meta property="rendition:spread">both</meta></metadata>
<manifest><item id="extra" href="extra.xhtml" media-type="application/xhtml+xml"/><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="flow" href="flow.xhtml" media-type="application/xhtml+xml"/><item id="left" href="left.xhtml" media-type="application/xhtml+xml"/><item id="right" href="right.xhtml" media-type="application/xhtml+xml" properties="scripted"/></manifest>
<spine page-progression-direction="rtl"><itemref idref="right" properties="page-spread-right"/><itemref idref="left" linear="no" properties="rendition:layout-pre-paginated rendition:page-spread-center"/><itemref idref="flow" properties="rendition:layout-reflowable"/></spine></package>`},
		{"nav.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head><body><nav epub:type="toc"><h1>Contents</h1><ol><li><a href="right.xhtml">Right</a></li><li><a href="left.xhtml">Left</a></li><li><a href="flow.xhtml">Flow</a></li></ol></nav></body></html>`},
	}
	for _, part := range []struct{ name, title, viewport, extra string }{
		{"right.xhtml", "Right", "height=900, width = 1200", `<script>void 0;</script><form><input name="query"/></form><a href="https://example.invalid/">External</a>`},
		{"left.xhtml", "Left", "width=600, height=900", ""},
		{"flow.xhtml", "Flow", "width=900, height=1200", ""},
		{"extra.xhtml", "Extra", "width=900, height=1200", ""},
	} {
		parts = append(parts, [2]string{part.name, `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>` + part.title + `</title><meta name="viewport" content="` + part.viewport + `"/><style>p{position:absolute}</style></head><body><h1>` + part.title + `</h1>` + part.extra + `</body></html>`})
	}
	for _, part := range parts {
		entry, err := z.CreateHeader(&zip.FileHeader{Name: part[0], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}
