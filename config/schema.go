package config

// Field описывает редактируемое свойство; Path одинаков в JSON, GUI и TUI.
type Field struct {
	Path        string   `json:"path"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Options     []string `json:"options,omitempty"`
	Min         float64  `json:"min,omitempty"`
	Max         float64  `json:"max,omitempty"`
	Restart     bool     `json:"restart"`
}

// Group объединяет свойства одной предметной области.
type Group struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Fields      []Field `json:"fields"`
}

// Schema возвращает декларативную схему всех пользовательских параметров.
func Schema() []Group {
	f := func(path, label, typ, description string, restart bool) Field {
		return Field{Path: path, Label: label, Type: typ, Description: description, Restart: restart}
	}
	choice := func(path, label string, values ...string) Field {
		return Field{Path: path, Label: label, Type: "select", Options: values}
	}
	number := func(path, label string, min, max float64, restart bool) Field {
		return Field{Path: path, Label: label, Type: "number", Min: min, Max: max, Restart: restart}
	}
	groups := []Group{
		{"appearance", "Внешний вид", "Оформление и доступность", []Field{choice("appearance.theme", "Тема", "graphite", "light", "sepia", "gruvbox", "monochrome", "eink"), choice("appearance.accent", "Акцент", "blue", "amber", "green"), choice("appearance.density", "Плотность", "comfortable", "compact"), number("appearance.ui_scale", "Масштаб", 0.75, 2, false), choice("appearance.language", "Язык интерфейса", "system", "en", "ru", "kk"), f("appearance.reduce_motion", "Уменьшить движение", "boolean", "Отключает декоративную анимацию", false)}},
		{"library", "Библиотека", "Языки, жанры и начальные фильтры", []Field{f("library.languages", "Предпочитаемые языки", "array", "Пустой список показывает все найденные языки", false), f("library.show_deleted", "Показывать помеченные удалёнными", "boolean", "Не определяет физическое наличие файла", false), f("library.show_missing", "Показывать недоступные файлы", "boolean", "Каталог доступен при отключённом носителе", false), choice("library.view", "Представление", "grid", "list"), f("library.table_columns", "Столбцы таблицы", "array", "Порядок и ширина столбцов настраиваются в библиотеке", false), f("library.views", "Сохранённые представления", "object", "Представления сохраняют оформление и сортировку", false), choice("library.start_screen", "Стартовый экран", "library", "home", "continue"), f("library.home_sections", "Разделы главной", "array", "Доступны reading, recent и collections", false), f("library.hidden_discovery", "Скрытые подборки", "array", "Настраиваются через виджеты главной", false), f("library.pinned_shelves", "Закреплённые коллекции", "array", "Коллекции закрепляются также на их экране", false), f("library.hide_stats", "Скрывать статистику", "boolean", "", false), number("library.page_size", "Книг на странице", 12, 200, false), f("library.genre_mapping", "Названия жанров", "object", "Исходные коды сохраняются; меняется отображение", false)}},
		{"reader", "Чтение", "Типографика и навигация", []Field{
			f("reader.font_family", "Гарнитура", "string", "Название шрифта для текста книги. Roboto Flex встроен в приложение.", false),
			number("reader.font_size", "Размер шрифта", 12, 48, false),
			number("reader.line_height", "Межстрочный интервал", 1, 2.5, false),
			number("reader.word_spacing", "Интервал между словами, % от кегля", -20, 40, false),
			number("reader.word_stretch", "Растяжка слов, %", -25, 25, false),
			f("reader.font_weight", "Насыщенность шрифта", "number", "Доступные ступени: −1, −½, 0, +½, +1, +1½ и +3.", false),
			choice("reader.font_rendering", "Отрисовка шрифта", "auto", "optimizeLegibility", "geometricPrecision"),
			choice("reader.kerning", "Кернинг", "auto", "normal", "none"),
			f("reader.high_contrast", "Высокий контраст текста", "boolean", "Усиливает контраст текста, ссылок и цитат на странице книги.", false),
			choice("reader.alignment", "Выравнивание текста", "left", "center", "right", "justify"),
			number("reader.width", "Ширина текста", 320, 1600, false),
			f("reader.full_width", "На всю доступную ширину", "boolean", "Использует всю доступную ширину в графической читалке", false),
			choice("reader.theme", "Тема страницы", "system", "dark", "paper", "sepia"),
			choice("reader.flow", "Режим чтения", "scroll", "pages"),
			number("reader.pdf_dpi", "Разрешение PDF", 72, 240, false),
			choice("reader.text_encoding", "Кодировка TXT", "auto", "utf-8", "windows-1251", "utf-16le", "utf-16be"),
			f("reader.remember_position", "Запоминать позицию", "boolean", "Сохраняет устойчивую позицию автоматически", false),
		}},
		{"indexing", "Индексация", "Нагрузка фоновых операций", []Field{number("indexing.workers", "Параллельные задачи", 1, 8, true), number("indexing.batch_size", "Записей в транзакции", 32, 4096, false), f("indexing.extract_visible_covers", "Извлекать видимые обложки", "boolean", "Локальные книги обрабатываются в фоне при просмотре полки", false), f("indexing.enrich_on_import", "Извлекать метаданные после импорта", "boolean", "Фоновое открытие файлов после появления каталога", false), number("indexing.watch_interval_seconds", "Интервал проверки, секунды", 0, 86400, true)}},
		{"storage", "Хранилище", "Границы памяти и кэша", []Field{number("storage.cache_mb", "Кэш документов, МБ", 32, 32768, true), number("storage.cover_cache_mb", "Кэш обложек, МБ", 16, 32768, true), number("storage.max_book_mb", "Максимальный файл, МБ", 1, 2048, true), number("storage.max_resource_mb", "Один ресурс, МБ", 1, 128, true), number("storage.max_open_documents", "Документов в памяти", 1, 12, true), number("storage.max_total_resource_mb", "Ресурсов одной книги, МБ", 1, 1024, true), number("storage.max_archive_entries", "Записей в ZIP", 100, 1000000, true), number("storage.max_chapters", "Глав в книге", 1, 100000, true), number("storage.max_pdf_pages", "Страниц PDF", 1, 100000, true), number("storage.max_open_archives", "Открытых ZIP", 1, 64, true)}},
		{"pdf", "PDF", "Сменный движок Poppler", []Field{f("pdf.text_command", "pdftotext", "string", "Путь к программе извлечения текста", true), f("pdf.info_command", "pdfinfo", "string", "Путь к программе сведений PDF", true), f("pdf.render_command", "pdftoppm", "string", "Путь к программе отрисовки страниц", true), number("pdf.timeout_seconds", "Тайм-аут, секунды", 1, 300, true)}},
		{"network", "Сеть", "Внешние каталоги и загрузки", []Field{number("network.timeout_seconds", "Тайм-аут, секунды", 1, 300, true), number("network.max_download_mb", "Максимальная загрузка, МБ", 1, 2048, true), f("network.metadata_endpoint", "Сервер метаданных", "string", "API Open Library либо совместимый сервер", true), f("network.cover_endpoint", "Сервер обложек", "string", "Covers API Open Library", true), number("network.metadata_interval_ms", "Интервал запросов метаданных, мс", 500, 60000, true), f("network.allow_remote_metadata", "Разрешить внешние метаданные", "boolean", "Дополнительные провайдеры используют это согласие", false)}},
		{"server", "Сервер", "Локальное и удалённое представление", []Field{f("server.address", "Адрес", "string", "По умолчанию доступ только с этого компьютера", true), f("server.allow_remote", "Удалённый доступ", "boolean", "Требует токен доступа; TLS обеспечивает внешний reverse proxy", true), f("server.token", "Токен", "password", "Не менее 24 символов при удалённом доступе", true)}},
		{"sources", "Источники", "INPX, папки, ZIP и OPDS", []Field{f("sources", "Определения источников", "array", "Изменяются также отдельными формами источников", false)}},
	}
	for gi := range groups {
		for fi := range groups[gi].Fields {
			if groups[gi].Fields[fi].Path == "reader.text_encoding" {
				groups[gi].Fields[fi].Restart = true
			}
		}
	}
	return groups
}
