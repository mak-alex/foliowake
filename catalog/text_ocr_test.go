package catalog

import (
	"context"
	"libreshelf/book"
	"libreshelf/source"
	"path/filepath"
	"strings"
	"testing"
)

func TestPDFOCRPublicationIsAtomicAndBookScoped(t *testing.T) {
	ctx := t.Context()
	member := WithProfile(ctx, "ocr-member")
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	contentID := "sha256:" + strings.Repeat("f", 64)
	revA, revB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	entry := source.Entry{SourceID: "books", Format: "pdf", Availability: "present",
		Location: source.Locator{Path: "/books/scan.pdf"}, Metadata: book.Metadata{Title: "Скан"}}
	first, second := entry, entry
	first.Key, second.Key = "first", "second"
	if err := store.UpsertBatch(ctx, []source.Entry{first}, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(member, []source.Entry{second}, 0); err != nil {
		t.Fatal(err)
	}
	a, b := ID(first.SourceID, first.Key), ID(second.SourceID, second.Key)
	target := func(ctx context.Context, id string) TextTarget {
		t.Helper()
		target, _, err := store.PDFTextTarget(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return target
	}
	expectRevision := func(ctx context.Context, id, expected string) {
		t.Helper()
		if got, err := store.PDFOCRRevision(ctx, id, contentID); err != nil || got != expected {
			t.Fatalf("ревизия %s: получено %q вместо %q, %v", id, got, expected, err)
		}
	}
	expectSearch := func(ctx context.Context, term string, expected ...string) {
		t.Helper()
		page, err := store.SearchText(ctx, term, TextScope{}, []string{"pdf"}, 10, 0)
		if err != nil || len(page.Items) != len(expected) || len(expected) == 1 && page.Items[0].BookID != expected[0] {
			t.Fatalf("поиск %q: %+v, %v", term, page, err)
		}
	}
	save := func(ctx context.Context, target TextTarget, rev, text string) {
		t.Helper()
		if ok, err := store.SavePDFOCRIndex(ctx, target, contentID, rev, []TextPart{{Page: 1, Body: text}}); err != nil || !ok {
			t.Fatalf("публикация OCR: %v, %v", ok, err)
		}
	}
	firstDraft, cleanDuplicate := target(ctx, a), target(member, b)
	save(ctx, firstDraft, revA, "Маяк")
	expectRevision(ctx, a, revA)
	expectRevision(member, b, "")
	expectSearch(member, "Маяк", a)
	save(member, cleanDuplicate, revB, "Lantern")
	expectRevision(member, b, revB)
	expectRevision(ctx, b, "")
	expectRevision(ctx, a, revA)
	expectSearch(member, "Lantern", b)
	expectSearch(ctx, "Lantern")

	if ok, err := store.SaveTextIndex(ctx, firstDraft, contentID, nil); err != nil || ok {
		t.Fatalf("запоздавший индекс встроенного текста затёр OCR: %v, %v", ok, err)
	}
	if ok, err := store.SavePDFOCRIndex(ctx, firstDraft, contentID, revB, []TextPart{{Body: "stale"}}); err != nil || ok {
		t.Fatalf("запоздавшая ревизия заменила публикацию: %v, %v", ok, err)
	}
	current := target(ctx, a)
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_test_ocr BEFORE INSERT ON text_parts
		WHEN new.body='abort' BEGIN SELECT RAISE(ABORT, 'test write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.SavePDFOCRIndex(ctx, current, contentID, revB, []TextPart{{Body: "abort"}}); err == nil || ok {
		t.Fatalf("ошибка записи FTS не отменила публикацию: %v, %v", ok, err)
	}
	expectRevision(ctx, a, revA)
	expectSearch(ctx, "Маяк", a)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	expectRevision(ctx, a, revA)
	expectRevision(member, b, revB)
	otherContent := "sha256:" + strings.Repeat("e", 64)
	if ok, err := store.SavePDFOCRIndex(ctx, current, otherContent, revA, []TextPart{{Body: "Beacon"}}); err != nil || !ok {
		t.Fatalf("не сохранился новый PDF с той же ревизией движка: %v, %v", ok, err)
	}
	if ok, err := store.SavePDFOCRIndex(ctx, current, contentID, revB, []TextPart{{Body: "stale"}}); err != nil || ok {
		t.Fatalf("прежние байты заменили новую публикацию: %v, %v", ok, err)
	}
	expectSearch(ctx, "Beacon", a)
	current = target(ctx, a)
	first.Modified++
	if err := store.UpsertBatch(ctx, []source.Entry{first}, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.SavePDFOCRIndex(ctx, current, contentID, revB, []TextPart{{Body: "stale"}}); err != nil || ok {
		t.Fatalf("зарегистрирована ревизия прежней версии файла: %v, %v", ok, err)
	}
	expectRevision(ctx, a, "")
	expectSearch(ctx, "Beacon")
}
