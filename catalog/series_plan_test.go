package catalog

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExactSeriesFilterUsesSeriesIndex(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	author := "Автор серии"
	where, args, err := buildWhere(Query{Series: "Серия", SeriesAuthor: &author, SeriesLanguage: "ru"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.db.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT count(*) FROM books b`+where, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "books_series_lookup") && strings.Contains(detail, "series=?") {
			return
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("запрос точной серии не использует ключ индекса: %v", details)
}
