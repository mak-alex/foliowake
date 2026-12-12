package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"libreshelf/catalog"
	"net/url"
	"strings"
)

// collectionQuery сохраняет общий с GUI контракт и допускает прежние текстовые и JSON-запросы.
func collectionQuery(raw string, pageSize int) (catalog.Query, error) {
	raw = strings.TrimSpace(raw)
	query := catalog.Query{Limit: pageSize, Sort: "added"}
	if strings.HasPrefix(raw, "{") {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&query); err != nil {
			return query, fmt.Errorf("условия коллекции: %w", err)
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return query, fmt.Errorf("условия коллекции должны содержать один объект JSON")
		}
	} else if isCollectionParameters(raw) {
		values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
		if err != nil {
			return query, fmt.Errorf("условия коллекции: %w", err)
		}
		query, err = catalog.QueryFromValues(values)
		if err != nil {
			return query, fmt.Errorf("условия коллекции: %w", err)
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
		return fmt.Errorf("укажите умный запрос для предпросмотра")
	}
	query, err := collectionQuery(raw, 1)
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
		m.toast(fmt.Sprintf("Предпросмотр · совпадений: %d", value.(int64)), false)
	})
	return nil
}
