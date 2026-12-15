# Сторонние компоненты

Ниже приведён объединённый граф Go-зависимостей корневого приложения и нативных клиентов. Лицензионные файлы копируются из исходников модулей, использованных в окружении сборки; модуль, присутствующий только в графе, может не входить в конкретный бинарник. Системные WebView/GTK и Poppler не входят в архивы программы. Node.js/jsdom нужны только для frontend-тестов; их исполняемый код в выпуск не включён. Лицензии сторонних компонентов остаются в исходном виде.

Организация словаря HUFF/CDIC в обработчике MOBI сверена с [Foliate-js](https://github.com/johnfactotum/foliate-js), [лицензия MIT](third_party/foliate-js/LICENSE).

Локальная озвучка использует отдельно устанавливаемые [KittenTTS 2 Mini](https://huggingface.co/KittenML/kitten-tts-2-mini), [KittenTTS 2 Nano](https://huggingface.co/KittenML/kitten-tts-2-nano) и [KittenML](https://github.com/KittenML/KittenTTS) с лицензией Apache 2.0. Модели и пакеты Python устанавливаются с уведомлениями издателей и хранятся в каталоге `narration`.

Shtorm Slow Q8 и Fast Q8 используют опубликованные [квантизированные пакеты Phonon](https://huggingface.co/kvark128/PocketTTS-RU-slow-phonon) от kvark128 на основе [Shtorm-PocketTTS-RU v2](https://huggingface.co/ArtShtorm/Shtorm-PocketTTS-RU) от ArtShtorm по CC BY 4.0. Mat-TTS v1 и Silero v5.6 распространяются авторами с ограничением на некоммерческое использование. [Mat-TTS](https://huggingface.co/matreek/mat-tts-v1) · [Silero](https://github.com/snakers4/silero-models/blob/master/LICENSE)

GigaEdge использует отдельно устанавливаемый [SDK](https://github.com/salute-developers/giga-edge-sdk) и [официальный TTS-пакет](https://huggingface.co/ai-sage/GigaEdge-Models) с лицензией MIT. Компоненты сторонних авторов сохраняют свои лицензии. Тексты и уведомления входят в локальный пакет. Веса дополнительных моделей не входят в APK и настольную сборку.

| Модуль | Версия | Лицензионные файлы |
|---|---|---|
| `github.com/clipperhouse/uax29/v2` | `v2.7.0` | [LICENSE](third_party/github.com_clipperhouse_uax29_v2@v2.7.0/LICENSE) |
| `github.com/dustin/go-humanize` | `v1.1.0` | [LICENSE](third_party/github.com_dustin_go-humanize@v1.1.0/LICENSE) |
| `github.com/ebitengine/purego` | `v0.11.1` | [LICENSE](third_party/github.com_ebitengine_purego@v0.11.1/LICENSE) |
| `github.com/egoist/mygo` | `v0.7.4` | [LICENSE](third_party/github.com_egoist_mygo@v0.7.4/LICENSE) |
| `github.com/egoist/mygo` | `v0.11.1` (Android) | [LICENSE](third_party/github.com_egoist_mygo@v0.11.1/LICENSE) |
| `github.com/gdamore/encoding` | `v1.0.1` | [LICENSE](third_party/github.com_gdamore_encoding@v1.0.1/LICENSE) |
| `github.com/gdamore/tcell/v2` | `v2.8.1` | [LICENSE](third_party/github.com_gdamore_tcell_v2@v2.8.1/LICENSE) |
| `github.com/go-text/typesetting` | `v0.3.5` | [LICENSE](third_party/github.com_go-text_typesetting@v0.3.5/LICENSE) |
| `github.com/google/go-cmp` | `v0.6.0` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `github.com/google/pprof` | `v0.0.0-20261016150608-1facf8f91b50` | [LICENSE](third_party/github.com_google_pprof@v0.0.0-20261016150608-1facf8f91b50/LICENSE) |
| `github.com/google/uuid` | `v1.6.0` | [LICENSE](third_party/github.com_google_uuid@v1.6.0/LICENSE) |
| `github.com/hajimehoshi/go-mp3` | `v0.3.4` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `github.com/hashicorp/golang-lru/v2` | `v2.0.7` | [LICENSE](third_party/github.com_hashicorp_golang-lru_v2@v2.0.7/LICENSE) |
| `github.com/hhrutter/tiff` | `v1.0.7` | [LICENSE](third_party/github.com_hhrutter_tiff@v1.0.7/LICENSE) |
| `github.com/jfreymuth/oggvorbis` | `v1.0.5` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `github.com/jfreymuth/vorbis` | `v1.0.2` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `github.com/lucasb-eyer/go-colorful` | `v1.2.0` | [LICENSE](third_party/github.com_lucasb-eyer_go-colorful@v1.2.0/LICENSE) |
| `github.com/mattn/go-isatty` | `v0.0.24` | [LICENSE](third_party/github.com_mattn_go-isatty@v0.0.24/LICENSE) |
| `github.com/mattn/go-runewidth` | `v0.0.31` | [LICENSE](third_party/github.com_mattn_go-runewidth@v0.0.31/LICENSE) |
| `github.com/ncruces/go-strftime` | `v1.1.0` | [LICENSE](third_party/github.com_ncruces_go-strftime@v1.1.0/LICENSE) |
| `github.com/nwaples/rardecode/v2` | `v2.4.6` | [LICENSE](third_party/github.com_nwaples_rardecode_v2@v2.4.6/LICENSE) |
| `github.com/pdfcpu/pdfcpu` | `v0.16.4` | [LICENSE.txt](third_party/github.com_pdfcpu_pdfcpu@v0.16.4/LICENSE.txt), [internal/filter/lzw/LICENSE](third_party/github.com_pdfcpu_pdfcpu@v0.16.4/internal/filter/lzw/LICENSE), [pkg/pdfcpu/pkcs7/LICENSE](third_party/github.com_pdfcpu_pdfcpu@v0.16.4/pkg/pdfcpu/pkcs7/LICENSE) |
| `github.com/remyoudompheng/bigfft` | `v0.0.0-20230129092748-24d4a6f8daec` | [LICENSE](third_party/github.com_remyoudompheng_bigfft@v0.0.0-20230129092748-24d4a6f8daec/LICENSE) |
| `github.com/pion/opus` | `v0.1.0` (Android) | [LICENSE](third_party/github.com_pion_opus@v0.1.0/LICENSE), [MIT](third_party/github.com_pion_opus@v0.1.0/MIT.txt) |
| `github.com/rivo/uniseg` | `v0.4.7` | [LICENSE.txt](third_party/github.com_rivo_uniseg@v0.4.7/LICENSE.txt) |
| `github.com/skip2/go-qrcode` | `v0.0.0-20200617195104-da1b6568686e` | [LICENSE](third_party/github.com_skip2_go-qrcode@v0.0.0-20200617195104-da1b6568686e/LICENSE) |
| `github.com/xdg-go/stringprep` | `v1.0.4` | [LICENSE](third_party/github.com_xdg-go_stringprep@v1.0.4/LICENSE) |
| `github.com/yuin/goldmark` | `v1.4.13` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `go.yaml.in/yaml/v3` | `v3.0.5` | [LICENSE](third_party/go.yaml.in_yaml_v3@v3.0.5/LICENSE), [NOTICE](third_party/go.yaml.in_yaml_v3@v3.0.5/NOTICE) |
| `golang.org/x/crypto` | `v0.46.0` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `golang.org/x/crypto` | `v0.57.0` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `golang.org/x/crypto` | `v0.58.0` | [LICENSE](third_party/golang.org_x_crypto@v0.58.0/LICENSE) |
| `golang.org/x/image` | `v0.47.0` | [LICENSE](third_party/golang.org_x_image@v0.47.0/LICENSE) |
| `golang.org/x/mod` | `v0.42.0` | [LICENSE](third_party/golang.org_x_mod@v0.42.0/LICENSE) |
| `golang.org/x/net` | `v0.60.0` | [LICENSE](third_party/golang.org_x_net@v0.60.0/LICENSE) |
| `golang.org/x/sync` | `v0.24.0` | [LICENSE](third_party/golang.org_x_sync@v0.24.0/LICENSE) |
| `golang.org/x/sys` | `v0.49.0` | [LICENSE](third_party/golang.org_x_sys@v0.49.0/LICENSE) |
| `golang.org/x/telemetry` | `v0.0.0-20240228155512-f48c80bd79b2` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `golang.org/x/term` | `v0.47.0` | [LICENSE](third_party/golang.org_x_term@v0.47.0/LICENSE) |
| `golang.org/x/text` | `v0.42.0` | [LICENSE](third_party/golang.org_x_text@v0.42.0/LICENSE) |
| `golang.org/x/text` | `v0.43.0` | [LICENSE](third_party/golang.org_x_text@v0.43.0/LICENSE) |
| `golang.org/x/tools` | `v0.52.0` | [LICENSE](third_party/golang.org_x_tools@v0.52.0/LICENSE) |
| `golang.org/x/xerrors` | `v0.0.0-20190717185122-a985d3407aa7` | Только метаданные графа в окружении; исходники этого модуля в поставку не включены |
| `modernc.org/cc/v4` | `v4.30.6-0.20261101114202-1b9d1a076f6b` | [LICENSE](third_party/modernc.org_cc_v4@v4.30.6-0.20261101114202-1b9d1a076f6b/LICENSE) |
| `modernc.org/ccgo/v4` | `v4.38.1` | [LICENSE](third_party/modernc.org_ccgo_v4@v4.38.1/LICENSE) |
| `modernc.org/fileutil` | `v1.4.0` | [LICENSE](third_party/modernc.org_fileutil@v1.4.0/LICENSE) |
| `modernc.org/gc/v2` | `v2.6.5` | [LICENSE](third_party/modernc.org_gc_v2@v2.6.5/LICENSE) |
| `modernc.org/gc/v3` | `v3.2.0` | [LICENSE](third_party/modernc.org_gc_v3@v3.2.0/LICENSE) |
| `modernc.org/goabi0` | `v0.2.0` | [LICENSE](third_party/modernc.org_goabi0@v0.2.0/LICENSE) |
| `modernc.org/libc` | `v1.80.1` | [LICENSE](third_party/modernc.org_libc@v1.80.1/LICENSE), [LICENSE-3RD-PARTY.md](third_party/modernc.org_libc@v1.80.1/LICENSE-3RD-PARTY.md) |
| `modernc.org/mathutil` | `v1.7.1` | [LICENSE](third_party/modernc.org_mathutil@v1.7.1/LICENSE) |
| `modernc.org/memory` | `v1.12.1` | [LICENSE](third_party/modernc.org_memory@v1.12.1/LICENSE), [LICENSE-GO](third_party/modernc.org_memory@v1.12.1/LICENSE-GO), [LICENSE-LOGO](third_party/modernc.org_memory@v1.12.1/LICENSE-LOGO), [LICENSE-MMAP-GO](third_party/modernc.org_memory@v1.12.1/LICENSE-MMAP-GO) |
| `modernc.org/opt` | `v0.2.0` | [LICENSE](third_party/modernc.org_opt@v0.2.0/LICENSE) |
| `modernc.org/sortutil` | `v1.2.1` | [LICENSE](third_party/modernc.org_sortutil@v1.2.1/LICENSE) |
| `modernc.org/sqlite` | `v1.64.0` | [LICENSE](third_party/modernc.org_sqlite@v1.64.0/LICENSE), [LICENSE-3RD-PARTY.md](third_party/modernc.org_sqlite@v1.64.0/LICENSE-3RD-PARTY.md), [LICENSE-SQLITE](third_party/modernc.org_sqlite@v1.64.0/LICENSE-SQLITE), [LICENSE-SQLITE_VEC](third_party/modernc.org_sqlite@v1.64.0/LICENSE-SQLITE_VEC) |
| `modernc.org/strutil` | `v1.2.1` | [LICENSE](third_party/modernc.org_strutil@v1.2.1/LICENSE) |
| `modernc.org/token` | `v1.1.0` | [LICENSE](third_party/modernc.org_token@v1.1.0/LICENSE) |

Среда исполнения Go: [LICENSE](third_party/go-1.27.4/LICENSE).

Шрифт читалки Roboto Flex распространяется на условиях SIL OFL 1.1. [Текст лицензии](third_party/roboto-flex/OFL.txt)

Дополнительный движок Phonon для Android ARM64 собирается из XN-PTTS 0.8.4. [Apache 2.0](third_party/phonon@v0.8.4/LICENSE-APACHE) · [MIT](third_party/phonon@v0.8.4/LICENSE-MIT)

В Android-сборках с офлайн-чтением DjVu используется [djvu-rs 0.46.0](https://github.com/matyushkin/djvu-rs/tree/v0.46.0) под лицензией MIT. Лицензии исходных пакетов из Cargo.lock включены в APK в `assets/third-party/djvu`. На компьютере и сервере DjVuLibre устанавливается отдельно.
