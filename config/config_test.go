package config_test

import (
	"encoding/json"
	"errors"
	"fmt"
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
		"en": "Enter a single Russian word and the same word with stress or the letter ё; Unsupported configuration version; Unsupported interface theme; Font size: 12–48",
		"kk": "Бір орыс сөзін және сол сөздің екпін қойылған немесе ё әрпі бар нұсқасын көрсетіңіз; Конфигурация нұсқасына қолдау көрсетілмейді; Интерфейс тақырыбына қолдау көрсетілмейді; Қаріп өлшемі: 12–48",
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

func TestNestedValidationDiagnosticsRetainIdentityAndTranslate(t *testing.T) {
	cases := []struct {
		err, sentinel error
		raw, en, kk   string
	}{
		{book.ValidatePronunciations(make([]book.Pronunciation, 257)), book.ErrPronunciationLimit, "в словаре ударений допускается до 256 записей", "The pronunciation dictionary allows up to 256 entries", "Айтылым сөздігінде 256 жазбаға дейін болуы мүмкін"},
		{book.ValidatePronunciations([]book.Pronunciation{{Word: "invalid"}}), book.ErrPronunciationRule, "укажите одно русское слово и тот же вариант с ударением или буквой ё", "Enter a single Russian word and the same word with stress or the letter ё", "Бір орыс сөзін және сол сөздің екпін қойылған немесе ё әрпі бар нұсқасын көрсетіңіз"},
		{book.ValidateComicSeriesAliases(make([]book.ComicSeriesAlias, 65)), book.ErrComicSeriesAliasLimit, "для источника допускается до 64 вариантов названий серий", "A source can have up to 64 series name variants", "Дереккөзде серия атауының 64 нұсқасына дейін болуы мүмкін"},
		{book.ValidateComicSeriesAliases([]book.ComicSeriesAlias{{Series: "B"}}), book.ErrComicSeriesAliasName, "укажите вариант и название серии, до 128 символов каждое", "Enter the variant and series name, up to 128 characters each", "Нұсқа мен серия атауын көрсетіңіз, әрқайсысы 128 таңбадан аспауы тиіс"},
		{book.ValidateComicSeriesAliases([]book.ComicSeriesAlias{{Variant: "A", Series: "B"}, {Variant: "A", Series: "C"}}), book.ErrComicSeriesAliasAmbiguous, "вариант названия или написание основной серии повторяется неоднозначно", "The name variant or primary series spelling is duplicated ambiguously", "Атау нұсқасы немесе негізгі серияның жазылуы екіұшты қайталанған"},
		{book.ValidateComicSeriesAliases([]book.ComicSeriesAlias{{Variant: "A", Series: "B"}, {Variant: "B", Series: "C"}}), book.ErrComicSeriesAliasTarget, "основное название не может одновременно быть вариантом", "The primary series name cannot also be a variant", "Негізгі серия атауы бір уақытта нұсқа бола алмайды"},
		{source.ValidateINPXFolders(make([]string, 17)), source.ErrINPXFolders, "недопустимый список подпапок INPX: укажите не более 16 подпапок", "Invalid INPX subfolders: enter no more than 16 subfolders", "INPX ішкі бумалары жарамсыз: 16-дан артық ішкі буманы көрсетпеңіз"},
		{source.ValidateINPXFolders([]string{"../outside"}), source.ErrINPXFolders, "недопустимый список подпапок INPX: пути должны быть относительными и разделяться знаком /", "Invalid INPX subfolders: paths must be relative and use / as the separator", "INPX ішкі бумалары жарамсыз: жолдар салыстырмалы болып, / таңбасымен бөлінуі тиіс"},
		{source.ValidateINPXFolders([]string{strings.Repeat("a", 256)}), source.ErrINPXFolders, "недопустимый список подпапок INPX: имя подпапки длиннее 255 байт", "Invalid INPX subfolders: a subfolder name exceeds 255 bytes", "INPX ішкі бумалары жарамсыз: ішкі бума атауы 255 байттан асады"},
		{source.ValidateINPXFolders([]string{"A", "A"}), source.ErrINPXFolders, "недопустимый список подпапок INPX: подпапки должны различаться", "Invalid INPX subfolders: subfolders must be unique", "INPX ішкі бумалары жарамсыз: ішкі бумалар бірегей болуы тиіс"},
	}
	for _, c := range cases {
		if !errors.Is(c.err, c.sentinel) || c.err.Error() != c.raw {
			t.Fatalf("changed identity or raw error: %v, want %q", c.err, c.raw)
		}
		en, kk, ok := config.ValidationTranslations(c.err)
		if !ok || en != c.en || kk != c.kk {
			t.Fatalf("translation missing for %q", c.raw)
		}
		wrapped := fmt.Errorf("outer source detail: %w", c.err)
		if _, _, ok := config.ValidationTranslations(wrapped); ok {
			t.Fatal("unknown wrapper context could be lost")
		}
	}
	c := config.Default()
	c.Sources = []source.Definition{{ID: "files", Kind: "files", Path: "local", INPXFolders: []string{"A", "A"}, ComicSeriesAliases: []book.ComicSeriesAlias{{Series: "B"}}}}
	err := c.Validate()
	en, kk, ok := config.ValidationTranslations(err)
	if !ok || !strings.Contains(err.Error(), cases[9].raw) || !strings.Contains(err.Error(), cases[3].raw) || !strings.Contains(en, cases[9].en) || !strings.Contains(en, cases[3].en) || !strings.Contains(kk, cases[9].kk) || !strings.Contains(kk, cases[3].kk) {
		t.Fatalf("nested config diagnostics missing: %v / %s / %s", err, en, kk)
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
