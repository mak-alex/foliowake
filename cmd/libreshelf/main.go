// Команда libreshelf предоставляет сервер, TUI и средства управления локальной коллекцией.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
		fmt.Fprintln(os.Stderr, "Foliowake:", err)
		os.Exit(1)
	}
}

func run() error {
	command := "tui"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	if command == "version" {
		fmt.Println("Foliowake", service.Version)
		return nil
	}
	if command == "check-update" {
		return checkUpdate(args)
	}
	if command == "help" {
		usage()
		return nil
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	dataDir := flags.String("data", service.DefaultDataDir(), "каталог базы, настроек и кэша")
	configPath := flags.String("config", "", "путь к settings.json")
	address := flags.String("addr", "", "адрес HTTP-сервера")
	openBrowser := flags.Bool("open-browser", false, "открыть локальный каталог в браузере после запуска сервера")
	apk := flags.String("apk", "", "путь к готовому APK для загрузки с телефона")
	var webHost, webCert, webKey string
	var lanWeb bool
	if command == "serve-mobile" {
		flags.BoolVar(&lanWeb, "lan-web", false, "открыть чтение по HTTP в подключённой домашней сети")
		flags.StringVar(&webHost, "web-host", "", "DNS-имя браузерного HTTPS")
		flags.StringVar(&webCert, "web-cert", "", "файл сертификата и цепочки браузерного HTTPS")
		flags.StringVar(&webKey, "web-key", "", "файл закрытого ключа браузерного HTTPS")
	}
	kind := flags.String("kind", "", "files, inpx, opds или audiobook")
	path := flags.String("path", "", "путь к файлу или папке")
	archiveRoot := flags.String("archive-root", "", "каталог файлов книг и ZIP для INPX")
	remoteURL := flags.String("url", "", "адрес OPDS")
	name := flags.String("name", "", "название источника")
	id := flags.String("id", "", "идентификатор книги или источника")
	query := flags.String("q", "", "поисковый запрос")
	limit := flags.Int("limit", 30, "число результатов")
	lang := flags.String("language", "", "фильтр языка")
	formatID := flags.String("format", "", "фильтр формата или books/comics для export-inpx")
	deleted := flags.Bool("include-deleted", false, "показывать помеченные удалёнными")
	output := flags.String("output", "", "файл результата")
	settingsFile := flags.String("from", "", "файл настроек или резервной копии")
	preview := flags.Bool("preview", false, "показать результат без применения изменений")
	restoreMode := flags.String("mode", "new", "режим восстановления: new, merge или replace")
	maxPages := flags.Int("max-pages", 1, "число последовательных страниц OPDS при сканировании")
	var registerOnly, scanAtStart bool
	var playlist, confirmOrder string
	if command == "import" {
		flags.BoolVar(&registerOnly, "register-only", false, "сохранить источник без индексирования и копирования книг")
		flags.StringVar(&playlist, "playlist", "", "имя локального M3U, M3U8 или CUE внутри папки MP3")
		flags.StringVar(&confirmOrder, "confirm-order", "", "значение confirmation из предпросмотра папки MP3")
	}
	if command == "serve" || command == "serve-mobile" {
		flags.BoolVar(&scanAtStart, "scan-sources", false, "проверить включённые локальные источники в фоне")
	}
	if err := flags.Parse(args); err != nil {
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
			return errors.New("укажите файл копии --from и новый каталог --data либо --preview")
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
			return errors.New("укажите новый файл резервной копии --output")
		}
		if _, err := os.Stat(filepath.Join(*dataDir, "catalog.sqlite")); err != nil {
			return fmt.Errorf("открытие каталога для резервной копии: %w", err)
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
					fmt.Fprintln(os.Stderr, "Не удалось запустить проверку источника:", err)
				}
			}
		}
	}
	switch command {
	case "tui":
		return runTUIWithUpdate(ctx, app)
	case "serve-mobile":
		certificate, err := mobilehost.LoadBrowserCertificate(webHost, webCert, webKey)
		if err != nil {
			return err
		}
		return serveMobile(ctx, app, *address, *apk, certificate, lanWeb)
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
			return errors.New("--open-browser требует локальный IP-адрес, например 127.0.0.1:0")
		}
		if !c.Server.AllowRemote && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("внешний адрес требует server.allow_remote и токен в настройках")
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
		fmt.Printf("Foliowake %s — http://%s\nДанные: %s\n", service.Version, listener.Addr(), app.DataDir)
		if *openBrowser {
			go openCatalogBrowser(ctx, "http://"+listener.Addr().String())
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
			return errors.New("укажите --path к файлу, папке, ZIP или INPX")
		}
		if *path != "" {
			*path, err = filepath.Abs(*path)
			if err != nil {
				return err
			}
		}
		if *kind == "audiobook" {
			if registerOnly || *id != "" || *archiveRoot != "" {
				return errors.New("импорт аудиокниги создаёт одну запись, поэтому --register-only, --id и --archive-root здесь неприменимы")
			}
			if !*preview && confirmOrder == "" {
				return errors.New("сначала проверьте порядок через --preview, затем передайте --confirm-order")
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
			return errors.New("--playlist и --confirm-order относятся к --kind audiobook")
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
			return errors.New("укажите --id существующего источника и --path к INPX")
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
			return errors.New("укажите файл --path")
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
		fmt.Println("Целостность каталога подтверждена")
		return nil
	case "doctor":
		c := app.Config()
		commands := map[string]string{"pdftotext": c.PDF.TextCommand, "pdfinfo": c.PDF.InfoCommand, "pdftoppm": c.PDF.RenderCommand}
		tools := map[string]string{}
		for name, command := range commands {
			path, err := exec.LookPath(command)
			if err != nil {
				tools[name] = "недоступен: " + err.Error()
			} else {
				tools[name] = path
			}
		}
		return writeJSON(map[string]any{"version": service.Version, "data": app.DataDir, "pdf": tools, "formats": []string{"fb2", "epub", "txt", "pdf"}, "sources": []string{"files", "inpx", "opds"}, "catalog_error": errorText(app.Catalog.Integrity(ctx))}, *output)
	default:
		return fmt.Errorf("неизвестная команда %q; используйте libreshelf help", command)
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

func usage() {
	fmt.Println(`Foliowake — локальная библиотека и ридер

  libreshelf tui   --data DIR
  libreshelf serve --data DIR [--addr 127.0.0.1:7410] [--open-browser]
  libreshelf serve-mobile --data DIR [--addr 0.0.0.0:7410] [--lan-web] [--apk FILE]
                        [--web-host NAME --web-cert CERT.pem --web-key KEY.pem]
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
  libreshelf restore --from backup.json --mode merge|replace --data CLOSED_PROFILE

Флаг --scan-sources запускает фоновое индексирование источников сервера.
GUI MyGo собирается из apps/desktop. Все параметры сохраняются в settings.json.
Флаг --data выбирает общий каталог GUI, TUI и сервера.`)
}
