package builtin_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"image"
	"image/png"
	"libreshelf/format"
	"libreshelf/format/fb2"
	"reflect"
	"testing"
)

func TestFB2ReadMetadataRetainsOnlyCheckedCover(t *testing.T) {
	ctx := t.Context()
	raw := fb2Document(t)
	coverImage := cover(t)
	full, err := fb2.New(format.Options{}).Open(ctx, writeFile(t, "reference.fb2", raw))
	if err != nil {
		t.Fatal(err)
	}
	var otherImage bytes.Buffer
	if err := png.Encode(&otherImage, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	otherBinaries := `<binary id="invalid">%%%%</binary><binary id="other">` + base64.StdEncoding.EncodeToString(otherImage.Bytes()) + `</binary>`
	raw = bytes.Replace(raw, []byte(`</FictionBook>`), []byte(otherBinaries+`</FictionBook>`), 1)
	cp, _, err := transform.Bytes(charmap.Windows1251.NewEncoder(), bytes.Replace(raw, []byte("UTF-8"), []byte("windows-1251"), 1))
	if err != nil {
		t.Fatal(err)
	}
	utf16, _, err := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder(), bytes.Replace(raw, []byte("UTF-8"), []byte("UTF-16"), 1))
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(raw, []byte(`<binary id="cover"`))
	end := start + bytes.Index(raw[start:], []byte(`</binary>`)) + len(`</binary>`)
	firstCover := append(bytes.Clone(raw[start:end]), []byte(`<description>`)...)
	withoutCover := append(bytes.Clone(raw[:start]), raw[end:]...)
	beforeDescription := bytes.Replace(withoutCover, []byte(`<description>`), firstCover, 1)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"book.fb2", raw},
		{"utf8-bom.fb2", append([]byte{0xef, 0xbb, 0xbf}, raw...)},
		{"cp1251.fb2", cp},
		{"utf16.fb2", utf16},
		{"cover-before-description.fb2", beforeDescription},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fb2.New(format.Options{MaxChapters: 1})
			doc, err := h.ReadMetadata(ctx, bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(doc.Metadata, full.Metadata) || doc.Format != full.Format || len(doc.Chapters) != 0 || len(doc.TOC) != 0 {
				t.Fatalf("сведения или структура: %+v", doc)
			}
			resource := doc.Resources[doc.Metadata.CoverID]
			if len(doc.Resources) != 1 || resource.MIME != "image/png" || !bytes.Equal(resource.Data, coverImage) || len(doc.Warnings) != 0 {
				t.Fatalf("обложка или посторонние ресурсы: %d, %q, %v", len(doc.Resources), resource.MIME, doc.Warnings)
			}
		})
	}
}

func TestFB2ReadMetadataValidatesSkippedXMLAndBoundsCover(t *testing.T) {
	raw := fb2Document(t)
	for _, tc := range []struct {
		name string
		data []byte
		opts format.Options
		want error
	}{
		{"truncated.fb2", bytes.TrimSuffix(raw, []byte(`</FictionBook>`)), format.Options{}, format.ErrMalformed},
		{"broken-body.fb2", bytes.Replace(raw, []byte(`</strong>`), []byte(`</emphasis>`), 1), format.Options{}, format.ErrMalformed},
		{"no-body.fb2", []byte(`<FictionBook><description/></FictionBook>`), format.Options{}, format.ErrMalformed},
		{"limited.fb2", raw, format.Options{MaxFileBytes: 64}, format.ErrLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fb2.New(tc.opts).ReadMetadata(t.Context(), bytes.NewReader(tc.data)); !errors.Is(err, tc.want) {
				t.Fatalf("ожидалась ошибка %v, получено %v", tc.want, err)
			}
		})
	}
	h := fb2.New(format.Options{MaxResourceBytes: 16})
	doc, err := h.ReadMetadata(t.Context(), bytes.NewReader(raw))
	if err != nil || doc.Metadata.Title == "" || doc.Metadata.CoverID != "" || len(doc.Resources) != 0 || len(doc.Warnings) == 0 {
		t.Fatalf("допустимые сведения при превышении лимита обложки: %+v, %v", doc, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.ReadMetadata(ctx, bytes.NewReader(raw)); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена чтения FB2: %v", err)
	}
}
