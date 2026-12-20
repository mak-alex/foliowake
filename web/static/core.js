// Чистые преобразования используются интерфейсом и проверяются независимо от DOM.
export function escapeHTML(value = "") {
  return String(value ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
}
// Codes are shared by the HTTP API and the Android gateway. Unknown details remain visible.
const apiErrorLabels = {
  invalid_request: ["Invalid request", "Жарамсыз сұрау"],
  not_found: ["Resource not found", "Ресурс табылмады"],
  position_conflict: ["Reading position conflict", "Оқу орнының қайшылығы"],
  annotation_conflict: ["Annotation conflict", "Жазба қайшылығы"],
  collection_conflict: ["Collection conflict", "Жинақ қайшылығы"],
  shelf_delete_study_notes: ["The shelf contains study notes", "Сөреде конспектілер бар"],
  study_note_conflict: ["Study note conflict", "Конспект қайшылығы"],
  study_quote_conflict: ["Quote conflict", "Дәйексөз қайшылығы"],
  metadata_conflict: ["Metadata conflict", "Метадеректер қайшылығы"],
  timeout: ["Request timed out", "Сұраудың күту уақыты аяқталды"],
  cancelled: ["Operation cancelled", "Әрекет тоқтатылды"],
  server_unavailable: ["Server unavailable", "Сервер қолжетімсіз"],
  mobile_server: ["Home server error", "Үй серверінің қатесі"],
  server_timeout: ["Server request timed out", "Сервер жауабын күту уақыты аяқталды"],
  discovery_timeout: ["Selection request timed out", "Топтаманы күту уақыты аяқталды"],
  offline: ["A server connection is required", "Серверге қосылу қажет"],
  offline_book: ["Book unavailable offline", "Кітап офлайн қолжетімсіз"],
  session_expired: ["Session expired", "Сеанс мерзімі аяқталды"],
  session_closed: ["Session closed", "Сеанс жабылды"],
  reader_not_found: ["Reading session unavailable", "Оқу сеансы қолжетімсіз"],
  invalid_book: ["Invalid book", "Жарамсыз кітап"],
  invalid_client: ["Invalid client", "Жарамсыз клиент"],
  route_unavailable: ["Feature unavailable", "Функция қолжетімсіз"],
  book_not_local: ["Book not saved on this device", "Кітап осы құрылғыда сақталмаған"],
  storage: ["Could not save data", "Деректерді сақтау мүмкін болмады"],
  review_cards_unavailable: ["Review cards unavailable", "Қайталау карточкалары қолжетімсіз"],
  note_conflict: ["Note conflict", "Жазба қайшылығы"],
  notes_changed: ["Notes changed", "Жазбалар өзгерді"],
  invalid_notes_export_format: ["Invalid notes export format", "Жазба экспортының пішімі жарамсыз"],
  notes_export_failed: ["Could not export notes", "Жазбаларды экспорттау мүмкін болмады"],
  notes_export_in_progress: ["Notes export in progress", "Жазбалар экспортталып жатыр"],
  notes_export_unavailable: ["Notes export unavailable", "Жазбаларды экспорттау қолжетімсіз"],
  invalid_study_note: ["Invalid study note", "Конспект жарамсыз"],
  study_quote_unavailable: ["Quote unavailable", "Дәйексөз қолжетімсіз"],
  study_unavailable: ["Study notes unavailable", "Конспектілер қолжетімсіз"],
  audio_download_busy: ["An audiobook download is in progress", "Аудиокітап жүктеліп жатыр"],
  invalid_audio: ["Invalid audio response", "Аудио жауабы жарамсыз"],
  narration_format: ["Narration unavailable for this format", "Бұл пішімде дыбыстау қолжетімсіз"],
  narration_unavailable: ["Narration unavailable", "Дыбыстау қолжетімсіз"],
  narration_busy: ["Narration service is busy", "Дыбыстау қызметі бос емес"],
  narration_failed: ["Narration failed", "Дыбыстау сәтсіз аяқталды"],
  model_busy: ["Voice model in use", "Дауыс моделі пайдаланылып жатыр"],
  model_forbidden: ["Voice model access denied", "Дауыс моделіне қолжетімділік жоқ"],
  model_invalid: ["Invalid voice model", "Дауыс моделі жарамсыз"],
  model_unavailable: ["Voice model unavailable", "Дауыс моделі қолжетімсіз"],
  ocr_book_changed: ["PDF version changed", "PDF нұсқасы өзгерді"],
  ocr_unavailable: ["OCR unavailable", "Мәтінді тану қолжетімсіз"],
  pdf_text: ["PDF text unavailable", "PDF мәтіні қолжетімсіз"],
  opds_download_failed: ["OPDS download failed", "OPDS жүктеуі сәтсіз аяқталды"],
  opds_unavailable: ["OPDS unavailable", "OPDS қолжетімсіз"],
  diagnostics_unavailable: ["Diagnostics unavailable", "Диагностика қолжетімсіз"],
  share_unavailable: ["Sharing unavailable", "Бөлісу қолжетімсіз"],
  qr_unavailable: ["QR code unavailable", "QR коды қолжетімсіз"],
  owner_required: ["Owner access required", "Иесінің рұқсаты қажет"],
  nearby_address: ["Local network address unavailable", "Жергілікті желі мекенжайы қолжетімсіз"],
  nearby_job: ["Transfer unavailable", "Тасымалдау қолжетімсіз"],
  nearby_transfer: ["Transfer failed", "Тасымалдау сәтсіз аяқталды"],
  update_unavailable: ["Update unavailable", "Жаңарту қолжетімсіз"],
};

// Translate exact firmware/server messages as well, including the same messages in status objects.
const apiErrorDetails = {
  "выберите доступный адрес локальной сети": ["Choose an available local network address", "Қолжетімді жергілікті желі мекенжайын таңдаңыз"],
  "порт должен быть в диапазоне 0–65535": ["The port must be between 0 and 65535", "Порт 0–65535 аралығында болуы керек"],
  "некорректное приглашение": ["Invalid invitation", "Шақыру жарамсыз"],
  "сначала запустите сервер в настройках": ["Start the server in Settings first", "Алдымен баптауларда серверді іске қосыңыз"],
  "сначала запустите мобильный сервер в настройках": ["Start the mobile server in Settings first", "Алдымен баптауларда мобильді серверді іске қосыңыз"],
  "защищённый адрес недоступен": ["The secure address is unavailable", "Қорғалған мекенжай қолжетімсіз"],
  "защищённый адрес в локальной сети недоступен": ["The secure address is unavailable on the local network", "Қорғалған мекенжай жергілікті желіде қолжетімсіз"],
  "выберите книгу для ссылки": ["Choose a book for the link", "Сілтеме үшін кітапты таңдаңыз"],
  "связь с сервером потеряна": ["Connection to the server was lost", "Сервермен байланыс үзілді"],
  "сервер недоступен": ["Server unavailable", "Сервер қолжетімсіз"],
  "домашний сервер недоступен": ["Home server unavailable", "Үй сервері қолжетімсіз"],
  "сервер не успел обработать запрос. попробуйте ещё раз": ["The server took too long to respond. Try again", "Сервер сұрауды уақытында өңдей алмады. Қайта көріңіз"],
  "сервер не успел подготовить подборку": ["The server took too long to prepare the selection", "Сервер топтаманы уақытында дайындай алмады"],
  "это действие доступно после подключения к серверу": ["Connect to the server to use this action", "Бұл әрекетті орындау үшін серверге қосылыңыз"],
  "книга ещё не сохранена на устройстве": ["The book is not saved on this device yet", "Кітап осы құрылғыда әлі сақталмаған"],
  "файл книги ещё не сохранён на устройстве": ["The book file is not saved on this device yet", "Кітап файлы осы құрылғыда әлі сақталмаған"],
  "сеанс доступа истёк. подключитесь к серверу заново": ["Session expired. Reconnect to the server", "Сеанс мерзімі аяқталды. Серверге қайта қосылыңыз"],
  "сеанс доступа истёк. войдите снова в настройках сервера": ["Session expired. Sign in again in the server settings", "Сеанс мерзімі аяқталды. Сервер баптауларында қайта кіріңіз"],
  "сеанс доступа истёк. вернитесь к подключению и введите актуальный токен": ["Session expired. Return to connection settings and enter the current token", "Сеанс мерзімі аяқталды. Қосылым баптауларына оралып, ағымдағы токенді енгізіңіз"],
  "сеанс библиотеки закрыт": ["Library session closed", "Кітапхана сеансы жабылды"],
  "сессия чтения завершена": ["Reading session ended", "Оқу сеансы аяқталды"],
  "сессия чтения завершена; откройте книгу повторно": ["Reading session ended. Reopen the book", "Оқу сеансы аяқталды. Кітапты қайта ашыңыз"],
  "позиция уже сохранена в другом сеансе": ["Reading position has already been saved in another session", "Оқу орны басқа сеанста сақталып қойған"],
  "позиция уже изменена на этом устройстве": ["Reading position has already changed on this device", "Оқу орны осы құрылғыда өзгертілген"],
  "статус чтения уже изменён на этом устройстве": ["Reading status has already changed on this device", "Оқу күйі осы құрылғыда өзгертілген"],
  "заметка уже изменена в другом сеансе": ["The annotation has already changed in another session", "Жазба басқа сеанста өзгертілген"],
  "коллекция изменилась на другом устройстве": ["The collection changed on another device", "Жинақ басқа құрылғыда өзгерді"],
  "на полке есть конспекты. для удаления откройте полку в браузере": ["This shelf contains study notes. Open the shelf in a browser to delete it", "Сөреде конспектілер бар. Оны жою үшін сөрені браузерде ашыңыз"],
  "конспект изменён в другом сеансе": ["The study note changed in another session", "Конспект басқа сеанста өзгертілген"],
  "выбранная цитата изменилась или недоступна": ["The selected quote has changed or is unavailable", "Таңдалған дәйексөз өзгерді немесе қолжетімсіз"],
  "подключитесь к серверу, чтобы сохранить аудиокнигу": ["Connect to the server to save the audiobook", "Аудиокітапты сақтау үшін серверге қосылыңыз"],
  "сначала завершите сохранение другой аудиокниги": ["Finish saving the other audiobook first", "Алдымен басқа аудиокітапты сақтап аяқтаңыз"],
  "для озвучки подключитесь к домашнему серверу": ["Connect to your home server for narration", "Дыбыстау үшін үй серверіне қосылыңыз"],
  "озвучка доступна для текстовых книг": ["Narration is available for text books", "Дыбыстау мәтіні бар кітаптарға қолжетімді"],
  "для фоновой озвучки нужна текстовая книга, сохранённая на устройстве": ["Background narration needs a text book saved on this device", "Фондық дыбыстау үшін құрылғыда сақталған мәтіні бар кітап қажет"],
  "после этой позиции нет текста для озвучки": ["There is no more text to narrate after this position", "Осы орыннан кейін дыбысталатын мәтін жоқ"],
  "распознавание pdf выполняется на подключённом сервере": ["PDF recognition runs on the connected server", "PDF мәтінін тану қосылған серверде орындалады"],
  "на сервере нет соответствующего pdf": ["No matching PDF on the server", "Серверде сәйкес PDF жоқ"],
  "не удалось сохранить выбор": ["Could not save the selection", "Таңдауды сақтау мүмкін болмады"],
  "подключитесь к домашнему серверу libreshelf, чтобы поделиться ссылкой": ["Connect to your home Foliowake server to share a link", "Сілтемемен бөлісу үшін Foliowake үй серверіне қосылыңыз"],
  "не удалось открыть меню android. скопируйте ссылку вручную": ["Could not open the Android share menu. Copy the link manually", "Android бөлісу мәзірін ашу мүмкін болмады. Сілтемені қолмен көшіріңіз"],
  "не удалось открыть меню android. скопируйте приглашение вручную": ["Could not open the Android share menu. Copy the invitation manually", "Android бөлісу мәзірін ашу мүмкін болмады. Шақыруды қолмен көшіріңіз"],
  "не удалось открыть меню отправки книги на android": ["Could not open the Android book share menu", "Android жүйесінде кітаппен бөлісу мәзірін ашу мүмкін болмады"],
  "не удалось подготовить zip. проверьте свободное место на устройстве": ["Could not prepare the ZIP file. Check free space on the device", "ZIP файлын дайындау мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз"],
  "для этой книги доступна обычная отправка файла": ["This book can be shared as a regular file", "Бұл кітапты кәдімгі файл ретінде бөлісуге болады"],
  "приглашение не относится к подключённому серверу": ["The invitation does not belong to the connected server", "Шақыру қосылған серверге тиесілі емес"],
  "не удалось подготовить приглашение": ["Could not prepare the invitation", "Шақыруды дайындау мүмкін болмады"],
  "соединение для передачи книги прервалось.": ["The book transfer connection was interrupted.", "Кітапты тасымалдау байланысы үзілді."],
  "приглашение передачи недействительно или истекло": ["The transfer invitation is invalid or has expired", "Тасымалдау шақыруы жарамсыз немесе мерзімі аяқталған"],
  "на устройстве уже идёт передача книги": ["A book transfer is already in progress", "Құрылғыда кітап тасымалданып жатыр"],
  "не удалось проверить ключ устройства из приглашения": ["Could not verify the device key from the invitation", "Шақырудағы құрылғы кілтін тексеру мүмкін болмады"],
  "для передачи выберите отправителя и получателя": ["Choose a sender and a receiver for the transfer", "Тасымалдау үшін жіберуші мен алушыны таңдаңыз"],
  "получены неверные данные передачи": ["Invalid transfer data received", "Тасымалдаудың жарамсыз деректері алынды"],
  "получатель не принял книгу": ["The recipient did not accept the book", "Алушы кітапты қабылдамады"],
  "не удалось сохранить книгу на устройстве получателя": ["Could not save the book on the recipient's device", "Кітапты алушының құрылғысында сақтау мүмкін болмады"],
  "контрольная сумма полученной книги не совпала": ["The received book checksum did not match", "Алынған кітаптың бақылау сомасы сәйкес келмеді"],
  "соединение для передачи книги прервалось или не установлено": ["The book transfer connection was interrupted or could not be established", "Кітапты тасымалдау байланысы үзілді немесе орнатылмады"],
  "книга ещё не сохранена на устройстве или превышает предел размера": ["The book is not saved on this device or exceeds the size limit", "Кітап құрылғыда сақталмаған немесе өлшем шегінен асып кеткен"],
  "время ожидания истекло. начните передачу заново.": ["The transfer timed out. Start it again.", "Тасымалдаудың күту уақыты аяқталды. Оны қайта бастаңыз."],
  "не удалось передать книгу. проверьте локальную сеть и свободное место на устройстве.": ["Could not transfer the book. Check the local network and free space on the device.", "Кітапты тасымалдау мүмкін болмады. Жергілікті желі мен құрылғыдағы бос орынды тексеріңіз."],
};

export function localizeAPIError(value, tr) {
  const detail = String(value?.error || "");
  if (typeof value?.error_en === "string" && value.error_en && typeof value?.error_kk === "string" && value.error_kk)
    return tr(detail, value.error_en, value.error_kk);
  const normalized = detail.toLowerCase();
  const catalogStatus = /^каталог вернул HTTP ([1-5]\d{2})$/.exec(detail);
  if (catalogStatus) return tr(detail, `The catalog returned HTTP ${catalogStatus[1]}`, `Каталог HTTP ${catalogStatus[1]} жауабын қайтарды`);
  const exact = Object.prototype.hasOwnProperty.call(apiErrorDetails, normalized) && apiErrorDetails[normalized];
  if (exact) return tr(detail, ...exact);
  if (value?.code === "mobile_server") {
    const separator = detail.indexOf(": ");
    if (separator >= 0) {
      const prefix = normalized.slice(0, separator);
      const labels = {
        "не удалось запустить мобильный сервер": ["Could not start the mobile server", "Мобильді серверді іске қосу мүмкін болмады"],
        "ключ мобильного доступа": ["Mobile access key", "Мобильді кіру кілті"],
        "защищённый вход недоступен": ["Secure sign-in is unavailable", "Қорғалған кіру қолжетімсіз"],
        "мобильный сервер остановлен": ["The mobile server stopped", "Мобильді сервер тоқтады"],
        "не удалось отозвать сохранённый токен": ["Could not revoke the saved token", "Сақталған токенді кері қайтару мүмкін болмады"],
      }[prefix];
      if (Array.isArray(labels)) return tr(detail, labels[0] + detail.slice(separator), labels[1] + detail.slice(separator));
    }
  }
  const label = Object.prototype.hasOwnProperty.call(apiErrorLabels, value?.code) && apiErrorLabels[value.code];
  if (!label) return detail;
  const [en, kk] = label;
  // Preserve unexpected server details; a typed summary alone can hide the recovery instructions.
  return tr(detail, detail === en ? en : `${en} · ${detail}`, detail === kk ? kk : `${kk} · ${detail}`);
}

export function apiResponseError(response, value, tr) {
  const detail = String(value?.error || `${response.status}: ${typeof value === "string" ? value.slice(0, 220) : response.statusText}`);
  const error = new Error(localizeAPIError({ code: value?.code, error: detail, error_en: value?.error_en, error_kk: value?.error_kk }, tr));
  error.detail = detail;
  error.code = value?.code;
  error.status = response.status;
  return error;
}

export function clamp(value, min, max) {
  return Math.min(max, Math.max(min, Number(value) || 0));
}
export async function withRequestTimeout(milliseconds, request) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), milliseconds);
  try {
    return await request(controller.signal);
  } finally {
    clearTimeout(timer);
  }
}
// Смещения API измеряются Unicode-кодами, а DOM использует кодовые единицы UTF-16.
export function runeLength(text) {
  let count = 0;
  for (const character of String(text || "")) count++;
  return count;
}
export function utf16Offset(text, offset) {
  let units = 0,
    runes = 0;
  for (const character of String(text || "")) {
    if (runes++ >= offset) break;
    units += character.length;
  }
  return units;
}
export function queryString(filters, page = true) {
  const out = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (!page && ["limit", "offset"].includes(key)) continue;
    if (Array.isArray(value))
      value.forEach((v) => {
        if (v !== "" && v != null) out.append(key, String(v));
      });
    else if (value !== null && value !== undefined && (value !== "" || key === "series_author"))
      out.set(key, String(value));
  }
  return out.toString();
}
export function parseQuery(query) {
  const out = {};
  for (const [key, value] of new URLSearchParams(query)) {
    if (["language", "format", "genre"].includes(key)) {
      (out[key] ??= []).push(value);
    } else out[key] = value;
  }
  return out;
}
export function getPath(object, path) {
  return path.split(".").reduce((o, key) => o?.[key], object);
}
export function setPath(object, path, value) {
  const keys = path.split(".");
  if (keys.some((k) => ["__proto__", "prototype", "constructor"].includes(k)))
    throw new Error("Недопустимый путь настройки");
  let target = object;
  keys.slice(0, -1).forEach((k) => {
    target = target[k] ??= {};
  });
  target[keys.at(-1)] = value;
  return object;
}
export function bookTitle(book) {
  return book?.metadata?.title || "—";
}
export function bookAuthors(book) {
  return (book?.metadata?.authors || []).join(", ");
}
export function progress(book) {
  return Math.round(clamp(book?.state?.position?.fraction, 0, 1) * 100);
}
export function fileSize(bytes) {
  const n = Number(bytes) || 0;
  if (n < 1024) return `${n} B`;
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1048576).toFixed(1)} MB`;
}
export function hasCapability(session, name) {
  const caps = session?.capabilities;
  if (Array.isArray(caps)) return caps.includes(name);
  return !!caps?.[name];
}
export function safeURL(value) {
  try {
    const u = new URL(value, globalThis.location?.origin || "http://localhost");
    return ["http:", "https:"].includes(u.protocol) ? u.href : "";
  } catch {
    return "";
  }
}
export function annotationPosition(position = {}) {
  return {
    content_id: position.content_id || "",
    chapter: Math.max(0, Number(position.chapter) || 0),
    block: Math.max(0, Number(position.block) || 0),
    offset: Math.max(0, Number(position.offset) || 0),
    page: Math.max(0, Number(position.page) || 0),
    fraction: clamp(position.fraction, 0, 1),
    quote: String(position.quote || ""),
    ...(position.region ? { region: position.region } : {}),
    ...(position.ink ? { ink: position.ink } : {}),
  };
}
export function defaultConfig() {
  return {
    version: 1,
    appearance: {
      theme: "graphite",
      accent: "blue",
      density: "comfortable",
      ui_scale: 1,
      language: "system",
      reduce_motion: false,
    },
    library: {
      languages: [],
      start_screen: "library",
      home_sections: ["reading", "recent", "collections"],
      pinned_shelves: [],
      hide_stats: false,
      show_deleted: false,
      show_missing: true,
      view: "list",
      page_size: 60,
      genre_mapping: {},
    },
    reader: {
      font_family: "Georgia",
      font_size: 22,
      line_height: 1.7,
      width: 780,
      full_width: false,
      alignment: "left",
      theme: "system",
      flow: "scroll",
      pdf_dpi: 120,
      remember_position: true,
    },
    indexing: {
      workers: 2,
      batch_size: 512,
      enrich_on_import: false,
      extract_visible_covers: true,
      watch_interval_seconds: 0,
    },
    storage: {
      cache_mb: 512,
      max_book_mb: 128,
      max_resource_mb: 16,
      max_open_documents: 3,
    },
    pdf: {
      text_command: "pdftotext",
      info_command: "pdfinfo",
      render_command: "pdftoppm",
      timeout_seconds: 45,
    },
    network: {
      timeout_seconds: 30,
      max_download_mb: 128,
      allow_remote_metadata: false,
    },
    server: { address: "127.0.0.1:7410" },
    sources: [],
  };
}
