package service

import (
	"context"
	"errors"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
)

// TextEncodingPreview показывает ограниченный фрагмент без записи пользовательского состояния.
type TextEncodingPreview struct {
	Encoding         string `json:"encoding"`
	ResolvedEncoding string `json:"resolved_encoding"`
	Sample           string `json:"sample"`
	ContentID        string `json:"content_id"`
	Limited          bool   `json:"limited"`
}

func (a *App) textEncodingRecord(ctx context.Context, id, encoding string) (catalog.Record, error) {
	if !format.ValidTextEncoding(encoding) {
		return catalog.Record{}, errors.New("неподдерживаемая кодировка TXT")
	}
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return record, err
	}
	if record.Format != "txt" && record.Format != "text" {
		return record, errors.New("выбор кодировки доступен только для TXT")
	}
	return record, nil
}

// PreviewTextEncoding читает копию текста с выбранной кодировкой без открытия сессии.
func (a *App) PreviewTextEncoding(ctx context.Context, id, encoding string) (TextEncodingPreview, error) {
	out := TextEncodingPreview{Encoding: encoding}
	record, err := a.textEncodingRecord(ctx, id, encoding)
	if err != nil {
		return out, err
	}
	err = a.Reader.InspectWithTextEncoding(ctx, record.Location, record.Format, encoding, func(doc *book.Document) error {
		out.ResolvedEncoding, out.ContentID = doc.ResolvedEncoding, doc.ContentID
		out.Sample, out.Limited = doc.DecodedSample, doc.SampleLimited
		return nil
	})
	return out, err
}

// SetTextEncoding сохраняет настройку для последующих открытий книги.
func (a *App) SetTextEncoding(ctx context.Context, id, encoding string) (catalog.Record, error) {
	record, err := a.textEncodingRecord(ctx, id, encoding)
	if err != nil {
		return record, err
	}
	if err := a.Catalog.SetTextEncoding(ctx, id, encoding); err != nil {
		return record, err
	}
	return a.Catalog.Get(ctx, id)
}
