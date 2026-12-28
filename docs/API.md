# Контракт приложений LibreShelf 0.1

Все маршруты имеют префикс `/api/v1`. JSON использует snake_case. Ошибка: `{ "error": "сообщение", "code": "код" }`. Пустые массивы возвращаются как `[]`. Приложение загружается с того же origin. Запись требует заголовок `X-LibreShelf-Client: web`; сервер проверяет Origin, Host и peer address. По умолчанию доступ ограничен loopback. При `server.allow_remote=true` каждый API-запрос требует `Authorization: Bearer TOKEN`, включая loopback; TLS настраивается внешним reverse proxy. Это токен одного владельца, а не многопользовательская модель. Все длительные обращения асинхронны для UI и отменяются AbortController.

## Читалка FolioInk

[FolioInk 0.3.0+ для BOOX Picco](https://mak-alex.github.io/folioink/ru/) подключается через API Foliowake 0.3.9 и новее. [Порядок привязки](USER_GUIDE.md#подключить-читалку-folioink) и [настройки клиента](https://github.com/mak-alex/folioink/wiki/RU-FolioWake) описаны отдельно.

При активном гостевом чтении (`serve-mobile --lan-web`) адрес обнаружения на выбранном LAN-интерфейсе принимает `GET /api/v1/folioink`. Ответ содержит `port` (номер порта HTTPS), `ca` (DER корневого сертификата в стандартном Base64 с дополнением) и `sha256` (64 строчные шестнадцатеричные цифры SHA-256 тех же байтов). В ответе нет учётных данных. HTTP не подтверждает подлинность этих сведений. Перед регистрацией пользователь сверяет отпечаток с `FolioInk CA SHA-256` в консоли сервера или полем `folioink_sha256` в статусе владельца.

Клиент подключается к тому же IPv4-адресу на порту `port` с SNI `folioink.foliowake.local`, проверяет сертификат на это имя по подтверждённому корню и передаёт HTTP `Host` в виде `IPv4:порт`. Для этого SNI применяется отдельная цепочка ECDSA P-256. Файл `.folioink-root.pem` в каталоге данных содержит закрытый ключ и доступен только владельцу. Не копируйте его на читалку. Сертификаты Android и браузера сохраняются.

Из той же частной подсети клиент отправляет по HTTPS `POST /api/v1/auth/device-connect` с заголовками `X-LibreShelf-Client: folioink`, `Content-Type: application/json` и объектом `{"token":"…"}`. Используйте 32 случайных байта в Base64 URL без дополнения. Запрос должен идти напрямую без прокси, cookie, Origin и Authorization. Ответ содержит `token` и `profile`. Дальнейшие запросы, включая скачивание, передают `Authorization: Bearer …` по проверенному HTTPS. Устройство получает обычный профиль устройства с доступом к общей библиотеке. Список источников гостевого чтения и публикация OPDS управляются отдельно.

## Каталог

- `GET /health`: `{version, ready}`.
- `GET /books?q=&language=ru&language=en&format=epub&genre=sf_fantasy&status=reading&favorite=true&source_id=&collection_id=&include_deleted=false&availability=present&index_deleted=true&sort=added&limit=60&offset=0`: `{items: Book[], total, limit, offset}`. Сортировки: `added`, `title`, `author`, `progress`, `recent`, `series`. `index_deleted` задаёт отдельный фильтр INPX DEL и совместим с `availability`. Параметры `author` и `series` сопоставляются с точным библиографическим именем. `series_author` и `series_language` уточняют серию.
  С `count=false` ответ содержит только `{items: Book[]}` и пропускает подсчёт общего числа совпадений.
  `source_id` вместе с `folder_id` из `GET /sources` сужает выдачу до выбранной подпапки действующего источника. Условия поиска и открытой полки применяются одновременно. В гостевом и семейном сеансах результаты не содержат ключи файлов и пути расположения. Неверная пара параметров даёт HTTP 400, а подпапка вне текущих настроек или прав доступа — HTTP 404. Фильтр предназначен для веб-каталога и не сохраняется в условиях умной полки.
- `GET /discovery?lane=genres|series|next&seed=&limit=12&offset=0`: `{items,total,limit,offset}` по истории текущего профиля. `genres` и `series` возвращают `{book,genre,genre_label?}`, `next` возвращает `{book,books[]}` с упорядоченными следующими томами одной серии. `total` обозначает размер ограниченной подборки. Используйте одинаковый `seed` на её страницах. Поддерживаются повторяемый `language` и `availability`.
- `GET /books/{id}`: Book.
- `PATCH /books/{id}/state`: частичный `{favorite:bool,status:"unread|reading|planned|finished",status_base?,position:Position,position_base:Position,rating:0..5}`. Сервер сравнивает переданные `position_base` и `status_base` с текущим состоянием. Несовпадение возвращает HTTP 409 без применения запроса. Статус можно сохранять отдельно. Ответ Book.
- `PATCH /books/{id}/metadata`: `{title,authors:[],language,genres:[],series,series_index,description,publisher,year,isbn}`. Ручные значения сохраняются при переиндексации. На домашнем сервере правка доступна владельцу по HTTPS. В этом сеансе `GET /settings` указывает `X-LibreShelf-Metadata-Edit: 1`. Ответ Book.
- `GET /books/{id}/cover`: SVG либо фактическое изображение. Типографическая обложка доступна сразу, имеет `Cache-Control: no-store` и `X-LibreShelf-Cover-State: fallback`; готовое изображение — `ready`. Видимые локальные книги могут поступать в фоновую очередь извлечения.
- `GET /books/{id}/metadata/candidates`: проверяемые предложения внешнего провайдера; требует `network.allow_remote_metadata`.
- `GET /books/{id}/metadata/candidates/{candidate}/cover`: изображение выбранного кандидата.
- `POST /books/{id}/metadata/apply`: `{candidate_id,fields:["description","cover"]}` → Book; явное принятие сохраняет ручной приоритет.
- `GET /books/{id}/metadata/history?limit=24&offset=0`: страница последних ручных изменений с прежними и новыми значениями затронутых полей.
- `POST /books/{id}/metadata/history/{revision}/undo`: отменяет указанное изменение и возвращает Book. HTTP 409 означает, что операция уже отменена или затронутое поле успело измениться.
- `POST /books/{id}/enrich`: `{}` → Job; извлечение встроенных метаданных и обложки.
- `GET /books/{id}/download`: исходный файл (скачивание только по явному действию).
- `GET /facets`: `{languages:[{value,label,count}],genres:[...],formats:[...],sources:[...],statuses:[...],total}`.
- `GET /stats`: `{books,reading,finished,favorites,notes,collections,sources,missing,unverified,deleted}`. `missing` и `unverified` считают записи со статусами `missing` и `unknown`. `deleted` отдельно считает пометки INPX DEL, в том числе записи с подтверждённым наличием файла.
- `GET /authors?q=&limit=60&offset=0` и `GET /series?q=&limit=60&offset=0`: страницы `{name,count}` и `{name,author,language,count}` соответственно. `GET /books/{id}/series/next` возвращает `{next:Book|null}`.
- `GET /series/order?series=&series_author=&series_language=&limit=36&offset=0` возвращает `{items,total,limit,offset,start,repeated_numbers}`. Указанный `series_author` ограничивает выборку основным автором, без него возвращаются все авторы серии. Книги без каталожного номера идут после пронумерованных, все записи с совпадающим номером остаются видимы. `start` содержит первый пронумерованный том с доступным или ещё не проверенным файлом либо `null`.

Для адаптивного извлечения поиск по книгам или текстам и открытие книги и главы отмечают активность клиента. Заголовок `X-LibreShelf-Activity: catalog` отмечает явное действие в каталоге без поисковой строки. Клиент задаёт `X-LibreShelf-Activity: background` при фоновом обновлении выдачи. `GET /jobs` с `X-LibreShelf-Activity: reading` продлевает приоритет открытого ридера. Web отправляет этот заголовок только из видимого окна с фокусом.

Параметр `rules` содержит закодированный в URL JSON. Пример дерева с `and`, `or`, `not`, `eq`, `match` и `range` по контракту каталога:

```json
{"op":"and","children":[{"op":"or","children":[{"op":"eq","field":"format","value":"fb2"},{"op":"eq","field":"format","value":"txt"}]},{"op":"not","children":[{"op":"eq","field":"favorite","value":true}]},{"op":"range","field":"year","min":1990}]}
```

Дерево ограничено 4 КиБ, 32 узлами и шестью уровнями. У `not` один дочерний узел. `match` ищет слова в названии, авторе, серии или описании. `range` принимает включительные целые границы для `year`, `rating` и `added_at` (миллисекунды Unix). Дерево применяется вместе с остальными фильтрами и сохраняется в `query` умной полки.

Book: `{id,source_id,key,metadata:{title,authors,language,genres,series,series_index,description,publisher,year,isbn,cover_id},format,size,location:{path,archive,member,url},availability,index_deleted,index_present,metadata_state,metadata_source,cover_source,cover_path,cover_mime,added_at,updated_at,state:{favorite,status,rating,position,updated_at}}`.

Для TXT и TEXT `text_encoding` возвращается при наличии индивидуальной настройки.

- `GET /books/{id}/copies` возвращает `items` с побайтовыми совпадениями, `possible` с совпадениями по метаданным и `hidden` с идентификаторами скрытых кандидатов. Флаги `incomplete` и `possible_incomplete` указывают на частичную проверку.
- `PUT /books/{id}/copies/visibility` принимает `{hidden: true|false}` и возвращает `204`. Видимость меняется для текущего профиля. Параметр списка книг `hidden_copies=true` показывает скрытые записи.

Position: `{content_id,chapter,block,offset,page,fraction,quote}`. Chapter/block 0-based; PDF page 1-based; fraction 0..1. Offset измеряется в Unicode code points, а не UTF-16 code units или байтах.

## Полнотекстовый индекс

Для поиска заметок этой же полки добавьте `collection_id` к `GET /annotations`. Обычные и умные полки применяют сохранённые условия текущего профиля. Ответы на запросы поиска, покрытия и заметок возвращают применённый `collection_id`.

- `GET /text-index?source_id=&collection_id=`: `{eligible,indexed,no_text,unindexed}` для выбранного источника, полки текущего профиля или всей локальной библиотеки.
- `POST /text-index`: `{source_id?,collection_id?,book_ids?,limit?}` → фоновая задача. Возможны повтор после сбоя и обработка изменившегося документа.
- `GET /text-search?q=&source_id=&collection_id=&limit=60&offset=0`: страница результатов `{book_id,title,excerpt,position}`. Выдача охватывает проиндексированные версии. Ответ о покрытии позволяет отличить частичную выдачу от отсутствия совпадений.

## Ридер

`GET /api/v1/narration/voices` возвращает объект `voices` со списком установленных голосов (`id`, `label`, `language`, `model`). `POST /api/v1/reader/{session}/narration` принимает `chapter`, `block`, `start`, `end` и `voice`, возвращает `audio/wav`. Смещения в текстовом блоке считаются в кодовых точках Unicode, начало включается в диапазон, конец исключается. Для запроса нужна собственная активная сессия чтения. Положение при прослушивании передаётся обычным `PATCH /api/v1/books/{id}/state`.

- `POST /books/{id}/open`: `{}` → `{id,book_id,metadata,format,capabilities,chapter_count,toc:[{title,chapter,anchor,level}],pages,warnings,position}`. Долгое открытие не блокирует main thread UI. При смене книги предыдущий fetch отменяется.
- `POST /reader/{session}/locate`: `Position` → `{status:"exact|reattached|unresolved",position:Position}`. Для новой версии позиция определяется по единственному точному совпадению цитаты внутри одного блока. При отсутствии однозначного совпадения возвращается исходная позиция. Запись заметки не изменяется.
- `GET /reader/{session}/chapters/{index}?view=text-notes` возвращает текстовое представление той же главы с теми же правами на сеанс. Поля ответа — `id`, `title`, `blocks`, `notes`. Разметка HTML в ответ не входит. Каждый элемент `notes` содержит текст сноски `text` и полуоткрытый диапазон маркера `[start,end)` в байтах UTF-8. Чтобы восстановить диапазоны, обрежьте пробелы по краям `blocks[].text`, отбросьте пустые абзацы и соедините оставшиеся через `\n`.
- Лимиты `text-notes` составляют 4 МиБ исходной разметки, 4096 блоков и 128 сносок. Текст одной сноски занимает до 8 КиБ, все сноски вместе до 32 КиБ. Если ответ со сносками превышает 512 КиБ, сервер повторяет сериализацию без сносок. При превышении лимита даже без них он возвращает HTTP 413. Старые серверы могут вернуть обычную главу. Отсутствие поля `notes` равнозначно пустому списку.
- `GET /reader/{session}/chapters/{index}`: `{id,title,html,blocks:[{id,kind,text}]}`. HTML санитарно обработан; `bookres://HASH` следует преобразовывать в `/api/v1/reader/{session}/resources/HASH`, `bookchapter://N#anchor` — в навигацию по главам. Нельзя выполнять HTML вне изолированного книжного контейнера с CSP.
- `GET /reader/{session}/resources/{id}`: ресурс с корректным MIME.
- `GET /reader/{session}/audio/{track}` возвращает диапазон байтов дорожки активной аудиокниги и поддерживает HTTP Range. Дополнительное поле `audio` в ответе открытия содержит дорожки и главы с таймкодами. Для аудио `Position.offset` хранит миллисекунды от начала дорожки выбранной главы. При открытии аудиокниги владельцем по HTTPS сервер устанавливает защищённую cookie для медиазапроса браузера. Срок действия ограничен 24 часами. Cookie даёт доступ к GET дорожек этой сессии и теряет силу при её закрытии или вытеснении из памяти.
- `GET /reader/{session}/pages/{page}?dpi=120`: PNG настоящей страницы PDF.
- `GET /reader/{session}/pages/{page}/text`: `{page,chapter,width,height,words:[{text,x_min,y_min,x_max,y_max,block?,offset?}],blocks?,reason?}`. Координаты выражены в пунктах от верхнего левого угла и относятся к ориентации PNG. `block` и `offset` присутствуют у слов с достоверной привязкой к каноническому тексту из `blocks`. Для скана или отказа извлечения `words` пуст, графическая страница доступна отдельно.
- `GET /reader/{session}/search?q=...&limit=100`: `{items:[{chapter,block,offset,text}],total}`.
- `DELETE /reader/{session}`: закрыть сессию.
- `POST /books/{id}/text-encoding/preview`: `{encoding}` → `{encoding,resolved_encoding,sample,limited,content_id}`. Образец сохраняет пробелы и переносы.
- `PUT /books/{id}/text-encoding`: `{encoding}` → Book. Допустимы `auto`, `utf-8`, `windows-1251`, `utf-16le`, `utf-16be` и пустая строка для наследования профиля. Настройка применяется при следующем открытии книги. Ответ `POST /books/{id}/open` для TXT включает `resolved_encoding`.
- `GET /books/{id}/annotations`: `{items:Annotation[]}`.
- `POST /books/{id}/annotations`: `{kind:"bookmark|note|highlight",title,text,color,position,tags:[]}` → Annotation. У заметки PDF `position.region` может содержать `{x,y,width,height}` в долях видимой области страницы PDF. Отсчёт идёт от её верхнего левого угла после поворота, заданного в файле. Поворот в интерфейсе в эти координаты не входит. Для области обязательны `content_id` и номер физической страницы, а `chapter` равен `page - 1`.
- `GET /annotations?q=&kind=&book_id=&tag=`: `{items:Annotation[]}`.
- `GET /annotations/{id}`: запись доступной книги в текущем профиле. При отсутствии доступа сервер возвращает `404`.
- `PATCH /annotations/{id}`: изменённая Annotation.
- `PATCH /annotations/{id}/position`: `Position` → `{ok:true}`. Ручная перепривязка меняет только положение и время последнего изменения текстовой заметки. Область PDF открывается в той же версии файла и не переносится по цитате.
- `DELETE /annotations/{id}`.
- `GET /annotations/export?format=markdown|json`: файл.
- `POST /reader/{session}/annotations/pdf`: `{ids:[...]}` → отдельный файл PDF с выбранными заметками и выделениями открытой книги текущего профиля. Сеанс сообщает доступность через `pdf_annotation_export`. Передаются от 1 до 128 идентификаторов заметок и выделений этой книги. При недоступной привязке, шифровании, версии ниже 1.4 или отмене файл не выдаётся.

Annotation: `{id,book_id,book_title,kind,title,text,color,position,tags,created_at,updated_at}`.

## Коллекции

- `GET /collections`: `{items:[{id,name,description,query,count,created_at}]}`. query — сохранённая строка фильтров URL для умной коллекции; пустая — обычная полка.
- `POST /collections`: `{name,description,query}` → Collection.
- `PATCH /collections/{id}`: `{name,description,query}`.
- `DELETE /collections/{id}`.
- `POST /collections/{id}/books`: `{book_ids:[]}`.
- `DELETE /collections/{id}/books/{book_id}`.

## Источники и задачи

- `POST /imports`: multipart `files`; до 200 файлов, до `storage.max_book_mb` на файл, до 1 ГиБ на запрос. Файлы копируются в каталог приложения. Один INPX с ZIP создаёт INPX-источник; отдельные книги из той же загрузки — дополнительный файловый источник. Ответ `{source,job,sources:[],jobs:[]}`. Несколько INPX загружаются отдельно. Для большой исходной коллекции используйте подключение по пути: копирование через HTTP не требуется.
- В `POST /imports/audiobook-folder` передайте JSON `{path,source_id?,playlist?,title?,confirmation?}`. Без `confirmation` возвращает `{preview}` с точным порядком дорожек. Передайте полученное `preview.confirmation` с теми же полями для импорта одной книги. Ответ `{preview,book}`, при изменении файлов нужна новая проверка. Владелец настольного приложения указывает абсолютный путь. В защищённом веб-интерфейсе домашнего сервера указывает `source_id` включённого файлового источника и относительный `path` внутри него, пустой путь выбирает его корень. Гостевой режим и профили устройств не имеют доступа к маршруту.
- `POST /imports/books`: multipart `files`, ответ `{items:[],problems:[]}`. При повторе элемент `items` содержит имеющуюся запись и `duplicate:true`. Android с заголовком `X-LibreShelf-Client: android` может указать `X-Foliowake-Anchor-Equivalence: epub-creator-order-v1`. При подтверждённой эквивалентности EPUB сервер добавит `anchor_equivalence` с `kind:"epub-creator-order-v1"`, `uploaded_content_id` и `retained_content_id`. Оба идентификатора имеют вид `sha256:<хеш оригинала>`. Подтверждение действует для этой пары оригиналов. При побайтовом совпадении оно отсутствует. Для Android без указанной возможности EPUB сверяется побайтово.
- При частичной постановке в очередь `POST /imports` возвращает HTTP 202 и `pending_scans:[{source_id,error,retry_url}]`. Источники из ответа уже сохранены. Каждый незапущенный обход можно повторить по его `retry_url`.

- `GET /sources` возвращает `{items:Source[]}`. Поле `inpx_access: true` отмечает возможность просматривать и скачивать индексы файлового источника в сеансе владельца на локальном компьютере или по HTTPS. `folders:[{id,label}]` перечисляет настроенные подпапки доступных рекурсивных источников без их путей.
- `GET /sources/{id}/inpx` возвращает `{maintain_inpx,items,scan_job?,folders:[{id,path,label,items,metadata_job?}]}`, где каждый элемент `items` содержит `{kind,state,published_at}`. Состояния `pending`, `ready`, `offline`, `disabled`, `error`. `published_at` содержит время последней успешной публикации в секундах Unix. Доступно владельцу. Для всех папок передайте `?counts=all`, для одной — `?counts=<id>`. Выбранные папки получат `catalog:{available,indexed,needs_metadata}`. `indexed` учитывает записи текущего пути, оставшиеся в каталоге даже при отключении папки. `needs_metadata` считает зарегистрированные кандидаты на извлечение, включая предыдущие ошибки. Проверка `available` обращается только к пути папки, без обхода её файлов.
- `PUT /sources/{id}/inpx` принимает `{maintain_inpx: true|false,inpx_folders?: string[]}`. `inpx_folders` задаёт до 16 относительных путей к вложенным папкам рекурсивного источника. Пропуск поля сохраняет выбор, пустой массив очищает. Автообновление всего источника и индексов папок настраивается независимо.
- `POST /sources/{id}/inpx/folders/{folder}/enrich` запускает извлечение встроенных сведений и обложек для уже проиндексированных книг выбранной подпапки. `folder` — идентификатор из `folders`. Ответ `Job`. При повторе для той же активной задачи возвращается тот же идентификатор. Если идёт обход источника или другая пакетная обработка, возвращается `409`. Доступно владельцу.
- `DELETE /sources/{id}/inpx/folders/{folder}/enrich?job_id=<id>` отменяет указанную задачу этой папки. Доступно владельцу.
- `GET /sources/{id}/inpx/{kind}` скачивает последний опубликованный индекс, `kind=books|comics`. Для вложенной папки передайте `?folder=<id>` из списка `folders`. Доступно владельцу, в том числе когда обновление приостановлено.
- `GET /profile/inpx/{kind}`: скачать последний индекс собственных загрузок. `kind` принимает `books` или `comics`. Пока начальная сборка ещё не завершена, ответ HTTP 404. Доступен только активному личному профилю.
- `POST /sources`: Source → Source. ID назначается сервером, если отсутствует.
- `POST /sources/preview`: Source → ограниченная выборка с `definition`, `inpx_candidates`, `sampled`, `limited`, `archives_present`, `archives_missing`, `checked`, `matched`, `conflicts`, `can_save`, `warnings`. При указанном `id` проверяется перепривязка существующего локального источника.
- `POST /sources/{id}/rebind`: `{path,archive_root}` → `{source,job}`. Перемещение сохраняет идентификаторы книг. Если расположение сохранено, а обход пока нельзя запустить, HTTP 202 содержит `scan_error` и `retry_url`.
- `PUT /sources/{id}`: Source → Source.
- `DELETE /sources/{id}`: отключить источник и убрать из настроек; оригиналы и пользовательские данные не удалять.
- `POST /sources/{id}/scan`: `{}` → Job.
- `GET /sources/{id}/browse?url=`: OPDS Feed `{title,url,entries:[Entry],links:[{title,url,rel,type}],next,search}`.

Публикация собственной библиотеки отдельно от входящих OPDS-источников. В защищённом сеансе владельца `GET /opds-publication` возвращает состояние, адрес и допустимые источники. `PUT /opds-publication` принимает `{"selected":["source-id"]}` и выдаёт пароль чтения. Ответы последующих запросов состояния его не содержат. `DELETE /opds-publication` отзывает доступ. Внешние читалки открывают `GET /opds` (Atom) или `GET /opds/v2` (JSON) вне префикса `/api/v1`. HTTPS в локальной сети и HTTP на loopback принимают Basic с именем `foliowake` и отдельным паролем. Поиск, обложки и скачивание требуют той же пары. При выключенной публикации каталог возвращает 404.

Начиная с версии 0.3.9 передавайте `Accept-Language` с каждым запросом OPDS. Поддерживаются русский, английский и казахский, включая региональные варианты и приоритеты, например `kk-KZ, ru;q=0.7`. Заголовок влияет на разделы, сортировку и жанры OPDS 2, описание поиска Atom и сообщения об ошибках OPDS. Ответы каталога содержат `Vary: Authorization, Accept-Language`. Без предпочтений язык разделов и ошибок остаётся русским, описание OpenSearch остаётся английским. Метаданные книг и переменные поиска сохраняются. Для Atom используется `/opds?q={searchTerms}`, для OPDS 2 — `/opds/v2{?query}` или `{&query}`, если в ссылке уже заданы параметры.

Ленты OPDS 2 доступны по `/opds/v2`, `/opds/v2/authors`, `/opds/v2/series` и `/opds/v2/genres` с типом `application/opds+json`. Публикация `/opds/v2/books/{id}` использует `application/opds-publication+json`. В `metadata.published` попадает только полная календарная дата или дата со временем по RFC 3339. Если известен лишь год, поле пропускается. Год сохраняется в локальном каталоге. Идите по ссылкам `next` и поисковому шаблону из `links`. Ленты принимают `query` или `q` и `offset` с шагом 20. Корневая лента поддерживает фильтры `author`, `series`, `genre` и сортировку `sort=title|author|added|series`. Сохраняйте параметры `series_author`, `series_language`, `series_group` из ссылок на серии. По умолчанию внутри серии книги идут по порядку томов.

Скачивание при заполненном открытыми книгами кэше возвращает `503` с заголовком `Retry-After`. Сеансы чтения сохраняются.
- `POST /sources/{id}/acquire`: Entry → Book; добавить выбранную книгу из каталога, загрузка только по open/download.
- `GET /jobs`: `{items:Job[]}`.
- `POST /jobs/{id}/cancel` и `/pause`, `/resume`.
- `POST /maintenance/scan`: `{}` → `{items:Job[]}`.
- `POST /maintenance/enrich`: `{limit:100}` → Job.

Source: `{id,kind:"files|inpx|opds",name,path,archive_root,url,enabled,recursive,include_deleted,max_pages,extensions:[]}`.
Job: `{id,kind,title,source_id,state:"queued|running|paused|completed|cancelled|failed",phase,processed,total,message,error,created_at,updated_at}`. Опрос не чаще 1 раза в секунду. Прогресс total=0 показывать неопределённым; не выдумывать проценты.

## Резервная копия

- `GET /backup`: JSON-файл версии 1 с контрольной суммой, настройками и личными данными профиля. Сетевой токен исключается; оригиналы книг остаются у источников.
- `POST /backup/inspect`: multipart `backup` и необязательный абсолютный `target`. Возвращает состав копии или сводку совместимости с указанным профилем.
- `POST /backup/restore`: multipart `backup`, абсолютный `target` и `mode=new|merge|replace`. Восстановление доступно через loopback. Слияние и замена требуют закрытого профиля и сохраняют его предыдущую копию для отката.

## Ограниченное управление по HTTP

С 0.3.10 на частном IPv4-адресе NAS с включёнными гостевым чтением и доступом admin анонимный `GET /api/v1/settings` возвращает `X-LibreShelf-Access: lan-reader` и `X-LibreShelf-LAN-Admin: 1`. Только в этом режиме показывайте [вход admin](USER_GUIDE.md#управление-по-http-на-synology). HTTP передаёт пароли и данные сеанса без шифрования. Используйте только доверенную локальную сеть.

Для всех запросов управления ниже нужен `X-LibreShelf-Client: web`. Отправляйте cookie в пределах того же origin без токена владельца. Для изменений нужен `Origin` текущего сайта, для POST и PUT также `Content-Type: application/json`. Пути указаны относительно `/api/v1`.

- `GET /lan-admin/session` возвращает `{"active":true,"remaining_seconds":384}` с остатком времени в секундах или `{"active":false,"remaining_seconds":0}`. Чтение состояния не продлевает сеанс.
- `POST /lan-admin/session` принимает `{"username":"admin","password":"…"}`, при успехе возвращает `{"active":true,"remaining_seconds":900}` и устанавливает cookie `foliowake-lan-admin` на 15 минут с `HttpOnly` и `SameSite=Strict`. Неверные данные дают 401, превышение лимита попыток — 429.
- `DELETE /lan-admin/session` отзывает сеанс и возвращает `{"active":false,"remaining_seconds":0}`.
- Только в активном сеансе доступны GET и PUT для `/lan-reader/sources`, а также GET, PUT и DELETE для `/opds-publication`. Форматы совпадают с описанными выше и ниже, без сеанса эти запросы возвращают 401. Настройки владельца закрыты.
- Публикация по HTTP на порте 17410 имеет собственные список и пароль, независимые от HTTPS на 17411. В неё входят только разрешённые гостям папки и INPX. Для `/opds` и `/opds/v2` вне префикса API нужен Basic с именем `foliowake` и паролем этой публикации.

## Настройки

- `GET /settings`: Config.
- `PUT /settings`: полный Config после валидации → сохранённый Config.
- `GET /lan-reader/sources` возвращает `{sources,selected}`. `PUT /lan-reader/sources` принимает `{selected:["source-id"]}` и возвращает тот же формат. Пустой массив закрывает доступ ко всем источникам. Оба метода доступны владельцу через HTTPS или loopback и в отдельном сеансе admin при включённом управлении по HTTP.
- `GET /settings/schema`: `{groups:[{id,title,description,fields:[{path,label,type,description,options,min,max,restart}]}],genre_labels:{…}}`. `genre_labels` содержит встроенные подписи жанров по их исходным кодам.
- `POST /demo`: `{}` → Job; создать небольшую библиотеку собственных демонстрационных документов.

Полный начальный профиль находится в [config.example.json](../config.example.json). Каноническая схема генерируется `config.Schema()` из девяти групп: appearance, library, reader, indexing, storage, pdf, network, server, sources. Значения проходят одну и ту же проверку в файловой конфигурации, GUI и TUI. Неизвестные JSON-поля отклоняются. Применяемые при запуске параметры имеют `restart:true`.

Форма настроек должна предоставлять все поля schema, включая редактирование массива языков, карты жанров и списка источников. Допустим редактор JSON для расширенных полей, с валидацией и сохранением через тот же endpoint. Интерфейс объясняет, какие изменения требуют перезапуска.

## Требования интерфейса

Графитовая палитра: фон #10151C, панели #171E28, поднятые #202A36, граница #324052, акцент #2F8CFF, текст #E7EDF5. Широкий desktop: слева навигация/фильтры, центр обложки, справа сведения книги. Верхняя навигация Библиотека / Чтение / Заметки / Коллекции / Статистика. Модальные формы, контекстные меню, toasts с отменой обратимого действия, keyboard/visible focus/ARIA. Чтение: сворачиваемое оглавление слева, спокойный текст по центру, закладки/заметки справа. Текст ридера не рендерится целиком при открытии — только глава. Состояния empty/loading/error/offline/missing поддерживаются явно. На малом окне панели становятся drawer. Списки ограничиваются серверной пагинацией; каталог не загружается целиком.
