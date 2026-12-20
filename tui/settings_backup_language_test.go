package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gdamore/tcell/v2"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/service"
)

func TestSettingsSchemaLanguageCoverage(t *testing.T) {
	m := newModel(nil, nil, context.Background(), func() {})
	original := config.Schema()
	for _, language := range []string{"ru", "en", "kk"} {
		m.cfg.Appearance.Language = language
		groups := m.settingsSchema()
		for i, group := range groups {
			if group.Title == "" || group.ID != original[i].ID {
				t.Fatalf("invalid group %s/%s", language, group.ID)
			}
			for j, field := range group.Fields {
				old := original[i].Fields[j]
				text, ok := settingLanguages[field.Path]
				if !ok || text.label[0] == "" || text.label[1] == "" || old.Description != "" && (text.description[0] == "" || text.description[1] == "") {
					t.Fatalf("missing translation for %s", field.Path)
				}
				if field.Path != old.Path || field.Type != old.Type || field.Label == "" {
					t.Fatalf("changed schema semantics: %+v", field)
				}
				for k, value := range field.Options {
					if value != old.Options[k] {
						t.Fatalf("changed stored value: %s", field.Path)
					}
				}
			}
		}
	}
}

func TestSettingsAndBackupDialogsUseInterfaceLanguage(t *testing.T) {
	for _, labels := range []struct {
		language, groups, layout, reader, font, backup, newBackup, saved, restore, preview, books, restored string
	}{
		{"en", "Groups", "Appearance", "Reading", "Font size", "Backup and restore", "New backup file", "Backup saved", "Restore a separate profile", "Restore a separate profile?", "Books: 1", "Profile restored"},
		{"kk", "Топтар", "Сыртқы көрініс", "Оқу", "Қаріп өлшемі", "Резервтік көшірме және қалпына келтіру", "Жаңа резервтік көшірме файлы", "Резервтік көшірме сақталды", "Бөлек профильді қалпына келтіру", "Бөлек профиль қалпына келтірілсін бе?", "Кітаптар: 1", "Профиль қалпына келтірілді"},
	} {
		t.Run(labels.language, func(t *testing.T) {
			app, id := newApp(t)
			note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: "Резервирование", Text: "Выбранная запись"})
			if err != nil {
				t.Fatal(err)
			}
			cfg := app.Config()
			cfg.Appearance.Language = labels.language
			if err := app.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			screen, done, _ := runObserved(t, app, 130, 36)
			waitFrame(t, screen, "Тестовая книга")
			screen.key(tcell.KeyF8)
			waitFrame(t, screen, labels.groups)
			waitFrame(t, screen, labels.layout)
			screen.key(tcell.KeyDown)
			screen.key(tcell.KeyDown)
			waitFrame(t, screen, labels.reader)
			waitFrame(t, screen, labels.font)
			screen.key(tcell.KeyF9)
			waitFrame(t, screen, labels.backup)
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, labels.newBackup)
			path := filepath.Join(t.TempDir(), "backup.json")
			screen.typeText(path)
			screen.key(tcell.KeyCtrlS)
			waitFrame(t, screen, labels.saved)
			screen.key(tcell.KeyF9)
			waitFrame(t, screen, labels.backup)
			screen.key(tcell.KeyDown)
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, labels.restore)
			screen.typeText(path)
			screen.key(tcell.KeyTab)
			target := filepath.Join(t.TempDir(), "restored")
			screen.typeText(target)
			screen.key(tcell.KeyCtrlS)
			waitFrame(t, screen, labels.preview)
			waitFrame(t, screen, labels.books)
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("profile appeared before confirmation: %v", err)
			}
			screen.typeText("y")
			waitFrame(t, screen, labels.restored)
			profile, err := service.New(t.Context(), service.Options{DataDir: target})
			if err != nil {
				t.Fatal(err)
			}
			defer profile.Close()
			restored, err := profile.Catalog.GetAnnotation(t.Context(), note.ID)
			if err != nil || restored.Text != note.Text || restored.BookID != id {
				t.Fatalf("note changed: %+v %v", restored, err)
			}
			screen.key(tcell.KeyCtrlQ)
			if err := waitDone(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}
