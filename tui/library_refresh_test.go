package tui

import (
	"context"
	"libreshelf/catalog"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestLibraryShowsMatchesBeforeLoadingFacets(t *testing.T) {
	app, bookID := newApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := newModel(app, nil, ctx, cancel)
	m.cfg = app.Config()
	m.query.Q = "Тестовая книга"
	m.searchNotice = true
	m.refreshLibrary()
	search := <-m.tasks
	value, err := search.run(search.ctx)
	if err != nil {
		t.Fatal(err)
	}
	delete(m.pending, search.name)
	search.done(m, value, nil)
	if m.page.Total != 1 || len(m.page.Items) != 1 || m.page.Items[0].ID != bookID || m.status != "Найдено: 1" {
		t.Fatalf("страница поиска ещё не показана: %+v, %s", m.page, m.status)
	}
	if m.facets.Total != 0 || !m.pending["facets"] {
		t.Fatalf("фасеты рассчитались до показа выдачи: %+v", m.facets)
	}
	facets := <-m.tasks
	value, err = facets.run(facets.ctx)
	if err != nil {
		t.Fatal(err)
	}
	facets.done(m, value, nil)
	if m.facets.Total != 1 || len(m.facets.Languages) != 1 || m.facets.Languages[0].Value != "ru" {
		t.Fatalf("фасеты не обновились после выдачи: %+v", m.facets)
	}
}

func TestOpenSelectedBookWhileCatalogRefreshes(t *testing.T) {
	app, bookID := newApp(t)
	page, err := app.Catalog.Search(t.Context(), catalog.Query{})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != bookID {
		t.Fatalf("исходная страница каталога: %+v, %v", page, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := newModel(app, nil, ctx, cancel)
	m.page = page
	m.loadLibrary(true)
	m.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if !m.pending["open"] {
		t.Fatalf("фоновое обновление мешает открыть выбранную книгу: %s", m.status)
	}
	<-m.tasks
	open := <-m.tasks
	openedBook, err := open.run(open.ctx)
	if err != nil || openedBook.(opened).session.BookID != bookID {
		t.Fatalf("открылась другая книга: %+v, %v", openedBook, err)
	}
	delete(m.pending, "open")
	m.query.Q = "другой запрос"
	m.refreshLibrary()
	m.loadLibrary(true)
	m.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if m.pending["open"] {
		t.Fatal("до завершения нового запроса открылась книга из прежнего результата")
	}
}

func TestBackgroundScanPreservesFocusedBook(t *testing.T) {
	app, _ := newApp(t)
	s, done, _ := runObserved(t, app, 150, 30)
	waitFrame(t, s, "Тестовая книга")
	const title = "Атлас фонового скана"
	path := filepath.Join(t.TempDir(), title+".txt")
	if err := os.WriteFile(path, []byte("Вторая книга, добавленная фоновым сканированием."), 0600); err != nil {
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
	updated, err := app.Jobs.Wait(t.Context(), job.ID)
	if err != nil || updated.State != "completed" {
		t.Fatalf("фоновой скан: %+v, %v", updated, err)
	}
	frame := waitFrame(t, s, title)
	if strings.Index(frame, title) >= strings.Index(frame, "Тестовая книга") {
		t.Fatal("новая книга должна появиться перед выбранной в сортировке по названию")
	}
	for _, line := range strings.Split(frame, "\n") {
		if strings.Contains(line, title) && strings.Contains(line, "▌") {
			t.Fatalf("фоновое обновление переместило выбор: %s", line)
		}
	}
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Читаемая строка 0.")
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
