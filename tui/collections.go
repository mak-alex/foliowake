package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/catalog"
	"net/url"
	"strings"
)

var errCollectionJSONObject = errors.New("условия коллекции должны содержать один объект JSON")

// collectionQuery сохраняет общий с GUI контракт и допускает прежние текстовые и JSON-запросы.
func collectionQuery(raw string, pageSize int) (catalog.Query, error) {
	raw = strings.TrimSpace(raw)
	query := catalog.Query{Limit: pageSize, Sort: "added"}
	if strings.HasPrefix(raw, "{") {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&query); err != nil {
			return query, err
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return query, errCollectionJSONObject
		}
	} else if isCollectionParameters(raw) {
		values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
		if err != nil {
			return query, err
		}
		query, err = catalog.QueryFromValues(values)
		if err != nil {
			return query, err
		}
	} else {
		query.Q = raw
	}
	query.Limit = pageSize
	query.Offset = 0
	if query.Sort == "" {
		query.Sort = "added"
	}
	return query, nil
}

func (m *model) collectionQuery(raw string, pageSize int) (catalog.Query, error) {
	query, err := collectionQuery(raw, pageSize)
	if errors.Is(err, errCollectionJSONObject) {
		return query, errors.New(m.tr(errCollectionJSONObject.Error(), "collection rules must contain a single JSON object", "жинақ шарттарында бір JSON нысаны болуы керек"))
	}
	if err != nil {
		return query, fmt.Errorf(m.tr("условия коллекции: %w", "collection rules: %w", "жинақ шарттары: %w"), err)
	}
	return query, nil
}

func isCollectionParameters(raw string) bool {
	if strings.HasPrefix(raw, "?") {
		return true
	}
	key, _, found := strings.Cut(raw, "=")
	if !found {
		return false
	}
	switch key {
	case "q", "language", "format", "genre", "author", "series", "series_author", "series_language", "rules", "status", "favorite", "source_id", "collection_id", "include_deleted", "index_deleted", "availability", "sort", "limit", "offset":
		return true
	}
	return false
}

func (m *model) previewCollection(form *dialog, draft *input) error {
	raw := string(draft.runes)
	if strings.TrimSpace(raw) == "" {
		return errors.New(m.tr("укажите умный запрос для предпросмотра", "enter a smart query to preview", "алдын ала қарау үшін ақылды сұрауды енгізіңіз"))
	}
	query, err := m.collectionQuery(raw, 1)
	if err != nil {
		return err
	}
	m.enqueue("collection-preview", func(ctx context.Context) (any, error) {
		page, err := m.app.Catalog.Search(ctx, query)
		return page.Total, err
	}, func(m *model, value any, err error) {
		if m.dialog != form || raw != string(draft.runes) {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		m.toast(m.formatNumbers(m.tr("Предпросмотр · совпадений: %d", "Preview · matches: %d", "Алдын ала қарау · сәйкестіктер: %d"), value.(int64)), false)
	})
	return nil
}
