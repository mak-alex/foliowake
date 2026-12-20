package tui

import "libreshelf/config"

type settingLanguage struct {
	label       [2]string
	description [2]string
}

var settingLanguages = map[string]settingLanguage{
	"library.languages":               {label: [2]string{"Preferred languages", "Таңдаулы тілдер"}, description: [2]string{"An empty list shows every language", "Бос тізім барлық табылған тілді көрсетеді"}},
	"library.show_deleted":            {label: [2]string{"Show books marked as deleted", "Жойылды деп белгіленген кітаптарды көрсету"}, description: [2]string{"Does not determine whether a file physically exists", "Файлдың нақты бар-жоғын анықтамайды"}},
	"library.show_missing":            {label: [2]string{"Show unavailable files", "Қолжетімсіз файлдарды көрсету"}, description: [2]string{"The catalog remains available with storage disconnected", "Тасымалдағыш ажыратылғанда каталог қолжетімді болып қалады"}},
	"library.view":                    {label: [2]string{"Catalog view", "Каталог көрінісі"}},
	"library.table_columns":           {label: [2]string{"Table columns", "Кесте бағандары"}, description: [2]string{"Set column order and width in the library", "Бағандардың реті мен ені кітапханада бапталады"}},
	"library.views":                   {label: [2]string{"Saved views", "Сақталған көріністер"}, description: [2]string{"Views preserve layout and sorting", "Көріністер безендіру мен сұрыптауды сақтайды"}},
	"library.start_screen":            {label: [2]string{"Start screen", "Бастапқы экран"}},
	"library.home_sections":           {label: [2]string{"Home widgets", "Басты бет виджеттері"}, description: [2]string{"Available: reading, recent and collections", "Қолжетімді: reading, recent және collections"}},
	"library.pinned_shelves":          {label: [2]string{"Pinned shelves", "Бекітілген сөрелер"}, description: [2]string{"Shelves can also be pinned in Collections", "Сөрелерді топтамалар бөлімінде де бекітуге болады"}},
	"library.hide_stats":              {label: [2]string{"Hide statistics", "Статистиканы жасыру"}},
	"library.page_size":               {label: [2]string{"Books per page", "Бір беттегі кітап саны"}},
	"library.genre_mapping":           {label: [2]string{"Genre names", "Жанр атаулары"}, description: [2]string{"Original codes are preserved; only display labels change", "Бастапқы кодтар сақталады, тек көрсетілетін атаулар өзгереді"}},
	"reader.font_family":              {label: [2]string{"Font family", "Қаріп гарнитурасы"}, description: [2]string{"Font name for book text. Roboto Flex is built into the app.", "Кітап мәтінінің қаріп атауы. Roboto Flex қолданбаға кірістірілген."}},
	"reader.font_size":                {label: [2]string{"Font size", "Қаріп өлшемі"}},
	"reader.line_height":              {label: [2]string{"Line spacing", "Жоларалық интервал"}},
	"reader.word_spacing":             {label: [2]string{"Word spacing, % of font size", "Сөзаралық интервал, қаріп өлшемінің %-ы"}},
	"reader.word_stretch":             {label: [2]string{"Word stretch, %", "Сөздерді созу, %"}},
	"reader.font_weight":              {label: [2]string{"Font weight", "Қаріп қалыңдығы"}, description: [2]string{"Available steps: −1, −½, 0, +½, +1, +1½ and +3.", "Қолжетімді қадамдар: −1, −½, 0, +½, +1, +1½ және +3."}},
	"reader.font_rendering":           {label: [2]string{"Font rendering", "Қаріпті көрсету"}},
	"reader.kerning":                  {label: [2]string{"Kerning", "Кернинг"}},
	"reader.high_contrast":            {label: [2]string{"High text contrast", "Мәтіннің жоғары контрасты"}, description: [2]string{"Increases the contrast of text, links and quotes on the book page.", "Кітап бетіндегі мәтіннің, сілтемелердің және дәйексөздердің контрастын күшейтеді."}},
	"reader.alignment":                {label: [2]string{"Text alignment", "Мәтінді туралау"}},
	"reader.width":                    {label: [2]string{"Text width", "Мәтін ені"}},
	"reader.full_width":               {label: [2]string{"Use full available width", "Бүкіл қолжетімді енді пайдалану"}, description: [2]string{"Uses all available width in the graphical reader", "Графикалық оқу режиміндегі бүкіл қолжетімді енді пайдаланады"}},
	"reader.theme":                    {label: [2]string{"Page theme", "Бет тақырыбы"}},
	"reader.flow":                     {label: [2]string{"Reading mode", "Оқу режимі"}},
	"reader.pdf_dpi":                  {label: [2]string{"PDF resolution", "PDF ажыратымдылығы"}},
	"reader.text_encoding":            {label: [2]string{"TXT encoding", "TXT кодтауы"}},
	"reader.remember_position":        {label: [2]string{"Remember reading position", "Оқу орнын сақтау"}, description: [2]string{"Automatically saves a stable reading position", "Оқу орнын автоматты түрде сақтайды"}},
	"indexing.workers":                {label: [2]string{"Parallel tasks", "Параллель тапсырмалар"}},
	"indexing.batch_size":             {label: [2]string{"Records per transaction", "Транзакциядағы жазбалар саны"}},
	"indexing.extract_visible_covers": {label: [2]string{"Extract visible covers", "Көрінетін мұқабаларды шығару"}, description: [2]string{"Local books are processed in the background while browsing a shelf", "Сөрені қарау кезінде жергілікті кітаптар фондық режимде өңделеді"}},
	"indexing.enrich_on_import":       {label: [2]string{"Extract metadata after import", "Импорттан кейін метадеректерді шығару"}, description: [2]string{"Opens files in the background after the catalog is available", "Каталог қолжетімді болғаннан кейін файлдар фондық режимде ашылады"}},
	"indexing.watch_interval_seconds": {label: [2]string{"Scan interval, seconds", "Тексеру аралығы, секунд"}},
	"storage.cache_mb":                {label: [2]string{"Document cache, MB", "Құжаттар кэші, МБ"}},
	"storage.cover_cache_mb":          {label: [2]string{"Cover cache, MB", "Мұқабалар кэші, МБ"}},
	"storage.max_book_mb":             {label: [2]string{"Maximum file size, MB", "Файлдың ең үлкен өлшемі, МБ"}},
	"storage.max_resource_mb":         {label: [2]string{"Single resource limit, MB", "Бір ресурс шегі, МБ"}},
	"storage.max_open_documents":      {label: [2]string{"Documents in memory", "Жадтағы құжаттар саны"}},
	"storage.max_total_resource_mb":   {label: [2]string{"Resources per book, MB", "Бір кітаптың ресурстары, МБ"}},
	"storage.max_archive_entries":     {label: [2]string{"ZIP entries", "ZIP жазбаларының саны"}},
	"storage.max_chapters":            {label: [2]string{"Chapters per book", "Бір кітаптағы тараулар саны"}},
	"storage.max_pdf_pages":           {label: [2]string{"PDF pages", "PDF беттерінің саны"}},
	"storage.max_open_archives":       {label: [2]string{"Open ZIP archives", "Ашық ZIP мұрағаттары"}},
	"pdf.text_command":                {label: [2]string{"pdftotext", "pdftotext"}, description: [2]string{"Path to the text extraction program", "Мәтінді шығару бағдарламасының жолы"}},
	"pdf.info_command":                {label: [2]string{"pdfinfo", "pdfinfo"}, description: [2]string{"Path to the PDF information program", "PDF мәліметтерін алу бағдарламасының жолы"}},
	"pdf.render_command":              {label: [2]string{"pdftoppm", "pdftoppm"}, description: [2]string{"Path to the page rendering program", "Беттерді көрсету бағдарламасының жолы"}},
	"pdf.timeout_seconds":             {label: [2]string{"Timeout, seconds", "Күту шегі, секунд"}},
	"network.timeout_seconds":         {label: [2]string{"Timeout, seconds", "Күту шегі, секунд"}},
	"network.max_download_mb":         {label: [2]string{"Maximum download, MB", "Жүктеудің ең үлкен өлшемі, МБ"}},
	"network.metadata_endpoint":       {label: [2]string{"Metadata server", "Метадеректер сервері"}, description: [2]string{"Open Library API or compatible server", "Open Library API немесе үйлесімді сервер"}},
	"network.cover_endpoint":          {label: [2]string{"Cover server", "Мұқабалар сервері"}, description: [2]string{"Open Library Covers API", "Open Library Covers API"}},
	"network.metadata_interval_ms":    {label: [2]string{"Metadata request interval, ms", "Метадеректер сұрауының аралығы, мс"}},
	"network.allow_remote_metadata":   {label: [2]string{"Allow external metadata", "Сыртқы метадеректерге рұқсат беру"}, description: [2]string{"Additional providers use this permission", "Қосымша провайдерлер осы рұқсатты пайдаланады"}},
	"server.address":                  {label: [2]string{"Address", "Мекенжай"}, description: [2]string{"Accessible only from this computer by default", "Әдепкіде тек осы компьютерден қолжетімді"}},
	"server.allow_remote":             {label: [2]string{"Remote access", "Қашықтан қол жеткізу"}, description: [2]string{"Requires an access token; TLS is provided by an external reverse proxy", "Қол жеткізу токені қажет; TLS-ті сыртқы кері прокси қамтамасыз етеді"}},
	"server.token":                    {label: [2]string{"Access token", "Қол жеткізу токені"}, description: [2]string{"At least 24 characters for remote access", "Қашықтан қол жеткізу үшін кемінде 24 таңба"}},
	"sources":                         {label: [2]string{"Source definitions", "Дереккөз анықтамалары"}, description: [2]string{"Can also be edited in the dedicated source forms", "Бөлек дереккөз нысандарында да өзгертуге болады"}},
	"appearance.theme":                {label: [2]string{"Theme", "Тақырып"}},
	"appearance.accent":               {label: [2]string{"Accent", "Екпін түсі"}},
	"appearance.density":              {label: [2]string{"Density", "Тығыздық"}},
	"appearance.ui_scale":             {label: [2]string{"Interface scale", "Интерфейс масштабы"}},
	"appearance.language":             {label: [2]string{"Interface language", "Интерфейс тілі"}},
	"appearance.reduce_motion":        {label: [2]string{"Reduce motion", "Қозғалысты азайту"}, description: [2]string{"Turns off decorative animations", "Сәндік анимацияны өшіреді"}},
	"library.hidden_discovery":        {label: [2]string{"Hidden selections", "Жасырылған топтамалар"}, description: [2]string{"Customize through the widgets dialog", "Виджеттерді баптау арқылы өзгертіледі"}},
}

var groupLanguages = map[string][2]string{
	"appearance": {"Appearance", "Сыртқы көрініс"},
	"library":    {"Library", "Кітапхана"},
	"reader":     {"Reading", "Оқу"},
	"indexing":   {"Indexing", "Индекстеу"},
	"storage":    {"Storage", "Деректер қоймасы"},
	"pdf":        {"PDF", "PDF"},
	"network":    {"Network", "Желі"},
	"server":     {"Server", "Сервер"},
	"sources":    {"Sources", "Дереккөздер"},
}

func (m *model) settingsSchema() []config.Group {
	groups := config.Schema()
	for i := range groups {
		group := &groups[i]
		if names, ok := groupLanguages[group.ID]; ok {
			group.Title = m.tr(group.Title, names[0], names[1])
		}
		for j := range group.Fields {
			field := &group.Fields[j]
			if text, ok := settingLanguages[field.Path]; ok {
				field.Label = m.tr(field.Label, text.label[0], text.label[1])
				if text.description[0] != "" {
					field.Description = m.tr(field.Description, text.description[0], text.description[1])
				}
			}
		}
	}
	return groups
}

// The stored option is always the schema value; only the label changes.
var settingChoices = map[string][2]string{
	"graphite": {"Graphite", "Графит"}, "light": {"Light", "Ашық"}, "dark": {"Dark", "Қараңғы"},
	"paper": {"Paper", "Қағаз"}, "sepia": {"Sepia", "Сепия"}, "monochrome": {"Monochrome", "Монохромды"},
	"eink": {"E-Ink", "Электрондық сия"}, "gruvbox": {"Gruvbox", "Gruvbox"},
	"blue": {"Blue", "Көк"}, "amber": {"Amber", "Сары"}, "green": {"Green", "Жасыл"},
	"comfortable": {"Comfortable", "Қалыпты"}, "compact": {"Compact", "Ықшам"},
	"system": {"System", "Жүйе тіліне сай"}, "en": {"English", "English"}, "ru": {"Русский", "Русский"}, "kk": {"Қазақша", "Қазақша"},
	"grid": {"Covers", "Мұқабалар"}, "list": {"List", "Тізім"}, "home": {"Home", "Басты бет"},
	"library": {"Library", "Кітапхана"}, "continue": {"Continue reading", "Оқуды жалғастыру"},
	"left": {"Left", "Солға"}, "center": {"Center", "Ортаға"}, "right": {"Right", "Оңға"}, "justify": {"Justify", "Ені бойынша"},
	"scroll": {"Continuous scrolling", "Үздіксіз айналдыру"}, "pages": {"Paginated", "Беттеп оқу"},
	"auto": {"Automatic", "Автоматты"}, "optimizeLegibility": {"Favor legibility", "Оқылымдылық басым"},
	"geometricPrecision": {"Favor precision", "Геометрия дәлдігі басым"}, "normal": {"On", "Қосулы"}, "none": {"Off", "Өшірулі"},
}

func (m *model) settingOption(value string) string {
	if label, ok := settingChoices[value]; ok {
		return m.tr(value, label[0], label[1])
	}
	return value
}
