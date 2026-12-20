package config_test

import (
	"encoding/json"
	"errors"
	"libreshelf/book"
	"libreshelf/config"
	"libreshelf/source"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestValidationDiagnosticsKeepRussianDefaultAndTranslateConstraints(t *testing.T) {
	c := config.Default()
	c.Version = 99
	c.Appearance.Theme = "invalid"
	c.Reader.FontSize = 100
	c.Reader.Pronunciations = []book.Pronunciation{{Word: "invalid", Spoken: "different"}}
	nested := book.ValidatePronunciations(c.Reader.Pronunciations)
	if nested == nil {
		t.Fatal("invalid pronunciation was accepted")
	}
	err := c.Validate()
	var diagnostic *config.ValidationError
	if !errors.As(err, &diagnostic) {
		t.Fatalf("missing validation diagnostic: %v", err)
	}
	expected := map[string]string{
		"ru": nested.Error() + "; неподдерживаемая версия конфигурации; неподдерживаемая тема интерфейса; размер шрифта: 12–48",
		"en": nested.Error() + "; Unsupported configuration version; Unsupported interface theme; Font size: 12–48",
		"kk": nested.Error() + "; Конфигурация нұсқасына қолдау көрсетілмейді; Интерфейс тақырыбына қолдау көрсетілмейді; Қаріп өлшемі: 12–48",
	}
	for language, want := range expected {
		if got := diagnostic.Text(language); got != want {
			t.Fatalf("%s: %q, want %q", language, got, want)
		}
	}
	if err.Error() != expected["ru"] || diagnostic.Text("system") != expected["ru"] {
		t.Fatal("legacy Russian error changed")
	}
}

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

func TestBuiltInGenreTranslationsAreComplete(t *testing.T) {
	original := config.GenreLabels()
	translations := config.GenreLabelTranslations()
	library := config.Default().Library
	for _, language := range []string{"en", "kk"} {
		labels := translations[language]
		if len(labels) != len(original) {
			t.Fatalf("%s: %d labels for %d codes", language, len(labels), len(original))
		}
		for code := range original {
			if label := labels[code]; strings.TrimSpace(label) == "" || library.GenreLabelIn(code, language) != label {
				t.Fatalf("%s translation missing for %q: %q", language, code, label)
			}
		}
	}
	library.GenreMapping = map[string]string{"sf_fantasy": "Қазақша жеке жанр"}
	for _, language := range []string{"ru", "en", "kk", "system"} {
		for code, want := range map[string]string{"sf_fantasy": "Қазақша жеке жанр", "new_genre_code": "New genre code", "自作ジャンル": "自作ジャンル"} {
			if got := library.GenreLabelIn(code, language); got != want {
				t.Fatalf("%s %q: %q, want %q", language, code, got, want)
			}
		}
	}
	if got := library.GenreLabelIn(" SF_ACTION ", "kk"); got != "Жауынгерлік фантастика" {
		t.Fatal(got)
	}
	if got := library.GenreLabel("sf_action"); got != "Боевая фантастика" {
		t.Fatal(got)
	}
	translations["en"]["sf_action"] = "mutated"
	if config.GenreLabelTranslations()["en"]["sf_action"] != "Action science fiction" {
		t.Fatal("shared mutable translations")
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

func TestINPXFoldersConfiguration(t *testing.T) {
	folders := []string{"Комиксы и книги", "Комиксы и книги/Выпуски"}
	for _, invalid := range [][]string{
		{""}, {"."}, {"/external"}, {"C:/external"}, {"series/../outside"}, {"series/./issues"},
		{"series//issues"}, {"series/"}, {"series\\issues"}, {"series\nissues"}, {"series:issues"},
		{"series", "series"}, {strings.Repeat("a", 256)}, make([]string, 17),
	} {
		if err := source.ValidateINPXFolders(invalid); !errors.Is(err, source.ErrINPXFolders) {
			t.Errorf("список %q: ожидалась ошибка проверки, получено %v", invalid, err)
		}
	}
	saved := config.Default()
	def := source.Definition{ID: "books", Kind: "files", Path: t.TempDir(), INPXFolders: folders}
	saved.Sources = []source.Definition{def}
	if err := saved.Validate(); err != nil {
		t.Fatal(err)
	}
	edit := config.Default()
	edit.Sources = []source.Definition{{ID: def.ID, Kind: def.Kind, Path: def.Path}}
	edit.PreserveSourceOptions(saved)
	if got := edit.Sources[0].INPXFolders; !slices.Equal(got, folders) {
		t.Fatalf("обычное сохранение настроек потеряло подпапки: %q", got)
	}
	edit.Sources[0].INPXFolders[0] = "Другая папка"
	if !slices.Equal(saved.Sources[0].INPXFolders, []string{"Комиксы и книги", "Комиксы и книги/Выпуски"}) {
		t.Fatal("редактирование изменило сохранённый список")
	}
	edit.Sources[0].Path = t.TempDir()
	edit.PreserveSourceOptions(saved)
	if got := edit.Sources[0].INPXFolders; len(got) != 0 {
		t.Fatalf("подпапки прежнего корня перенесены в новый: %q", got)
	}
	saved.Sources[0].Kind = "opds"
	if err := saved.Validate(); err == nil {
		t.Fatal("список подпапок принят для OPDS")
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

func TestExistingInterfaceLanguageSurvivesConfigurationLoad(t *testing.T) {
	for original, expected := range map[string]string{"": "system", "en": "en", "ru": "ru", "kk": "kk"} {
		t.Run(expected, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			data := `{"version":1}`
			if original != "" {
				data = `{"version":1,"appearance":{"language":"` + original + `"}}`
			}
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			store, err := config.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := store.Snapshot().Appearance.Language; got != expected {
				t.Fatalf("language %q, want %q", got, expected)
			}
		})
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
			if got := reopened.Snapshot().Reader; !reflect.DeepEqual(got, reader) {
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
