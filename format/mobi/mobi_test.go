package mobi

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/format"
)

func TestOpenMOBI(t *testing.T) {
	const markup = `<html><body><h1>Начало</h1><p>— Послушай. Книгу можно читать и слушать.</p><script>служебная строка</script><img recindex="1" /><mbp:pagebreak/><h2>Дальше</h2><p>Приключение продолжается.</p></body></html>`
	plain := []byte(markup)
	palm := make([]byte, 0, len(plain)*2)
	for len(plain) != 0 {
		n := min(8, len(plain))
		palm = append(palm, byte(n))
		palm = append(palm, plain[:n]...)
		plain = plain[n:]
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	huff := make([]byte, 16+1024+256)
	copy(huff, "HUFF")
	binary.BigEndian.PutUint32(huff[4:], 16)
	binary.BigEndian.PutUint32(huff[8:], 16)
	binary.BigEndian.PutUint32(huff[12:], 16+1024)
	binary.BigEndian.PutUint32(huff[16:], 0x88)
	cdic := make([]byte, 20)
	copy(cdic, "CDIC")
	binary.BigEndian.PutUint32(cdic[4:], 16)
	binary.BigEndian.PutUint32(cdic[8:], 1)
	binary.BigEndian.PutUint32(cdic[12:], 1)
	binary.BigEndian.PutUint16(cdic[16:], 2)
	binary.BigEndian.PutUint16(cdic[18:], uint16(len(markup))|0x8000)
	cdic = append(cdic, markup...)

	tests := []struct {
		name        string
		compression uint16
		records     [][]byte
	}{
		{"plain", 1, [][]byte{[]byte(markup), cover.Bytes()}},
		{"palmdoc", 2, [][]byte{palm, cover.Bytes()}},
		{"huffcdic", huffCompression, [][]byte{{0}, huff, cdic, cover.Bytes()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finder := New(format.Options{})
			name := filepath.Join(t.TempDir(), "book.mobi")
			if err := os.WriteFile(name, mobiFile(len(markup), tt.compression, tt.records), 0600); err != nil {
				t.Fatal(err)
			}
			metadata, err := finder.Inspect(context.Background(), name)
			if err != nil || metadata.Title != "Озвучиваемая книга" || metadata.Language != "ru" || strings.Join(metadata.Authors, "") != "Автор" {
				t.Fatalf("сведения MOBI: %+v, %v", metadata, err)
			}
			doc, err := finder.Open(context.Background(), name)
			if err != nil {
				t.Fatal(err)
			}
			if !(doc.Capabilities.Text && len(doc.Chapters) == 2 && len(doc.TOC) == 2 && len(doc.Resources) == 1 && doc.Metadata.CoverID != "") {
				t.Fatalf("структура книги: %+v", doc)
			}
			if doc.Chapters[0].Blocks[1].Text != "— Послушай. Книгу можно читать и слушать." ||
				!strings.Contains(doc.Chapters[0].HTML, "bookres://") || strings.Contains(doc.Chapters[0].HTML, "служебная строка") ||
				doc.Chapters[1].Title != "Дальше" {
				t.Fatalf("отображаемые разделы: %+v", doc.Chapters)
			}
		})
	}
}

func TestInspectMOBICoverSkipsBody(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "book.mobi")
	if err := os.WriteFile(name, mobiFile(8, 2, [][]byte{{8}, raster.Bytes()}), 0600); err != nil {
		t.Fatal(err)
	}
	handler := New(format.Options{})
	metadata, cover, err := handler.InspectWithCover(t.Context(), name, 1<<20)
	if err != nil || metadata.Title != "Озвучиваемая книга" || metadata.CoverID == "" ||
		metadata.CoverID != cover.ID || cover.MIME != "image/png" || !bytes.Equal(cover.Data, raster.Bytes()) {
		t.Fatalf("Не удалось прочитать сведения и обложку: %v", err)
	}
	if _, skipped, err := handler.InspectWithCover(t.Context(), name, 8); err != nil || skipped.ID != "" {
		t.Fatalf("Обложка сверх лимита не была пропущена: %v", err)
	}
	if _, err := handler.Open(t.Context(), name); err == nil {
		t.Fatal("Повреждённая запись текста неожиданно открылась")
	}
}

func mobiFile(textLength int, compression uint16, records [][]byte) []byte {
	main := make([]byte, 16+232)
	binary.BigEndian.PutUint16(main, compression)
	binary.BigEndian.PutUint32(main[4:], uint32(textLength))
	binary.BigEndian.PutUint16(main[8:], 1)
	copy(main[16:], "MOBI")
	binary.BigEndian.PutUint32(main[20:], 232)
	binary.BigEndian.PutUint32(main[28:], 65001)
	binary.BigEndian.PutUint32(main[36:], 6)
	binary.BigEndian.PutUint32(main[92:], 25)
	binary.BigEndian.PutUint32(main[108:], uint32(len(records)))
	if compression == huffCompression {
		binary.BigEndian.PutUint32(main[112:], 2)
		binary.BigEndian.PutUint32(main[116:], 2)
	}
	binary.BigEndian.PutUint32(main[128:], 0x40)
	exth := make([]byte, 12)
	copy(exth, "EXTH")
	binary.BigEndian.PutUint32(exth[8:], 3)
	for _, item := range []struct {
		id   uint32
		data string
	}{{100, "Автор"}, {503, "Озвучиваемая книга"}, {201, "\x00\x00\x00\x00"}} {
		exth = binary.BigEndian.AppendUint32(exth, item.id)
		exth = binary.BigEndian.AppendUint32(exth, uint32(8+len(item.data)))
		exth = append(exth, item.data...)
	}
	binary.BigEndian.PutUint32(exth[4:], uint32(len(exth)))

	records = append([][]byte{append(main, exth...)}, records...)
	out := make([]byte, 78+8*len(records)+2)
	copy(out[60:], "BOOKMOBI")
	binary.BigEndian.PutUint16(out[76:], uint16(len(records)))
	for i, record := range records {
		binary.BigEndian.PutUint32(out[78+8*i:], uint32(len(out)))
		out = append(out, record...)
	}
	return out
}
