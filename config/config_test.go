package config_test

import (
	"encoding/json"
	"libreshelf/config"
	"libreshelf/source"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestGenreLabelsRespectCustomNamesAndLegacySettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"library":{"genre_mapping":{"sf_action":"Приключения в космосе","sci_history":" "}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	library := settings.Snapshot().Library
	for code, want := range map[string]string{
		"sf_action":            "Приключения в космосе",
		"love_contemporary":    "Современные любовные романы",
		"sci_history":          "История",
		"nonf_publicism":       "Публицистика",
		" network_literature ": "Сетевая литература и самиздат",
		"new_genre_code":       "New genre code",
		"Детективы и нуар":     "Детективы и нуар",
	} {
		if got := library.GenreLabel(code); got != want {
			t.Errorf("подпись жанра %q = %q; ожидалось %q", code, got, want)
		}
	}
	if got := config.GenreLabels()["sf_action"]; got != "Боевая фантастика" {
		t.Errorf("встроенная подпись должна быть независима от настроек: %q", got)
	}
}

// Снимок настроек должен исключать случайное изменение общих карт и массивов.
func TestAtomicSettingsAndConcurrentUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := store.Snapshot()
	snapshot.Library.GenreMapping["sf_fantasy"] = "Изменено только в копии"
	if store.Snapshot().Library.GenreMapping["sf_fantasy"] == snapshot.Library.GenreMapping["sf_fantasy"] {
		t.Fatal("снимок разделяет карту")
	}
	invalid := store.Snapshot()
	invalid.Indexing.Workers = 0
	if err = store.Replace(invalid); err == nil {
		t.Fatal("неверная настройка принята")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.Update(func(c *config.Config) error { c.Library.PageSize++; return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	restored, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored.Snapshot().Library.PageSize; got != 80 {
		t.Fatalf("потеря параллельной правки: %d", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c config.Config
	if err = json.Unmarshal(data, &c); err != nil {
		t.Fatal("атомарное сохранение нарушило JSON:", err)
	}
}

// Пользовательский идентификатор не должен становиться путём к файлу контрольной точки.
func TestSourceIDsAndRemoteTokenValidation(t *testing.T) {
	c := config.Default()
	c.Sources = []source.Definition{{ID: "../outside", Kind: "files"}}
	if c.Validate() == nil {
		t.Fatal("небезопасный идентификатор принят")
	}
	c = config.Default()
	c.Server.AllowRemote = true
	if c.Validate() == nil {
		t.Fatal("удалённый доступ разрешён без токена")
	}
	c.Server.Token = "a-long-local-test-token-with-entropy"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Файловые настройки не должны молча принимать опечатки и неизвестные режимы интерфейса.
func TestStrictConfigurationInput(t *testing.T) {
	for _, data := range []string{`{"reader":{"font_szie":20}}`, `{"appearance":{"theme":"unknown"}}`, `{"reader":{"text_encoding":"arbitrary"}}`, `{"reader":{"alignment":"unknown"}}`, `{"version":1}{"version":1}`} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Open(path); err == nil {
			t.Fatalf("ошибочный профиль принят: %s", data)
		}
	}
}

func TestReaderPreferencesAcceptLegacyFilesAndPersistNewValues(t *testing.T) {
	for _, test := range []struct{ name, reader, theme string }{
		{"без темы", `{"width":640,"line_height":1.45}`, "system"},
		{"тёмная", `{"width":640,"line_height":1.45,"theme":"dark"}`, "dark"},
		{"светлая", `{"width":640,"line_height":1.45,"theme":"paper"}`, "paper"},
		{"сепия", `{"width":640,"line_height":1.45,"theme":"sepia"}`, "sepia"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(`{"version":1,"reader":`+test.reader+`}`), 0600); err != nil {
				t.Fatal(err)
			}
			store, err := config.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			reader := store.Snapshot().Reader
			if reader.Theme != test.theme || reader.Width != 640 || reader.LineHeight != 1.45 ||
				reader.Alignment != "left" || reader.FullWidth {
				t.Fatalf("параметры прежнего профиля: %+v", reader)
			}
			reader.Theme, reader.FullWidth = "system", true
			reader.WordSpacing, reader.WordStretch, reader.FontWeight = -7.5, 12, 1.5
			reader.FontRendering, reader.Kerning, reader.HighContrast = "optimizeLegibility", "none", true
			for _, alignment := range []string{"left", "center", "right", "justify"} {
				reader.Alignment = alignment
				if err := store.Update(func(c *config.Config) error { c.Reader = reader; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			reopened, err := config.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Snapshot().Reader; got != reader {
				t.Fatalf("сохранённые настройки чтения: %+v", got)
			}
		})
	}
}

func TestReaderTypographicLimits(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*config.Reader)
	}{
		{"пробел", func(reader *config.Reader) { reader.WordSpacing = -20.1 }},
		{"растяжка", func(reader *config.Reader) { reader.WordStretch = 25.1 }},
		{"насыщенность", func(reader *config.Reader) { reader.FontWeight = 2 }},
		{"отрисовка", func(reader *config.Reader) { reader.FontRendering = "invalid" }},
		{"кернинг", func(reader *config.Reader) { reader.Kerning = "invalid" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings := config.Default()
			test.edit(&settings.Reader)
			if err := settings.Validate(); err == nil {
				t.Fatal("ожидается отказ при недопустимом параметре")
			}
		})
	}
}
