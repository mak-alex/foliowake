package tui

import (
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestScannedPDFHandoffKeepsPhysicalPage(t *testing.T) {
	for _, name := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("не установлен Poppler: %s", name)
		}
	}
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir(), ConfigPath: filepath.Join(t.TempDir(), "Reader's settings.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	path, err := filepath.Abs("../tests/testdata/scanned-two-pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: path, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	finished, err := app.Jobs.Wait(t.Context(), job.ID)
	if err != nil || finished.State != "completed" {
		t.Fatalf("не удалось индексировать PDF: %+v, %v", finished, err)
	}
	page, err := app.Catalog.Search(t.Context(), catalog.Query{SourceID: def.ID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("PDF отсутствует в каталоге: %+v, %v", page, err)
	}
	s, done, _ := runObserved(t, app, 150, 38)
	waitFrame(t, s, page.Items[0].Metadata.Title)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "PDF без доступного текстового слоя")
	s.typeText(".")
	waitFrame(t, s, "Страница 2")
	s.typeText("G")
	frame := waitFrame(t, s, "?book="+page.Items[0].ID+"&page=2")
	for _, part := range []string{"Завершите TUI", "--book-id ", "--page 2", "libreshelf serve", "--config"} {
		if !strings.Contains(frame, part) {
			t.Fatalf("в подсказке перехода недостаёт %q:\n%s", part, frame)
		}
	}
	s.key(tcell.KeyEsc)
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
