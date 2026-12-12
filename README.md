<div align="center">
  <img src="assets/brand/icon.png" width="116" alt="Логотип Foliowake">
  <h1>Foliowake</h1>
  <p><strong>Домашняя библиотека и читалка с озвучкой</strong></p>
  <p>Соберите книги на компьютере или внешнем диске. Читайте на ПК, в браузере и на Android. Переключайтесь между текстом и голосом с одной позиции.</p>
  <p><a href="https://github.com/mak-alex/foliowake/releases">Скачать</a> · <a href="#первый-запуск">Первый запуск</a> · <a href="#возможности">Возможности</a> · <a href="CHANGELOG.md">Что нового</a></p>
  <p><a href="https://github.com/mak-alex/foliowake/wiki">Вики</a> · <a href="https://github.com/mak-alex/foliowake/issues/13">Дорожная карта</a> · <a href="CONTRIBUTING.md">Как помочь</a></p>
</div>

<p align="center">
  <img src="docs/media/desktop-library.webp" width="960" alt="Демобиблиотека Foliowake в настольном окне macOS с обложками и фильтрами">
</p>

## В работе

<details>
<summary><strong>Настольное приложение</strong> · Каталог, читалка и закладка</summary>

![Работа с каталогом в настольном Foliowake](docs/media/desktop-catalog.gif)

[Снимок читалки в macOS](docs/media/desktop-reader.webp)

</details>

<details>
<summary><strong>Браузер</strong> · Каталог, читалка и заметки</summary>

![Поиск и просмотр книги в браузере](docs/media/web-catalog.gif)

![Озвучка с подсветкой и закладка в веб-читалке](docs/media/web-reader.gif)

[Умная коллекция с предпросмотром](docs/media/web-collections.gif) · [Поиск и импорт из OPDS](docs/media/web-opds.gif) · [Снимок библиотеки](docs/media/library-web.webp) · [Снимок читалки](docs/media/reader-web.webp)

</details>

<details>
<summary><strong>Android</strong> · Импорт и чтение без сети</summary>

<img src="docs/media/android-reader.gif" width="320" alt="Чтение EPUB в режиме полёта, оглавление и полноэкранный режим">

[Импорт файлов и ZIP на устройстве](docs/media/android-import.gif) · [Снимок библиотеки](docs/media/android-library.webp) · [Снимок читалки](docs/media/android-reader.webp)

</details>

## Возможности

| Задача | Как это работает |
| --- | --- |
| **Собрать библиотеку** | Подключите папку, отдельные файлы, многокнижный ZIP или INPX с архивами. Foliowake хранит каталог в SQLite и открывает книгу из архива по запросу. |
| **Найти и выбрать книгу** | Ищите по названию, автору или серии. Можно отфильтровать выдачу по жанру, языку, формату и статусу чтения. Карточка показывает аннотацию и доступный фрагмент. |
| **Разложить по полкам** | Создавайте обычные и умные коллекции. Подборки учитывают историю чтения. Для серий видны порядок томов и доступные продолжения. |
| **Открыть сетевой каталог** | OPDS 1.2 поддерживает навигацию, поиск и получение книг. Если в локальной библиотеке совпадений нет, поиск обращается к подключённым каталогам. |
| **Читать и слушать** | FB2, EPUB, MOBI, TXT, PDF и комиксы CBR и CBZ открываются во встроенной читалке. Доступны тема для E‑Ink, режим «Только книга», размер и интервалы текста, закладки и заметки. Комиксы можно листать в обе стороны или читать непрерывной прокруткой. Озвучка текстовых форматов подсвечивает текущую фразу и сохраняет позицию чтения. |
| **Взять книги с собой** | Android хранит выбранные книги на устройстве, импортирует FB2, EPUB, MOBI, CBR, CBZ и ZIP из «Загрузок» или внутренней памяти и пропускает побайтовые дубликаты. Подключение к домашнему серверу синхронизирует позиции, заметки, коллекции и новые книги. |
| **Подключить семью** | В одной локальной сети Android подключается по адресу сервера или QR. Личные профили хранят собственный прогресс, заметки и коллекции. Для учётной записи доступна двухфакторная защита. |

В читалке можно менять голос и скорость озвучки. Голосовые пакеты устанавливаются отдельно. На Android ARM64 сборка с Phonon озвучивает сохранённую книгу без сети после загрузки Shtorm Slow Q8 или Fast Q8. [Форматы, озвучка и резервные копии](docs/USER_GUIDE.md)

## Первый запуск

1. Распакуйте архив своей платформы. Запустите **Foliowake** или приложение из строки таблицы ниже.
2. В пустой библиотеке нажмите **Попробовать демоколлекцию**. Чтобы добавить свою, откройте действия библиотеки или подключите источник по пути. Исходники папок и архивов остаются в выбранном месте.
3. Для Android установите APK. Книги можно добавить сразу. Подключить домашний компьютер можно позже через **Настройки → Сервер**.

Для запуска браузерной версии из распакованного архива:

```bash
./foliowake demo --data ./demo-library
./foliowake serve --data ./demo-library --addr 127.0.0.1:7410
```

Откройте [локальный интерфейс](http://127.0.0.1:7410). В PowerShell команды выполняет `.\foliowake-cli.exe`. Встроенный веб-интерфейс поставляется вместе с программой.

## Сборки

| Платформа | Архитектура | Что запускать |
| --- | --- | --- |
| macOS | Apple Silicon · arm64 | `Foliowake.app` |
| Windows | x86‑64 · amd64, ARM64 | `Foliowake.exe`, требуется WebView2 Runtime |
| Windows | x86 · 32 бита | `Foliowake.cmd`, браузер и CLI/TUI |
| Linux | x86‑64 · amd64, ARM64 | `foliowake-desktop`, требуются GTK 3 и WebKitGTK 4.1 |
| Linux | x86 · 32 бита, ARMv7 | `start-foliowake`, браузер и CLI/TUI |
| Android | ARM64, ARMv7, x86‑64 · Android 8+ | `foliowake-<версия>-android.apk` |

Архивы, APK и `SHA256SUMS` размещаются в разделе **Releases**. [Скачать выпуск](https://github.com/mak-alex/foliowake/releases) · [Установка и контрольные суммы](docs/INSTALL.md) · [Подготовка выпуска в GitHub Actions](docs/INSTALL.md#релизы-на-github)

Android проверяет обновления в приложении. Если на домашнем сервере нет новой сборки, приложение может найти её в GitHub Releases через интернет. [Обновление Android](docs/INSTALL.md#обновление-android)

Профиль и импортированные книги хранятся локально. Для внешнего диска разместите каталог данных рядом с файлами и переносите их вместе. [Подключение источников и перенос профиля](docs/USER_GUIDE.md)

Foliowake — новое название LibreShelf. При обновлении откройте прежний каталог данных, чтобы продолжить с сохранёнными книгами, полками и прогрессом.

## Из исходников

```bash
make demo desktop
./bin/libreshelf-desktop --data-dir ./var/demo
```

Нужен Go 1.27.3 или новее. Встроенный интерфейс работает в системном WebView. Для сборки APK и запуска тестов понадобятся инструменты из руководства. [Сборка и проверки](docs/INSTALL.md) · [Архитектура](docs/ARCHITECTURE.md) · [HTTP API](docs/API.md) · [Сторонние компоненты](docs/THIRD_PARTY.md)

## About Foliowake

Foliowake is a self-hosted ebook library and reader for desktop, web, and Android. Read EPUB, FB2, MOBI, TXT, and PDF, browse OPDS catalogs, and switch between reading and text-to-speech at the same position in supported text formats. Android works offline and syncs with your home server when it is available.
