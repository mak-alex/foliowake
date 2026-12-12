package mobi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/format"
)

func TestCalibreKF8AndHybridMOBI(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		handler *Handler
	}{
		{"synthetic.azw3", NewAZW3(format.Options{})},
		{"synthetic-hybrid.mobi", New(format.Options{})},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			path := filepath.Join("testdata", fixture.name)
			doc, err := fixture.handler.Open(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			m := doc.Metadata
			if m.Title != "Тихая гавань" || len(m.Authors) != 1 || m.Authors[0] != "Лина Волна" || m.Language != "ru" {
				t.Fatalf("неверные сведения о книге: %+v", m)
			}
			cover := doc.Resources[m.CoverID]
			if len(doc.Chapters) != 3 || len(doc.TOC) != 3 || len(cover.Data) == 0 || len(doc.Resources) < 2 {
				t.Fatalf("главы, оглавление или изображения отсутствуют: %d, %d, %d", len(doc.Chapters), len(doc.TOC), len(doc.Resources))
			}
			second, nested := doc.TOC[1], doc.TOC[2]
			if second.Title != "Вторая глава" || nested.Title != "Сигнал маяка" || second.Chapter != 1 || nested.Chapter != 1 || nested.Level != 1 || nested.Anchor == second.Anchor {
				t.Fatalf("неверная структура оглавления: %+v", doc.TOC)
			}
			link := "bookchapter://1#" + nested.Anchor
			if !strings.Contains(doc.Chapters[0].HTML, link) || !strings.Contains(doc.Chapters[0].HTML, "bookres://") ||
				!strings.Contains(doc.Chapters[1].HTML, `id="`+nested.Anchor+`"`) || !strings.Contains(doc.Chapters[1].HTML, "Свет маяка виден в тумане.") {
				t.Fatalf("неверный переход или содержимое глав: %s\n%s", doc.Chapters[0].HTML, doc.Chapters[1].HTML)
			}
			_, inspected, err := fixture.handler.InspectWithCover(t.Context(), path, 1<<20)
			if err != nil || !bytes.Equal(cover.Data, inspected.Data) {
				t.Fatalf("при импорте прочитана другая обложка: %v", err)
			}
		})
	}
}

func TestCalibreLegacyMOBIAliases(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "synthetic-legacy.mobi"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"mobi", "prc", "azw"} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "Тихая гавань."+ext)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			doc, err := New(format.Options{}).Open(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Format != "mobi" || doc.Metadata.Title != "Тихая гавань" || len(doc.Chapters) != 3 || doc.Metadata.CoverID == "" ||
				!strings.Contains(doc.Chapters[0].HTML, "Тонкие облака плыли над морем.") {
				t.Fatal("поддержка прежнего формата MOBI нарушена")
			}
		})
	}
}

func TestAlternateKF8Writer(t *testing.T) {
	doc, err := NewAZW3(format.Options{}).Open(t.Context(), filepath.Join("testdata", "alternate-writer.azw3"))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Chapters) != 2 || len(doc.TOC) != 2 || doc.Metadata.CoverID == "" {
		t.Fatalf("не восстановлены главы или обложка KF8: %+v", doc.TOC)
	}
	for i, title := range []string{"Первая глава", "Вторая глава"} {
		if item := doc.TOC[i]; item.Title != title || item.Chapter != i {
			t.Fatalf("ошибочная привязка раздела по абсолютной позиции: %+v", item)
		}
	}
	if !strings.Contains(doc.Chapters[0].HTML, "bookres://") || !strings.Contains(doc.Chapters[1].HTML, "Свет маяка виден в тумане.") {
		t.Fatal("не восстановлены иллюстрация или текст в AZW3")
	}
}

func TestKF8RefusesProtectedAndBrokenHeaders(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "synthetic.azw3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want error
		set  func([]byte)
	}{
		{"DRM", drm, func(header []byte) { binary.BigEndian.PutUint16(header[12:], 2) }},
		{"повреждённый индекс", format.ErrMalformed, func(header []byte) { binary.BigEndian.PutUint32(header[252:], noIndex) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := bytes.Clone(data)
			tc.set(copy[binary.BigEndian.Uint32(copy[78:]):])
			path := filepath.Join(t.TempDir(), "fixture.azw3")
			if err := os.WriteFile(path, copy, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := NewAZW3(format.Options{}).Open(t.Context(), path); !errors.Is(err, tc.want) {
				t.Fatalf("получена ошибка %v, ожидалась %v", err, tc.want)
			}
		})
	}
}
