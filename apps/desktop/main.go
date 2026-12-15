// Command desktop запускает настоящую оболочку MyGo с общим прикладным ядром.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"libreshelf/httpapi"
	"libreshelf/mobilehost"
	"libreshelf/service"
	"libreshelf/web"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == desktopInstallWorkerArg {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		executable, err := os.Executable()
		if err == nil {
			err = runDesktopInstallWorker(ctx, os.Stdin, executable)
		}
		if err != nil {
			log.Print(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == desktopCrashMonitorArg {
		if err := captureDesktopCrash(os.Stdin, os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	dataDir := flag.String("data-dir", "", "Каталог пользовательских данных")
	configPath := flag.String("config", "", "Путь к файлу настроек")
	bookID := flag.String("book-id", "", "Идентификатор книги для открытия")
	page := flag.Int("page", 0, "Физическая страница PDF, начиная с единицы")
	mobileAddress := flag.String("mobile-listen", "0.0.0.0:7410", "Адрес доступа с телефона, пустое значение отключает автозапуск")
	apk := flag.String("apk", "", "Путь к готовому APK для загрузки с телефона")
	installReady := flag.String("foliowake-install-ready", "", "Идентификатор запуска после обновления")
	version := flag.Bool("version", false, "Показать версию")
	flag.Parse()
	if *version {
		fmt.Println("Foliowake", service.Version, "· MyGo v0.7.4")
		return
	}
	if *installReady != "" && !validDesktopLaunchTicket(*installReady) {
		log.Print("Неверный идентификатор запуска после обновления")
		os.Exit(1)
	}
	launch, err := mobilehost.ReaderLaunchQuery(*bookID, *page)
	var mobile netip.AddrPort
	if err == nil && *mobileAddress != "" {
		mobile, err = netip.ParseAddrPort(*mobileAddress)
	}
	if err == nil {
		err = run(*dataDir, *configPath, launch, mobile, *apk, *installReady, flag.NFlag() == 0)
	}
	if err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

type mobileServerControls interface {
	BookURL(string) (string, error)
	DeviceInviteQR(string) (map[string]string, error)
	InviteQR(string) (map[string]string, error)
	OwnerQR() (map[string]string, error)
	Start(string, int) (mobilehost.Status, error)
	Status() mobilehost.Status
	Stop() mobilehost.Status
}

// mobileServerIPC ограничивает доступ из веб-интерфейса методами управления сервером.
type mobileServerIPC struct{ mobileServerControls }

// run ограничивает слушатель loopback-интерфейсом и закрывает ресурсы после оконного цикла.
func run(dataDir, configPath string, launch url.Values, mobileAddress netip.AddrPort, apk, installReady string, defaultLaunch bool) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	mygo.App.SetName("Foliowake")
	// Системный запуск ссылки передаёт URL, а явный запуск CLI сохраняет свои флаги.
	if defaultLaunch && runtime.GOOS != "darwin" {
		if !mygo.App.RequestSingleInstanceLock() {
			return nil
		}
		if err := mygo.App.RegisterURLScheme("libreshelf"); err != nil {
			log.Print("Системный обработчик ссылок Foliowake недоступен")
		}
	}
	if dataDir == "" {
		dataDir = service.DefaultDataDir()
	}
	if err := startDesktopCrashMonitor(dataDir); err != nil {
		log.Print("Диагностика аварийного завершения недоступна.")
	}
	settingsPath := configPath
	if settingsPath == "" {
		settingsPath = filepath.Join(dataDir, "settings.json")
	}
	_, settingsErr := os.Stat(settingsPath)
	app, err := service.New(ctx, service.Options{DataDir: dataDir, ConfigPath: configPath})
	if err != nil {
		return fmt.Errorf("открытие библиотеки: %w", err)
	}
	defer app.Close()
	if apk == "" {
		apk = filepath.Join(app.DataDir, "programs", "LibreShelf-android-debug.apk")
	}
	mobile := mobilehost.New(ctx, app, apk, nil)
	defer mobile.Close()
	if mobileAddress.IsValid() {
		if _, err := mobile.Start(mobileAddress.Addr().String(), int(mobileAddress.Port())); err != nil {
			log.Print(err)
		}
	}
	mygo.BindAs("MobileServer", mobileServerIPC{mobile})
	mygo.BindAs("DesktopCrash", &desktopCrash{dataDir: app.DataDir})
	update := newDesktopUpdate(ctx, app.DataDir, configPath, apk, installReady, mobile.ListenAddress, app.CheckPortableUpdateLayout)
	defer update.close()
	mygo.BindAs("DesktopUpdate", update)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("локальный транспорт: %w", err)
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	startURL := origin + "/"
	if len(launch) > 0 {
		startURL += "?" + launch.Encode()
	}
	server := &http.Server{
		Handler:           httpapi.WithAndroidAPK(httpapi.NewLoopback(app), apk),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	var shutdown sync.Once
	stop := func() {
		shutdown.Do(func() {
			cancel()
			deadline, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			if err := server.Shutdown(deadline); err != nil {
				_ = server.Close()
			}
		})
	}
	defer stop()
	serverResult := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serverResult <- err
		if err != nil {
			cancel()
		}
	}()
	mygo.App.SetVersion(service.Version)
	mygo.App.SetPath(mygo.PathUserData, filepath.Join(app.DataDir, "desktop"))
	mygo.App.SetPath(mygo.PathCache, filepath.Join(app.DataDir, "cache", "desktop"))
	var window *mygo.Window
	mygo.App.OnOpenURL(func(raw string) {
		fragment := web.AnnotationLinkFragment(raw)
		if fragment == "" {
			return
		}
		target := origin + "/" + fragment
		if window == nil {
			startURL = target
			return
		}
		if err := window.Page().LoadURL(target); err != nil {
			log.Print("Не удалось открыть ссылку на заметку")
			return
		}
		window.Show()
		window.Focus()
	})
	mygo.App.WhenReady(func() {
		preload := ""
		if settingsErr == nil {
			preload = fmt.Sprintf("window.foliowakeStartupLanguage = %q", app.Config().Appearance.Language)
		}
		window = mygo.NewWindow(mygo.WindowOptions{
			Title: "Foliowake", URL: startURL, Width: 1550, Height: 980,
			MinWidth: 420, MinHeight: 520, StateKey: "main",
			Page: mygo.PageOptions{TrustedOrigins: []string{origin}, Autoplay: mygo.AutoplayAllow, PreloadScript: preload},
		})
		icon := web.AppIcon()
		if runtime.GOOS == "darwin" {
			_ = mygo.App.Dock.SetIcon(icon)
		} else {
			_ = window.SetIcon(icon)
		}
		// Внешняя ссылка открывается системным обработчиком, сохраняя локальное окно.
		window.Page().OnWillNavigate(func(event *mygo.NavigateEvent) {
			// WebKitGTK передаёт загрузку встроенного документа главы как навигацию главного окна.
			if runtime.GOOS == "linux" && event.URL == "about:srcdoc" {
				return
			}
			u, err := url.Parse(event.URL)
			if err != nil {
				event.PreventDefault()
				return
			}
			if u.Scheme+"://"+u.Host != origin {
				event.PreventDefault()
				if event.UserInitiated && (u.Scheme == "http" || u.Scheme == "https") {
					go func() { _ = mygo.Shell.OpenExternal(u.String()) }()
				}
			}
		})
		setupDesktopLauncher(ctx, app, window, mobile.BookURL)
		if installReady != "" {
			window.Show()
			if window.IsVisible() {
				close(update.windowShown)
			}
		}
	})
	go func() {
		<-ctx.Done()
		mygo.App.Quit()
	}()
	loopErr := mygo.App.Run()
	stop()
	serveErr := <-serverResult
	return errors.Join(loopErr, serveErr)
}
