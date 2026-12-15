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

func checkUpdate(args []string, language cliLanguage) error {
	tr := language.tr
	flags := flag.NewFlagSet("check-update", flag.ContinueOnError)
	directory := flags.String("download", "", tr(
		"существующий каталог для сохранения проверенного архива",
		"existing directory for the verified archive",
		"тексерілген мұрағатты сақтауға арналған бар қалта",
	))
	stage := flags.String("stage", "", tr(
		"существующий каталог для подготовки выпуска с проверкой происхождения",
		"existing directory to prepare a release after verifying its provenance",
		"шығу тегін тексеріп, шығарылымды дайындауға арналған бар қалта",
	))
	install := flags.Bool("install", false, tr(
		"установить проверенный переносимый выпуск с сохранением снимка профиля",
		"install the verified portable release and save a profile snapshot",
		"профильдің көшірмесін сақтап, тексерілген тасымалды шығарылымды орнату",
	))
	profile := flags.String("data", "", tr(
		"явный каталог закрытого профиля для --stage или --install",
		"explicit directory of the closed profile for --stage or --install",
		"--stage немесе --install үшін жабық профильдің нақты қалтасы",
	))
	provenance := flags.Bool("verify-provenance", false, tr(
		"проверить происхождение архива с помощью GitHub CLI",
		"verify archive provenance with GitHub CLI",
		"мұрағаттың шығу тегін GitHub CLI арқылы тексеру",
	))
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), tr(
			"foliowake check-update — проверить стабильную версию и обновить переносимую сборку.",
			"foliowake check-update — check the stable version and update a portable build.",
			"foliowake check-update — тұрақты нұсқаны тексеру және тасымалды жинақты жаңарту.",
		))
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(tr(
			"команда check-update не принимает аргументы",
			"check-update does not accept positional arguments",
			"check-update пәрмені позициялық аргументтерді қабылдамайды",
		))
	}
	if *install && (*stage != "" || *directory != "" || *provenance) {
		return errors.New(tr(
			"--install уже включает скачивание, проверку происхождения и подготовку выпуска",
			"--install already downloads the release, verifies its provenance and prepares it",
			"--install шығарылымды жүктеп алуды, шығу тегін тексеруді және дайындауды қамтиды",
		))
	}
	if *stage != "" && (*directory != "" || *provenance) {
		return errors.New(tr(
			"--stage уже включает скачивание и проверку происхождения",
			"--stage already downloads the release and verifies its provenance",
			"--stage шығарылымды жүктеп алуды және шығу тегін тексеруді қамтиды",
		))
	}
	if *provenance && *directory == "" {
		return errors.New(tr(
			"для --verify-provenance укажите --download DIR",
			"specify --download DIR with --verify-provenance",
			"--verify-provenance үшін --download DIR көрсетіңіз",
		))
	}
	var prepareRecovery bool
	flags.Visit(func(option *flag.Flag) { prepareRecovery = prepareRecovery || option.Name == "data" })
	var installDir string
	if *install {
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
			return errors.New(tr(
				"установка обновления доступна на macOS, Linux и Windows",
				"updates can be installed on macOS, Linux and Windows",
				"жаңартуды macOS, Linux және Windows жүйелерінде орнатуға болады",
			))
		}
		if strings.TrimSpace(*profile) == "" {
			return errors.New(tr(
				"для --install укажите --data PROFILE",
				"specify --data PROFILE with --install",
				"--install үшін --data PROFILE көрсетіңіз",
			))
		}
		path, err := filepath.Abs(*profile)
		if err != nil {
			return err
		}
		*profile = path
		installDir, err = portableUpdateInstallDir(language)
		if err != nil {
			return err
		}
	} else if prepareRecovery {
		if *stage == "" {
			return errors.New(tr(
				"для --data укажите --stage DIR или --install",
				"specify --stage DIR or --install with --data",
				"--data үшін --stage DIR немесе --install көрсетіңіз",
			))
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
	fmt.Printf(tr(
		"Текущая версия Foliowake: %s\nПоследний стабильный выпуск: %s\n",
		"Current Foliowake version: %s\nLatest stable release: %s\n",
		"Foliowake ағымдағы нұсқасы: %s\nСоңғы тұрақты шығарылым: %s\n",
	), service.Version, result.Version)
	if !result.Newer {
		fmt.Println(tr("Обновлений нет.", "You’re up to date.", "Жаңарту жоқ."))
		return nil
	}
	if result.Notes != "" {
		fmt.Printf(tr("\nЧто изменилось\n%s\n", "\nWhat’s new\n%s\n", "\nНе өзгерді\n%s\n"), result.Notes)
	}
	fmt.Printf(tr("\nВыпуск: %s\n", "\nRelease: %s\n", "\nШығарылым: %s\n"), result.URL)
	if result.Package == nil {
		message := tr(
			"Для этой системы в выпуске нет совместимого переносимого архива.",
			"This release has no compatible portable archive for this system.",
			"Бұл шығарылымда жүйеңізге сай тасымалды мұрағат жоқ.",
		)
		if *directory != "" || *stage != "" || *install {
			return errors.New(message)
		}
		fmt.Println(message)
		return nil
	}
	fmt.Printf(tr(
		"Переносимый архив: %s (%d байт)\nСкачать: %s\nSHA-256: %s\n",
		"Portable archive: %s (%d B)\nDownload: %s\nSHA-256: %s\n",
		"Тасымалды мұрағат: %s (%d байт)\nЖүктеп алу: %s\nSHA-256: %s\n",
	),
		result.Package.Name, result.Package.Size, result.Package.URL, result.Package.SHA256)
	if *install {
		return installPortableUpdate(ctx, installDir, *profile, result, language)
	}
	if *stage != "" {
		fmt.Fprintln(os.Stderr, tr(
			"Скачиваем архив, проверяем происхождение и распаковываем выпуск…",
			"Downloading the archive, verifying provenance and extracting the release…",
			"Мұрағат жүктеліп, шығу тегі тексеріліп, шығарылым ашылып жатыр…",
		))
		path, err := releaseupdate.StageVerified(ctx, result, *stage)
		if err != nil {
			return err
		}
		fmt.Printf(tr("Выпуск подготовлен: %s\n", "Release prepared: %s\n", "Шығарылым дайын: %s\n"), path)
		if prepareRecovery {
			recovery := filepath.Join(filepath.Dir(path), "recovery-profile")
			fmt.Fprintln(os.Stderr, tr(
				"Подготавливаем снимок закрытого профиля…",
				"Preparing a snapshot of the closed profile…",
				"Жабық профильдің көшірмесі дайындалып жатыр…",
			))
			if err := service.PrepareUpdateRecovery(ctx, *profile, recovery); err != nil {
				return fmt.Errorf(tr("снимок профиля: %w", "profile snapshot: %w", "профиль көшірмесі: %w"), err)
			}
			fmt.Printf(tr("Снимок профиля сохранён: %s\n", "Profile snapshot saved: %s\n", "Профиль көшірмесі сақталды: %s\n"), recovery)
		}
	}
	if *directory != "" {
		download := releaseupdate.Download
		message := tr(
			"Скачиваем архив и проверяем SHA-256…",
			"Downloading the archive and verifying SHA-256…",
			"Мұрағат жүктеліп, SHA-256 хэші тексеріліп жатыр…",
		)
		if *provenance {
			download = releaseupdate.DownloadVerified
			message = tr(
				"Скачиваем архив и проверяем SHA-256 и происхождение…",
				"Downloading the archive and verifying SHA-256 and provenance…",
				"Мұрағат жүктеліп, SHA-256 хэші мен шығу тегі тексеріліп жатыр…",
			)
		}
		fmt.Fprintln(os.Stderr, message)
		path, err := download(ctx, result, *directory)
		if err != nil {
			return err
		}
		fmt.Printf(tr("Проверенный архив сохранён: %s\n", "Verified archive saved: %s\n", "Тексерілген мұрағат сақталды: %s\n"), path)
	}
	return nil
}

func portableUpdateInstallDir(language cliLanguage) (string, error) {
	tr := language.tr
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
		return "", fmt.Errorf(tr(
			"запустите %s из переносимой сборки",
			"run %s from a portable build",
			"%s файлын тасымалды жинақтан іске қосыңыз",
		), name)
	}
	return filepath.Dir(executable), nil
}

func runTUIWithUpdate(ctx context.Context, app *service.App, language cliLanguage) error {
	preferred := func(value string) cliLanguage {
		switch cliLanguage(value) {
		case "ru", "en", "kk":
			return cliLanguage(value)
		default:
			return language
		}
	}
	selection, err := tui.RunWithUpdate(ctx, app, func() (string, error) {
		directory, err := portableUpdateInstallDir(preferred(app.Config().Appearance.Language))
		if err != nil {
			return "", err
		}
		return directory, app.CheckPortableUpdateLayout(directory)
	}, func(preference, ru, en, kk string) string {
		return preferred(preference).tr(ru, en, kk)
	})
	if err != nil || selection == nil {
		return err
	}
	language = preferred(app.Config().Appearance.Language)
	tr := language.tr
	if err := app.Close(); err != nil {
		return fmt.Errorf(tr(
			"не удалось закрыть профиль перед обновлением: %w",
			"could not close the profile before updating: %w",
			"жаңарту алдында профиль жабылмады: %w",
		), err)
	}
	if err := installPortableUpdate(ctx, selection.Directory, app.DataDir, selection.Release, language); err != nil {
		return fmt.Errorf(tr(
			"обновление не завершено: %w\nПовторите проверку из TUI или через check-update",
			"update failed: %w\nRetry from the TUI or with check-update",
			"жаңарту аяқталмады: %w\nTUI немесе check-update арқылы қайталаңыз",
		), err)
	}
	return nil
}

func installPortableUpdate(ctx context.Context, installDir, profile string, release releaseupdate.Result, language cliLanguage) error {
	tr := language.tr
	fmt.Fprintln(os.Stderr, tr(
		"Подготавливаем проверенный выпуск и снимок закрытого профиля…",
		"Preparing the verified release and a snapshot of the closed profile…",
		"Тексерілген шығарылым мен жабық профильдің көшірмесі дайындалып жатыр…",
	))
	updated, err := service.ActivatePortableUpdate(ctx, installDir, profile, release)
	if err != nil {
		return err
	}
	fmt.Printf(tr(
		"Установлен Foliowake %s: %s\nПредыдущая сборка: %s\nСнимок профиля: %s\n",
		"Installed Foliowake %s: %s\nPrevious build: %s\nProfile snapshot: %s\n",
		"Foliowake %s орнатылды: %s\nАлдыңғы жинақ: %s\nПрофиль көшірмесі: %s\n",
	),
		release.Version, updated.Install, updated.PreviousInstall, updated.RecoveryProfile)
	if updated.Install != installDir {
		fmt.Printf(tr(
			"Терминальная версия: %s\nЗапускайте её с командой tui --data и тем же профилем: %s\n",
			"Terminal version: %s\nRun it with tui --data and the same profile: %s\n",
			"Терминал нұсқасы: %s\nОны tui --data пәрменімен және сол профильмен іске қосыңыз: %s\n",
		),
			filepath.Join(updated.Install, service.PortableUpdateExecutableName()), profile)
	}
	return nil
}
