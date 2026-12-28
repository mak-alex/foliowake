// Команда libreshelf предоставляет сервер, TUI и средства управления локальной коллекцией.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/mobilehost"
	"libreshelf/service"
	"libreshelf/source"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		message := err.Error()
		if en, kk, ok := config.ValidationTranslations(err); ok {
			message = cliLanguageFromEnv(os.Getenv).tr(message, en, kk)
		}
		fmt.Fprintln(os.Stderr, "Foliowake:", message)
		os.Exit(1)
	}
}

func run() error {
	language := cliLanguageFromEnv(os.Getenv)
	tr := language.tr
	command := "tui"
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "-help") {
		usage(os.Stdout, language)
		return nil
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	if command == "lan-admin-password" {
		return lanAdminPassword(args, os.Stdin, os.Stdout, language)
	}
	if command == "version" {
		fmt.Println("Foliowake", service.Version)
		return nil
	}
	if command == "check-update" {
		return checkUpdate(args, language)
	}
	if command == "help" {
		usage(os.Stdout, language)
		return nil
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), tr("Использование %s:\n", "Usage of %s:\n", "%s пәрменін қолдану:\n"), command)
		flags.PrintDefaults()
	}
	dataDir := flags.String("data", service.DefaultDataDir(), tr(
		"каталог базы, настроек и кэша",
		"database, settings and cache directory",
		"дерекқор, баптаулар және кэш қалтасы",
	))
	configPath := flags.String("config", "", tr("путь к settings.json", "path to settings.json", "settings.json файлының жолы"))
	address := flags.String("addr", "", tr("адрес HTTP-сервера", "HTTP server address", "HTTP серверінің мекенжайы"))
	openBrowser := flags.Bool("open-browser", false, tr(
		"открыть локальный каталог в браузере после запуска сервера",
		"open the local library in a browser after starting the server",
		"сервер іске қосылғанда жергілікті кітапхананы браузерде ашу",
	))
	apk := flags.String("apk", "", tr(
		"путь к готовому APK для загрузки с телефона",
		"path to an APK available for download from a phone",
		"телефоннан жүктеп алуға арналған APK файлының жолы",
	))
	var webHost, webCert, webKey, lanAdminFile string
	var lanWeb bool
	if command == "serve-mobile" {
		flags.BoolVar(&lanWeb, "lan-web", false, tr(
			"открыть чтение по HTTP в подключённой домашней сети",
			"enable reading over HTTP on the connected home network",
			"қосылған үй желісінде HTTP арқылы оқуға рұқсат беру",
		))
		flags.StringVar(&lanAdminFile, "lan-admin-file", "", tr(
			"закрытый файл хеша admin для HTTP домашней сети DSM (только с --lan-web, порт 17410)",
			"private admin password hash for DSM LAN HTTP (requires --lan-web, port 17410)",
			"DSM үй желісіндегі HTTP үшін жабық admin хеш файлы (--lan-web, 17410 порты)",
		))
		flags.StringVar(&webHost, "web-host", "", tr(
			"DNS-имя браузерного HTTPS",
			"DNS name for browser HTTPS",
			"браузердегі HTTPS үшін DNS атауы",
		))
		flags.StringVar(&webCert, "web-cert", "", tr(
			"файл сертификата и цепочки браузерного HTTPS",
			"certificate chain file for browser HTTPS",
			"браузердегі HTTPS сертификаттар тізбегінің файлы",
		))
		flags.StringVar(&webKey, "web-key", "", tr(
			"файл закрытого ключа браузерного HTTPS",
			"private key file for browser HTTPS",
			"браузердегі HTTPS жабық кілтінің файлы",
		))
	}
	kind := flags.String("kind", "", tr(
		"files, inpx, opds или audiobook",
		"files, inpx, opds or audiobook",
		"files, inpx, opds немесе audiobook",
	))
	path := flags.String("path", "", tr("путь к файлу или папке", "path to a file or directory", "файлдың немесе қалтаның жолы"))
	archiveRoot := flags.String("archive-root", "", tr(
		"каталог файлов книг и ZIP для INPX",
		"directory with book files and ZIP archives for INPX",
		"INPX үшін кітап файлдары мен ZIP мұрағаттарының қалтасы",
	))
	remoteURL := flags.String("url", "", tr("адрес OPDS", "OPDS address", "OPDS мекенжайы"))
	name := flags.String("name", "", tr("название источника", "source name", "дереккөз атауы"))
	id := flags.String("id", "", tr(
		"идентификатор книги или источника",
		"book or source identifier",
		"кітаптың немесе дереккөздің идентификаторы",
	))
	query := flags.String("q", "", tr("поисковый запрос", "search query", "іздеу сұрауы"))
	limit := flags.Int("limit", 30, tr("число результатов", "number of results", "нәтижелер саны"))
	lang := flags.String("language", "", tr("фильтр языка", "language filter", "тіл сүзгісі"))
	formatID := flags.String("format", "", tr(
		"фильтр формата или books/comics для export-inpx",
		"format filter or books/comics for export-inpx",
		"пішім сүзгісі немесе export-inpx үшін books/comics",
	))
	deleted := flags.Bool("include-deleted", false, tr(
		"показывать помеченные удалёнными",
		"include items marked as deleted",
		"жойылды деп белгіленген жазбаларды көрсету",
	))
	output := flags.String("output", "", tr("файл результата", "output file", "нәтиже файлы"))
	settingsFile := flags.String("from", "", tr(
		"файл настроек или резервной копии",
		"settings or backup file",
		"баптаулар немесе сақтық көшірме файлы",
	))
	preview := flags.Bool("preview", false, tr(
		"показать результат без применения изменений",
		"show the result without applying changes",
		"өзгерістерді қолданбай нәтижені көрсету",
	))
	restoreMode := flags.String("mode", "new", tr(
		"режим восстановления: new, merge или replace",
		"restore mode: new, merge or replace",
		"қалпына келтіру режимі: new, merge немесе replace",
	))
	maxPages := flags.Int("max-pages", 1, tr(
		"число последовательных страниц OPDS при сканировании",
		"number of consecutive OPDS pages to scan",
		"сканерленетін қатарлас OPDS беттерінің саны",
	))
	var registerOnly, scanAtStart bool
	var playlist, confirmOrder string
	if command == "import" {
		flags.BoolVar(&registerOnly, "register-only", false, tr(
			"сохранить источник без индексирования и копирования книг",
			"save the source without indexing or copying books",
			"дереккөзді кітаптарды индекстемей және көшірмей сақтау",
		))
		flags.StringVar(&playlist, "playlist", "", tr(
			"имя локального M3U, M3U8 или CUE внутри папки MP3",
			"name of the local M3U, M3U8 or CUE in the MP3 directory",
			"MP3 қалтасындағы жергілікті M3U, M3U8 немесе CUE атауы",
		))
		flags.StringVar(&confirmOrder, "confirm-order", "", tr(
			"значение confirmation из предпросмотра папки MP3",
			"confirmation value from the MP3 directory preview",
			"MP3 қалтасын алдын ала қараудағы confirmation мәні",
		))
	}
	if command == "serve" || command == "serve-mobile" {
		flags.BoolVar(&scanAtStart, "scan-sources", false, tr(
			"проверить включённые локальные источники в фоне",
			"scan enabled local sources in the background",
			"қосылған жергілікті дереккөздерді фондық режимде сканерлеу",
		))
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *path == "" && len(flags.Args()) > 0 {
		*path = flags.Args()[0]
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if command == "restore" {
		var targetSpecified bool
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "data" {
				targetSpecified = true
			}
		})
		if *settingsFile == "" || (!*preview && !targetSpecified) {
			return errors.New(tr(
				"укажите файл копии --from и новый каталог --data либо --preview",
				"specify the backup with --from and a new directory with --data, or use --preview",
				"сақтық көшірмені --from және жаңа қалтаны --data арқылы көрсетіңіз немесе --preview қолданыңыз",
			))
		}
		backup, err := os.Open(*settingsFile)
		if err != nil {
			return err
		}
		defer backup.Close()
		var result any
		switch {
		case *preview && targetSpecified:
			result, err = service.PreviewBackup(ctx, backup, *dataDir)
		case *preview:
			result, err = service.InspectBackup(ctx, backup)
		case *restoreMode == "new":
			result, err = service.RestoreBackup(ctx, backup, *dataDir)
		default:
			result, err = service.RestoreBackupToProfile(ctx, backup, *dataDir, service.RestoreMode(*restoreMode))
		}
		if err != nil {
			return err
		}
		return writeJSON(result, "")
	}
	if command == "export-inpx" {
		database, err := filepath.Abs(filepath.Join(*dataDir, "catalog.sqlite"))
		if err != nil {
			return err
		}
		library, err := catalog.OpenSnapshotSource(ctx, database)
		if err != nil {
			return err
		}
		defer library.Close()
		result, err := service.ExportINPX(ctx, library, *archiveRoot, *formatID, *output, *id)
		if err != nil {
			return err
		}
		return writeJSON(result, "")
	}
	if command == "backup" {
		if *output == "" {
			return errors.New(tr(
				"укажите новый файл резервной копии --output",
				"specify a new backup file with --output",
				"--output арқылы жаңа сақтық көшірме файлын көрсетіңіз",
			))
		}
		if _, err := os.Stat(filepath.Join(*dataDir, "catalog.sqlite")); err != nil {
			return fmt.Errorf(tr(
				"открытие каталога для резервной копии: %w",
				"open the catalog for backup: %w",
				"сақтық көшірме жасау үшін каталогты ашу: %w",
			), err)
		}
	}
	app, err := service.New(ctx, service.Options{DataDir: *dataDir, ConfigPath: *configPath})
	if err != nil {
		return err
	}
	defer app.Close()
	if scanAtStart {
		for _, def := range app.Config().Sources {
			if def.Enabled && def.Kind != "opds" {
				if _, err := app.ScanSource(def.ID); err != nil {
					fmt.Fprintln(os.Stderr, tr(
						"Не удалось запустить проверку источника:",
						"Could not start the source scan:",
						"Дереккөзді сканерлеу басталмады:",
					), err)
				}
			}
		}
	}
	switch command {
	case "tui":
		return runTUIWithUpdate(ctx, app, language)
	case "serve-mobile":
		certificate, err := mobilehost.LoadBrowserCertificate(webHost, webCert, webKey)
		if err != nil {
			return err
		}
		return serveMobile(ctx, app, *address, *apk, certificate, lanWeb, lanAdminFile, language)
	case "serve":
		c := app.Config()
		if *apk == "" {
			*apk = filepath.Join(app.DataDir, "programs", "LibreShelf-android-debug.apk")
		}
		if *address == "" {
			*address = c.Server.Address
		}
		host, _, err := net.SplitHostPort(*address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if *openBrowser && (ip == nil || !ip.IsLoopback()) {
			return errors.New(tr(
				"--open-browser требует локальный IP-адрес, например 127.0.0.1:0",
				"--open-browser requires a loopback IP address, such as 127.0.0.1:0",
				"--open-browser үшін 127.0.0.1:0 сияқты кері байланыс IP мекенжайы қажет",
			))
		}
		if !c.Server.AllowRemote && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New(tr(
				"внешний адрес требует server.allow_remote и токен в настройках",
				"an external address requires server.allow_remote and a token in the settings",
				"сыртқы мекенжай үшін баптауларда server.allow_remote және токен қажет",
			))
		}
		listener, err := net.Listen("tcp", *address)
		if err != nil {
			return err
		}
		newHandler := httpapi.New
		if *openBrowser {
			newHandler = httpapi.NewDesktopBrowser
		}
		server := &http.Server{Handler: httpapi.WithAndroidAPK(newHandler(app), *apk), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
		done := make(chan error, 1)
		go func() { done <- server.Serve(listener) }()
		fmt.Printf(tr(
			"Foliowake %s — http://%s\nДанные: %s\n",
			"Foliowake %s — http://%s\nData: %s\n",
			"Foliowake %s — http://%s\nДеректер: %s\n",
		), service.Version, listener.Addr(), app.DataDir)
		if *openBrowser {
			go openCatalogBrowser(ctx, "http://"+listener.Addr().String(), language)
		}
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				_ = server.Close()
				return err
			}
			return nil
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		}
	case "import":
		if *kind == "" {
			*kind = "files"
			if strings.EqualFold(filepath.Ext(*path), ".inpx") {
				*kind = "inpx"
			}
			if *remoteURL != "" {
				*kind = "opds"
			}
		}
		if *kind != "opds" && *path == "" {
			return errors.New(tr(
				"укажите --path к файлу, папке, ZIP или INPX",
				"specify --path to a file, directory, ZIP or INPX",
				"файлдың, қалтаның, ZIP немесе INPX мұрағатының жолын --path арқылы көрсетіңіз",
			))
		}
		if *path != "" {
			*path, err = filepath.Abs(*path)
			if err != nil {
				return err
			}
		}
		if *kind == "audiobook" {
			if registerOnly || *id != "" || *archiveRoot != "" {
				return errors.New(tr(
					"импорт аудиокниги создаёт одну запись, поэтому --register-only, --id и --archive-root здесь неприменимы",
					"audiobook import creates a single entry and does not support --register-only, --id or --archive-root",
					"аудиокітап импорты бір жазба жасайды және --register-only, --id немесе --archive-root параметрлерін қолданбайды",
				))
			}
			if !*preview && confirmOrder == "" {
				return errors.New(tr(
					"сначала проверьте порядок через --preview, затем передайте --confirm-order",
					"check the order with --preview, then pass --confirm-order",
					"алдымен ретін --preview арқылы тексеріңіз, содан кейін --confirm-order көрсетіңіз",
				))
			}
			if *preview {
				confirmOrder = ""
			}
			plan, imported, err := app.ImportAudiobookFolder(ctx, *path, *name, playlist, confirmOrder)
			if err != nil {
				return err
			}
			if imported == nil {
				return writeJSON(plan, *output)
			}
			return writeJSON(imported, *output)
		}
		if playlist != "" || confirmOrder != "" {
			return errors.New(tr(
				"--playlist и --confirm-order относятся к --kind audiobook",
				"--playlist and --confirm-order require --kind audiobook",
				"--playlist және --confirm-order үшін --kind audiobook қажет",
			))
		}
		if *archiveRoot != "" {
			*archiveRoot, err = filepath.Abs(*archiveRoot)
			if err != nil {
				return err
			}
		}
		if *kind == "files" && *id == "" && !registerOnly {
			imported, recognized, err := app.ImportBookPath(ctx, *path)
			if recognized {
				if err != nil {
					return err
				}
				if imported.MetadataJob != "" {
					if state, err := app.Jobs.Wait(ctx, imported.MetadataJob); err == nil && state.State == "failed" {
						imported.Warning = state.Error
					}
					if record, err := app.Catalog.Get(ctx, imported.ID); err == nil {
						imported.Record = record
					}
				}
				return writeJSON(imported, *output)
			}
		}
		if registerOnly && *id == "" {
			for _, def := range app.Config().Sources {
				if def.Kind == *kind && def.Path == *path && def.ArchiveRoot == *archiveRoot && def.URL == *remoteURL {
					return writeJSON(def, *output)
				}
			}
		}
		def, err := app.SaveSource(source.Definition{ID: *id, Kind: *kind, Name: *name, Path: *path, ArchiveRoot: *archiveRoot, URL: *remoteURL, Enabled: true, Recursive: true, IncludeDeleted: *deleted, MaxPages: *maxPages})
		if err != nil {
			return err
		}
		if registerOnly {
			return writeJSON(def, *output)
		}
		job, err := app.ScanSource(def.ID)
		if err != nil {
			return err
		}
		return waitJob(ctx, app, job, *output)
	case "scan":
		if *id == "" {
			for _, s := range app.Config().Sources {
				if s.Enabled {
					job, err := app.ScanSource(s.ID)
					if err != nil {
						return err
					}
					if err = waitJob(ctx, app, job, ""); err != nil {
						return err
					}
				}
			}
			return nil
		}
		job, err := app.ScanSource(*id)
		if err != nil {
			return err
		}
		return waitJob(ctx, app, job, *output)
	case "apply-inpx":
		if *id == "" || *path == "" {
			return errors.New(tr(
				"укажите --id существующего источника и --path к INPX",
				"specify the existing source with --id and the INPX file with --path",
				"бар дереккөзді --id және INPX файлын --path арқылы көрсетіңіз",
			))
		}
		result, err := app.OverlayINPX(ctx, *id, *path, *archiveRoot, *preview)
		if err != nil {
			return err
		}
		return writeJSON(result, *output)
	case "demo":
		job, err := app.CreateDemo()
		if err != nil {
			return err
		}
		return waitJob(ctx, app, job, *output)
	case "list":
		q := catalog.Query{Q: *query, Limit: *limit, IncludeDeleted: *deleted}
		if *lang != "" {
			q.Languages = []string{*lang}
		}
		if *formatID != "" {
			q.Formats = []string{*formatID}
		}
		value, err := app.Catalog.Search(ctx, q)
		if err != nil {
			return err
		}
		return writeJSON(value, *output)
	case "info":
		value, err := app.Catalog.Get(ctx, *id)
		if err != nil {
			return err
		}
		return writeJSON(value, *output)
	case "sources":
		return writeJSON(app.Config().Sources, *output)
	case "stats":
		value, err := app.Catalog.Stats(ctx)
		if err != nil {
			return err
		}
		return writeJSON(value, *output)
	case "inspect":
		if *path == "" {
			return errors.New(tr("укажите файл --path", "specify the file with --path", "файлды --path арқылы көрсетіңіз"))
		}
		handler, err := app.Formats.ForPath(*path)
		if err != nil {
			return err
		}
		value, err := handler.Inspect(ctx, *path)
		if err != nil {
			return err
		}
		return writeJSON(value, *output)
	case "settings":
		if *settingsFile != "" {
			data, err := os.ReadFile(*settingsFile)
			if err != nil {
				return err
			}
			value := config.Default()
			if err = json.Unmarshal(data, &value); err != nil {
				return err
			}
			if err = app.SaveSettings(value); err != nil {
				return err
			}
		}
		return writeJSON(app.Config(), *output)
	case "export-notes":
		value, err := app.Catalog.Annotations(ctx, *id, "", *query)
		if err != nil {
			return err
		}
		return writeJSON(value, *output)
	case "backup":
		result, err := app.BackupToFile(ctx, *output)
		if err != nil {
			return err
		}
		return writeJSON(result, "")
	case "verify":
		if err := app.Catalog.Integrity(ctx); err != nil {
			return err
		}
		fmt.Println(tr("Целостность каталога подтверждена", "Catalog integrity verified", "Каталогтың тұтастығы расталды"))
		return nil
	case "doctor":
		c := app.Config()
		commands := map[string]string{"pdftotext": c.PDF.TextCommand, "pdfinfo": c.PDF.InfoCommand, "pdftoppm": c.PDF.RenderCommand}
		tools := map[string]string{}
		for name, command := range commands {
			path, err := exec.LookPath(command)
			if err != nil {
				tools[name] = tr("недоступен: ", "unavailable: ", "қолжетімсіз: ") + err.Error()
			} else {
				tools[name] = path
			}
		}
		return writeJSON(map[string]any{"version": service.Version, "data": app.DataDir, "pdf": tools, "formats": []string{"fb2", "epub", "txt", "pdf"}, "sources": []string{"files", "inpx", "opds"}, "catalog_error": errorText(app.Catalog.Integrity(ctx))}, *output)
	default:
		return fmt.Errorf(tr(
			"неизвестная команда %q; используйте libreshelf help",
			"unknown command %q. Use libreshelf help",
			"белгісіз пәрмен %q. libreshelf help пәрменін қолданыңыз",
		), command)
	}
}

func waitJob(ctx context.Context, app *service.App, job jobs.Snapshot, output string) error {
	value, err := app.Jobs.Wait(ctx, job.ID)
	if err != nil {
		return err
	}
	if err = writeJSON(value, output); err != nil {
		return err
	}
	if value.State == "failed" {
		return errors.New(value.Error)
	}
	if value.State == "cancelled" {
		return context.Canceled
	}
	return nil
}
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
func writeJSON(value any, path string) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func usage(output io.Writer, language cliLanguage) {
	fmt.Fprintln(output, language.tr(
		"Foliowake — локальная библиотека и ридер",
		"Foliowake — local library and reader",
		"Foliowake — жергілікті кітапхана және оқу құралы",
	))
	fmt.Fprintln(output, `
  libreshelf tui   --data DIR
  libreshelf serve --data DIR [--addr 127.0.0.1:7410] [--open-browser]
  libreshelf serve-mobile --data DIR [--addr 0.0.0.0:7410] [--lan-web] [--apk FILE]
                        [--web-host NAME --web-cert CERT.pem --web-key KEY.pem]
                        [--lan-admin-file FILE]
  libreshelf lan-admin-password < PASSWORD_FILE
  libreshelf demo  --data DIR
  libreshelf import --data DIR --path COLLECTION.inpx --archive-root BOOKS_DIR
  libreshelf import --data DIR --path BOOK_OR_DIRECTORY [--register-only]
  libreshelf import --data DIR --kind opds --url https://example.org/opds
  libreshelf scan --data DIR [--id SOURCE_ID]
  libreshelf apply-inpx --data DIR --id SOURCE_ID --path COLLECTION.inpx [--archive-root DIR] [--preview]
  libreshelf list --data DIR --q QUERY [--language ru] [--format epub]
  libreshelf info --data DIR --id BOOK_ID
  libreshelf inspect --path BOOK
  libreshelf sources|stats|doctor|verify --data DIR
  libreshelf check-update [--download DIR [--verify-provenance] | --stage DIR [--data PROFILE] | --install --data PROFILE]
  libreshelf settings --data DIR [--from settings.json] [--output file.json]
  libreshelf export-notes --data DIR [--id BOOK_ID] [--output notes.json]
  libreshelf export-inpx --data DIR --archive-root BOOKS_DIR --format books|comics --output FILE.inpx [--id SOURCE_ID]
  libreshelf backup --data DIR --output backup.json
  libreshelf restore --from backup.json --preview
  libreshelf restore --from backup.json --data NEW_DIR
  libreshelf restore --from backup.json --preview --data CLOSED_PROFILE
  libreshelf restore --from backup.json --mode merge|replace --data CLOSED_PROFILE`)
	fmt.Fprintln(output)
	fmt.Fprintln(output, folioInkHelp(language))
	fmt.Fprintln(output, language.tr(
		"Флаг --scan-sources запускает фоновое индексирование источников сервера.\n"+
			"GUI MyGo собирается из apps/desktop. Все параметры сохраняются в settings.json.\n"+
			"Флаг --data выбирает общий каталог GUI, TUI и сервера.",
		"The --scan-sources flag starts background indexing of server sources.\n"+
			"Build the MyGo GUI from apps/desktop. Settings are saved in settings.json.\n"+
			"The --data flag selects the shared data directory for the GUI, TUI and server.",
		"--scan-sources жалаушасы сервер дереккөздерін фондық режимде индекстеуді бастайды.\n"+
			"MyGo графикалық интерфейсі apps/desktop бумасынан құрастырылады. Баптаулар settings.json файлында сақталады.\n"+
			"--data жалаушасы графикалық интерфейске, TUI мен серверге ортақ деректер қалтасын таңдайды.",
	))
}
