package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/mobilehost"
	"libreshelf/service"
	"libreshelf/source"
)

func TestLauncherSearchUsesCatalogFiltersAndShowsRealCover(t *testing.T) {
	ctx := t.Context()
	temp := t.TempDir()
	app, err := service.New(ctx, service.Options{DataDir: filepath.Join(temp, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	settings := app.Config()
	settings.Library.ShowMissing = false
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(temp, "book.txt")
	if err := os.WriteFile(path, []byte("Текст проверочной книги."), 0600); err != nil {
		t.Fatal(err)
	}
	entries := []source.Entry{
		{SourceID: "local", Key: "visible", Format: "txt", Availability: "present", Location: source.Locator{Path: path}, Metadata: book.Metadata{Title: "Тихий берег", Authors: []string{"Ирина Северная"}, Language: "ru"}},
		{SourceID: "local", Key: "deleted", Format: "txt", Availability: "present", IndexDeleted: true, Location: source.Locator{Path: path}, Metadata: book.Metadata{Title: "Удалённый том", Authors: []string{"Ирина Северная"}, Language: "ru"}},
		{SourceID: "local", Key: "missing", Format: "txt", Availability: "missing", Location: source.Locator{Path: filepath.Join(temp, "absent.txt")}, Metadata: book.Metadata{Title: "Отсутствующий том", Authors: []string{"Ирина Северная"}, Language: "ru"}},
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID("local", "visible")
	covers := filepath.Join(temp, "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 24, 36))
	img.Set(2, 2, color.RGBA{R: 75, G: 120, B: 160, A: 255})
	file, err := os.Create(covers)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.SetCover(ctx, id, covers, "image/png"); err != nil {
		t.Fatal(err)
	}
	records, err := searchLauncherBooks(ctx, app, "  Северная ")
	if err != nil || len(records) != 1 || records[0].ID != id {
		t.Fatalf("ожидалась одна доступная книга автора, получено %v, %v", len(records), err)
	}
	if records[0].Metadata.Title != "Тихий берег" {
		t.Fatalf("название книги не совпало: %q", records[0].Metadata.Title)
	}
	cover := loadLauncherCover(ctx, app, id)
	if cover == nil {
		t.Fatal("ожидалась встроенная обложка из каталога")
	}
	if w, h := ui.ImageSize(cover); w != 24 || h != 36 {
		t.Fatalf("неверные размеры обложки: %g × %g", w, h)
	}
	launcher := &desktopLauncher{
		results: records, covers: map[string]*ui.Bitmap{id: cover}, query: "Северная",
		bookURL: func(selected string) (string, error) {
			if selected != id {
				t.Fatalf("выбран неверный идентификатор: %s", selected)
			}
			return "http://192.168.1.5:19560/?book=" + selected, nil
		},
	}
	panel := ui.NewTester(launcher.view, 640, 408)
	panel.Frame()
	for _, label := range []string{"Тихий берег", "Ирина Северная", "На телефон · QR", "Открыть"} {
		if !panel.HasText(label) {
			t.Fatalf("в панели поиска отсутствует %q", label)
		}
	}
	if err := panel.Click("На телефон · QR"); err != nil {
		t.Fatal(err)
	}
	panel.Frame()
	if launcher.qr == nil || !panel.HasText("К результатам поиска") {
		t.Fatal("панель не показала QR-код выбранной книги")
	}
	if w, h := ui.ImageSize(launcher.qr); w != 256 || h != 256 {
		t.Fatalf("неверные размеры QR-кода: %g × %g", w, h)
	}
}

func TestLauncherLanguage(t *testing.T) {
	for _, test := range []struct {
		preference, want string
		preferred        []string
	}{
		{"en", "en", []string{"kk-KZ"}},
		{"ru", "ru", []string{"en-US"}},
		{"kk", "kk", []string{"ru-RU"}},
		{"system", "kk", []string{"ja-JP", "kk-Cyrl-KZ", "en-GB"}},
		{"system", "en", []string{"ja-JP", "en-GB"}},
		{"system", "ru", []string{"ja-JP"}},
	} {
		if language := launcherLanguage(test.preference, test.preferred); language != test.want {
			t.Fatalf("language for %q and %v = %q, want %q", test.preference, test.preferred, language, test.want)
		}
	}
}

func TestKazakhLauncherMenuAndQR(t *testing.T) {
	launcher := &desktopLauncher{language: "kk"}
	menu := launcher.menu().Items()
	for index, label := range map[int]string{0: "Кітапхананы ашу", 1: "Жылдам іздеу", 3: "Foliowake қолданбасынан шығу"} {
		if menu[index].Label != label {
			t.Fatalf("menu label = %q, want %q", menu[index].Label, label)
		}
	}
	panel := ui.NewTester(launcher.view, 640, 408)
	panel.Frame()
	if !panel.HasText("Кітап атауын, авторын немесе сериясын енгізіңіз.") || !panel.HasText("Ашу") {
		t.Fatal("Kazakh search controls missing")
	}

	const title = "Таңғы жарық"
	id := strings.Repeat("a", 32)
	launcher.results = []catalog.Record{{ID: id, Metadata: book.Metadata{Title: title, Authors: []string{"Айдана Ермек"}}}}
	launcher.bookURL = func(string) (string, error) {
		return "", fmt.Errorf("book link: %w", mobilehost.ErrServerNotRunning)
	}
	panel.Frame()
	if !panel.HasText(title) || !panel.HasText("Айдана Ермек") {
		t.Fatal("original book metadata missing")
	}
	if err := panel.Click("Телефонға · QR"); err != nil {
		t.Fatal(err)
	}
	panel.Frame()
	if !panel.HasText("Алдымен Баптаулар бөлімінде мобильді серверді іске қосыңыз.") {
		t.Fatal("Kazakh QR connection message missing")
	}
	launcher.bookURL = func(string) (string, error) { return "http://127.0.0.1:7410/?book=" + id, nil }
	if err := panel.Click("Телефонға · QR"); err != nil {
		t.Fatal(err)
	}
	panel.Frame()
	if launcher.qr == nil || !panel.HasText("Іздеу нәтижелеріне оралу") || !panel.HasText(title) {
		t.Fatal("Kazakh QR view or original title missing")
	}
}
