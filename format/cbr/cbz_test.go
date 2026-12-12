package cbr_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"libreshelf/format"
	"libreshelf/format/builtin"
)

func TestCBZNaturalOrderWithComicInfo(t *testing.T) {
	one, two, ten := pngPage(t, 1), pngPage(t, 2), pngPage(t, 10)
	archive := zipArchive(t, []page{
		{"pages/10.png", ten}, {"pages/2.png", two}, {"pages/1.png", one},
		{"ComicInfo.xml", []byte(`<ComicInfo><Title>Тишина</Title><Series>Космос</Series><Volume>2024</Volume><Number>2.5</Number>
<Writer>Автор, Художник</Writer><Penciller>Художник</Penciller><Summary>Путешествие.</Summary>
<Pages><Page Image="oops" Type="FrontCover"/><Page Image="1" Type="FrontCover"/></Pages></ComicInfo>`)},
	})
	name := writeCBZ(t, archive)
	handler, err := builtin.New(format.Options{}).ForPath(name)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := handler.Open(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	m := doc.Metadata
	if doc.Format != "cbz" || doc.Pages != 3 || m.Title != "Тишина" || m.Series != "Космос" || m.SeriesIndex != 2.5 ||
		m.SeriesVolume != "2024" || m.SeriesNumber != "2.5" || m.Description != "Путешествие." || !slices.Equal(m.Authors, []string{"Автор", "Художник"}) {
		t.Fatalf("неверные данные ComicInfo.xml: %+v", m)
	}
	if cover := doc.Resources[m.CoverID]; !bytes.Equal(cover.Data, two) {
		t.Fatal("обложка должна соответствовать номеру изображения из ComicInfo.xml")
	}
	render := handler.(format.PageRenderer)
	for i, expected := range [][]byte{one, two, ten} {
		data, mime, err := render.RenderPage(t.Context(), name, i+1, 120)
		if err != nil || mime != "image/png" || !bytes.Equal(data, expected) {
			t.Fatalf("неверный порядок страницы %d: %v", i+1, err)
		}
	}
}

func TestCBZFallbackCoverAndArchiveValidation(t *testing.T) {
	picture := pngPage(t, 42)
	name := writeCBZ(t, zipArchive(t, []page{
		{"1.png", []byte("повреждённое изображение")}, {"2.png", picture},
		{"ComicInfo.xml", []byte(`<ComicInfo><Series>Космос</Series><Number>0A</Number></ComicInfo>`)},
	}))
	handler, _ := builtin.New(format.Options{}).ForPath(name)
	doc, err := handler.Open(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.Title != "Пример" || doc.Metadata.SeriesNumber != "0A" || !bytes.Equal(doc.Resources[doc.Metadata.CoverID].Data, picture) {
		t.Fatalf("ожидалась первая доступная обложка и номер выпуска 0A: %+v", doc.Metadata)
	}
	if _, err := handler.Open(t.Context(), writeCBZ(t, rar4Archive([]page{{"page.png", picture}}))); !errors.Is(err, format.ErrMalformed) {
		t.Fatalf("CBZ должен требовать ZIP: %v", err)
	}
	bounded, _ := builtin.New(format.Options{MaxResourceBytes: 8}).ForPath(name)
	if _, err := bounded.Open(t.Context(), name); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("CBZ нарушил предел размера страницы: %v", err)
	}
}

func writeCBZ(t *testing.T, data []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "Пример.cbz")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}
