<div align="center">
  <img src="assets/brand/icon.png" width="116" alt="Foliowake logo">
  <h1>Foliowake</h1>
  <p><strong>English</strong> · <a href="README.ru.md">Русский</a> · <a href="README.kk.md">Қазақша</a></p>
  <p><strong>A self-hosted ebook library and reader with text-to-speech</strong></p>
  <p>Read EPUB, FB2, PDF, and comics on desktop and Android. Connect folders and ZIP + INPX archives in place, or make your library available in a browser from your computer or Synology.</p>
  <p><a href="https://github.com/mak-alex/foliowake/releases/latest">Download</a> · <a href="#quick-start">Quick start</a> · <a href="#features">Features</a> · <a href="CHANGELOG.md">What's new</a></p>
  <p><a href="https://mak-alex.github.io/foliowake/">Website</a> · <a href="https://github.com/mak-alex/foliowake/wiki/EN-Home">Wiki</a> · <a href="https://github.com/mak-alex/foliowake/issues/13">Roadmap</a> · <a href="CONTRIBUTING.md">Contributing</a></p>
  <p><strong><a href="https://mak-alex.github.io/folioink/">FolioInk for BOOX Picco</a></strong> · <a href="https://github.com/mak-alex/folioink/wiki/EN-FolioWake">Connect your reader</a> · <a href="https://mak-alex.github.io/foliowake/#picco">Catalog and footnotes</a></p>
</div>

<p align="center">
  <img src="docs/media/en/desktop-library.webp" width="960" alt="Demo library with book covers and details for the selected book">
</p>

## Start with the books you have

- **A collection on your computer.** Open a folder as a source or import individual books. Foliowake reads books from ZIP + INPX collections on demand. [Connect an existing library](https://github.com/mak-alex/foliowake/wiki/EN-Library)
- **Books on your Android device.** Import books from the phone and read in airplane mode. Connect a home server later to sync positions, notes, and collections. [Set up offline reading](https://github.com/mak-alex/foliowake/wiki/EN-Android)
- **A library on Synology.** Install the DSM 7 package for v1000 in Package Center and grant it read access to your existing folders. Open the library in a browser. [Set up a home server](https://github.com/mak-alex/foliowake/wiki/EN-Home-Server)

  Starting with Foliowake 0.3.10, you can enable guest reading and admin access when installing or upgrading the package. Set a unique password. At `http://NAS-IP:17410/#settings`, sign in as `admin`, choose guest sources and issue a separate HTTP OPDS password. HTTP sends credentials unencrypted. Use only a trusted home network.
- **A BOOX Picco with [FolioInk](https://github.com/mak-alex/folioink).** Find a book on your home server, read a chapter and tap a footnote right on the page. Pair over HTTPS to take books offline. [Set up Picco](#folioink)

## See it in action

These examples use a demo library in desktop and mobile browser layouts.

<details>
<summary><strong>Desktop</strong> · Switch between covers and a list in your library</summary>

![Switch between covers and a list in your library](docs/media/en/desktop-catalog.gif)

[Publish an OPDS catalog](docs/media/en/opds.webp) · [Library](docs/media/en/desktop-library.webp)

</details>

<details>
<summary><strong>Browser</strong> · Read a chapter and open your notes</summary>

![Read a chapter and open your notes](docs/media/en/web-reader.gif)

[Study notes](docs/media/en/study-note.webp) · [PDF notes](docs/media/en/pdf-region.webp) · [Review cards](docs/media/en/review-card.webp)

</details>

<details>
<summary><strong>Phone</strong> · Table of contents and full screen in the mobile reader</summary>

<img src="docs/media/en/android-reader.gif" width="320" alt="Table of contents and full screen in the mobile reader">

[Native Android recording (Russian)](docs/media/android-reader.gif) · [Earlier recordings (mostly Russian)](docs/media/)

</details>

## Features

| What you can do | How it works |
| --- | --- |
| **Choose your interface language** | In Settings, find **Interface language** and select English, Русский, Қазақша, or System language. The language choice works offline and is independent of the language of your books. |
| **Customize your home** | Choose which home widgets and library recommendations to show, including the optional OPDS new releases widget. |
| **Build a library** | Add folders, individual files, ZIP archives of books, or an INPX index with its archives. Foliowake keeps the catalog in SQLite and opens books from archives on demand. |
| **Find a book** | Search by title, author, or series. Filter by genre, language, format, and reading status. Book details show the description and a preview when available. |
| **Organize your shelves** | Create manual and smart collections. Recommendations use your reading history. Series show reading order and available sequels. |
| **Browse online catalogs** | Browse, search, and import books through OPDS 1.2 (Atom) or 2.0 (JSON). Publish selected sources for other readers. Foliowake 0.3.9 adds OPDS 2.0 and uses the client’s language preference for catalog controls and errors in English, Russian or Kazakh. Search can also check connected OPDS catalogs when the library has no match. |
| **Read and listen** | Open FB2, EPUB, MOBI, DRM-free AZW3/KF8 (0.3.3+), TXT, PDF, CBR, and CBZ in the built-in reader. Adjust text size and spacing, enable book-only mode or an E-Ink theme, and add bookmarks and notes. Builds with a DjVu decoder open self-contained DjVu files page by page. Comics support either reading direction and continuous scrolling. In supported text formats, text-to-speech highlights the passage and saves your place. |
| **Study and work** | In 0.3.6, build a notebook from several books, annotate a region on a PDF page, and revisit the material with review cards. [Step-by-step guide](https://github.com/mak-alex/foliowake/wiki/EN-Study-workflows) |
| **Take books with you** | Save books to Android and import supported files and ZIP archives from Downloads or internal storage. The app skips identical files. A connection to your home server syncs reading positions, notes, collections, and new books. |
| **Share a book file** | On Android 0.3.4 and later, open the menu on a saved book and choose **Share book**. Android offers installed sharing apps. Choose **Share as ZIP** if Bluetooth needs a compatible format. The recipient can open the file in Foliowake without a home server. |
| **Share a home library** | Connect Android on the local network using the server address or a QR code. Reader profiles keep their own progress, notes, and collections. Accounts support two-factor authentication. |

You can change the voice and playback speed. On Android ARM64 builds with Phonon, download a Shtorm Slow Q8 or Fast Q8 voice once to listen to saved books offline. Since 0.3.7, the downloaded voice can also read a saved book when a connected home server has no compatible voice. [Reading and listening guide](https://github.com/mak-alex/foliowake/wiki/EN-Home)

## Quick start

1. Extract the package for your platform and launch **Foliowake** using the entry below.
2. Choose the demo collection to explore the reader. To add your own books, use the library actions or add a source by path. Original folders and archives stay where you put them.
3. On Android, install the APK and add books right away. Connect your home computer later under **Settings → Server**.

Start the web interface from the extracted package:

```bash
./foliowake demo --data ./demo-library
./foliowake serve --data ./demo-library --addr 127.0.0.1:7410
```

Open the [local web interface](http://127.0.0.1:7410). On Windows, use `.\foliowake-cli.exe` in PowerShell for both commands. The web interface is bundled with Foliowake.

[Save a quote and return to its source](https://mak-alex.github.io/foliowake/#quote)

## FolioInk

[FolioInk for BOOX Picco](https://mak-alex.github.io/folioink/) · [Connect your reader](https://github.com/mak-alex/folioink/wiki/EN-FolioWake) · [Catalog and footnotes](https://mak-alex.github.io/foliowake/#picco)

Use [FolioInk](https://github.com/mak-alex/folioink/releases/latest) 0.3.0 or later and Foliowake 0.3.9 or later for pairing and online footnotes. If your Picco runs 0.2.0, install [`folioink-setup.bin`](https://github.com/mak-alex/folioink/releases/tag/v0.3.0) from the SD card, then download and install the latest stable version over Wi-Fi. Pair again if you previously used a development build.

1. On a trusted home network, close the app using your library, then run `./foliowake serve-mobile --data ./demo-library --addr 192.168.1.10:7410 --lan-web`. Substitute your profile folder and the server’s private IPv4 address. OPDS publication is optional.
2. **Read as a guest.** On Picco, choose **OPDS catalogs → Add FolioWake** and enter the HTTP discovery address shown in the console. By default, guests on the subnet can read all active folder and INPX sources. HTTP sends text unencrypted.
3. **Save a book.** Choose **Connect device**. Confirm only if all 64 characters match **FolioInk CA SHA-256** in the server console. This creates a separate profile with access to the shared library over HTTPS. Choose **Save offline** for EPUB, FB2 or TXT up to 64 MiB. Reading progress stays on Picco.

## Packages

| Platform | Architecture | Entry point |
| --- | --- | --- |
| macOS | Apple Silicon · ARM64 | `Foliowake.app` |
| Windows | x86-64 · AMD64, ARM64 | `Foliowake.exe` with WebView2 Runtime |
| Windows | x86 · 32-bit | `Foliowake.cmd` for browser and CLI/TUI |
| Linux | x86-64 · AMD64, ARM64 | `foliowake-desktop` with GTK 3 and WebKitGTK 4.1 |
| Linux | x86 · 32-bit, ARMv7 | `start-foliowake` for browser and CLI/TUI |
| Android | ARM64, ARMv7, x86-64 · Android 8+ | `foliowake-<version>-android.apk` |
| Synology DSM 7 | v1000 | SPK via **Package Center → Manual Install**. [Synology installation](packaging/synology/README.md) |

GitHub Releases includes the archives, APK, SPK, and `SHA256SUMS`. Android can check GitHub Releases for updates over the internet while the home server is unavailable. [Latest stable release](https://github.com/mak-alex/foliowake/releases/latest) · [Installation and checksums](https://github.com/mak-alex/foliowake/wiki/EN-Installation)

Your profile and imported books are stored locally. For a portable library, keep your data directory alongside the book files. Foliowake was previously called LibreShelf. Open your existing data directory after updating to keep your books, shelves, and progress.

## Build from source

```bash
make demo desktop
./bin/libreshelf-desktop --data-dir ./var/demo
```

The project requires Go 1.27.3 or later. The desktop app uses the system WebView. Find Android build and test dependencies in [the build instructions](docs/INSTALL.md). [Architecture](docs/ARCHITECTURE.md) · [HTTP API](docs/API.md)

## License

Foliowake’s own code is available under the [MIT License](LICENSE). The Roboto Flex font is distributed under the [SIL Open Font License 1.1](web/static/reader-font/OFL.txt). [Third-party components](docs/THIRD_PARTY.md), books and text-to-speech voices retain their own terms.

Foliowake 0.3.11 includes the license and third-party notices in the desktop, server, Android and Synology packages. [Find the license files](docs/INSTALL.md#лицензии-в-пакетах)
