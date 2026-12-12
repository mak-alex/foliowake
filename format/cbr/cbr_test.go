package cbr_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/format"
	"libreshelf/format/cbr"
)

type page struct {
	name string
	data []byte
}

func TestCBRContainersRenderInNaturalOrder(t *testing.T) {
	front, middle, last := pngPage(t, 1), pngPage(t, 2), pngPage(t, 3)
	pages := []page{{"images/10.png", last}, {"images/2.png", middle}, {"images/1.png", front}}
	for _, fixture := range []struct {
		name string
		data []byte
	}{
		{"zip", zipArchive(t, pages)}, {"rar4", rar4Archive(pages)}, {"rar5", rar5Archive(pages)},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			h := cbr.New(format.Options{})
			name := comicFile(t, fixture.data)
			doc, err := h.Open(t.Context(), name)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Pages != 3 || len(doc.Chapters) != 3 || !doc.Capabilities.FixedLayout ||
				!doc.Capabilities.PageRendering || doc.Capabilities.Text || doc.Metadata.Title != "Синтетический комикс" {
				t.Fatalf("неверные сведения о комиксе: %+v", doc)
			}
			if cover := doc.Resources[doc.Metadata.CoverID]; !bytes.Equal(cover.Data, front) {
				t.Fatal("обложкой должна быть первая страница")
			}
			for i, expected := range [][]byte{front, middle, last} {
				data, mime, err := h.RenderPage(t.Context(), name, i+1, 120)
				if err != nil || mime != "image/png" || !bytes.Equal(data, expected) {
					t.Fatalf("страница %d: тип %s, ошибка %v", i+1, mime, err)
				}
			}
			if _, _, err := h.RenderPage(t.Context(), name, 4, 120); err == nil {
				t.Fatal("несуществующая страница принята")
			}
		})
	}
}

func TestCBRParsesVolumeIndependentlyOfIssue(t *testing.T) {
	picture := pngPage(t, 1)
	for _, test := range []struct{ volumeXML, expected string }{
		{"<Volume> +00 </Volume>", "0"},
		{"<Volume>02</Volume>", "2"},
		{"<Volume>-1</Volume>", ""},
		{"<Volume>2147483648</Volume>", ""},
		{"<Volume>Том</Volume>", ""},
		{"", ""},
	} {
		t.Run(test.volumeXML, func(t *testing.T) {
			filename := comicFile(t, rar4Archive([]page{{"1.png", picture}, {
				"ComicInfo.xml", []byte(`<ComicInfo><Series>Космос</Series><Number>0A</Number>` + test.volumeXML + `</ComicInfo>`),
			}}))
			metadata, err := cbr.New(format.Options{}).Inspect(t.Context(), filename)
			if err != nil || metadata.Series != "Космос" || metadata.SeriesNumber != "0A" ||
				metadata.SeriesVolume != test.expected || metadata.SeriesIndex != 0 {
				t.Fatalf("неверные сведения о томе и выпуске: %+v, ошибка %v", metadata, err)
			}
		})
	}
}

func TestCBRRejectsTraversalAndLimitsResources(t *testing.T) {
	picture := pngPage(t, 12)
	for _, example := range []struct {
		name    string
		data    []byte
		options format.Options
		want    error
	}{
		{"zip traversal", zipArchive(t, []page{{"../page.png", picture}}), format.Options{}, format.ErrMalformed},
		{"rar traversal", rar4Archive([]page{{"../page.png", picture}}), format.Options{}, format.ErrMalformed},
		{"zip limit", zipArchive(t, []page{{"page.png", picture}}), format.Options{MaxResourceBytes: 8}, format.ErrLimit},
		{"rar limit", rar5Archive([]page{{"page.png", picture}}), format.Options{MaxResourceBytes: 8}, format.ErrLimit},
		{"no pages", zipArchive(t, []page{{"ComicInfo.xml", []byte("<ComicInfo/>")}}), format.Options{}, format.ErrMalformed},
		{"invalid archive", []byte("not an archive"), format.Options{}, format.ErrMalformed},
	} {
		t.Run(example.name, func(t *testing.T) {
			h := cbr.New(example.options)
			_, err := h.Open(t.Context(), comicFile(t, example.data))
			if !errors.Is(err, example.want) {
				t.Fatalf("получено %v, ожидалось %v", err, example.want)
			}
		})
	}

	h := cbr.New(format.Options{})
	name := comicFile(t, zipArchive(t, []page{{"page.png", []byte("<svg/>")}}))
	if _, _, err := h.RenderPage(t.Context(), name, 1, 120); err == nil {
		t.Fatal("активное содержимое со сменённым расширением принято")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Inspect(cancelled, name); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена проигнорирована: %v", err)
	}
}

func comicFile(t *testing.T, data []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "Синтетический комикс.cbr")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func pngPage(t *testing.T, width int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipArchive(t *testing.T, pages []page) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range pages {
		w, err := z.Create(p.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Для проверки создаются записи RAR без сжатия со штатными контрольными суммами.
func rar4Archive(pages []page) []byte {
	le := binary.LittleEndian
	out := []byte("Rar!\x1a\x07\x00")
	block := func(kind byte, flags uint16, fields []byte) {
		header := []byte{0, 0, kind}
		header = le.AppendUint16(header, flags)
		header = le.AppendUint16(header, uint16(7+len(fields)))
		header = append(header, fields...)
		le.PutUint16(header, uint16(crc32.ChecksumIEEE(header[2:])))
		out = append(out, header...)
	}
	block(0x73, 0, make([]byte, 6))
	for _, p := range pages {
		fields := le.AppendUint32(nil, uint32(len(p.data)))
		fields = le.AppendUint32(fields, uint32(len(p.data)))
		fields = append(fields, 3)
		fields = le.AppendUint32(fields, crc32.ChecksumIEEE(p.data))
		fields = le.AppendUint32(fields, 0)
		fields = append(fields, 20, 0x30)
		fields = le.AppendUint16(fields, uint16(len(p.name)))
		fields = le.AppendUint32(fields, 0100644)
		block(0x74, 0x8000, append(fields, p.name...))
		out = append(out, p.data...)
	}
	block(0x7b, 0, nil)
	return out
}

func rar5Archive(pages []page) []byte {
	out := []byte("Rar!\x1a\x07\x01\x00")
	block := func(header []byte) {
		raw := append(binary.AppendUvarint(nil, uint64(len(header))), header...)
		out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(raw))
		out = append(out, raw...)
	}
	block([]byte{1, 0, 0})
	for _, p := range pages {
		fields := binary.AppendUvarint([]byte{2, 2}, uint64(len(p.data)))
		fields = binary.AppendUvarint(append(fields, 4), uint64(len(p.data)))
		fields = binary.AppendUvarint(fields, 0100644)
		fields = binary.LittleEndian.AppendUint32(fields, crc32.ChecksumIEEE(p.data))
		fields = binary.AppendUvarint(append(fields, 0, 1), uint64(len(p.name)))
		block(append(fields, p.name...))
		out = append(out, p.data...)
	}
	block([]byte{5, 0, 0})
	return out
}
