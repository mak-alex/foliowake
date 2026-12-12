# Установка Foliowake

Пакеты выпуска имеют имя `foliowake-<версия>-<платформа>.zip`. Каждый архив содержит приложение для указанной архитектуры, краткие инструкции и сведения о сборке. Список контрольных сумм `SHA256SUMS` находится рядом с архивами.

| Пакет | Система | Что запускать |
| --- | --- | --- |
| `darwin-arm64` | macOS, Apple Silicon | `Foliowake.app` |
| `windows-amd64` | 64-битная Windows на Intel / AMD | `Foliowake.exe` |
| `windows-arm64` | Windows на ARM64 | `Foliowake.exe` |
| `windows-386` | 32-битная Windows | `Foliowake.cmd` и браузер |
| `linux-amd64` | 64-битный Linux на Intel / AMD | `foliowake-desktop` |
| `linux-arm64` | Linux на ARM64 | `foliowake-desktop` |
| `linux-386` | 32-битный Linux на Intel / AMD | `start-foliowake` и браузер |
| `linux-armv7` | 32-битный Linux на ARMv7 | `start-foliowake` и браузер |

В каждом архиве есть CLI и терминальный интерфейс. Запускайте `foliowake` в Linux и macOS или `foliowake-cli.exe` в Windows. Профиль создаётся при первом запуске. Книги добавляются из своей коллекции или из встроенной демоколлекции. Голоса устанавливаются отдельно.

## Настольное окно

**macOS.** Распакуйте архив в Finder и откройте `Foliowake.app`. Приложение использует системный WKWebView. Пакет подписан локальной подписью, Apple Developer ID и нотарификация для этой сборки не применялись. При предупреждении проверьте источник файла и контрольную сумму. [Проверка загруженных приложений в macOS](https://support.apple.com/en-us/102445)

**Windows.** Извлеките все файлы архива перед запуском. На x86‑64 и ARM64 нужен Microsoft Edge WebView2 Runtime. [Установка WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/#download)

**Linux.** Настольному окну нужны GTK 3 и WebKitGTK 4.1 в графической сессии. Например, в Ubuntu 24.04 установите пакеты `libgtk-3-0t64` и `libwebkit2gtk-4.1-0`. [WebKitGTK в Ubuntu 24.04](https://packages.ubuntu.com/noble/libwebkit2gtk-4.1-0)

Настольная и браузерная версии используют Poppler для PDF. Сделайте доступными в `PATH` команды `pdfinfo`, `pdftoppm` и `pdftotext` или укажите пути к ним в настройках PDF. В Ubuntu пакет называется `poppler-utils`, в Homebrew — `poppler`. Проверку можно выполнить командой `foliowake doctor` после закрытия настольного приложения.

## Локальный веб-интерфейс и TUI

Сценарии запуска в 32-битных пакетах поднимают веб-интерфейс на `127.0.0.1:7410`. Чтобы использовать собственный каталог данных, запустите сервер из распакованной папки:

```bash
./foliowake demo --data ./my-demo-library
./foliowake serve --data ./my-demo-library --addr 127.0.0.1:7410
```

Откройте [локальную библиотеку](http://127.0.0.1:7410). Вместо сервера можно запустить `./foliowake tui --data ./my-demo-library`. На Windows используйте `.\foliowake-cli.exe`. Для одного профиля запускайте один экземпляр ядра. Для нескольких браузеров и телефона используйте подключение к запущенному настольному приложению или серверу.

Флаг `--data-dir` настольной версии и `--data` CLI задают каталог профиля. Выберите папку рядом с книгами, если планируете переносить библиотеку на внешнем диске. Источники, архивы и данные профиля можно хранить на одном носителе. [Подключение и резервирование коллекции](USER_GUIDE.md)

## Android и домашняя сеть

1. Установите APK на Android 8.0 или новее. В библиотеке можно выбрать файлы, папку, «Загрузки» или поиск по общей внутренней памяти. Для двух последних вариантов на новых Android потребуется разрешить доступ ко всем файлам через системные настройки.
2. Для связи с компьютером откройте меню Foliowake → **Настройки → Сервер**. На телефоне откройте тот же раздел и введите показанный адрес или отсканируйте QR. Оба устройства должны быть в одной локальной сети. Также можно подключить отдельную учётную запись.
3. Книги, сохранённые в разделе **На устройстве**, открываются без связи. Изменения чтения и новые импортированные книги синхронизируются, когда домашний сервер снова доступен.

В настольном приложении порт доступа из локальной сети по умолчанию `7410`. Семейные профили используют HTTPS на соседнем порту `7411`. Для запуска настольного приложения только на этом компьютере используйте флаг `--mobile-listen=`.

## Обновление Android

Приложение проверяет наличие новой сборки на домашнем сервере, а при её отсутствии обращается к последнему стабильному выпуску Foliowake в GitHub Releases. Для проверки на GitHub нужен интернет и опубликованный выпуск в публичном репозитории. [Выпуски Foliowake](https://github.com/mak-alex/foliowake/releases)

При появлении новой версии приложение показывает список изменений и ход загрузки. Подтвердите установку в системном окне Android. Обновление устанавливается поверх текущей версии, если идентификатор приложения и ключ подписи совпадают. [Правила подписи Android](https://developer.android.com/studio/publish/app-signing)

## Озвучка

На компьютере можно установить KittenTTS с Python 3.12 из каталога исходников:

```bash
python3.12 scripts/install-narration.py ./my-library/narration
```

При установке нужен интернет. Синтез после установки выполняется на компьютере. С этого же сервера озвучка поступает в браузер и Android. Для Android ARM64 сборка с Phonon предлагает загрузку Shtorm Slow Q8 или Fast Q8 на устройство. После загрузки модели сохранённая книга озвучивается без сети. Список доступных голосов зависит от установленного движка. [Модели и условия лицензий](THIRD_PARTY.md)

## Проверка архива

В папке с архивами выполните `shasum -a 256 -c SHA256SUMS` на macOS или `sha256sum -c SHA256SUMS` на Linux.

В Windows сравните значение команды `Get-FileHash -Algorithm SHA256 .\имя-архива.zip` с записью в `SHA256SUMS`.

## Сборка и проверки

Для настольного приложения и CLI нужен Go 1.27.3 или новее. Команда `bash scripts/build-releases.sh` формирует релизные архивы. Для сборки APK нужны Android SDK 36, NDK 28.2.13676358 и JDK 22. Укажите их пути через `ANDROID_HOME`, `ANDROID_NDK_HOME` и `JAVA_HOME`, затем запустите `make android`. Для Shtorm на Android ARM64 можно собрать Phonon через `scripts/build-phonon-android.sh` и передать полученную библиотеку в `make android ANDROID_PHONON_ARCHIVE=/путь/libptts_ffi.a`.

```bash
make build desktop
go test -race ./...
go -C apps/desktop test -race ./...
go -C apps/android test -race ./...
npm --prefix web ci
npm --prefix web test
```

`make e2e` проверяет встроенный интерфейс в Chromium и TUI в терминале. Для этой проверки понадобятся Node.js, Python 3 и Poppler. Условия нативных прогонов записаны в [NATIVE_TESTS.md](NATIVE_TESTS.md).

## Релизы на GitHub

Workflow **Build release** собирает восемь ZIP-архивов и APK. Для пробной сборки откройте **Actions → Build release → Run workflow**. Файлы появятся в артефакте `foliowake-release`. При отправке тега `vX.Y.Z` workflow готовит черновик в **Releases** с контрольными суммами и русским описанием из `CHANGELOG.md`. После проверки черновика выпуск можно опубликовать. [Workflow](https://github.com/mak-alex/foliowake/blob/main/.github/workflows/release.yml)

Для получения обновления из приложения опубликуйте стабильный выпуск с обоими файлами `foliowake-X.Y.Z-android.apk` и `foliowake-X.Y.Z-android.apk.json`. Второй файл содержит код версии, размер, контрольную сумму APK и описание изменений.

Перед выпуском приведите `service/app.go`, версию в `apps/android/mygo.json` и верхний раздел `CHANGELOG.md` к одной версии. Код версии Android вычисляется из номера версии и должен расти с каждым обновлением. После коммита отправьте тег, например `v0.3.0`.

Пробная сборка и выпуск используют хранилище подписи Android из **Settings → Secrets and variables → Actions**.

| Секрет | Значение |
| --- | --- |
| `ANDROID_KEYSTORE_BASE64` | Бинарное хранилище ключа, закодированное в Base64 |
| `ANDROID_KEYSTORE_PASSWORD` | Пароль хранилища |
| `ANDROID_KEY_ALIAS` | Имя ключа в хранилище |
| `ANDROID_KEY_PASSWORD` | Пароль ключа |

Чтобы APK устанавливался поверх ранее выданного, используйте его ключ подписи. Храните исходный файл и его резервную копию отдельно от репозитория. [Секреты GitHub Actions](https://docs.github.com/en/actions/how-tos/write-workflows/choose-what-workflows-do/use-secrets) · [Правила подписи Android](https://developer.android.com/studio/publish/app-signing)
