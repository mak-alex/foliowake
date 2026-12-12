package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/source"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type textCoverage struct {
	Eligible  int `json:"eligible"`
	Indexed   int `json:"indexed"`
	NoText    int `json:"no_text"`
	Unindexed int `json:"unindexed"`
}

type textHit struct {
	BookID   string        `json:"book_id"`
	Title    string        `json:"title"`
	Excerpt  string        `json:"excerpt"`
	Position book.Position `json:"position"`
}

func corpusPDF(text bool) []byte {
	page := "0.2 g 30 30 150 150 re f"
	second := page
	if text {
		second = "BT /F1 14 Tf 40 240 Td (On page two: Riverstone.) Tj ET"
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Contents 6 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(second), second),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

func TestShelfSearchScopesTextNotesAndIndexJobs(t *testing.T) {
	ctx := t.Context()
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	const phrase = "riverstone"
	add := func(name, body string) string {
		t.Helper()
		book, err := app.ImportBook(ctx, name+".txt", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return book.ID
	}
	first := add("alpha", "A first riverstone paragraph.")
	second := add("beta", "A second riverstone paragraph.")
	if err := app.Catalog.SetMetadata(ctx, second, book.Metadata{Title: "Beta Reader"}, true); err != nil {
		t.Fatal(err)
	}
	save := func(shelf catalog.Collection) catalog.Collection {
		t.Helper()
		result, err := app.Catalog.SaveCollection(ctx, shelf)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	manual := save(catalog.Collection{Name: "One shelf"})
	if err := app.Catalog.AddToCollection(ctx, manual.ID, []string{first}); err != nil {
		t.Fatal(err)
	}
	smart := save(catalog.Collection{Name: "Smart shelf", Query: "q=Beta"})
	for _, id := range []string{first, second} {
		if _, err := app.Catalog.AddAnnotation(ctx, id, catalog.Annotation{Kind: "note", Text: phrase}); err != nil {
			t.Fatal(err)
		}
	}
	other := catalog.WithProfile(ctx, catalog.NewID())
	if _, err := app.Catalog.AddAnnotation(other, first, catalog.Annotation{Kind: "note", Text: phrase}); err != nil {
		t.Fatal(err)
	}
	private, err := app.Catalog.SaveCollection(other, catalog.Collection{Name: "Private shelf"})
	if err != nil {
		t.Fatal(err)
	}
	coverage := func(id string, want textCoverage) {
		t.Helper()
		var got textCoverage
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-index?collection_id="+id, nil), &got)
		if got != want {
			t.Fatalf("shelf coverage: got %+v, want %+v", got, want)
		}
	}
	index := func(id string) {
		t.Helper()
		var job jobs.Snapshot
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]string{"collection_id": id}), &job)
		if done := awaitJob(t, app, job); done.State != "completed" {
			t.Fatal(done)
		}
	}
	coverage(manual.ID, textCoverage{Eligible: 1, Unindexed: 1})
	blocked, release := context.WithCancel(ctx)
	defer release()
	for range app.Config().Indexing.Workers {
		if _, err := app.Jobs.Submit("test", "worker gate", "", func(context.Context, *jobs.Progress) error {
			<-blocked.Done()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	var cancelled jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]string{"collection_id": manual.ID}), &cancelled)
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/jobs/"+cancelled.ID+"/cancel", map[string]any{}), &cancelled)
	if done := awaitJob(t, app, cancelled); done.State != "cancelled" {
		t.Fatal(done)
	}
	release()
	coverage(manual.ID, textCoverage{Eligible: 1, Unindexed: 1})
	index(manual.ID)
	coverage(manual.ID, textCoverage{Eligible: 1, Indexed: 1})
	coverage(smart.ID, textCoverage{Eligible: 1, Unindexed: 1})
	index(smart.ID)
	for shelf, id := range map[string]string{manual.ID: first, smart.ID: second} {
		qs := "?collection_id=" + shelf + "&q=" + phrase
		var hits catalog.Page[textHit]
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-search"+qs, nil), &hits)
		if hits.Total != 1 || len(hits.Items) != 1 || hits.Items[0].BookID != id || hits.Items[0].Position.ContentID == "" {
			t.Fatalf("text hits for shelf %s: %+v", shelf, hits)
		}
		var notes struct{ Items []catalog.Annotation }
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/annotations?kind=note&"+strings.TrimPrefix(qs, "?"), nil), &notes)
		if len(notes.Items) != 1 || notes.Items[0].BookID != id {
			t.Fatalf("note hits for shelf %s: %+v", shelf, notes)
		}
	}
	if response := apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]string{"collection_id": private.ID}); response.Code != http.StatusNotFound {
		t.Fatalf("foreign shelf index: HTTP %d", response.Code)
	}
	for _, path := range []string{"text-index", "text-search", "annotations"} {
		if response := apiRequest(t, handler, http.MethodGet, "/api/v1/"+path+"?q="+phrase+"&collection_id="+private.ID, nil); response.Code != http.StatusNotFound {
			t.Fatalf("foreign shelf %s: HTTP %d", path, response.Code)
		}
	}
}

func TestCorpusTextSearchTracksCoverageAndFileVersion(t *testing.T) {
	for _, command := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip("для проверки требуется Poppler: " + command)
		}
	}
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	const txt = "Следующее слово: Riverstone."
	fb2 := `<FictionBook><description><title-info><book-title>Local FB2</book-title></title-info></description><body><section><p>Кириллица Riverstone.</p></section></body></FictionBook>`
	var imported struct {
		Source source.Definition `json:"source"`
		Job    jobs.Snapshot     `json:"job"`
	}
	decodeResponse(t, multipartRequest(t, handler, map[string][]byte{
		"note.txt": []byte(txt), "plain.fb2": []byte(fb2), "text.pdf": corpusPDF(true), "scan.pdf": corpusPDF(false),
		"skip.rtf": []byte(`{\rtf1 Riverstone}`),
	}), &imported)
	if done := awaitJob(t, app, imported.Job); done.State != "completed" {
		t.Fatal(done)
	}
	checkCoverage := func(want textCoverage) {
		t.Helper()
		var got textCoverage
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-index?source_id="+imported.Source.ID, nil), &got)
		if got != want {
			t.Fatalf("покрытие индекса: %+v; требуется %+v", got, want)
		}
	}
	search := func(q string, total int64) []textHit {
		t.Helper()
		var hits catalog.Page[textHit]
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-search?q="+q, nil), &hits)
		if hits.Total != total || int64(len(hits.Items)) != total {
			t.Fatalf("выдача для %q: %+v; требуется %d", q, hits, total)
		}
		return hits.Items
	}
	indexBooks := func(body map[string]any) {
		t.Helper()
		var job jobs.Snapshot
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", body), &job)
		if done := awaitJob(t, app, job); done.State != "completed" {
			t.Fatal(done)
		}
	}
	checkCoverage(textCoverage{Eligible: 4, Unindexed: 4})
	noteID := catalog.ID(imported.Source.ID, "file:note.txt")
	indexBooks(map[string]any{"book_ids": []string{noteID}})
	checkCoverage(textCoverage{Eligible: 4, Indexed: 1, Unindexed: 3})
	hit := search("riverstone", 1)[0]
	if hit.BookID != noteID || hit.Position.ContentID == "" || hit.Position.Offset != 17 || !strings.Contains(hit.Position.Quote, "Riverstone") {
		t.Fatalf("семантическая позиция в TXT: %+v", hit)
	}
	indexBooks(map[string]any{"source_id": imported.Source.ID, "limit": 10})
	checkCoverage(textCoverage{Eligible: 4, Indexed: 3, NoText: 1})
	seenPDF := false
	for _, hit := range search("riverstone", 3) {
		if hit.Title == "text" {
			seenPDF = hit.Position.Page == 2 && strings.Contains(hit.Excerpt, "Riverstone")
		}
	}
	if !seenPDF {
		t.Fatal("совпадение PDF не связано со второй физической страницей")
	}
	path := filepath.Join(imported.Source.Path, "note.txt")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(t.TempDir(), "new.txt")
	if err := os.WriteFile(replacement, []byte(strings.Replace(txt, "Riverstone", "Cloudstone", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if err := os.Chtimes(replacement, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, imported.Source)
	checkCoverage(textCoverage{Eligible: 4, Indexed: 2, NoText: 1, Unindexed: 1})
	search("riverstone", 2)
	indexBooks(map[string]any{"book_ids": []string{noteID}})
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, app.DataDir)
	handler = httpapi.New(app)
	checkCoverage(textCoverage{Eligible: 4, Indexed: 3, NoText: 1})
	revised := search("cloudstone", 1)[0]
	if revised.BookID != hit.BookID || revised.Position.ContentID == hit.Position.ContentID {
		t.Fatalf("замена изменила идентичность книги или сохранила прежнюю версию: %+v", revised)
	}
}

func TestCorpusTextSearchInvalidatesChangedINPXArchive(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(root, "catalog.inpx")
	makeINPX(t, index, 1)
	archive := filepath.Join(root, "books.zip")
	writeZIP := func(text string) {
		t.Helper()
		var data bytes.Buffer
		writer := zip.NewWriter(&data)
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: "1.txt", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeZIP("Riverstone")
	app := newApp(t, filepath.Join(root, "data"))
	def := source.Definition{Kind: "inpx", ID: "archive", Enabled: true, Path: index}
	scanSource(t, app, def)
	handler := httpapi.New(app)
	var job jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]string{"source_id": def.ID}), &job)
	if done := awaitJob(t, app, job); done.State != "completed" {
		t.Fatal(done)
	}
	check := func(query string, total int64) {
		t.Helper()
		var hits catalog.Page[textHit]
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-search?q="+query, nil), &hits)
		if hits.Total != total {
			t.Fatalf("выдача для %q: %+v; требуется %d", query, hits, total)
		}
	}
	check("riverstone", 1)
	old, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	writeZIP("Cloudstone")
	if err := os.Chtimes(archive, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, def)
	check("riverstone", 0)
}

func TestCorpusTextSearchLeavesExtractorFailureUnindexed(t *testing.T) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("для проверки требуется Poppler: pdfinfo")
	}
	root := t.TempDir()
	path := filepath.Join(root, "text.pdf")
	if err := os.WriteFile(path, corpusPDF(true), 0600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	settings, err := config.Open(filepath.Join(dataDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(c *config.Config) error {
		c.PDF.TextCommand = filepath.Join(root, "unavailable-pdftotext")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, dataDir)
	scanSource(t, app, source.Definition{ID: "pdf", Kind: "files", Enabled: true, Path: path})
	handler := httpapi.New(app)
	var job jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]string{"source_id": "pdf"}), &job)
	done := awaitJob(t, app, job)
	var coverage textCoverage
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-index", nil), &coverage)
	if done.State != "failed" || coverage != (textCoverage{Eligible: 1, Unindexed: 1}) {
		t.Fatalf("сбой извлечения текста выдан за отсутствие текста: %+v, %+v", done, coverage)
	}
}
