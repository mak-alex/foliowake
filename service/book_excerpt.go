package service

import (
	"context"
	"errors"
	"libreshelf/book"
	"libreshelf/reader"
)

// BookExcerpt читает начало локальной книги без открытия сессии и изменения её метаданных.
func (a *App) BookExcerpt(ctx context.Context, id string) (string, error) {
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if record.Location.URL != "" {
		return "", errors.New("фрагмент доступен для локальных книг")
	}
	var excerpt string
	err = a.Reader.InspectWithTextEncoding(ctx, record.Location, record.Format, record.TextEncoding, func(doc *book.Document) error {
		var err error
		excerpt, err = reader.Excerpt(ctx, doc, 800)
		return err
	})
	return excerpt, err
}
