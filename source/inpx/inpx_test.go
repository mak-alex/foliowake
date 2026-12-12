package inpx

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"libreshelf/source"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func makeIndex(t *testing.T, members map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "catalog.inpx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, data := range members {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func defaultRecord(id, file, deleted string) string {
	return strings.Join([]string{"Громов,Александр,Николаевич:", "sf_social:sf_fantasy:", "Название", "Серия", "2", file, "1234", id, deleted, "fb2", "2026-12-01", "ru", "3", ""}, "\x04") + "\x04\r\n"
}

func TestDefaultStructurePreservesDeletedAndUnknownAvailability(t *testing.T) {
	p := makeIndex(t, map[string]string{"books.inp": defaultRecord("42", "42", "0") + defaultRecord("43", "43", "1")})
	var entries []source.Entry
	err := New().Scan(context.Background(), source.Definition{ID: "local", Path: p, IncludeDeleted: false}, func(e source.Entry) error { entries = append(entries, e); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].IndexDeleted || !entries[1].IndexDeleted {
		t.Fatalf("пометка удаления потеряна: %+v", entries)
	}
	for _, e := range entries {
		if e.Availability != "unknown" || e.SourceID != "local" || e.Metadata.Language != "ru" {
			t.Fatalf("неверное наблюдение: %+v", e)
		}
		if e.Metadata.Authors[0] != "Громов Александр Николаевич" || len(e.Metadata.Genres) != 2 || e.Metadata.SeriesIndex != 2 {
			t.Fatalf("неверные метаданные: %+v", e.Metadata)
		}
		if e.Location.Archive != filepath.Join(filepath.Dir(p), "books.zip") || !strings.HasSuffix(e.Location.Member, ".fb2") {
			t.Fatalf("неверное местоположение: %+v", e.Location)
		}
	}
}

func TestStructureInfoOrderAndArchiveRoot(t *testing.T) {
	p := makeIndex(t, map[string]string{
		"structure.info": "\ufeffTITLE;FILE;EXT;DEL;LANG;LIBID;SIZE;AUTHOR;GENRE;FOLDER;\r\n",
		"other.inp":      strings.Join([]string{"Книга", "nested/book.epub", "epub", "1", "en-US", "abc", "0", "Doe,Jane:", "science:", "shelf/second.zip"}, "\x04") + "\n",
	})
	root := t.TempDir()
	var entry source.Entry
	err := New().Scan(context.Background(), source.Definition{Path: p, ArchiveRoot: root}, func(e source.Entry) error { entry = e; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if entry.Location.Archive != filepath.Join(root, "shelf", "second.zip") || entry.Location.Member != "nested/book.epub" || !strings.HasPrefix(entry.Key, "id:abc:") || entry.LibraryID != "abc" || entry.Metadata.Language != "en-us" {
		t.Fatalf("неверный разбор структуры: %+v", entry)
	}
}

func TestCopiesInDifferentArchivesHaveDistinctKeysAndSurviveRootMove(t *testing.T) {
	filename := makeIndex(t, map[string]string{"first.inp": defaultRecord("42", "42", "1"), "second.inp": defaultRecord("42", "42", "1")})
	def := source.Definition{ID: "persistent", Path: filename, ArchiveRoot: t.TempDir()}
	first := map[string]source.Entry{}
	if err := New().Scan(context.Background(), def, func(e source.Entry) error { first[e.Key] = e; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 {
		t.Fatal("физические копии с одинаковым LIBID схлопнулись")
	}
	def.ArchiveRoot = t.TempDir()
	if err := New().Scan(context.Background(), def, func(e source.Entry) error {
		old, ok := first[e.Key]
		if !ok || old.LibraryID != "42" || e.LibraryID != "42" || old.SourceID != e.SourceID || old.Location.Archive == e.Location.Archive || !e.IndexDeleted {
			t.Fatalf("идентичность изменена при переносе корня: %+v", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestScanCancellationAndLimits(t *testing.T) {
	p := makeIndex(t, map[string]string{"books.inp": defaultRecord("1", "1", "0") + defaultRecord("2", "2", "0")})
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	err := New().Scan(ctx, source.Definition{Path: p}, func(e source.Entry) error { n++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatalf("отмена: n=%d err=%v", n, err)
	}
	err = New(Options{MaxEntries: 1}).Scan(context.Background(), source.Definition{Path: p}, func(e source.Entry) error { return nil })
	if !errors.Is(err, source.ErrLimitExceeded) {
		t.Fatalf("ожидалось ограничение: %v", err)
	}
	err = New(Options{MaxIndexBytes: 1}).Scan(context.Background(), source.Definition{Path: p}, func(e source.Entry) error { return nil })
	if !errors.Is(err, source.ErrLimitExceeded) {
		t.Fatalf("ожидалось ограничение размера: %v", err)
	}
}

func TestRejectEscapingMembers(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "C:/windows", "nested\\evil"} {
		t.Run(name, func(t *testing.T) {
			p := makeIndex(t, map[string]string{"books.inp": defaultRecord("1", name, "0")})
			called := false
			err := New().Scan(context.Background(), source.Definition{Path: p}, func(e source.Entry) error { called = true; return nil })
			if err == nil || called {
				t.Fatalf("опасное имя принято: %q", name)
			}
		})
	}
}

func TestStableFallbackKeyAndCallbackFailure(t *testing.T) {
	p := makeIndex(t, map[string]string{"books.inp": defaultRecord("", "42", "0")})
	var first source.Entry
	def := source.Definition{ID: "identity", Path: p}
	if err := New().Scan(context.Background(), def, func(e source.Entry) error { first = e; return nil }); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("остановка приёмника")
	err := New().Scan(context.Background(), def, func(e source.Entry) error {
		if e.Key != first.Key || e.SourceID != first.SourceID {
			t.Fatal("идентичность нестабильна")
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

// TestRealINPX выполняется только с явно указанным пользовательским индексом; его байты не входят в исходники.
func TestRealINPX(t *testing.T) {
	p := os.Getenv("LIBRESHELF_TEST_INPX")
	if p == "" {
		t.Skip("путь реального INPX не указан")
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	var first time.Duration
	count, deleted := 0, 0
	languages := map[string]int{}
	archives := map[string]bool{}
	err := New().Scan(context.Background(), source.Definition{ID: "real-inpx", Path: p}, func(e source.Entry) error {
		count++
		if count == 1 {
			first = time.Since(start)
		}
		if e.IndexDeleted {
			deleted++
		}
		languages[e.Metadata.Language]++
		archives[e.Location.Archive] = true
		if e.Availability != "unknown" {
			t.Fatalf("неожиданная проверка наличия: %s", e.Availability)
		}
		return nil
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	report := map[string]any{"records": count, "deleted": deleted, "archives": len(archives), "languages": languages, "elapsed_ms": elapsed.Milliseconds(), "first_entry_us": first.Microseconds(), "records_per_second": float64(count) / elapsed.Seconds(), "allocated_bytes": after.TotalAlloc - before.TotalAlloc, "heap_live_after_bytes": after.HeapAlloc, "gc_cycles": after.NumGC - before.NumGC}
	b, _ := json.Marshal(report)
	t.Log(string(b))
}
