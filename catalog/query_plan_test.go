package catalog

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogCountAvoidsReadingBookRecords(t *testing.T) {
	ctx := WithProfile(t.Context(), "device")
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, q := range []Query{{}, {Languages: []string{"ru", "en"}}} {
		where, args, err := scopedWhere(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var id, parent, unused int
		var detail string
		if err := store.db.QueryRowContext(ctx, `EXPLAIN QUERY PLAN SELECT count(*) FROM books b`+where, args...).Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(detail, "COVERING INDEX books_visible_count") {
			t.Fatalf("подсчёт для языков %v обращается к строкам книг: %s", q.Languages, detail)
		}
	}
}
