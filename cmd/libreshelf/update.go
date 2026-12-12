package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
	"libreshelf/tui"
)

func checkUpdate(args []string) error {
	flags := flag.NewFlagSet("check-update", flag.ContinueOnError)
	directory := flags.String("download", "", "существующий каталог для сохранения проверенного архива")
	stage := flags.String("stage", "", "существующий каталог для подготовки выпуска с проверкой происхождения")
	install := flags.Bool("install", false, "установить проверенный переносимый выпуск с сохранением снимка профиля")
	profile := flags.String("data", "", "явный каталог закрытого профиля для --stage или --install")
	provenance := flags.Bool("verify-provenance", false, "проверить происхождение архива с помощью GitHub CLI")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "foliowake check-update — проверить стабильную версию и обновить переносимую сборку.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("команда check-update не принимает аргументы")
	}
	if *install && (*stage != "" || *directory != "" || *provenance) {
		return errors.New("--install уже включает скачивание, проверку происхождения и подготовку выпуска")
	}
	if *stage != "" && (*directory != "" || *provenance) {
		return errors.New("--stage уже включает скачивание и проверку происхождения")
	}
	if *provenance && *directory == "" {
		return errors.New("для --verify-provenance укажите --download DIR")
	}
	var prepareRecovery bool
	flags.Visit(func(option *flag.Flag) { prepareRecovery = prepareRecovery || option.Name == "data" })
	var installDir string
	if *install {
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
			return errors.New("установка обновления доступна на macOS, Linux и Windows")
		}
		if strings.TrimSpace(*profile) == "" {
			return errors.New("для --install укажите --data PROFILE")
		}
		path, err := filepath.Abs(*profile)
		if err != nil {
			return err
		}
		*profile = path
		installDir, err = portableUpdateInstallDir()
		if err != nil {
			return err
		}
	} else if prepareRecovery {
		if *stage == "" {
			return errors.New("для --data укажите --stage DIR или --install")
		}
		parent, err := service.UpdateRecoveryParent(*profile, *stage)
		if err != nil {
			return err
		}
		*stage = parent
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, err := releaseupdate.Check(ctx, service.Version)
	if err != nil {
		return err
	}
	fmt.Printf("Текущая версия Foliowake: %s\nПоследний стабильный выпуск: %s\n", service.Version, result.Version)
	if !result.Newer {
		fmt.Println("Обновлений нет.")
		return nil
	}
	if result.Notes != "" {
		fmt.Printf("\nЧто изменилось\n%s\n", result.Notes)
	}
	fmt.Printf("\nВыпуск: %s\n", result.URL)
	if result.Package == nil {
		message := "Для этой системы в выпуске нет совместимого переносимого архива."
		if *directory != "" || *stage != "" || *install {
			return errors.New(message)
		}
		fmt.Println(message)
		return nil
	}
	fmt.Printf("Переносимый архив: %s (%d байт)\nСкачать: %s\nSHA-256: %s\n",
		result.Package.Name, result.Package.Size, result.Package.URL, result.Package.SHA256)
	if *install {
		return installPortableUpdate(ctx, installDir, *profile, result)
	}
	if *stage != "" {
		fmt.Fprintln(os.Stderr, "Скачиваем архив, проверяем происхождение и распаковываем выпуск…")
		path, err := releaseupdate.StageVerified(ctx, result, *stage)
		if err != nil {
			return err
		}
		fmt.Printf("Выпуск подготовлен: %s\n", path)
		if prepareRecovery {
			recovery := filepath.Join(filepath.Dir(path), "recovery-profile")
			fmt.Fprintln(os.Stderr, "Подготавливаем снимок закрытого профиля…")
			if err := service.PrepareUpdateRecovery(ctx, *profile, recovery); err != nil {
				return fmt.Errorf("снимок профиля: %w", err)
			}
			fmt.Printf("Снимок профиля сохранён: %s\n", recovery)
		}
	}
	if *directory != "" {
		download := releaseupdate.Download
		message := "Скачиваем архив и проверяем SHA-256…"
		if *provenance {
			download = releaseupdate.DownloadVerified
			message = "Скачиваем архив и проверяем SHA-256 и происхождение…"
		}
		fmt.Fprintln(os.Stderr, message)
		path, err := download(ctx, result, *directory)
		if err != nil {
			return err
		}
		fmt.Printf("Проверенный архив сохранён: %s\n", path)
	}
	return nil
}

func portableUpdateInstallDir() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	name := service.PortableUpdateExecutableName()
	if filepath.Base(executable) != name && !(runtime.GOOS == "windows" && strings.EqualFold(filepath.Base(executable), name)) {
		return "", fmt.Errorf("запустите %s из переносимой сборки", name)
	}
	return filepath.Dir(executable), nil
}

func runTUIWithUpdate(ctx context.Context, app *service.App) error {
	selection, err := tui.RunWithUpdate(ctx, app, func() (string, error) {
		directory, err := portableUpdateInstallDir()
		if err != nil {
			return "", err
		}
		return directory, app.CheckPortableUpdateLayout(directory)
	})
	if err != nil || selection == nil {
		return err
	}
	if err := app.Close(); err != nil {
		return fmt.Errorf("не удалось закрыть профиль перед обновлением: %w", err)
	}
	if err := installPortableUpdate(ctx, selection.Directory, app.DataDir, selection.Release); err != nil {
		return fmt.Errorf("обновление не завершено: %w\nПовторите проверку из TUI или через check-update", err)
	}
	return nil
}

func installPortableUpdate(ctx context.Context, installDir, profile string, release releaseupdate.Result) error {
	fmt.Fprintln(os.Stderr, "Подготавливаем проверенный выпуск и снимок закрытого профиля…")
	updated, err := service.ActivatePortableUpdate(ctx, installDir, profile, release)
	if err != nil {
		return err
	}
	fmt.Printf("Установлен Foliowake %s: %s\nПредыдущая сборка: %s\nСнимок профиля: %s\n",
		release.Version, updated.Install, updated.PreviousInstall, updated.RecoveryProfile)
	if updated.Install != installDir {
		fmt.Printf("Терминальная версия: %s\nЗапускайте её с командой tui --data и тем же профилем: %s\n",
			filepath.Join(updated.Install, service.PortableUpdateExecutableName()), profile)
	}
	return nil
}
