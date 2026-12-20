package tui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gdamore/tcell/v2"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

type updateLabels struct {
	entry, retry, release, bytes, confirm, confirmButton string
}

func TestSimulationReleaseCheckRetryAndConfirmedHandoff(t *testing.T) {
	for _, test := range []struct {
		language string
		labels   updateLabels
	}{
		{"ru", updateLabels{
			"Проверить обновления Foliowake", "Повторить проверку", "Обновление Foliowake", "12 345 байт",
			"Завершить работу и обновить Foliowake?", "Подтвердить",
		}},
		{"en", updateLabels{
			"Check for Foliowake updates", "Retry check", "Foliowake update", "12,345 bytes",
			"Quit and update Foliowake?", "Confirm",
		}},
		{"kk", updateLabels{
			"Foliowake жаңартуларын тексеру", "Қайта тексеру", "Foliowake жаңартуы", "12 345 байт",
			"Foliowake қолданбасын жауып, жаңарту керек пе?", "Растау",
		}},
	} {
		t.Run(test.language, func(t *testing.T) {
			testReleaseScreen(t, test.language, test.labels)
		})
	}
}

func testReleaseScreen(t *testing.T, language string, labels updateLabels) {
	app, id := newApp(t)
	settings := app.Config()
	settings.Appearance.Language = language
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	release := releaseupdate.Result{
		Version: "88.0.0", URL: "https://github.com/mak-alex/foliowake/releases/tag/v88.0.0", Newer: true,
		Notes:   "Проверочное описание изменений на русском.",
		Package: &releaseupdate.Package{Name: "foliowake-synthetic.zip", Size: 12345, SHA256: "synthetic-digest"},
	}
	var attempts atomic.Int32
	updates := &updateFlow{
		check: func(_ context.Context, current string) (releaseupdate.Result, error) {
			if current != service.Version {
				t.Errorf("текущая версия: %q", current)
			}
			if attempts.Add(1) == 1 {
				return releaseupdate.Result{}, errors.New("сеть недоступна")
			}
			return release, nil
		},
		portableTarget: func() (string, error) { return "synthetic-portable", nil },
		translate: func(preference, ru, en, kk string) string {
			return map[string]string{"ru": ru, "en": en, "kk": kk}[preference]
		},
	}
	screen := newObserved(120, 34)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runScreen(ctx, app, screen, false, updates) }()
	waitFrame(t, screen, "Тестовая книга")
	if attempts.Load() != 0 {
		t.Fatal("запуск TUI обращался к GitHub")
	}
	screen.key(tcell.KeyEnter)
	waitFrame(t, screen, "Читаемая строка 0")
	for range 3 {
		screen.key(tcell.KeyDown)
	}
	check := func() {
		t.Helper()
		screen.key(tcell.KeyCtrlK)
		waitFrame(t, screen, labels.entry)
		for range viewNames {
			screen.key(tcell.KeyDown)
		}
		screen.key(tcell.KeyEnter)
	}
	check()
	failed := waitFrame(t, screen, labels.retry)
	if !strings.Contains(failed, "сеть недоступна") {
		t.Fatalf("нет причины сбоя:\n%s", failed)
	}
	screen.key(tcell.KeyEnter)
	waitFrame(t, screen, labels.release+" "+service.Version+" → "+release.Version)
	screen.key(tcell.KeyEnter)
	notes := waitFrame(t, screen, release.Notes)
	for _, fragment := range []string{release.Package.Name, labels.bytes, release.URL} {
		if !strings.Contains(notes, fragment) {
			t.Fatalf("в описании отсутствует %q:\n%s", fragment, notes)
		}
	}
	screen.key(tcell.KeyEsc)
	screen.key(tcell.KeyEnd)
	screen.key(tcell.KeyEnter)
	waitFrame(t, screen, "Читаемая строка")
	check()
	waitFrame(t, screen, labels.release+" "+service.Version+" → "+release.Version)
	screen.key(tcell.KeyDown)
	screen.key(tcell.KeyEnter)
	if frame := waitFrame(t, screen, labels.confirm); !strings.Contains(frame, labels.confirmButton) {
		t.Fatalf("missing confirmation control %q:\n%s", labels.confirmButton, frame)
	}
	screen.key(tcell.KeyEnter)
	waitFrame(t, screen, labels.release+" "+service.Version+" → "+release.Version)
	screen.key(tcell.KeyEnter)
	waitFrame(t, screen, labels.confirm)
	screen.typeText("y")
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	if selected := updates.selected; selected == nil || selected.Release != release || selected.Directory != "synthetic-portable" || attempts.Load() != 3 {
		t.Fatalf("выбранный выпуск изменился: %+v, проверок %d", selected, attempts.Load())
	}
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil || record.State.Position.ContentID == "" || record.State.Position.Block == 0 {
		t.Fatalf("позиция чтения не сохранилась: %+v, %v", record.State.Position, err)
	}
}

func TestReleaseDialogsForCurrentAndManagedInstallations(t *testing.T) {
	m := &model{}
	current := m.updateDialog(updateOffer{UpdateSelection: UpdateSelection{Release: releaseupdate.Result{Version: service.Version}}})
	if current.title != "Обновлений нет" {
		t.Fatalf("при актуальной версии: %q", current.title)
	}
	for _, pkg := range []*releaseupdate.Package{nil, {Name: "sample.zip", Size: 64}} {
		managed := m.updateDialog(updateOffer{UpdateSelection: UpdateSelection{Release: releaseupdate.Result{Version: "88.0.0", Newer: true, Package: pkg}}})
		if len(managed.choices) != 3 || managed.choices[1].label != "Способ обновления" ||
			!strings.Contains(managed.choices[1].detail, "Центр пакетов DSM") {
			t.Fatalf("нет указания на штатное обновление: %+v", managed.choices)
		}
	}
}
