// Package config обеспечивает единую проверяемую конфигурацию для всех интерфейсов.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/source"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Appearance определяет представление библиотеки независимо от конкретного клиента.
type Appearance struct {
	Theme        string  `json:"theme"`
	Accent       string  `json:"accent"`
	Density      string  `json:"density"`
	UIScale      float64 `json:"ui_scale"`
	Language     string  `json:"language"`
	ReduceMotion bool    `json:"reduce_motion"`
}

// Library задаёт начальные фильтры и пользовательское представление жанров.
type Library struct {
	Languages       []string             `json:"languages"`
	StartScreen     string               `json:"start_screen,omitempty"`
	HomeSections    []string             `json:"home_sections"`
	HiddenDiscovery []string             `json:"hidden_discovery"`
	PinnedShelves   []string             `json:"pinned_shelves"`
	HideStats       bool                 `json:"hide_stats"`
	ShowDeleted     bool                 `json:"show_deleted"`
	ShowMissing     bool                 `json:"show_missing"`
	View            string               `json:"view"`
	PageSize        int                  `json:"page_size"`
	GenreMapping    map[string]string    `json:"genre_mapping"`
	TableColumns    []TableColumn        `json:"table_columns,omitempty"`
	Views           map[string]SavedView `json:"views,omitempty"`
}

// TableColumn определяет порядок и ширину одного видимого столбца каталога.
type TableColumn struct {
	Key   string `json:"key"`
	Width int    `json:"width"`
}

// SavedView хранит оформление и сортировку каталога отдельно от условий поиска.
type SavedView struct {
	Layout  string        `json:"layout"`
	Sort    string        `json:"sort"`
	Density string        `json:"density"`
	Columns []TableColumn `json:"columns,omitempty"`
}

// Reader хранит независимые от документа предпочтения чтения.
type Reader struct {
	FontFamily       string  `json:"font_family"`
	FontSize         int     `json:"font_size"`
	LineHeight       float64 `json:"line_height"`
	WordSpacing      float64 `json:"word_spacing"`
	WordStretch      float64 `json:"word_stretch"`
	FontWeight       float64 `json:"font_weight"`
	FontRendering    string  `json:"font_rendering,omitempty"`
	Kerning          string  `json:"kerning,omitempty"`
	HighContrast     bool    `json:"high_contrast"`
	Alignment        string  `json:"alignment"`
	Width            int     `json:"width"`
	FullWidth        bool    `json:"full_width"`
	Theme            string  `json:"theme"`
	Flow             string  `json:"flow"`
	ComicMode        string  `json:"comic_mode,omitempty"`
	PDFDPI           int     `json:"pdf_dpi"`
	RememberPosition bool    `json:"remember_position"`
	TextEncoding     string  `json:"text_encoding"`

	Pronunciations []book.Pronunciation `json:"pronunciations,omitempty"`
}

// Indexing ограничивает конкуренцию фоновых задач и размер транзакции.
type Indexing struct {
	Workers              int  `json:"workers"`
	BatchSize            int  `json:"batch_size"`
	EnrichOnImport       bool `json:"enrich_on_import"`
	ExtractVisibleCovers bool `json:"extract_visible_covers"`
	WatchIntervalSeconds int  `json:"watch_interval_seconds"`
}

// Storage задаёт верхние границы дискового кэша и одного открытого документа.
type Storage struct {
	CacheMB            int `json:"cache_mb"`
	CoverCacheMB       int `json:"cover_cache_mb"`
	MaxBookMB          int `json:"max_book_mb"`
	MaxResourceMB      int `json:"max_resource_mb"`
	MaxOpenDocuments   int `json:"max_open_documents"`
	MaxTotalResourceMB int `json:"max_total_resource_mb"`
	MaxArchiveEntries  int `json:"max_archive_entries"`
	MaxChapters        int `json:"max_chapters"`
	MaxPDFPages        int `json:"max_pdf_pages"`
	MaxOpenArchives    int `json:"max_open_archives"`
}

// PDF содержит команды сменного движка фиксированной вёрстки.
type PDF struct {
	TextCommand    string `json:"text_command"`
	InfoCommand    string `json:"info_command"`
	RenderCommand  string `json:"render_command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// Network ограничивает обращения к внешним каталогам и размер загрузки.
type Network struct {
	TimeoutSeconds      int    `json:"timeout_seconds"`
	MaxDownloadMB       int    `json:"max_download_mb"`
	AllowRemoteMetadata bool   `json:"allow_remote_metadata"`
	MetadataEndpoint    string `json:"metadata_endpoint"`
	CoverEndpoint       string `json:"cover_endpoint"`
	MetadataIntervalMS  int    `json:"metadata_interval_ms"`
}

// Server определяет адрес HTTP-представления; удалённый доступ требует явного разрешения.
type Server struct {
	Address     string `json:"address"`
	AllowRemote bool   `json:"allow_remote"`
	Token       string `json:"token,omitempty"`
}

// Config является единственной моделью файловых и интерактивных настроек.
type Config struct {
	Version             int                 `json:"version"`
	Appearance          Appearance          `json:"appearance"`
	Library             Library             `json:"library"`
	Reader              Reader              `json:"reader"`
	Indexing            Indexing            `json:"indexing"`
	Storage             Storage             `json:"storage"`
	PDF                 PDF                 `json:"pdf"`
	Network             Network             `json:"network"`
	Server              Server              `json:"server"`
	Sources             []source.Definition `json:"sources"`
	DefaultOPDSDisabled bool                `json:"default_opds_disabled,omitempty"`
	LANReaderSources    []string            `json:"lan_reader_sources,omitzero"`
}

// Default возвращает полный автономный профиль без обязательной сети.
func Default() Config {
	return Config{
		Version:    1,
		Appearance: Appearance{"graphite", "blue", "comfortable", 1, "system", false},
		Library:    Library{Languages: []string{}, StartScreen: "library", HomeSections: []string{"reading", "recent", "collections"}, HiddenDiscovery: []string{}, PinnedShelves: []string{}, ShowMissing: true, View: "list", PageSize: 60, GenreMapping: map[string]string{}},
		Reader:     Reader{FontFamily: "Georgia", FontSize: 22, LineHeight: 1.7, Alignment: "left", Width: 780, Theme: "system", Flow: "scroll", PDFDPI: 120, RememberPosition: true, TextEncoding: "auto"},
		Indexing:   Indexing{Workers: 2, BatchSize: 512, EnrichOnImport: false, ExtractVisibleCovers: true, WatchIntervalSeconds: 0}, Storage: Storage{CacheMB: 512, CoverCacheMB: 256, MaxBookMB: 128, MaxResourceMB: 16, MaxOpenDocuments: 3, MaxTotalResourceMB: 64, MaxArchiveEntries: 100000, MaxChapters: 10000, MaxPDFPages: 20000, MaxOpenArchives: 8},
		PDF: PDF{"pdftotext", "pdfinfo", "pdftoppm", 45}, Network: Network{TimeoutSeconds: 30, MaxDownloadMB: 128, AllowRemoteMetadata: false, MetadataEndpoint: "https://openlibrary.org", CoverEndpoint: "https://covers.openlibrary.org", MetadataIntervalMS: 1200},
		Server: Server{Address: "127.0.0.1:7410"}, Sources: []source.Definition{},
	}
}

// Validate проверяет ограничения до сохранения конфигурации.
func (c Config) Validate() error {
	var errs [][3]string
	rawDiagnostic := func(err error) {
		text := err.Error()
		if en, kk, ok := ValidationTranslations(err); ok {
			errs = append(errs, [3]string{text, en, kk})
		} else {
			errs = append(errs, [3]string{text, text, text})
		}
	}
	if err := book.ValidatePronunciations(c.Reader.Pronunciations); err != nil {
		rawDiagnostic(err)
	}
	check := func(ok bool, ru, en, kk string) {
		if !ok {
			errs = append(errs, [3]string{ru, en, kk})
		}
	}
	check(c.Version == 1, "неподдерживаемая версия конфигурации", "Unsupported configuration version", "Конфигурация нұсқасына қолдау көрсетілмейді")
	check(slices.Contains([]string{"graphite", "light", "sepia", "gruvbox", "monochrome", "eink"}, c.Appearance.Theme), "неподдерживаемая тема интерфейса", "Unsupported interface theme", "Интерфейс тақырыбына қолдау көрсетілмейді")
	check(slices.Contains([]string{"blue", "amber", "green"}, c.Appearance.Accent), "неподдерживаемый цвет акцента", "Unsupported accent color", "Акцент түсіне қолдау көрсетілмейді")
	check(slices.Contains([]string{"comfortable", "compact"}, c.Appearance.Density), "неподдерживаемая плотность интерфейса", "Unsupported interface density", "Интерфейс тығыздығына қолдау көрсетілмейді")
	check(slices.Contains([]string{"grid", "list"}, c.Library.View), "представление библиотеки: grid или list", "Library layout: grid or list", "Кітапхана көрінісі: grid немесе list")
	check(slices.Contains([]string{"", "library", "home", "continue"}, c.Library.StartScreen), "стартовый экран: library, home или continue", "Start screen: library, home or continue", "Бастапқы экран: library, home немесе continue")
	check(len(c.Library.HomeSections) <= 3, "главная содержит до трёх разных разделов", "Home can contain up to three different sections", "Басты бетте үш түрлі бөлімге дейін болуы мүмкін")
	for _, section := range c.Library.HomeSections {
		check(slices.Contains([]string{"reading", "recent", "collections"}, section), "неизвестный раздел главной", "Unknown home section", "Басты беттің белгісіз бөлімі")
	}
	check(len(c.Library.HiddenDiscovery) <= 4, "не более четырёх скрытых подборок", "No more than four hidden discovery lists", "Төрттен артық топтаманы жасыруға болмайды")
	for _, section := range c.Library.HiddenDiscovery {
		check(slices.Contains([]string{"opds", "genres", "series", "next"}, section), "неизвестная подборка библиотеки", "Unknown library discovery list", "Кітапхананың белгісіз топтамасы")
	}
	check(len(c.Library.PinnedShelves) <= 100, "на главной допускается до 100 закреплённых коллекций", "Home can contain up to 100 pinned collections", "Басты бетте 100-ге дейін бекітілген жинақ болуы мүмкін")
	for _, id := range c.Library.PinnedShelves {
		check(len(id) > 0 && len(id) <= 128, "недопустимый идентификатор закреплённой коллекции", "Invalid pinned collection ID", "Бекітілген жинақтың идентификаторы жарамсыз")
	}
	check(validColumns(c.Library.TableColumns), "недопустимый состав, порядок или ширина столбцов", "Invalid column selection, order or width", "Бағандардың құрамы, реті немесе ені жарамсыз")
	check(len(c.Library.Views) <= 32, "можно сохранить до 32 представлений", "Up to 32 views can be saved", "32 көрініске дейін сақтауға болады")
	for name, view := range c.Library.Views {
		check(strings.TrimSpace(name) == name && name != "" && len([]rune(name)) <= 64, "имя представления содержит от 1 до 64 символов", "View name must contain 1–64 characters", "Көрініс атауында 1–64 таңба болуы тиіс")
		check(slices.Contains([]string{"grid", "list"}, view.Layout) && slices.Contains([]string{"comfortable", "compact"}, view.Density), "недопустимый вид или плотность представления", "Invalid view layout or density", "Көрініс түрі немесе тығыздығы жарамсыз")
		check(slices.Contains([]string{"added", "title", "author", "progress", "recent", "series"}, view.Sort) && validColumns(view.Columns), "недопустимая сортировка или столбцы представления", "Invalid view sort or columns", "Көріністі сұрыптау немесе бағандары жарамсыз")
	}
	check(slices.Contains([]string{"system", "dark", "paper", "sepia"}, c.Reader.Theme), "неподдерживаемая тема чтения", "Unsupported reader theme", "Оқу тақырыбына қолдау көрсетілмейді")
	check(slices.Contains([]string{"left", "center", "right", "justify"}, c.Reader.Alignment), "неподдерживаемое выравнивание текста", "Unsupported text alignment", "Мәтінді туралау түріне қолдау көрсетілмейді")
	check(slices.Contains([]string{"scroll", "pages"}, c.Reader.Flow), "режим чтения: scroll или pages", "Reading mode: scroll or pages", "Оқу режимі: scroll немесе pages")
	check(slices.Contains([]string{"", "ltr", "rtl", "webtoon"}, c.Reader.ComicMode), "неподдерживаемый режим комиксов", "Unsupported comic mode", "Комикс режиміне қолдау көрсетілмейді")
	check(slices.Contains([]string{"auto", "utf-8", "windows-1251", "utf-16le", "utf-16be"}, c.Reader.TextEncoding), "неподдерживаемая кодировка TXT", "Unsupported TXT encoding", "TXT кодтамасына қолдау көрсетілмейді")
	check(c.Appearance.UIScale >= 0.75 && c.Appearance.UIScale <= 2, "масштаб интерфейса должен находиться между 0.75 и 2", "Interface scale must be between 0.75 and 2", "Интерфейс масштабы 0.75 пен 2 аралығында болуы тиіс")
	check(slices.Contains([]string{"system", "en", "ru", "kk"}, c.Appearance.Language), "язык интерфейса: system, en, ru или kk", "Interface language: system, en, ru or kk", "Интерфейс тілі: system, en, ru немесе kk")
	check(c.Library.PageSize >= 12 && c.Library.PageSize <= 200, "размер страницы: 12–200", "Page size: 12–200", "Бет өлшемі: 12–200")
	check(c.Reader.FontSize >= 12 && c.Reader.FontSize <= 48, "размер шрифта: 12–48", "Font size: 12–48", "Қаріп өлшемі: 12–48")
	check(c.Reader.LineHeight >= 1 && c.Reader.LineHeight <= 2.5, "межстрочный интервал: 1–2.5", "Line spacing: 1–2.5", "Жол аралығы: 1–2.5")
	check(c.Reader.WordSpacing >= -20 && c.Reader.WordSpacing <= 40, "интервал между словами: от −20 до +40 %", "Word spacing: −20 to +40%", "Сөз аралығы: −20-дан +40 %-ға дейін")
	check(c.Reader.WordStretch >= -25 && c.Reader.WordStretch <= 25, "растяжка слов: от −25 до +25 %", "Word stretch: −25 to +25%", "Сөздерді созу: −25-тен +25 %-ға дейін")
	check(slices.Contains([]float64{-1, -.5, 0, .5, 1, 1.5, 3}, c.Reader.FontWeight), "неподдерживаемая насыщенность шрифта", "Unsupported font weight", "Қаріп қалыңдығына қолдау көрсетілмейді")
	check(slices.Contains([]string{"", "auto", "optimizeLegibility", "geometricPrecision"}, c.Reader.FontRendering), "неподдерживаемая настройка отрисовки шрифта", "Unsupported font rendering setting", "Қаріпті бейнелеу баптауына қолдау көрсетілмейді")
	check(slices.Contains([]string{"", "auto", "normal", "none"}, c.Reader.Kerning), "неподдерживаемая настройка кернинга", "Unsupported kerning setting", "Кернинг баптауына қолдау көрсетілмейді")
	check(c.Reader.Width >= 320 && c.Reader.Width <= 1600, "ширина чтения: 320–1600", "Reading width: 320–1600", "Оқу аймағының ені: 320–1600")
	check(c.Reader.PDFDPI >= 72 && c.Reader.PDFDPI <= 240, "разрешение PDF: 72–240 dpi", "PDF resolution: 72–240 dpi", "PDF ажыратымдылығы: 72–240 dpi")
	check(c.Indexing.Workers >= 1 && c.Indexing.Workers <= 8, "число фоновых исполнителей: 1–8", "Background workers: 1–8", "Фондық орындаушылар саны: 1–8")
	check(c.Indexing.BatchSize >= 32 && c.Indexing.BatchSize <= 4096, "размер транзакции: 32–4096", "Transaction size: 32–4096", "Транзакция өлшемі: 32–4096")
	check(c.Indexing.WatchIntervalSeconds == 0 || c.Indexing.WatchIntervalSeconds >= 10 && c.Indexing.WatchIntervalSeconds <= 86400, "интервал обновления: 0 или 10–86400 секунд", "Update interval: 0 or 10–86400 seconds", "Жаңарту аралығы: 0 немесе 10–86400 секунд")
	check(c.Storage.CoverCacheMB >= 16 && c.Storage.CoverCacheMB <= 32768, "кэш обложек: 16–32768 МБ", "Cover cache: 16–32768 MB", "Мұқабалар кэші: 16–32768 МБ")
	check(c.Storage.CacheMB >= 32 && c.Storage.CacheMB <= 32768, "кэш: 32–32768 МБ", "Cache: 32–32768 MB", "Кэш: 32–32768 МБ")
	check(c.Storage.CacheMB >= c.Storage.MaxBookMB, "кэш должен вмещать хотя бы один максимальный файл", "The cache must hold at least one maximum-size file", "Кэш ең үлкен рұқсат етілген файлдың кемінде біреуін сыйдыруы тиіс")
	check(c.Storage.MaxBookMB >= 1 && c.Storage.MaxBookMB <= 2048, "максимальный файл: 1–2048 МБ", "Maximum file size: 1–2048 MB", "Файлдың ең үлкен өлшемі: 1–2048 МБ")
	check(c.Storage.MaxResourceMB >= 1 && c.Storage.MaxResourceMB <= 128, "максимальный ресурс: 1–128 МБ", "Maximum resource size: 1–128 MB", "Ресурстың ең үлкен өлшемі: 1–128 МБ")
	check(c.Storage.MaxTotalResourceMB >= 1 && c.Storage.MaxTotalResourceMB <= 1024, "суммарные ресурсы: 1–1024 МБ", "Total resource size: 1–1024 MB", "Ресурстардың жалпы өлшемі: 1–1024 МБ")
	check(c.Storage.MaxArchiveEntries >= 100 && c.Storage.MaxArchiveEntries <= 1000000, "число записей архива: 100–1000000", "Archive entries: 100–1000000", "Архив жазбаларының саны: 100–1000000")
	check(c.Storage.MaxChapters >= 1 && c.Storage.MaxChapters <= 100000, "число глав: 1–100000", "Number of chapters: 1–100000", "Тараулар саны: 1–100000")
	check(c.Storage.MaxPDFPages >= 1 && c.Storage.MaxPDFPages <= 100000, "число страниц PDF: 1–100000", "PDF page count: 1–100000", "PDF беттерінің саны: 1–100000")
	check(c.Storage.MaxOpenArchives >= 1 && c.Storage.MaxOpenArchives <= 64, "открытые архивы: 1–64", "Open archives: 1–64", "Ашық архивтер саны: 1–64")
	check(c.Storage.MaxOpenDocuments >= 1 && c.Storage.MaxOpenDocuments <= 12, "число открытых документов: 1–12", "Open documents: 1–12", "Ашық құжаттар саны: 1–12")
	check(c.Network.TimeoutSeconds >= 1 && c.Network.TimeoutSeconds <= 300, "сетевой тайм-аут: 1–300 секунд", "Network timeout: 1–300 seconds", "Желі күту уақыты: 1–300 секунд")
	check(c.Network.MaxDownloadMB >= 1 && c.Network.MaxDownloadMB <= 2048, "размер загрузки: 1–2048 МБ", "Download size: 1–2048 MB", "Жүктеу өлшемі: 1–2048 МБ")
	check(c.Network.MetadataIntervalMS >= 500 && c.Network.MetadataIntervalMS <= 60000, "интервал метаданных: 500–60000 мс", "Metadata interval: 500–60000 ms", "Метадеректер аралығы: 500–60000 мс")
	for _, endpoint := range []string{c.Network.MetadataEndpoint, c.Network.CoverEndpoint} {
		if endpoint != "" {
			_, err := source.ValidateHTTPURL(endpoint)
			check(err == nil, "сервер метаданных и обложек должен иметь корректный HTTP(S) URL", "The metadata and cover server must have a valid HTTP(S) URL", "Метадеректер мен мұқабалар серверінің жарамды HTTP(S) URL мекенжайы болуы тиіс")
		}
	}
	check(c.PDF.TimeoutSeconds >= 1 && c.PDF.TimeoutSeconds <= 300, "тайм-аут PDF: 1–300 секунд", "PDF timeout: 1–300 seconds", "PDF күту уақыты: 1–300 секунд")
	check(strings.TrimSpace(c.Server.Address) != "", "адрес сервера не может быть пустым", "Server address cannot be empty", "Сервер мекенжайы бос болмауы тиіс")
	check(!c.Server.AllowRemote || len(c.Server.Token) >= 24, "удалённый сервер требует токен не короче 24 символов", "A remote server requires a token of at least 24 characters", "Қашықтағы серверге кемінде 24 таңбалық токен қажет")
	ids := map[string]bool{}
	aliasSources := map[string]int{}
	for _, s := range c.Sources {
		check(validID(s.ID), "идентификатор источника: 1–128 букв ASCII, цифр, дефисов или подчёркиваний", "Source ID: 1–128 ASCII letters, digits, hyphens or underscores", "Дереккөз идентификаторы: 1–128 ASCII әріптері, цифрлар, дефистер немесе астыңғы сызықтар")
		check(!ids[s.ID], "идентификаторы источников должны различаться", "Source IDs must be unique", "Дереккөз идентификаторлары бірегей болуы тиіс")
		ids[s.ID] = true
		check(s.Kind != "", "источник должен иметь тип", "A source must have a type", "Дереккөздің түрі болуы тиіс")
		check(!s.MaintainINPX || s.Kind == "files" && strings.TrimSpace(s.Path) != "", "для обновляемого INPX нужна локальная папка", "A maintained INPX requires a local folder", "Жаңартылып отыратын INPX үшін жергілікті бума қажет")
		if len(s.INPXFolders) != 0 {
			check(s.Kind == "files" && strings.TrimSpace(s.Path) != "", "подпапки INPX доступны для локального источника", "INPX subfolders require a local source", "INPX ішкі бумалары жергілікті дереккөз үшін қолжетімді")
			if err := source.ValidateINPXFolders(s.INPXFolders); err != nil {
				rawDiagnostic(err)
			}
		}
		check(s.MaxPages >= 0 && s.MaxPages <= 1000, "число страниц OPDS: 0–1000", "OPDS page count: 0–1000", "OPDS беттерінің саны: 0–1000")
		if len(s.ComicSeriesAliases) > 0 {
			check(s.Kind == "files", "варианты названий комиксов доступны для файловых источников", "Comic series aliases are available for file sources", "Комикс сериялары атауының нұсқалары файлдық дереккөздер үшін қолжетімді")
			if err := book.ValidateComicSeriesAliases(s.ComicSeriesAliases); err != nil {
				rawDiagnostic(err)
			} else {
				for _, rule := range s.ComicSeriesAliases {
					key := book.ComicSeriesNameKey(rule.Variant)
					aliasSources[key]++
					// Один из 500 членов UNION занимает обычный поиск.
					check(aliasSources[key] <= 499, "один вариант названия допускается в 499 источниках", "One name variant is allowed in up to 499 sources", "Бір атау нұсқасын 499 дереккөзге дейін қолдануға болады")
				}
			}
		}
	}
	if len(errs) > 0 {
		return &ValidationError{messages: errs}
	}
	return nil
}

func validColumns(columns []TableColumn) bool {
	if len(columns) == 0 {
		return true
	}
	seen := map[string]bool{}
	for _, column := range columns {
		if seen[column.Key] || !slices.Contains([]string{"title", "language", "format", "progress", "year", "source"}, column.Key) ||
			(column.Width != 0 && (column.Width < 52 || column.Width > 1200)) {
			return false
		}
		seen[column.Key] = true
	}
	return seen["title"]
}

// Store сериализует обновления и публикует неизменяемые копии настроек.
type Store struct {
	mu    sync.RWMutex
	path  string
	value Config
}

// Path возвращает путь к файлу настроек, переданный при открытии хранилища.
func (s *Store) Path() string { return s.path }

// Open загружает настройки поверх значений по умолчанию и создаёт отсутствующий файл.
func Open(path string) (*Store, error) {
	s := &Store{path: path, value: Default()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = s.save(s.value); err != nil {
			return nil, err
		}
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&s.value); err != nil {
		return nil, fmt.Errorf("конфигурация: %w", err)
	}
	if err = decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("конфигурация должна содержать ровно один JSON-объект")
	}
	if err = s.value.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

// Snapshot возвращает глубокую копию, исключая изменение общих карт вызывающим кодом.
func (s *Store) Snapshot() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, _ := json.Marshal(s.value)
	var c Config
	_ = json.Unmarshal(b, &c)
	return c
}

// PreserveSourceOptions сохраняет настройки источников при записи общей конфигурации.
func (c *Config) PreserveSourceOptions(previous Config) {
	c.Sources = slices.Clone(c.Sources)
	for i := range c.Sources {
		def := &c.Sources[i]
		def.INPXFolders = nil
		if def.Kind != "files" {
			continue
		}
		for _, old := range previous.Sources {
			if old.ID == def.ID && old.Kind == def.Kind {
				if def.ComicSeriesAliases == nil {
					def.ComicSeriesAliases = old.ComicSeriesAliases
				}
				if def.Path == old.Path {
					def.INPXFolders = slices.Clone(old.INPXFolders)
				}
				break
			}
		}
	}
}

// ComicSeriesAliasRules копирует только подтверждённые соответствия файловых источников.
func (s *Store) ComicSeriesAliasRules() map[string][]book.ComicSeriesAlias {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules := map[string][]book.ComicSeriesAlias{}
	for _, def := range s.value.Sources {
		if len(def.ComicSeriesAliases) > 0 {
			rules[def.ID] = slices.Clone(def.ComicSeriesAliases)
		}
	}
	return rules
}

// WithSource удерживает настройки до конца короткой операции с текущим источником.
func (s *Store) WithSource(id string, fn func(source.Definition) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, def := range s.value.Sources {
		if def.ID == id {
			def.Extensions = slices.Clone(def.Extensions)
			def.ComicSeriesAliases = slices.Clone(def.ComicSeriesAliases)
			def.INPXFolders = slices.Clone(def.INPXFolders)
			return fn(def)
		}
	}
	return fn(source.Definition{})
}

// Replace атомарно сохраняет проверенную конфигурацию и только затем публикует её.
func (s *Store) Replace(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.save(c); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	return json.Unmarshal(b, &s.value)
}

// Update выполняет неделимое изменение модели без потери параллельного обновления.
func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(s.value)
	var c Config
	_ = json.Unmarshal(b, &c)
	if err := fn(&c); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if err := s.save(c); err != nil {
		return err
	}
	s.value = c
	return nil
}

func (s *Store) save(c Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	f, err := os.CreateTemp(filepath.Dir(s.path), ".settings-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, s.path)
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}
