import { applyDocumentLanguage, interfaceLanguage, rememberStartupLanguage, startupLanguage, startupText, supportsInterfaceLanguage } from "./startup.js";
import { icon } from "./icons.js";
import { crashReport } from "./crash-report.js";
import { profileRequest, profileSignInFields, profilePanel, configureProfileTOTP } from "./profile.js";
import { mountRuleEditor, opdsShelfRules, ruleFieldLabels } from "./advanced-filter.js";
import { readingAnchor, readingAnchorAtPoint, scrollToReadingAnchor, screenPages, pdfPagePoint, showNarrationHighlight, clearNarrationHighlight } from "./reading-layout.js";
import { NarrationPlayer } from "./narration.js";
import { NativeNarration, nativeNarrationStatus, nativeNarrationCommand } from "./native-narration.js";
import {
  escapeHTML as esc,
  clamp,
  queryString,
  parseQuery,
  getPath,
  setPath,
  bookTitle,
  bookAuthors,
  progress,
  fileSize,
  hasCapability,
  annotationPosition,
  defaultConfig,
  safeURL,
  runeLength,
  utf16Offset,
  withRequestTimeout,
  apiResponseError,
  localizeAPIError,
} from "./core.js";

// Safari может оставить временный слой Dark Reader даже при darkreader-lock.
if (document.head.querySelector('meta[name="darkreader-lock"]')) {
  const disableFallback = (node) => {
    if (node.matches?.("style.darkreader.darkreader--fallback")) node.media = "not all";
  };
  const observer = new window.MutationObserver((changes) => {
    for (const { addedNodes } of changes) for (const node of addedNodes) disableFallback(node);
  });
  for (const parent of [document.head, document.documentElement]) {
    for (const node of parent.children) disableFallback(node);
    observer.observe(parent, { childList: true });
  }
}

const emptyFacets = () => ({ languages: [], genres: [], formats: [], sources: [] });

// Состояние приложения содержит только ограниченную страницу каталога и открытую главу.
const S = {
  config: defaultConfig(),
  schema: { groups: [] },
  view: "library",
  librarySection: "all",
  filter: {
    q: "",
    language: [],
    format: [],
    genre: [],
    sort: "added",
    limit: 60,
    offset: 0,
  },
  books: [],
  total: 0,
  facets: emptyFacets(),
  stats: {},
  sources: [],
  sourcesReady: false,
  pendingScans: new Map(),
  collections: [],
  jobs: [],
  annotations: [],
  selected: null,
  selectedAnnotations: [],
  selectedIDs: new Set(),
  loading: true,
  error: "",
  offline: false,
  android: null,
  mobileAccess: false,
  audiobookFolder: "",
  lanReader: false,
  lanAdmin: false,
  releaseVersion: "",
  shtormInstall: false,
  automaticReleaseCheck: false,
  opdsPublication: false,
  lanReaderPolicy: false,
  profile: null,
  sidebar: false,
  inspector: false,
  settingsGroup: "appearance",
  settingsSearch: "",
  settingsDraft: null,
  settingsDirty: false,
  settingsError: "",
  notesQuery: "",
  notesKind: "",
  notesTag: "",
  notesLoading: false,
  reader: null,
  opds: null,
  metadataBooks: [],
  metadataPage: { offset: 0, requestedOffset: null, total: 0, loading: false, error: "" },
  textSearch: { query: "", source: "", collection: "", offset: 0, total: 0, items: [], notes: [], loading: false },
  authors: { query: "", offset: 0, items: [] },
  series: { query: "", offset: 0, items: [], author: "" },
  seriesOrder: null,
  home: {},
};
const app = document.getElementById("app"),
  layer = document.getElementById("layer"),
  menus = document.getElementById("context-menu");
let authToken = sessionStorage.getItem("libreshelf.token") || "",
  authPending = null;
let browserSignIn = null, initialProfileInvite = "";
const imageCache = new Map();
const imageSources = new Map();
const controllers = new Map();
let queryTimer,
  readerSaveTimer,
  pollTimer,
  modalFocus = null,
  modalSubmit = null,
  modalCancel = null,
  lastLocation = "",
  libraryScroll = 0,
  readerGeneration = 0;
const pageSize = () =>
  Math.round(clamp(S.config.library.page_size || 60, 12, 200));
const systemLanguage = interfaceLanguage("system");
const uiLanguage = () => supportsInterfaceLanguage(S.config.appearance.language) ? S.config.appearance.language : systemLanguage;
const tr = (ru, en, kk = ru) => {
  const language = uiLanguage();
  return language === "en" ? en : language === "kk" ? kk : ru;
};
const androidClient = location.protocol === "mygo:" || location.hostname.endsWith(".mygo.localhost");
function canReportCrash() {
  return androidClient || (["127.0.0.1", "localhost"].includes(location.hostname) && typeof window.mygo?.call === "function");
}

async function localCrashReport() {
  const platform = androidClient ? "android" : "desktop";
  const history = await (androidClient
    ? withRequestTimeout(2500, async (signal) => {
        const response = await fetch("/diagnostics/crashes", { signal, cache: "no-store" });
        return response.ok ? response.json() : null;
      })
    : window.mygo.call("DesktopCrash.History")).catch(() => null);
  return crashReport({ ...history, platform }, undefined, tr);
}

async function notifyAboutCrash() {
  if (!canReportCrash()) return;
  const report = await localCrashReport();
  if (report.recent) toast(tr("Foliowake сохранил сведения о недавнем сбое", "Foliowake saved diagnostics from a recent crash", "Foliowake соңғы ақау туралы деректерді сақтады"),
    "error", showCrashReport, tr("Посмотреть", "Review", "Қарау"));
}

async function showCrashReport() {
  const report = await localCrashReport();
  showModal(
    tr("Сообщить о сбое", "Report a crash", "Ақау туралы хабарлау"),
    tr("Откроется черновик публичного Issue. На GitHub можно проверить данные, дописать шаги и отправить сообщение.", "A public GitHub issue draft will open. Review the details and add steps before submitting.", "GitHub-та ашық мәселенің нобайы ашылады. Жібермес бұрын деректерді қарап, ақауды қайталау қадамдарын жазыңыз."),
    (report.hasEvent ? "" : `<p class="muted">${esc(tr("Сохранённой записи о сбое нет. Случившееся можно описать в черновике.", "No crash was recorded. You can describe what happened in the draft.", "Ақау жазбасы сақталмады. Не болғанын нобайда сипаттай аласыз."))}</p>`) +
    field(tr("Диагностические данные", "Crash diagnostics", "Ақауды диагностикалау деректері"),
      `<textarea readonly rows="7" aria-label="${esc(tr("Диагностические данные", "Crash diagnostics", "Ақауды диагностикалау деректері"))}">${esc(report.preview)}</textarea>`),
    null,
    tr("Открыть черновик на GitHub", "Open GitHub draft", "GitHub-та нобайды ашу"),
    { confirmLink: report.issue, cancelText: tr("Закрыть", "Close", "Жабу") },
  );
}

const touchLayout = () => !!window.matchMedia?.("(hover: none) and (pointer: coarse)")?.matches;
const shortcutsEnabled = () => !touchLayout() && !(S.mobileAccess && innerWidth <= 600);
const serverVisible = () => !androidClient || !!S.android?.online;
const opdsAvailable = () => !S.lanReader && (serverVisible() || !!S.android?.opds_available);
const remoteViews = new Set(["text-search", "sources", "jobs", "health", "metadata"]);
const viewAvailable = (view) => S.lanReader ? view === "library" || view === "reader" || (S.lanAdmin && view === "settings")
  : view === "opds" ? opdsAvailable() : (!S.mobileAccess || view !== "metadata") && (serverVisible() || !remoteViews.has(view));
const lanUnavailableActions = new Set([
  "add-source", "add-to-collection", "book-copies", "book-note", "bulk-collection", "bulk-favorite",
  "clear-reading-list", "command", "demo", "download-book", "download-inpx", "edit-book-metadata", "enrich-book", "source-inpx", "source-inpx-setting", "source-comic-aliases", "scan-source-comic-aliases", "enrich-inpx-folder", "cancel-inpx-enrichment",
  "favorite", "highlight", "import-audiobook-folder", "import-files", "new-note", "open-series-order", "rate", "reader-bookmark",
  "save-search", "saved-views", "selection-note", "series-next", "set-book-status", "table-columns",
  "edit-review-card", "review-queue", "review-reveal", "review-grade", "review-source", "export-review-cards",
]);
const actionAvailable = (name) => !S.lanReader || !lanUnavailableActions.has(name);
const lanPositionKey = (id) => "libreshelf.lanPosition." + id;
const lanPreferencesKey = "libreshelf.lanPreferences";
function readLocalJSON(key) {
  try { return JSON.parse(localStorage.getItem(key)); } catch { return null; }
}
const n = (value) =>
  new Intl.NumberFormat(uiLanguage()).format(Number(value) || 0);
const russianBookCount = new Intl.PluralRules("ru");
function bookCountLabel(count) {
  const russian = { one: "книга", few: "книги" }[russianBookCount.select(count)] || "книг";
  return `${n(count)} ${tr(russian, Number(count) === 1 ? "book" : "books", "кітап")}`;
}
const date = (value) => {
  if (!value) return "—";
  const d = new Date(value);
  return Number.isNaN(d.valueOf())
    ? "—"
    : new Intl.DateTimeFormat(
        uiLanguage(),
        { day: "numeric", month: "short", year: "numeric" },
      ).format(d);
};
const cover = (book) =>
  protectedImage(
    `/api/v1/books/${encodeURIComponent(book.id)}/cover${book.updated_at ? "?v=" + encodeURIComponent(book.updated_at) : ""}`,
    book,
  );
const btn = (action, label, ic = "", cls = "", attrs = "") => !actionAvailable(action) ? "" :
  `<button type="button" class="btn ${cls}" data-action="${action}" ${attrs}>${ic ? icon(ic) : ""}<span>${esc(label)}</span></button>`;
const ib = (action, label, ic, cls = "", attrs = "") => !actionAvailable(action) ? "" :
  `<button type="button" class="icon-btn ${cls}" data-action="${action}" aria-label="${esc(label)}" title="${esc(label)}" ${attrs}>${icon(ic)}</button>`;
const field = (label, control, hint = "") =>
  `<label class="field"><span>${esc(label)}</span>${control}${hint ? `<small>${esc(hint)}</small>` : ""}</label>`;
const input = (name, value = "", type = "text", attrs = "") =>
  `<input name="${name}" type="${type}" value="${esc(value)}" ${attrs}>`;
const option = (value, label, current) =>
  `<option value="${esc(value)}" ${String(value) === String(current) ? "selected" : ""}>${esc(label)}</option>`;
const isPlainText = (book) => ["txt", "text"].includes(book?.format);
const textEncodingButton = (book, compact = false) => !S.mobileAccess && isPlainText(book)
  ? (compact ? ib : btn)("text-encoding", tr("Кодировка TXT", "TXT encoding", "TXT кодтауы"), "file", "small", `data-id="${esc(book.id)}"`)
  : "";
const stateLabel = (s) =>
  ({
    unread: tr("Не начато", "Unread", "Басталмаған"),
    reading: tr("Читаю", "Reading", "Оқып жүрмін"),
    planned: tr("Планирую", "To read", "Оқуды жоспарлаймын"),
    finished: tr("Прочитано", "Finished", "Оқылды"),
  })[s] || tr("Не начато", "Unread", "Басталмаған");
const viewLabel = (v) =>
  ({
    library: tr("Библиотека", "Library", "Кітапхана"),
    home: tr("Главная", "Home", "Басты бет"),
    reader: tr("Чтение", "Reading", "Оқу"),
    notes: tr("Заметки", "Notes", "Жазбалар"),
    collections: tr("Коллекции", "Collections", "Жинақтар"),
    stats: tr("Статистика", "Statistics", "Статистика"),
    sources: tr("Источники", "Sources", "Дереккөздер"),
    jobs: tr("Центр задач", "Background tasks", "Тапсырмалар"),
    settings: tr("Настройки", "Settings", "Баптаулар"),
    metadata: tr("Обложки и описания", "Covers & descriptions", "Мұқабалар мен сипаттамалар"),
    health: tr("Состояние коллекции", "Collection health", "Жинақ күйі"),
    opds: tr("Сетевой каталог", "Network catalog", "Желілік каталог"),
    "text-search": tr("Поиск по текстам", "Text search", "Мәтіннен іздеу"),
    authors: tr("Авторы", "Authors", "Авторлар"),
    series: tr("Серии", "Series", "Сериялар"),
    "series-order": tr("Порядок серии", "Series reading order", "Сериядағы рет"),
  })[v] || v;
const sectionTitle = (title, subtitle = "", actions = "") =>
  `<div class="page-head"><div><h1>${esc(title)}</h1>${subtitle ? `<p>${esc(subtitle)}</p>` : ""}</div>${actions ? `<div class="row wrap">${actions}</div>` : ""}</div>`;
const noData = (ic, title, description, actions = "") =>
  `<div class="empty-state"><div class="empty-icon">${icon(ic)}</div><h2>${esc(title)}</h2><p>${esc(description)}</p>${actions ? `<div class="row wrap">${actions}</div>` : ""}</div>`;
let androidAPKAvailable = false;
let androidUpdate = null, nextAndroidUpdate = 0, androidUpdateCheck = null, androidUpdateFailures = 0, androidInstall = null;
const hasAndroidUpdateSource = (status = S.android) => androidClient && !!(status?.connected || status?.update_source || status?.github_updates);
const currentAndroidInstall = () => androidInstall?.started && (androidInstall.active || !androidUpdate || androidInstall.build.version === androidUpdate.version) ? androidInstall : null;
const androidUpdateHTML = () => currentAndroidInstall() ? btn("android-update-details", tr("Ход обновления", "Update progress", "Жаңарту барысы"), "download", "small outline")
  : !hasAndroidUpdateSource() ? "" : androidUpdate
  ? btn("android-update-details", tr("Что нового", "What's new", "Жаңалықтар"), "download", "small outline")
  : btn("android-check-update", tr("Проверить обновления", "Check for updates", "Жаңартуларды тексеру"), "refresh", "small outline");
const androidDownloadHTML = () => androidAPKAvailable
  ? `<a class="btn outline" href="/downloads/libreshelf.apk" download>${icon("download")}${esc(tr("Скачать APK", "Download APK", "APK жүктеп алу"))}</a>`
  : "";
const androidImportActions = () => [
  { href: "/android/import", icon: "plus", label: tr("Выбрать файлы", "Choose files", "Файлдарды таңдау") },
  { href: "/android/import-downloads", icon: "download", label: tr("Импортировать из загрузок", "Import from Downloads", "Жүктеп алынғандардан импорттау") },
  { href: "/android/import-folder", icon: "folder", label: tr("Найти книги в папке", "Find books in a folder", "Бумадан кітаптарды табу") },
];
const androidImportHTML = () => androidImportActions().map((action, index) =>
  `<a class="btn ${index ? "outline" : "primary"}" href="${action.href}">${icon(action.icon)}${esc(action.label)}</a>`).join("");
function requireToken() {
  if (authPending) return authPending;
  if (!androidClient && location.protocol === "https:") {
    authPending = new Promise((resolve, reject) => {
      browserSignIn = { resolve, reject, credentials: null };
      showProfileSignIn(initialProfileInvite ? "register" : "login");
    });
    return authPending;
  }
  return requireLegacyToken();
}
function showProfileSignIn(mode) {
  if (!browserSignIn) return;
  closeModal(false);
  const value = (data, name) => String(data.get(name) || "");
  showModal(
    mode === "register" ? tr("Создать учётную запись", "Create account", "Есептік жазба жасау") : tr("Войти в Foliowake", "Sign in to Foliowake", "Foliowake жүйесіне кіру"),
    mode === "totp" ? tr("Введите код из приложения-аутентификатора.", "Enter the code from your authenticator app.", "Аутентификатор қолданбасындағы кодты енгізіңіз.") : "",
    profileSignInFields(mode, tr, initialProfileInvite) + androidDownloadHTML(),
    async (data) => {
      const session = browserSignIn;
      try {
        const payload = mode === "register" ? {
          invite: value(data, "invite"), nickname: value(data, "nickname"), email: value(data, "email"),
          password: value(data, "password"),
        } : mode === "totp" ? { ...session.credentials, code: value(data, "code") }
          : { login: value(data, "login"), password: value(data, "password") };
        if (mode === "login") session.credentials = payload;
        const result = await profileRequest(mode === "register" ? "register" : "login", { ...payload, cookie: true }, tr);
        if (browserSignIn !== session) return;
        authPending = browserSignIn = null;
        initialProfileInvite = authToken = "";
        sessionStorage.removeItem("libreshelf.token");
        S.profile = result.profile;
        catalogPageKey = "";
        clearLibraryDiscovery();
        if (S.view === "library") fire(refreshOverview());
        session.resolve();
        mountLibraryDiscovery();
      } catch (error) {
        if (browserSignIn === session && mode === "login" && error.code === "totp_required") {
          showProfileSignIn("totp");
          return;
        }
        throw error;
      }
    },
    mode === "register" ? tr("Создать", "Create", "Жасау") : tr("Войти", "Sign in", "Кіру"),
    { onCancel: () => {
      const pending = browserSignIn;
      authPending = browserSignIn = null;
      pending?.reject(new Error(tr("Для подключения нужен вход.", "Sign in to connect.", "Қосылу үшін кіріңіз.")));
    } },
  );
  const passwordToggle = layer.querySelector("[data-profile-password]");
  passwordToggle?.addEventListener("change", () => {
    layer.querySelector("[name=password]").type = passwordToggle.checked ? "text" : "password";
  });
}
function requireLegacyToken() {
  if (authPending) return authPending;
  authPending = new Promise((resolve, reject) => {
    showModal(
      tr("Токен доступа", "Access token", "Кіру токені"),
      tr(
        "Для этого сервера включена авторизация. Токен сохраняется только до закрытия вкладки.",
        "This server requires authentication. The token is kept only for this tab session.",
        "Бұл сервер кіруді талап етеді. Токен осы қойынды жабылғанша ғана сақталады.",
      ),
      field(
        tr("Токен", "Token", "Токен"),
        input(
          "token",
          "",
          "password",
          'required autocomplete="off" minlength="24"',
        ),
      ) + androidDownloadHTML(),
      async (data) => {
        const token = String(data.get("token") || "");
        const response = await fetch("/api/v1/health", {
          headers: {
            Authorization: "Bearer " + token,
            Accept: "application/json",
          },
          credentials: "same-origin",
        });
        if (!response.ok)
          throw new Error(
            tr(
              "Токен не принят. Проверьте значение.",
              "The token was not accepted. Check the value.",
              "Токен қабылданбады. Оны тексеріңіз.",
            ),
          );
        authToken = token;
        sessionStorage.setItem("libreshelf.token", token);
        authPending = null;
        resolve();
        setTimeout(() => {
          if (S.view !== "reader") render();
        }, 0);
      },
      tr("Подключиться", "Connect", "Қосылу"),
      {
        onCancel: () => {
          authPending = null;
          reject(
            new Error(
              tr(
                "Для подключения нужен токен.",
                "An access token is required.",
                "Қосылу үшін кіру токені қажет.",
              ),
            ),
          );
        },
      },
    );
  });
  return authPending;
}
async function rawAPI(path, signal) {
  const headers = {};
  if (authToken && !S.lanReader) headers.Authorization = "Bearer " + authToken;
  const response = await fetch(path, { headers, credentials: "same-origin", signal });
  if (response.status === 401 && !S.lanReader) {
    await requireToken();
    return rawAPI(path, signal);
  }
  if (!response.ok) throw apiResponseError(response, await response.json().catch(() => null), tr);
  return response;
}
// Известная встроенная обложка может быть временно вытеснена дисковым LRU.
// Состояние определяется ответом сервера, а повторные попытки ограничены и видимостью, и временем.
const observedCoverImages = new Set();
const queuedCovers = new Set();
let activeCoverRequests = 0;
let imageObservationQueued = false;
const coverImageObserver =
  typeof IntersectionObserver === "function"
    ? new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            if (!entry.isIntersecting) continue;
            const record = imageRecord(entry.target);
            if (record) loadImageRecord(record);
            coverImageObserver.unobserve(entry.target);
            observedCoverImages.delete(entry.target);
          }
        },
        { rootMargin: "120px" },
      )
    : null;
function imageRecord(image) {
  return imageSources.get(image.getAttribute("src"));
}
function forgetImage(record) {
  imageCache.delete(record.path);
  imageSources.delete(record.placeholder);
  queuedCovers.delete(record);
  if (record.url) {
    imageSources.delete(record.url);
    URL.revokeObjectURL(record.url);
  }
}
const missingCoverImage = "data:image/svg+xml," + encodeURIComponent(
  '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450" viewBox="0 0 300 450"><rect width="300" height="450" rx="12" fill="#171e28"/><rect x="16" y="16" width="268" height="418" rx="7" fill="none" stroke="#667788"/><path d="M150 193c-21-14-45-13-63-4v69c18-9 42-10 63 4 21-14 45-13 63-4v-69c-18-9-42-10-63 4zm0 0v69" fill="none" stroke="#a6b3c5" stroke-width="5" stroke-linejoin="round"/></svg>',
);
const coverPath = /^\/api\/v1\/books\/[^/]+\/cover(?:\?|$)/;
const waitingCoverImages = new WeakMap();
document.addEventListener("load", async ({ target }) => {
  if (!(target instanceof HTMLImageElement)) return;
  const source = target.getAttribute("src");
  if (waitingCoverImages.get(target) !== source || !target.naturalWidth) return;
  waitingCoverImages.delete(target);
  const ready = !!imageRecord(target) || typeof target.decode !== "function" ||
    await target.decode().then(() => true, () => false);
  if (!target.isConnected || target.getAttribute("src") !== source) return;
  target.classList.remove("cover-loading");
  if (ready) target.classList.add("cover-arrived");
}, true);
document.addEventListener("error", ({ target }) => {
  if (!(target instanceof HTMLImageElement)) return;
  const path = imageRecord(target)?.path || target.getAttribute("src") || "";
  if (!coverPath.test(path)) return;
  waitingCoverImages.delete(target);
  target.classList.remove("cover-loading");
  target.src = missingCoverImage;
}, true);
function scheduleImageObservation() {
  if (imageObservationQueued) return;
  imageObservationQueued = true;
  requestAnimationFrame(() => {
    imageObservationQueued = false;
    for (const image of observedCoverImages)
      if (!image.isConnected) {
        coverImageObserver?.unobserve(image);
        observedCoverImages.delete(image);
      }
    const mounted = new Set();
    for (const image of document.querySelectorAll("img")) {
      const record = imageRecord(image);
      if (record) mounted.add(record);
      else if (!image.complete && coverPath.test(image.getAttribute("src") || "")) {
        waitingCoverImages.set(image, image.getAttribute("src"));
        image.classList.add("cover-loading");
      }
      if (!record?.tracked || record.url || record.pending || record.error)
        continue;
      if (coverImageObserver) {
        coverImageObserver.observe(image);
        observedCoverImages.add(image);
      } else loadImageRecord(record);
    }
    for (const record of queuedCovers) {
      if (mounted.has(record)) continue;
      queuedCovers.delete(record);
      record.pending = false;
    }
    if (imageCache.size > 180) {
      const frame = document.getElementById("book-frame")?.contentDocument;
      for (const image of frame?.images || []) {
        const record = imageRecord(image);
        if (record) mounted.add(record);
      }
      for (const record of imageCache.values()) {
        if (imageCache.size <= 180) break;
        if (!mounted.has(record) && !record.pending) forgetImage(record);
      }
    }
  });
}
function tracksCover(book) {
  return S.config.indexing?.extract_visible_covers &&
    (book?.cover_source === "embedded" && book.metadata_state !== "failed" ||
      S.lanReader && book?.format !== "txt" && needsCoverRefresh(book));
}
function protectedImage(path, book = null) {
  const tracked = tracksCover(book);
  if (!authToken && !tracked) return path;
  const existing = imageCache.get(path);
  if (existing) {
    if (book) existing.book = book;
    if (existing.tracked && !existing.url) scheduleImageObservation();
    return existing.url || existing.placeholder;
  }
  const placeholder =
    (book ? missingCoverImage : "data:image/svg+xml," + encodeURIComponent(
      '<svg xmlns="http://www.w3.org/2000/svg" width="200" height="300"><rect width="200" height="300" fill="#171e28"/></svg>',
    )) +
    "#" +
    encodeURIComponent(path);
  const record = {
    path,
    placeholder,
    url: null,
    book,
    tracked,
    state: "",
    attempts: 0,
    pending: false,
    deadline: 0,
    nextRetry: 0,
  };
  imageCache.set(path, record);
  imageSources.set(placeholder, record);
  scheduleImageObservation();
  if (!tracked) loadImageRecord(record);
  return placeholder;
}
function loadImageRecord(record) {
  if (record.pending || imageCache.get(record.path) !== record) return;
  record.pending = true;
  if (!record.book) return fetchImageRecord(record);
  queuedCovers.add(record);
  drainCovers();
}
function drainCovers() {
  while (activeCoverRequests < 4 && queuedCovers.size) {
    const record = queuedCovers.values().next().value;
    queuedCovers.delete(record);
    activeCoverRequests++;
    void fetchImageRecord(record).finally(() => {
      activeCoverRequests--;
      drainCovers();
    });
  }
}
function fetchImageRecord(record) {
  record.attempts++;
  const read = async (signal) => {
    const response = await rawAPI(record.path, signal);
    return {
      blob: await response.blob(),
      state: response.headers.get("X-LibreShelf-Cover-State") || "",
      metadataState: response.headers.get("X-LibreShelf-Metadata-State") || "",
    };
  };
  return (record.book ? withRequestTimeout(10000, read) : read())
    .then(async ({ blob, state, metadataState }) => {
      if (imageCache.get(record.path) !== record) return;
      const url = URL.createObjectURL(blob);
      // Декодирование до замены сохраняет прежнюю обложку при медленном или повреждённом ответе.
      if (record.book && typeof Image.prototype.decode === "function") {
        const image = new Image();
        image.src = url;
        try {
          await image.decode();
        } catch (error) {
          URL.revokeObjectURL(url);
          throw error;
        }
      }
      if (imageCache.get(record.path) !== record) {
        URL.revokeObjectURL(url);
        return;
      }
      const previous = record.url;
      const reveal = record.book && state !== "fallback" && (!previous || record.state === "fallback");
      record.url = url;
      imageSources.set(record.url, record);
      record.state = state;
      record.metadataState = metadataState;
      record.error = "";
      if ((state === "fallback" || metadataState === "basic") && record.tracked) {
        record.deadline ||= Date.now() + 30000;
        record.nextRetry =
          Date.now() +
          [2000, 3000, 5000, 8000, 10000][Math.min(record.attempts - 1, 4)];
      }
      const docs = [
        document,
        document.getElementById("book-frame")?.contentDocument,
      ].filter(Boolean);
      for (const doc of docs)
        doc.querySelectorAll("img").forEach((image) => {
          const src = image.getAttribute("src");
          if (src !== record.placeholder && (!previous || src !== previous)) return;
          if (reveal) waitingCoverImages.set(image, url);
          image.src = url;
        });
      if (previous) {
        imageSources.delete(previous);
        URL.revokeObjectURL(previous);
      }
    })
    .catch((error) => {
      record.error = error.message;
    })
    .finally(() => {
      record.pending = false;
      if (imageCache.size > 180) scheduleImageObservation();
    });
}
function clearFailedImages() {
  for (const record of imageCache.values())
    if (record.error) forgetImage(record);
}
function refreshEvictedCovers() {
  if (!S.config.indexing?.extract_visible_covers) return;
  const now = Date.now(),
    requests = new Set();
  for (const image of document.querySelectorAll("img")) {
    const record = imageRecord(image);
    if (
      !record?.tracked ||
      (record.state !== "fallback" && record.metadataState !== "basic") ||
      record.pending ||
      record.attempts >= 6 ||
      now > record.deadline ||
      now < record.nextRetry ||
      !visibleElement(image, image.closest(".catalog-scroll,.inspector,.page,.modal-body"))
    )
      continue;
    if (!tracksCover(record.book)) continue;
    requests.add(record);
  }
  for (const record of requests) loadImageRecord(record);
}
const statusText = (book) => {
  if (book.availability === "missing")
    return tr("Файл отсутствует", "File missing", "Файл жоқ");
  if (["offline", "unavailable"].includes(book.availability))
    return tr("Источник недоступен", "Source unavailable", "Дереккөз қолжетімсіз");
  if (["error", "corrupt"].includes(book.availability))
    return tr("Ошибка чтения", "Read error", "Оқу қатесі");
  if (book.availability === "present")
    return tr("Файл доступен", "File available", "Файл қолжетімді");
  if (book.location?.url)
    return tr("Из сетевого каталога", "From network catalog", "Желілік каталогтан");
  return tr("Файл ещё не проверен", "File not yet verified", "Файл әлі тексерілмеген");
};
function abort(key) {
  controllers.get(key)?.abort();
  const c = new AbortController();
  controllers.set(key, c);
  return c.signal;
}
async function api(path, options = {}) {
  const { method = "GET", body, signal, keepalive = false, activity, audio = false, fileType, anonymous = false } = options;
  const rawBody = body instanceof FormData || body instanceof Blob;
  const headers = { Accept: fileType ? `${fileType}, application/json` : audio ? `${document.createElement("audio").canPlayType('audio/ogg; codecs="opus"') ? "audio/ogg, " : ""}audio/wav, application/json` : "application/json" };
  if (activity) headers["X-LibreShelf-Activity"] = activity;
  const lanControl = S.lanReader && lanRoutes.has(path);
  const generation = lanSessionGeneration;
  if (lanControl) {
    if (!onLANSettings() || (path !== lanSession && !canManageLAN())) throw new DOMException("Inactive", "AbortError");
    headers["X-LibreShelf-Client"] = "web";
  }
  if (authToken && !anonymous && !S.lanReader) headers.Authorization = "Bearer " + authToken;
  if (method !== "GET") {
    headers["X-LibreShelf-Client"] = "web";
    if (!rawBody) headers["Content-Type"] = "application/json";
  }
  let response;
  try {
    response = await fetch("/api/v1" + path, {
      method,
      headers,
      body:
        body === undefined
          ? undefined
          : rawBody
            ? body
            : JSON.stringify(body),
      signal,
      keepalive,
      credentials: anonymous ? "omit" : "same-origin",
      ...(lanControl ? { cache: "no-store", redirect: "error" } : {}),
    });
  } catch (e) {
    if (options.trackConnection !== false && e.name !== "AbortError" && e.name !== "TimeoutError") {
      S.offline = true;
      updateConnection();
    }
    throw e;
  }
  if (S.offline && options.trackConnection !== false) {
    S.offline = false;
    updateConnection();
    void checkBrowserServerVersion(true);
  }
  if (response.status === 401 && !anonymous && !S.lanReader && options.reauthenticate !== false) {
    await requireToken();
    return api(path, options);
  }
  if (response.status === 204 && !audio) return null;
  const type = response.headers.get("content-type") || "";
  if (audio && response.ok && type.startsWith("audio/")) return response.blob();
  if (fileType && response.ok && type.split(";")[0] === fileType) return response;
  const value = type.includes("application/json")
    ? await response.json()
    : await response.text();
  if (lanControl && generation !== lanSessionGeneration) throw new DOMException("Stale", "AbortError");
  if (lanControl && path !== lanSession && response.status === 401) {
    expireLANSettings();
    throw new DOMException("Expired", "AbortError");
  }
  if (!response.ok) throw apiResponseError(response, value, tr);
  if (audio) throw new Error(tr("Сервер не вернул аудио", "The server did not return audio", "Сервер аудионы қайтармады"));
  if (fileType) throw new Error(tr("Сервер не вернул запрошенный файл", "The server did not return the requested file", "Сервер сұралған файлды қайтармады"));
  if (method === "GET" && path === "/settings") {
    const access = response.headers.get("X-LibreShelf-Access");
    S.lanReader = !androidClient && access === "lan-reader";
    S.lanAdmin = S.lanReader && location.protocol === "http:" && response.headers.get("X-LibreShelf-LAN-Admin") === "1";
    if (S.lanReader) {
      authToken = "";
      sessionStorage.removeItem("libreshelf.token");
    }
    S.mobileAccess = androidClient || S.lanReader || access === "reader";
    S.metadataEdit = !androidClient && !S.lanReader && response.headers.get("X-LibreShelf-Metadata-Edit") === "1";
    S.audiobookFolder = !androidClient && !S.lanReader && response.headers.get("X-LibreShelf-Audiobook-Folder") || "";
    S.releaseVersion = androidClient || S.lanReader ? "" : response.headers.get("X-LibreShelf-Release-Check") || "";
    S.shtormInstall = !androidClient && !S.lanReader && response.headers.get("X-LibreShelf-Narration-Install") === "1";
    if (!androidClient && !canManageLocalServer()) browserServerVersion ||= S.releaseVersion;
    S.automaticReleaseCheck = Boolean(S.releaseVersion) && response.headers.get("X-LibreShelf-Release-Automatic") === "1";
    scheduleDesktopReleaseCheck();
    S.lanReaderPolicy = !androidClient && !S.lanReader && response.headers.get("X-LibreShelf-LAN-Reader-Policy") === "1";
    S.opdsPublication = !androidClient && !S.lanReader && response.headers.get("X-LibreShelf-OPDS-Publication") === "1";
  }
  return value;
}
function fire(promise) {
  Promise.resolve(promise).catch((e) => {
    if (e.name !== "AbortError") toast(e.message || String(e), "error");
  });
}
function updateConnection() {
  const el = document.getElementById("connection-state");
  if (!el) return;
  if (androidClient) {
    const status = S.android;
    const imports = status?.imports;
    const label = status?.conflicts
      ? tr("Есть различия между устройствами", "Changes differ across devices", "Құрылғылардағы өзгерістер әртүрлі")
      : imports?.auth ? tr("Проверьте вход на сервер", "Check your server sign-in", "Серверге кіру деректерін тексеріңіз")
        : !status?.online ? tr("Офлайн · книги на устройстве", "Offline · books on this device", "Офлайн · осы құрылғыдағы кітаптар")
        : imports?.active ? tr("Отправляем книги", "Uploading books", "Кітаптар жіберіліп жатыр") + ` · ${n(imports.pending)}`
          : imports?.pending && (imports.rejected || imports.access || imports.file || status.offline_writes === false)
            ? tr("Есть неотправленные книги", "Some books were not uploaded", "Кейбір кітаптар жіберілмеді")
            : status.pending ? tr("Синхронизация изменений", "Syncing changes", "Өзгерістер синхрондалып жатыр") : "";
    const found = status?.server_found && !status.connected && !status.online;
    const brief = S.view !== "library" ? "" : status?.conflicts ? btn("android-conflicts", label, "refresh", "small outline")
      : found ? `<span>${esc(tr("Foliowake найден в локальной сети", "Foliowake found on this network", "Жергілікті желіден Foliowake табылды"))}</span><a class="btn small outline" href="/android/connect">${esc(tr("Подключить", "Connect", "Қосылу"))}</a>`
        : status?.connected && imports?.pending ? btn("android-import-status", label, "refresh", "small ghost")
          : status?.pending ? esc(label) : "";
    const markup = brief ? `<div class="android-connection row wrap" role="status">${brief}</div>` : "";
    if (el.innerHTML !== markup) el.innerHTML = markup;
    return;
  }
  const markup = S.offline
    ? `<div class="top-alert">${icon("warning")}${esc(tr("Нет связи с приложением. Ваши изменения остаются на экране.", "Connection lost. Your changes remain on screen.", "Қолданбамен байланыс үзілді. Өзгерістеріңіз экранда сақталып тұр."))}${btn("retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small ghost")}</div>`
    : browserServerChanged
      ? `<div class="top-alert server-version-alert" role="status">${esc(tr("Версия Foliowake на сервере изменилась.", "The Foliowake server version has changed.", "Сервердегі Foliowake нұсқасы өзгерді."))}${btn("refresh-browser-interface", tr("Обновить интерфейс", "Refresh interface", "Интерфейсті жаңарту"), "refresh", "small ghost")}</div>`
      : "";
  if (el.innerHTML !== markup) el.innerHTML = markup;
}
let androidEInkAppearance = false;
function applyAppearance(config = S.config) {
  const a = config.appearance || {};
  const theme = a.theme || "graphite";
  const eink = theme === "eink";
  if (androidClient && androidEInkAppearance !== eink) {
    androidEInkAppearance = eink;
    androidImmersiveRequest = androidImmersiveRequest.then(() => fetch("/android/appearance", {
      method: "POST", headers: { "X-LibreShelf-Client": "android" }, body: String(eink),
    })).catch(() => {});
  }
  const root = document.documentElement;
  if (root.dataset.theme !== theme) {
    root.dataset.theme = theme;
    const chromeTheme = document.querySelector('meta[name="theme-color"]');
    if (chromeTheme) chromeTheme.content = getComputedStyle(root).getPropertyValue("--bg").trim();
  }
  document.documentElement.dataset.density = a.density || "comfortable";
  document.documentElement.dataset.reduceMotion = String(!!a.reduce_motion);
  document.documentElement.style.setProperty(
    "--ui-scale",
    clamp(a.ui_scale || 1, 0.8, 1.5),
  );
  const colors = {
    blue: "#2f8cff",
    amber: "#e6b563",
    purple: "#a788fa",
    green: "#4fb99a",
    orange: "#e6a258",
    pink: "#db81b8",
  };
  const color =
    colors[a.accent] ||
    (String(a.accent || "").match(/^#[0-9a-f]{6}$/i) ? a.accent : null);
  if (color && !["gruvbox", "monochrome", "eink"].includes(a.theme)) {
    document.documentElement.style.setProperty("--accent", color);
    document.documentElement.style.setProperty(
      "--accent-rgb",
      [1, 3, 5].map((i) => parseInt(color.slice(i, i + 2), 16)).join(","),
    );
  } else {
    document.documentElement.style.removeProperty("--accent");
    document.documentElement.style.removeProperty("--accent-rgb");
  }
  applyDocumentLanguage(uiLanguage());
  document.title = `Foliowake — ${viewLabel(S.view)}`;
}
function toast(message, kind = "success", onAction, actionLabel = tr("Отменить", "Undo", "Болдырмау")) {
  const stack = document.getElementById("toasts");
  const previous = [...stack.children];
  if (kind === "error" && !onAction) {
    const duplicate = previous.find((item) => item.classList.contains("error") &&
      !item.querySelector(".btn") && item.querySelector(".toast-text")?.textContent === message);
    if (duplicate) return duplicate;
  }
  const el = document.createElement("div");
  el.className = `toast ${kind}`;
  el.setAttribute("role", kind === "error" ? "alert" : "status");
  el.innerHTML = `${icon(kind === "error" ? "warning" : "check")}<span class="toast-text">${esc(message)}</span>${onAction ? `<button class="btn ghost small" type="button">${esc(actionLabel)}</button>` : ""}<button class="icon-btn" type="button" aria-label="${esc(tr("Закрыть", "Dismiss", "Жабу"))}">${icon("close")}</button>`;
  let timer;
  const schedule = () => {
    clearTimeout(timer);
    timer = setTimeout(
      () => el.remove(),
      onAction ? 12000 : kind === "error" ? 14000 : 5500,
    );
  };
  el.lastElementChild.onclick = () => el.remove();
  if (onAction)
    el.querySelector(".btn").onclick = () => {
      el.remove();
      fire(onAction());
    };
  el.addEventListener("mouseenter", () => clearTimeout(timer));
  el.addEventListener("focusin", () => clearTimeout(timer));
  el.addEventListener("mouseleave", schedule);
  el.addEventListener("focusout", schedule);
  if (previous.length >= 3) {
    const dismissible = previous.filter((item) => !item.contains(document.activeElement));
    (dismissible.find((item) => !item.querySelector(".btn")) || dismissible[0]).remove();
  }
  stack.append(el);
  schedule();
  return el;
}
function showModal(
  title,
  subtitle,
  body,
  submit,
  submitText = tr("Сохранить", "Save", "Сақтау"),
  options = {},
) {
  closeMenu();
  if (layer.firstChild) closeModal(true);
  modalFocus = options.returnFocus || document.activeElement;
  modalSubmit = submit;
  modalCancel = options.onCancel || null;
  const confirm = options.confirmLink
    ? `<a class="btn primary" href="${esc(options.confirmLink)}">${esc(submitText)}</a>`
    : submit ? `<button class="btn primary" type="submit">${esc(submitText)}</button>` : "";
  layer.innerHTML = `<div class="modal-backdrop"><section role="dialog" aria-modal="true" aria-labelledby="modal-title" class="modal ${options.wide ? "wide" : ""} ${esc(options.className || "")}"><header class="modal-header"><div><h2 id="modal-title">${esc(title)}</h2>${subtitle ? `<p>${esc(subtitle)}</p>` : ""}</div>${ib("modal-close", tr("Закрыть", "Close", "Жабу"), "close")}</header><form id="modal-form" novalidate><div class="modal-body">${body}<div id="modal-error" class="error-box" hidden></div></div><footer class="modal-footer">${options.hint ? `<span class="modal-hint">${esc(options.hint)}</span>` : ""}${btn("modal-close", options.cancelText || tr("Отмена", "Cancel", "Бас тарту"), "", "ghost")}${confirm}</footer></form></section></div>`;
  const form = document.getElementById("modal-form");
  form.style.display = "contents";
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const b = form.querySelector("[type=submit]"),
      err = document.getElementById("modal-error");
    if (!form.reportValidity()) return;
    err.hidden = true;
    if (b) b.disabled = true;
    try {
      if (modalSubmit) await modalSubmit(new FormData(form), form);
      if (form.isConnected) {
        if (options.keepOpen) b.disabled = false;
        else closeModal(false);
      }
    } catch (e) {
      err.hidden = false;
      err.textContent = e.message || String(e);
      if (b) b.disabled = false;
    }
  });
  requestAnimationFrame(() => {
    if (form.isConnected && !layer.contains(document.activeElement))
      layer.querySelector("input,select,textarea,button")?.focus();
  });
}
function closeModal(cancelled = true) {
  if (!layer.firstChild) return;
  if (cancelled && modalCancel) modalCancel();
  layer.innerHTML = "";
  modalSubmit = null;
  modalCancel = null;
  const target = modalFocus;
  modalFocus = null;
  if (target) focusRestore({ element: target, id: target.id });
}

// HTTP-администратор управляет только публикациями. Читалка остаётся гостевой.
const lanSession = "/lan-admin/session";
const lanRoutes = new Set([lanSession, "/lan-reader/sources", "/opds-publication"]);
const onLANSettings = () => S.lanAdmin && S.lanReader && S.view === "settings";
const canManageLAN = () => onLANSettings() && lanSessionState === "active";
let lanSessionState = "checking", lanSessionError = "", lanSessionGeneration = 0, lanSessionTimer;

function resetLANSettings() {
  ++lanSessionGeneration;
  clearTimeout(lanSessionTimer);
  lanSessionState = "checking";
  lanSessionError = "";
  if (layer.querySelector(".lan-admin-modal")) closeModal(false);
}

function expireLANSettings() {
  resetLANSettings();
  lanSessionState = "login";
  lanSessionError = tr("Сеанс admin завершён. Войдите снова.", "The admin session ended. Sign in again.", "admin сеансы аяқталды. Қайта кіріңіз.");
  if (onLANSettings()) render();
}

async function updateLANSession(method = "GET", form) {
  if (!onLANSettings() || lanSessionState === "pending") return;
  const generation = ++lanSessionGeneration;
  const password = form?.elements.password;
  const body = password ? { username: "admin", password: password.value } : undefined;
  if (password) password.value = "";
  lanSessionState = "pending";
  lanSessionError = "";
  render();
  try {
    const session = await withRequestTimeout(12000, (signal) => api(lanSession, { method, body, signal }));
    if (generation !== lanSessionGeneration || !onLANSettings()) return;
    lanSessionState = session?.active === true ? "active" : "login";
    clearTimeout(lanSessionTimer);
    if (session.active) {
      const remaining = Number.isInteger(session.remaining_seconds) ? session.remaining_seconds : 0;
      lanSessionTimer = setTimeout(expireLANSettings, Math.min(900, Math.max(0, remaining)) * 1000);
    }
  } catch (e) {
    if (generation !== lanSessionGeneration || !onLANSettings()) return;
    lanSessionState = method === "DELETE" ? "active" : "login";
    lanSessionError = e.status === 429
      ? tr("Слишком много попыток. Повторите позже.", "Too many attempts. Try again later.", "Әрекеттер тым көп. Кейінірек қайталаңыз.")
      : method === "POST" && e.status === 401
        ? tr("Неверный пароль admin.", "Incorrect admin password.", "admin құпиясөзі қате.")
        : method === "DELETE"
          ? tr("Не удалось выйти. Проверьте сеть и повторите выход.", "Could not sign out. Check the connection and try signing out again.", "Шығу мүмкін болмады. Желіні тексеріп, қайта шығып көріңіз.")
          : tr("Проверьте подключение и доступ admin в настройках пакета.", "Check the connection and admin access in the package settings.", "Желі мен пакет баптауларындағы admin рұқсатын тексеріңіз.");
  }
  render();
  if (method !== "GET") document.querySelector("#lan-admin-password, #lan-admin-controls button")?.focus();
}

function lanSettingsHTML() {
  const active = lanSessionState === "active";
  const waiting = ["checking", "pending"].includes(lanSessionState);
  const warning = tr(
    "HTTP не шифрует пароли и данные сеанса. Используйте только доверенную домашнюю сеть. Не вводите пароль DSM.",
    "HTTP sends passwords and session data unencrypted. Use only a trusted home network. Never enter your DSM password.",
    "HTTP құпиясөздер мен сеанс деректерін шифрламайды. Тек сенімді үй желісін пайдаланыңыз. DSM құпиясөзін енгізбеңіз.",
  );
  const controls = active ? `<div id="lan-admin-controls" class="stack">
    <div class="row between wrap"><strong>admin</strong>${btn("lan-admin-logout", tr("Выйти", "Sign out", "Шығу"), "", "outline")}</div>
    <div class="panel stack">
      ${btn("lan-reader-policy", tr("Источники веб-читалки по HTTP", "Sources for reading over HTTP", "HTTP арқылы оқуға арналған дереккөздер"), "folder", "outline")}
      <p>${esc(tr("Выберите, какие папки и INPX гости смогут читать без входа.", "Choose which folders and INPX sources guests can read without signing in.", "Қонақтар жүйеге кірмей оқи алатын қалталар мен INPX дереккөздерін таңдаңыз."))}</p>
    </div>
    <div class="panel stack">
      ${btn("opds-publication", tr("Каталог OPDS", "OPDS catalogue", "OPDS каталогы"), "book", "outline")}
      <p>${esc(tr("Опубликуйте гостевые источники для внешних читалок с отдельным паролем OPDS. Каталог HTTPS не изменится.", "Publish guest sources for external readers with a separate OPDS password. The HTTPS catalogue stays unchanged.", "Қонақ дереккөздерін сыртқы оқу қолданбаларына бөлек OPDS құпиясөзімен жариялаңыз. HTTPS каталогы өзгермейді."))}</p>
    </div>
  </div>` : `<form class="panel stack" id="lan-admin-login" method="post">
    ${field(tr("Имя пользователя", "Username", "Пайдаланушы аты"), input("username", "admin", "text", 'readonly autocomplete="username"'))}
    ${field(tr("Пароль admin", "Admin password", "admin құпиясөзі"), input("password", "", "password", 'id="lan-admin-password" required autocomplete="current-password" aria-describedby="lan-admin-warning lan-admin-hint"'))}
    <p id="lan-admin-hint">${esc(tr("Введите пароль, заданный при установке или обновлении пакета Foliowake.", "Use the password you set when installing or updating the Foliowake package.", "Foliowake пакетін орнатқанда немесе жаңартқанда орнатқан құпиясөзді енгізіңіз."))}</p>
    <button type="submit" class="btn primary">${esc(tr("Войти", "Sign in", "Кіру"))}</button>
  </form>`;
  return `<section class="page" id="settings-page"><div class="page-inner lan-admin">
    ${sectionTitle(viewLabel("settings"), tr("Управление по HTTP · Сеанс на 15 минут", "HTTP management · 15-minute session", "HTTP арқылы басқару · 15 минуттық сеанс"))}
    <div id="lan-admin-warning">${icon("warning")}<p>${esc(warning)}</p></div>
    ${lanSessionError ? `<div role="alert" class="error-box">${esc(lanSessionError)}</div>` : ""}
    ${waiting ? '<div role="status" class="spinner"></div>' : controls}
  </div></section>`;
}

async function showLANReaderPolicy() {
  if (!S.lanReaderPolicy && !canManageLAN()) return;
  const { sources, selected } = await api("/lan-reader/sources", { reauthenticate: false });
  const choices = sources.map((source) => `<label class="check"><input type="checkbox" name="source" value="${esc(source.id)}" ${selected.includes(source.id) ? "checked" : ""}><span>${esc(source.name)}</span></label>`).join("");
  showModal(tr("Источники веб-читалки по HTTP", "Sources for reading over HTTP", "HTTP арқылы оқуға арналған дереккөздер"),
    tr("Отмеченные источники доступны для чтения устройствам в домашней подсети, если в DSM включена веб-читалка по HTTP.", "Selected sources can be read from the home subnet when the HTTP reader is enabled on the server.", "DSM-де HTTP веб-оқу қосылған болса, таңдалған дереккөздер үй желісіндегі құрылғыларға қолжетімді."),
    choices || `<p>${esc(tr("Нет активных файловых источников.", "There are no enabled file sources.", "Белсенді файл дереккөздері жоқ."))}</p>`,
    async (form) => {
      await api("/lan-reader/sources", { method: "PUT", body: { selected: form.getAll("source") }, reauthenticate: false });
      if (canManageLAN()) {
        catalogDirty = true;
        fire(refreshOverview());
      }
      toast(tr("Доступ к источникам обновлён", "Source access updated", "Дереккөздерге қолжетімділік жаңартылды"));
    }, undefined, { className: canManageLAN() ? "lan-admin-modal" : "" });
}

async function showOPDSPublication(publication) {
  if (!S.opdsPublication && !canManageLAN()) return;
  const state = publication || await api("/opds-publication", { reauthenticate: false });
  const server = mobileServerState.current;
  const loopback = /^(?:localhost|127\.[\d.]+|\[::1\])$/.test(location.hostname);
  const base = canManageLAN() ? location.origin : [server?.browser_url, server?.secure_url, location.origin].find((value, index) =>
    value?.startsWith("https://") || index === 2 && loopback);
  const address = base ? new URL(state.path, base).href : "";
  const v2 = base && state.path_v2 ? new URL(state.path_v2, base).href : "";
  const choices = state.sources.map((source) => `<label class="check"><input type="checkbox" name="source" value="${esc(source.id)}" ${state.selected.includes(source.id) ? "checked" : ""}><span>${esc(source.name)}</span></label>`).join("");
  const copy = (id, label) => btn("mobile-server-copy", label, "copy", "outline", `data-target="${id}"`);
  const details = state.enabled ? `<div class="stack">
    ${address
      ? field("OPDS 1.2 · Atom", input("opds-address", address, "text", 'id="opds-publication-address" readonly'))
      : `<p>${esc(tr("Откройте HTTPS-адрес сервера, чтобы скопировать адрес каталога.", "Open the server over HTTPS to copy the catalogue address.", "Каталог мекенжайын көшіру үшін сервердің HTTPS мекенжайын ашыңыз."))}</p>`}
    ${address ? copy("opds-publication-address", tr("Копировать адрес OPDS 1.2", "Copy OPDS 1.2 address", "OPDS 1.2 мекенжайын көшіру")) : ""}
    ${v2 ? field("OPDS 2.0 · JSON", input("opds-address-v2", v2, "text", 'id="opds-publication-address-v2" readonly'))
      + copy("opds-publication-address-v2", tr("Копировать адрес OPDS 2.0", "Copy OPDS 2.0 address", "OPDS 2.0 мекенжайын көшіру")) : ""}
    ${field(tr("Имя пользователя", "Username", "Пайдаланушы аты"), input("opds-username", state.username, "text", "readonly"))}
    ${state.password ? `<p>${esc(tr("Сохраните пароль. Он показывается один раз.", "Save this password. It is shown once.", "Құпиясөзді сақтап алыңыз. Ол бір рет көрсетіледі."))}</p>
      ${field(tr("Пароль OPDS", "OPDS password", "OPDS құпиясөзі"), input("opds-password", state.password, "text", 'id="opds-publication-password" readonly autocomplete="off" spellcheck="false"'))}
      ${copy("opds-publication-password", tr("Копировать пароль", "Copy password", "Құпиясөзді көшіру"))}` : ""}
    ${btn("opds-publication-revoke", tr("Отозвать доступ", "Revoke access", "Қолжетімділікті қайтарып алу"), "stop", "outline")}</div>` : "";
  showModal(tr("Каталог OPDS", "OPDS catalogue", "OPDS каталогы"),
    state.enabled ? tr("Каталог включён", "Catalogue enabled", "Каталог қосылған") : tr("Каталог выключен", "Catalogue disabled", "Каталог өшірілген"),
    `<div class="stack">${details}<p>${esc(tr("Выберите источники для чтения во внешних читалках.", "Choose the sources that external readers may access.", "Сыртқы оқу қолданбаларында оқылатын дереккөздерді таңдаңыз."))}</p>
      ${choices || `<p>${esc(tr("Нет доступных файловых источников.", "No local file sources are available.", "Қолжетімді файл дереккөздері жоқ."))}</p>`}
      ${state.enabled && choices ? `<p class="muted">${esc(tr("Новый пароль отзовёт прежний доступ.", "A new password revokes the existing access.", "Жаңа құпиясөз бұрынғы қолжетімділікті жояды."))}</p>` : ""}</div>`,
    choices ? async (form) => {
      const saved = await api("/opds-publication", { method: "PUT", body: { selected: form.getAll("source") }, reauthenticate: false });
      await showOPDSPublication(saved);
    } : null,
    state.enabled ? tr("Выдать новый пароль", "Issue a new password", "Жаңа құпиясөз беру") : tr("Включить и выдать пароль", "Enable and issue a password", "Қосу және құпиясөз беру"),
    { className: canManageLAN() ? "lan-admin-modal" : "", cancelText: tr("Закрыть", "Close", "Жабу") });
}

let releaseCheckTimer, desktopRelease;
let browserServerVersion = "", browserServerChanged = false;
let browserVersionChecking = false, nextBrowserVersionCheck = 0, browserRefreshPending = false;

async function checkBrowserServerVersion(reconnected = false) {
  if (androidClient || canManageLocalServer() || document.visibilityState === "hidden" || navigator.onLine === false ||
      browserVersionChecking || (!reconnected && Date.now() < nextBrowserVersionCheck)) return;
  browserVersionChecking = true;
  nextBrowserVersionCheck = Date.now() + 3000;
  try {
    const server = await withRequestTimeout(4000, (signal) => api("/health", { signal, reauthenticate: false, trackConnection: false }));
    if (!server?.ready || typeof server.version !== "string" || !server.version) return;
    browserServerVersion ||= server.version;
    const changed = browserServerVersion !== server.version;
    if (changed !== browserServerChanged || S.offline) {
      browserServerChanged = changed;
      S.offline = false;
      updateConnection();
    }
  } catch {
    // Следующее переподключение или возвращение во вкладку даёт новую попытку.
  } finally {
    browserVersionChecking = false;
  }
}

async function refreshBrowserInterface() {
  if (browserRefreshPending || !browserServerChanged) return;
  const editing = () => S.settingsDirty || Boolean(layer.firstChild);
  const editingMessage = tr("Сначала завершите редактирование или закройте диалог.", "Finish editing or close the dialog before refreshing.", "Алдымен өңдеуді аяқтаңыз немесе диалогты жабыңыз.");
  if (editing()) throw new Error(editingMessage);
  browserRefreshPending = true;
  try {
    const reader = S.view === "reader" ? S.reader : null;
    if (reader?.session) {
      await stopNarration(reader);
      await saveReaderPosition();
      if (S.reader !== reader || (!S.lanReader && (reader.positionConflict || localStorage.getItem("libreshelf.pendingPosition." + reader.book.id)))) {
        throw new Error(tr("Дождитесь сохранения позиции чтения.", "Wait for the reading position to save.", "Оқу орны сақталғанша күтіңіз."));
      }
    }
    if (editing()) throw new Error(editingMessage);
    location.reload();
  } finally {
    browserRefreshPending = false;
  }
}

const releaseRetryDelay = 60 * 60 * 1000;
function scheduleDesktopReleaseCheck(delay = 5000) {
  if (!S.automaticReleaseCheck || releaseCheckTimer) return;
  releaseCheckTimer = setTimeout(async () => {
    let next = releaseRetryDelay;
    try {
      if (!S.automaticReleaseCheck) return;
      if (document.visibilityState === "hidden" || navigator.onLine === false) {
        next = 60000;
        return;
      }
      const installed = S.releaseVersion;
      const release = await withRequestTimeout(12000, (signal) => api("/updates/check?background=1", {
        method: "POST", signal, reauthenticate: false, trackConnection: false,
      }));
      if (!S.automaticReleaseCheck || installed !== S.releaseVersion || release?.current !== installed) return;
      if (release.newer && release.latest !== desktopRelease?.latest) {
        toast(`${tr("Доступно обновление", "Update available", "Жаңарту қолжетімді")} · ${release.latest}`,
          "success", () => showReleaseCheck(), tr("Подробнее", "Details", "Толығырақ"));
      }
      desktopRelease = release.newer ? release : null;
      next = 24 * releaseRetryDelay;
    } catch (error) {
      if (error.status === 429) next = 60000;
    } finally {
      releaseCheckTimer = undefined;
      scheduleDesktopReleaseCheck(next);
    }
  }, delay);
}

const desktopPreparationStages = {
  checking: ["Проверяем выпуск…", "Checking the release…", "Шығарылым тексеріліп жатыр…"],
  downloading: ["Скачиваем пакет…", "Downloading the package…", "Пакет жүктеліп жатыр…"],
  verifying: ["Проверяем целостность и происхождение…", "Checking integrity and provenance…", "Тұтастығы мен шығу тегі тексеріліп жатыр…"],
  unpacking: ["Распаковываем проверенный пакет…", "Extracting the verified package…", "Тексерілген пакет ашылып жатыр…"],
};

const desktopUpdateErrors = {
  checking: ["Не удалось проверить выпуск или подготовить установку.", "Could not check the release or prepare the installation.", "Шығарылымды тексеру немесе орнатуға дайындау мүмкін болмады."],
  downloading: ["Не удалось скачать пакет.", "Could not download the package.", "Пакетті жүктеп алу мүмкін болмады."],
  verifying: ["Не удалось подтвердить целостность и происхождение пакета.", "Could not verify package integrity and provenance.", "Пакеттің тұтастығы мен шығу тегін растау мүмкін болмады."],
  unpacking: ["Не удалось распаковать или сохранить проверенный пакет.", "Could not extract or save the verified package.", "Тексерілген пакетті ашу немесе сақтау мүмкін болмады."],
  prepared_missing: ["Папка подготовленного выпуска переместилась или недоступна.", "The prepared release folder was moved or is unavailable.", "Дайындалған шығарылым бумасы жылжытылған немесе қолжетімсіз."],
  handoff: ["Не удалось передать управление процессу установки.", "Could not hand off to the installer.", "Орнатушыға басқаруды беру мүмкін болмады."],
  profile_busy: ["Профиль занят. Закройте другие экземпляры Foliowake.", "The profile is busy. Close other Foliowake instances.", "Профиль бос емес. Foliowake бағдарламасының басқа даналарын жабыңыз."],
  installation: ["Не удалось установить подготовленный выпуск.", "Could not install the prepared release.", "Дайындалған шығарылымды орнату мүмкін болмады."],
  launch: ["Не удалось подтвердить запуск новой версии.", "Could not confirm the new version started.", "Жаңа нұсқаның іске қосылғанын растау мүмкін болмады."],
  previous_launch: ["Не удалось запустить предыдущую версию.", "Could not start the previous version.", "Алдыңғы нұсқаны іске қосу мүмкін болмады."],
  reveal: ["Не удалось открыть папку выпуска.", "Could not open the release folder.", "Шығарылым бумасын ашу мүмкін болмады."],
};
function desktopUpdateError(code) {
  const text = Object.hasOwn(desktopUpdateErrors, code) && desktopUpdateErrors[code];
  return text ? tr(...text) : tr("Ошибка обновления.", "Update error.", "Жаңарту қатесі.");
}

function mountDesktopPreparation(scope) {
  const section = scope.querySelector("[data-prepare-release]");
  if (!section) return;
  const version = section.dataset.prepareRelease;
  section.innerHTML = `<p role="status" hidden></p><details class="muted" hidden><summary>${esc(tr("Технические подробности", "Technical details", "Техникалық мәліметтер"))}</summary><p data-update-error></p></details><progress aria-label="${esc(tr("Скачивание пакета", "Package download", "Пакетті жүктеп алу"))}" hidden></progress>
    <div class="row wrap">
      <button class="btn primary" type="button" data-prepare="Prepare" hidden>${esc(tr("Подготовить пакет", "Prepare package", "Пакетті дайындау"))}</button>
      <button class="btn ghost" type="button" data-prepare="Cancel" hidden>${esc(tr("Отменить подготовку", "Cancel preparation", "Дайындаудан бас тарту"))}</button>
      <button class="btn primary" type="button" data-prepare="Install" hidden>${esc(tr("Установить и перезапустить", "Install and restart", "Орнату және қайта іске қосу"))}</button>
      <button class="btn outline" type="button" data-prepare="Reveal" hidden>${esc(tr("Показать папку выпуска", "Show release folder", "Шығарылым бумасын көрсету"))}</button>
    </div>`;
  const status = section.querySelector("[role=status]");
  const diagnostics = section.querySelector("details");
  const diagnosticText = diagnostics.querySelector("[data-update-error]");
  const progress = section.querySelector("progress");
  const prepare = section.querySelector('[data-prepare="Prepare"]');
  const cancel = section.querySelector('[data-prepare="Cancel"]');
  const install = section.querySelector('[data-prepare="Install"]');
  const reveal = section.querySelector('[data-prepare="Reveal"]');
  let timer, pending, current;
  const paint = (state) => {
    const stage = desktopPreparationStages[state.phase];
    const matching = state.version === version;
    const ready = matching && state.phase === "ready";
    const installing = state.phase === "installing";
    const unavailable = state.phase === "unavailable";
    const error = matching && (ready || state.phase === "error") && state.error;
    diagnosticText.textContent = error || "";
    diagnostics.hidden = !error;
    const text = stage ? tr(...stage)
      : unavailable ? tr("Обновите эту установку её штатным способом.", "Use this installation’s usual update method.", "Бұл орнатылымды әдеттегі жаңарту тәсілімен жаңартыңыз.")
      : installing ? tr("Закрываем Foliowake для установки…", "Closing Foliowake to install…", "Орнату үшін Foliowake жабылып жатыр…")
      : ready && state.error ? desktopUpdateError(state.error_code)
      : ready && state.can_install ? tr("Пакет проверен. Для установки Foliowake закроется и создаст снимок профиля.", "Package verified. Foliowake will close and create a profile snapshot to install it.", "Пакет тексерілді. Орнату үшін Foliowake жабылып, профильдің көшірмесін жасайды.")
      : ready ? tr("Пакет проверен и подготовлен для установки вручную.", "The verified package is ready for manual installation.", "Пакет тексеріліп, қолмен орнатуға дайындалды.")
      : matching && state.phase === "error" ? desktopUpdateError(state.error_code)
      : matching && state.phase === "canceled" ? tr("Подготовка отменена.", "Preparation canceled.", "Дайындау тоқтатылды.") : "";
    if (status.textContent !== text) status.textContent = text;
    status.hidden = !text;
    progress.hidden = state.phase !== "downloading" || !state.total;
    if (!progress.hidden) {
      progress.max = state.total;
      progress.value = state.downloaded || 0;
    }
    prepare.hidden = unavailable || ready && !state.error || installing || !!stage;
    prepare.textContent = ready ? tr("Подготовить заново", "Prepare again", "Қайта дайындау") : tr("Подготовить пакет", "Prepare package", "Пакетті дайындау");
    cancel.hidden = !stage;
    install.hidden = !ready || !state.can_install;
    reveal.hidden = !ready;
    if (stage || installing) timer = setTimeout(() => void request("Status"), 400);
  };
  async function request(method) {
    if (!section.isConnected || pending) return;
    clearTimeout(timer);
    pending = true;
    const actionButtons = method === "Status" ? [] : [prepare, cancel, install, reveal];
    for (const button of actionButtons) button.disabled = true;
    let bridge = false;
    try {
      if (method === "Install") {
        if (S.settingsDirty) throw new Error(tr("Сохраните изменения настроек перед перезапуском.", "Save settings changes before restarting.", "Қайта іске қоспас бұрын баптаулар өзгерістерін сақтаңыз."));
        if (S.view === "reader" && S.reader?.session) {
          await stopNarration(S.reader);
          await saveReaderPosition();
          if (localStorage.getItem("libreshelf.pendingPosition." + S.reader.book.id)) {
            throw new Error(tr("Дождитесь сохранения позиции перед перезапуском.", "Wait for the reading position to save before restarting.", "Қайта іске қоспас бұрын оқу орны сақталғанша күтіңіз."));
          }
        }
      }
      bridge = true;
      current = await window.mygo.call("DesktopUpdate." + method, ...(method === "Prepare" ? [version] : []));
      if (section.isConnected) paint(current);
    } catch (error) {
      if (section.isConnected) {
        if (current) paint(current);
        const detail = error.message || String(error);
        const code = { Status: "checking", Prepare: "checking", Install: "handoff", Reveal: "reveal" }[method];
        status.textContent = bridge ? desktopUpdateError(code) : detail;
        diagnosticText.textContent = bridge ? detail : "";
        diagnostics.hidden = !bridge;
        status.hidden = false;
      }
    } finally {
      for (const button of actionButtons) button.disabled = false;
      pending = false;
    }
  }
  section.addEventListener("click", (event) => {
    const method = event.target.closest("button[data-prepare]")?.dataset.prepare;
    if (method) void request(method);
  });
  void request("Status");
}

async function notifyDesktopInstall() {
  if (!S.automaticReleaseCheck || !canManageLocalServer()) return;
  const report = await window.mygo.call("DesktopUpdate.Outcome").catch(() => null);
  if (!report?.version) return;
  const problem = report.pending ? tr("Установка обновления не завершилась.", "The update installation did not finish.", "Жаңартуды орнату аяқталмады.") : report.error && desktopUpdateError(report.error_code);
  const title = problem ? tr("Не удалось завершить обновление", "Could not finish the update", "Жаңартуды аяқтау мүмкін болмады")
    : `${tr("Установлен Foliowake", "Installed Foliowake", "Foliowake орнатылды")} ${report.version}`;
  const details = () => showModal(title, "",
    `${problem ? `<p>${esc(problem)}</p>` : ""}${report.error ? `<details class="muted"><summary>${esc(tr("Технические подробности", "Technical details", "Техникалық мәліметтер"))}</summary><p>${esc(report.error)}</p></details>` : ""}${report.install ?
      `<p>${esc(tr("Папка установленного выпуска", "Installed release folder", "Орнатылған шығарылым бумасы"))} <strong>${esc(report.install)}</strong></p>` : ""}${report.previous ?
      `<p>${esc(tr("Предыдущая сборка", "Previous release", "Алдыңғы жинақ"))} <strong>${esc(report.previous)}</strong></p>` : ""}${report.recovery ?
      `<p>${esc(tr("Снимок профиля", "Profile snapshot", "Профиль көшірмесі"))} <strong>${esc(report.recovery)}</strong></p>` : ""}${report.install && report.install !== report.previous ?
      `<p>${esc(tr("Для следующих запусков используйте установленный выпуск из указанной папки.", "Use the installed release in the folder shown for future launches.", "Келесі іске қосуларда көрсетілген бумадағы орнатылған шығарылымды пайдаланыңыз."))}</p>` : ""}`, null, "",
    { cancelText: tr("Закрыть", "Close", "Жабу") });
  toast(title, problem ? "error" : "success", details, tr("Подробнее", "Details", "Толығырақ"));
}

function showShtormInstall() {
  if (!S.shtormInstall) return;
  let timer, pending = false, status;
  showModal(tr("Серверные голоса", "Server voices", "Сервер дауыстары"),
    tr("Выберите голос Shtorm для озвучки на сервере. Для загрузки моделей и Python-зависимостей нужен интернет.", "Select a Shtorm voice for narration on the server. Downloading models and Python dependencies requires internet access.", "Серверде дыбыстау үшін Shtorm дауысын таңдаңыз. Модельдер мен Python тәуелділіктерін жүктеу үшін интернет қажет."),
    `<div class="stack"><div role="status" id="shtorm-installed"></div>${field(tr("Модель", "Model", "Модель"), `<select id="shtorm-model"><option value="slow">Shtorm Slow Q8</option><option value="fast">Shtorm Fast Q8</option></select>`)}
    <p id="shtorm-download-size" class="muted"></p><label class="check"><input id="shtorm-confirm" type="checkbox"><span>${esc(tr("Подтверждаю загрузку модели и установку Python-зависимостей на сервере", "I confirm downloading the model and installing Python dependencies on the server", "Серверге модельді жүктеуді және Python тәуелділіктерін орнатуды растаймын"))}</span></label>
    <p id="shtorm-status" role="status"></p><progress id="shtorm-progress" hidden></progress>
    <div class="row wrap"><button class="btn primary" type="button" id="shtorm-start" disabled>${esc(tr("Установить голос", "Install voice", "Дауысты орнату"))}</button><button class="btn outline" type="button" id="shtorm-refresh">${esc(tr("Проверить снова", "Check again", "Қайта тексеру"))}</button><button class="btn outline" type="button" id="shtorm-cancel" hidden>${esc(tr("Отменить установку", "Cancel installation", "Орнатудан бас тарту"))}</button></div></div>`,
    null, "", { cancelText: tr("Готово", "Done", "Дайын"), onCancel: () => clearTimeout(timer) });
  const section = document.getElementById("shtorm-status");
  const form = section.closest("form"), model = form.querySelector("#shtorm-model"), confirm = form.querySelector("#shtorm-confirm");
  const start = form.querySelector("#shtorm-start"), cancel = form.querySelector("#shtorm-cancel"), refresh = form.querySelector("#shtorm-refresh");
  const progress = form.querySelector("#shtorm-progress"), installed = form.querySelector("#shtorm-installed"), downloadSize = form.querySelector("#shtorm-download-size");
  const active = () => ["queued", "running", "paused"].includes(status?.job?.state);
  const controls = () => {
    const busy = active();
    model.disabled = confirm.disabled = pending || busy;
    start.disabled = pending || busy || status?.state !== "ready" || !confirm.checked;
    cancel.hidden = !busy;
    cancel.disabled = refresh.disabled = pending;
  };
  const unavailable = {
    unsupported: tr("Установщик доступен в поддерживаемой серверной сборке DSM.", "The installer is available in a supported DSM server build.", "Орнатушы қолдау көрсетілетін DSM сервер жинағында қолжетімді."),
    missing_installer: tr("В этой сборке сервера нет установщика Shtorm.", "This server build has no Shtorm installer.", "Бұл сервер жинағында Shtorm орнатушысы жоқ."),
    missing_python: tr("На сервере требуется Python 3.9 или новее с venv и ensurepip. Установите его через Центр пакетов DSM и проверьте снова.", "The server requires Python 3.9 or later with venv and ensurepip. Install it through DSM Package Center and check again.", "Серверге venv және ensurepip бар Python 3.9 не жаңарақ нұсқасы қажет. Оны DSM пакет орталығынан орнатып, қайта тексеріңіз."),
    custom_directory: tr("Для отдельного каталога озвучки используйте ручную установку.", "Use manual installation for a custom narration directory.", "Озвучканың бөлек каталогы үшін қолмен орнатуды пайдаланыңыз."),
  };
  const phases = {
    space: tr("Проверяем свободное место", "Checking free space", "Бос орын тексерілуде"),
    runtime: tr("Подготовка Python и среды Phonon", "Preparing Python and Phonon", "Python және Phonon ортасы дайындалуда"),
    download: tr("Загрузка и проверка файлов", "Downloading and verifying files", "Файлдар жүктеліп, тексерілуде"),
    verify: tr("Проверяем синтез", "Checking synthesis", "Синтез тексерілуде"),
    done: tr("Голос проверен", "Voice verified", "Дауыс тексерілді"),
  };
  const paint = () => {
    const options = ["slow", "fast"].map((mode) => `Shtorm ${mode === "slow" ? "Slow" : "Fast"} Q8 · ${status.installed.includes(mode) ? tr("Установлен", "Installed", "Орнатылған") : tr("Не установлен", "Not installed", "Орнатылмаған")}`);
    installed.textContent = options.join(" · ");
    downloadSize.textContent = status.download_bytes > 0 ? `${tr("До", "Up to", "Шамамен")} ${fileSize(status.download_bytes)} · ${tr("модель и словари, дополнительно возможна загрузка Python-зависимостей. Уже проверенные файлы используются повторно.", "model and dictionaries, plus Python dependencies if needed. Verified files are reused.", "модель және сөздіктер, қажет болса Python тәуелділіктері қосымша жүктеледі. Тексерілген файлдар қайта пайдаланылады.")}` : "";
    const job = status.job;
    progress.hidden = !active();
    progress.removeAttribute("value");
    if (active() && job.phase === "download" && job.total > 0) {
      progress.max = job.total;
      progress.value = Math.min(job.processed, job.total);
    }
    const phase = phases[job?.phase] || tr("В очереди", "Queued", "Кезекте");
    const space = job?.phase === "space" ? `${tr("Нужно", "Required", "Қажет")} ${fileSize(job.total)} · ${tr("Свободно", "Free", "Бос орын")} ${fileSize(job.processed)}` : "";
    section.textContent = job?.state === "failed" ? [job.error, space].filter(Boolean).join(" · ") :
      job?.state === "completed" ? `${job.title} · ${tr("Голос установлен и проверен", "Voice installed and verified", "Дауыс орнатылып, тексерілді")}` :
      job?.state === "cancelled" ? tr("Установка отменена. Можно повторить.", "Installation cancelled. You can retry.", "Орнату тоқтатылды. Қайталауға болады.") :
      active() ? [job.title, phase, job.phase === "download" ? job.message : "", job.total > 0 && job.phase === "download" ? `${fileSize(job.processed)} / ${fileSize(job.total)}` : ""].filter(Boolean).join(" · ") :
      unavailable[status.state] || tr("Готов к установке", "Ready to install", "Орнатуға дайын");
    controls();
  };
  const update = async (method = "GET", body) => {
    if (pending || !section.isConnected) return;
    clearTimeout(timer);
    pending = true;
    controls();
    try {
      if (method !== "GET") {
        await api("/narration/install", { method, body, reauthenticate: false });
        confirm.checked = false;
      }
      const previous = status?.job;
      status = await api("/narration/install", { reauthenticate: false });
      if (!section.isConnected) return;
      if (status.job?.state === "completed" && (previous?.id !== status.job.id || previous.state !== "completed")) void loadNarrationVoices();
      paint();
    } catch (error) {
      if (section.isConnected) section.textContent = error.message;
    } finally {
      pending = false;
      if (section.isConnected) {
        controls();
        if (active()) timer = setTimeout(() => void update(), 1200);
      }
    }
  };
  confirm.addEventListener("change", controls);
  refresh.addEventListener("click", () => void update());
  start.addEventListener("click", () => void update("POST", { model: model.value, confirm: confirm.checked }));
  cancel.addEventListener("click", () => void update("DELETE"));
  void update();
}

function showReleaseCheck() {
  if (!S.releaseVersion) return;
  let controller;
  const currentLabel = tr("Текущая версия", "Current version", "Ағымдағы нұсқа");
  const latestLabel = tr("Последняя стабильная версия", "Latest stable version", "Соңғы тұрақты нұсқа");
  const link = (url, label) => `<a class="btn outline" href="${esc(url)}" ${canManageLocalServer() ? "" : 'target="_blank" rel="noopener noreferrer"'}>${esc(label)}</a>`;
  const releaseLabel = (release) => release.newer ? tr("Доступно обновление", "Update available", "Жаңарту қолжетімді") : tr("Новых обновлений нет", "No updates available", "Жаңа жаңартулар жоқ");
  const releaseDetails = (release) => {
    const url = safeURL(release.release_url);
    const size = release.package_size;
    let packageDetails = "";
    if (S.automaticReleaseCheck && release.newer && Number.isSafeInteger(size) && size >= 0) {
      packageDetails = size
        ? `<p>${esc(tr("Размер пакета", "Package size", "Пакет өлшемі"))} <strong>${esc(fileSize(size))}</strong></p>`
        : `<p>${esc(tr("Для этой системы нет совместимого переносимого пакета.", "No compatible portable package is available for this system.", "Бұл жүйеге үйлесімді тасымалды пакет жоқ."))}</p>`;
    }
    const preparation = S.automaticReleaseCheck && canManageLocalServer() && release.newer && size > 0
      ? `<section data-prepare-release="${esc(release.latest)}"></section>` : "";
    const updateMethods = release.newer && !canManageLocalServer() ? `<h3>${esc(tr("Установка на сервере", "Updating the server", "Серверді жаңарту"))}</h3>
      <ul><li>${esc(tr("Synology DSM. Установите пакет SPK через Центр пакетов.", "Synology DSM. Install the SPK through Package Center.", "Synology DSM. SPK пакетін Пакеттер орталығы арқылы орнатыңыз."))}</li>
      <li>${esc(tr("Менеджер пакетов. Обновите приложение тем же менеджером, через который установили его.", "Package manager. Use the same package manager you installed the application with.", "Пакет менеджері. Қолданбаны орнатқан пакет менеджері арқылы жаңартыңыз."))}</li>
      <li>${esc(tr("Переносимая сборка. Закройте сервер и запустите CLI из родительской папки установки.", "Portable build. Stop the server and run its CLI from the parent folder of the installation.", "Тасымалды жинақ. Серверді жабыңыз да, CLI-ді орнатылымның жоғарғы бумасынан іске қосыңыз."))} <code>check-update --install --data PROFILE</code></li></ul>
      ${link("https://github.com/mak-alex/foliowake/blob/main/docs/INSTALL.md#проверка-обновления-переносимой-сборки", tr("Инструкция по установке и откату", "Install and rollback instructions", "Орнату және алдыңғы нұсқаға қайту нұсқаулығы"))}` : "";
    return `<p>${esc(latestLabel)} <strong>${esc(release.latest)}</strong></p>${packageDetails}${release.notes ?
      `<h3>${esc(tr("Что изменилось", "What’s new", "Не өзгерді"))}</h3><p style="white-space:pre-wrap;overflow-wrap:anywhere">${esc(release.notes)}</p>` : ""}${url ?
      link(url, tr("Открыть выпуск на GitHub", "Open release on GitHub", "GitHub-та шығарылымды ашу")) : ""}${preparation}${updateMethods}`;
  };
  const known = S.automaticReleaseCheck && desktopRelease?.current === S.releaseVersion ? desktopRelease : null;
  showModal(tr("Обновления Foliowake", "Foliowake updates", "Foliowake жаңартулары"), "",
    `<p>${esc(currentLabel)} <strong id="release-installed">${esc(S.releaseVersion)}</strong></p><p id="release-status" role="status">${known ? esc(releaseLabel(known)) : ""}</p><div id="release-details">${known ? releaseDetails(known) : ""}</div>`,
    async (_, form) => {
      const status = form.querySelector("#release-status");
      const details = form.querySelector("#release-details");
      const request = new AbortController();
      controller = request;
      const timer = setTimeout(() => request.abort(), 12000);
      status.textContent = tr("Проверяем GitHub Releases…", "Checking GitHub Releases…", "GitHub шығарылымдары тексеріліп жатыр…");
      details.replaceChildren();
      try {
        const release = await api("/updates/check", { method: "POST", signal: request.signal, reauthenticate: false });
        if (!form.isConnected) return;
        if (S.automaticReleaseCheck && release.current === S.releaseVersion) desktopRelease = release.newer ? release : null;
        form.querySelector("#release-installed").textContent = release.current;
        status.textContent = releaseLabel(release);
        details.innerHTML = releaseDetails(release);
        mountDesktopPreparation(details);
      } catch (error) {
        if (!form.isConnected) return;
        status.textContent = "";
        details.innerHTML = link("https://github.com/mak-alex/foliowake/releases", tr("Выпуски на GitHub", "Releases on GitHub", "GitHub шығарылымдары"));
        if (request.signal.aborted) throw new Error(tr("Проверка обновлений заняла слишком много времени. Попробуйте ещё раз.", "Checking for updates took too long. Try again.", "Жаңартуларды тексеру тым ұзаққа созылды. Қайталап көріңіз."));
        throw error;
      } finally {
        clearTimeout(timer);
      }
    }, tr("Проверить обновления", "Check for updates", "Жаңартуларды тексеру"),
    { keepOpen: true, cancelText: S.automaticReleaseCheck ? tr("Позже", "Later", "Кейінірек") : tr("Закрыть", "Close", "Жабу"), onCancel: () => controller?.abort() });
  mountDesktopPreparation(layer);
}

const androidInstallStages = {
  checking: ["Проверяем обновление…", "Checking the update…", "Жаңарту тексеріліп жатыр…"],
  downloading: ["Загружаем APK…", "Downloading the APK…", "APK жүктеліп жатыр…"],
  verifying: ["Проверяем скачанный файл…", "Verifying the downloaded file…", "Жүктелген файл тексеріліп жатыр…"],
  installing: ["Открываем установщик Android…", "Opening the Android installer…", "Android орнатқышы ашылып жатыр…"],
};

function paintAndroidInstall(state) {
  const option = document.getElementById("android-update-option");
  if (option) {
    const html = androidUpdateHTML();
    if (option.innerHTML !== html) option.innerHTML = html;
  }
  const dialog = layer.querySelector(".android-update-modal");
  if (!dialog || dialog.dataset.updateVersion !== state.build.version) return;
  const stage = state.report?.stage;
  const error = stage === "error";
  const complete = stage === "handed_off";
  const status = state.attempt === null ? (state.progressUnavailable
    ? tr("Не удалось проверить состояние установки. Повторяем…", "Could not check installation status. Retrying…", "Орнату күйін тексеру мүмкін болмады. Қайталап жатырмыз…")
    : tr("Проверяем состояние установки…", "Checking installation status…", "Орнату күйі тексеріліп жатыр…"))
    : error ? state.report.error && localizeAPIError(state.report, tr) || tr("Не удалось установить обновление.", "Could not install the update.", "Жаңартуды орнату мүмкін болмады.")
      : complete ? tr("APK передан Android. Подтвердите установку в системном окне.", "The APK was handed to Android. Confirm installation in the system prompt.", "APK Android жүйесіне берілді. Жүйелік терезеде орнатуды растаңыз.")
        : state.active ? tr(...androidInstallStages[stage]) : "";
  const section = dialog.querySelector(".android-update-progress");
  section.hidden = !status;
  section.classList.toggle("error-box", error);
  const message = section.querySelector("[role=status]");
  if (message.textContent !== status) message.textContent = status;
  const track = section.querySelector("[role=progressbar]");
  track.hidden = !state.active;
  const total = Number.isSafeInteger(state.report?.total) && state.report.total > 0 ? state.report.total : 0;
  const received = Number.isSafeInteger(state.report?.received) ? Math.max(0, state.report.received) : 0;
  const percent = total ? Math.min(100, 100 * received / total) : 0;
  track.classList.toggle("indeterminate", !total);
  if (total) {
    track.firstElementChild.style.width = `${percent}%`;
    track.setAttribute("aria-valuenow", String(Math.floor(percent)));
  } else {
    track.firstElementChild.style.removeProperty("width");
    track.removeAttribute("aria-valuenow");
  }
  const size = section.querySelector(".android-update-progress-size");
  size.hidden = !state.active || (!total && !received);
  const sizeText = total ? `${Math.floor(percent)}% · ${fileSize(Math.min(received, total))} / ${fileSize(total)}` : fileSize(received);
  if (!size.hidden && size.textContent !== sizeText) size.textContent = sizeText;
  const submit = dialog.querySelector("footer a.primary");
  const blocked = state.attempt === null || state.active;
  submit.setAttribute("aria-disabled", String(blocked));
  submit.tabIndex = blocked ? -1 : 0;
  const submitText = error || complete ? tr("Повторить", "Retry", "Қайталау") : tr("Обновить", "Update", "Жаңарту");
  if (submit.textContent !== submitText) submit.textContent = submitText;
  const close = dialog.querySelector("footer [data-action=modal-close]");
  const closeText = state.started ? tr("Закрыть", "Close", "Жабу") : tr("Позже", "Later", "Кейінірек");
  if (close.textContent !== closeText) close.textContent = closeText;
}

async function monitorAndroidInstall(state) {
  if (androidInstall !== state || state.polling || (!state.active && (state.attempt !== null || !layer.querySelector(".android-update-modal")))) return;
  state.polling = true;
  try {
    const report = await withRequestTimeout(2000, async (signal) => {
      const reply = await fetch("/android/update-progress", { signal, cache: "no-store" });
      if (!reply.ok) throw new Error(String(reply.status));
      const value = await reply.json();
      if (!Number.isSafeInteger(value?.attempt) || value.attempt < 0 ||
          !Object.prototype.hasOwnProperty.call(androidInstallStages, value.stage) && !["idle", "error", "handed_off"].includes(value.stage)) throw new Error("invalid update status");
      return value;
    });
    if (androidInstall !== state) return;
    state.progressUnavailable = false;
    const active = Object.prototype.hasOwnProperty.call(androidInstallStages, report.stage);
    if (state.attempt === null) {
      state.attempt = report.attempt;
      if (active) {
        state.active = state.started = true;
        state.expected = report.attempt;
        state.report = report;
      }
    } else if (state.active && report.attempt >= Math.max(state.expected, state.attempt) && report.stage !== "idle") {
      state.attempt = report.attempt;
      state.active = active;
      state.report = report;
      if (report.stage === "error" && S.android?.github_updates) void checkAndroidUpdate(true);
    }
  } catch {
    state.progressUnavailable = true;
  } finally {
    state.polling = false;
    if (androidInstall === state) {
      if (state.active && state.attempt < state.expected && Date.now() - state.requestedAt > 12000) {
        state.active = false;
        state.report = { stage: "error", error: tr("Установка не запустилась. Повторите попытку.", "The installation did not start. Try again.", "Орнату басталмады. Қайталап көріңіз.") };
      }
      paintAndroidInstall(state);
      if (state.active || state.attempt === null && layer.querySelector(".android-update-modal"))
        setTimeout(() => void monitorAndroidInstall(state), state.progressUnavailable ? 1200 : 450);
    }
  }
}

function showAndroidUpdate(automatic = false) {
  const previous = currentAndroidInstall();
  const build = previous?.build || (hasAndroidUpdateSource() && androidUpdate);
  if (!build || layer.firstChild) return;
  const { version, changes } = build;
  const key = "libreshelf.androidUpdateSeen." + version;
  if (automatic && (previous || S.loading || S.error || S.view === "reader" || document.visibilityState === "hidden" || localStorage.getItem(key))) return;
  const acknowledge = () => localStorage.setItem(key, "1");
  const state = androidInstall = previous || { build, attempt: null, active: false };
  const notes = changes?.length
    ? `<ul>${changes.map((change) => `<li>${esc(change)}</li>`).join("")}</ul>`
    : `<p>${esc(tr("Для этой версии нет списка изменений.", "This version has no release notes.", "Бұл нұсқаның өзгерістер тізімі жоқ."))}</p>`;
  const installURL = S.android?.github_updates ? "/android/install-update?version=" + encodeURIComponent(version) : "/android/install-update";
  showModal(
    tr("Обновление Foliowake ", "Foliowake update ", "Foliowake жаңартуы ") + version,
    "",
    `${notes}<p class="muted">${esc(tr("Книги, прогресс чтения и подключение к серверу сохранятся.", "Your books, reading progress, and server connection will be kept.", "Кітаптар, оқу барысы және сервер қосылымы сақталады."))}</p>
      <div class="android-update-progress" hidden><p role="status"></p><div class="progress-track indeterminate" role="progressbar" aria-label="${esc(tr("Ход загрузки APK", "APK download progress", "APK жүктеу барысы"))}" aria-valuemin="0" aria-valuemax="100" hidden><span></span></div><small class="android-update-progress-size muted" hidden></small></div>`,
    null,
    tr("Обновить", "Update", "Жаңарту"),
    { className: "android-update-modal", cancelText: tr("Позже", "Later", "Кейінірек"), confirmLink: installURL, onCancel: acknowledge },
  );
  const dialog = layer.querySelector(".android-update-modal");
  dialog.dataset.updateVersion = version;
  dialog.querySelector("footer a.primary").addEventListener("click", (event) => {
    if (state.attempt === null || state.active) {
      event.preventDefault();
      return;
    }
    acknowledge();
    state.expected = state.attempt + 1;
    state.requestedAt = Date.now();
    state.active = state.started = true;
    state.report = { stage: "checking" };
    paintAndroidInstall(state);
    void monitorAndroidInstall(state);
  });
  paintAndroidInstall(state);
  if (state.attempt === null) void monitorAndroidInstall(state);
}
function checkAndroidUpdate(force = false) {
  if (!hasAndroidUpdateSource()) return;
  if (androidUpdateCheck) return androidUpdateCheck;
  if (!force && Date.now() < nextAndroidUpdate) return;
  androidUpdateCheck = withRequestTimeout(6500, async (signal) => {
    const reply = await fetch("/android/update", { signal, cache: "no-store" });
    if (reply.status === 204) return null;
    if (!reply.ok) throw apiResponseError(reply, await reply.json().catch(() => null), tr);
    return await reply.json();
  }).then((build) => {
    androidUpdateFailures = 0;
    nextAndroidUpdate = Date.now() + (S.android?.github_updates ? 15 * 60_000 : 60_000);
    androidUpdate = hasAndroidUpdateSource() && build?.version ? build : null;
    return { build: androidUpdate };
  }).catch(() => {
    const github = S.android?.github_updates;
    if (!github) {
      androidUpdate = null;
      if (!currentAndroidInstall() && layer.querySelector(".android-update-modal")) closeModal(false);
    }
    nextAndroidUpdate = Date.now() + Math.min(github ? 300_000 : 60_000, (github ? 30_000 : 2500) * 2 ** Math.min(androidUpdateFailures++, 5));
    return { error: true };
  }).finally(() => {
    androidUpdateCheck = null;
    const option = document.getElementById("android-update-option");
    if (option) option.innerHTML = androidUpdateHTML();
    showAndroidUpdate(true);
  });
  return androidUpdateCheck;
}
let catalogMenuAnchor;
function closeMenu(restoreFocus = false) {
  menus.hidden = true;
  menus.innerHTML = "";
  menus.classList.remove("catalog-actions-menu");
  if (catalogMenuAnchor) {
    catalogMenuAnchor.setAttribute("aria-expanded", "false");
    if (restoreFocus) focusRestore({ element: catalogMenuAnchor });
    catalogMenuAnchor = null;
  }
}
function focusRestore(before) {
  if (!before) return;
  const original = before.element;
  let target = original?.isConnected ? original : document.getElementById(before.id);
  if (!target && original?.dataset.action) {
    const attributes = Object.entries(original.dataset);
    const matches = [...app.querySelectorAll("[data-action]")].filter((item) =>
      attributes.every(([key, value]) => item.dataset[key] === value),
    );
    if (matches.length === 1) target = matches[0];
  }
  if (target) {
    target.focus({ preventScroll: true });
    if (typeof before.start === "number" && target.setSelectionRange)
      try {
        target.setSelectionRange(before.start, before.end);
      } catch {}
  }
}
function render({ keepCatalog = false, animateCatalog = false, keepScroll = false } = {}) {
  cancelHiddenWidgets();
  if (S.view !== "library" && androidLibrarySearch) {
    stopAndroidSearch();
    stopLibraryOPDS();
    catalogDirty = true;
  }
  if (S.view !== "library" && libraryOPDS?.loading) stopLibraryOPDS();
  for (const receipt of document.querySelectorAll(".toast[data-import-view]"))
    if (receipt.dataset.importView !== S.view) receipt.remove();
  if (S.view === "reader" && S.reader?.frameReady) readCurrentPosition();
  if (S.reader) S.reader.frameReady = false;
  if (S.reader?.mode === "pdf") {
    rememberPDFScroll(S.reader);
    removeSelectionBar();
    S.reader.selection = null;
  }
  const active = document.activeElement;
  const before = active
    ? { element: active, id: active.id, start: active.selectionStart, end: active.selectionEnd }
    : null;
  const reading = S.view === "reader" && !!S.reader?.session;
  syncAndroidImmersive(reading && !!S.reader.focus);
  const catalogScaleOpen = S.view === "library" && document.querySelector(".cover-scale.scale-open") !== null;
  const currentCatalog = S.view === "library" ? document.getElementById("catalog-scroll") : null;
  const previousCatalog = keepCatalog ? currentCatalog : null;
  const currentDiscovery = currentCatalog?.querySelector("#library-discovery");
  const previousDiscovery = previousCatalog ? null : currentDiscovery;
  const previousScroll = currentCatalog?.scrollTop ?? libraryScroll;
  const discoveryScroll = new Map();
  for (const track of currentDiscovery?.hidden ? [] : currentDiscovery?.querySelectorAll(".discovery-track") || []) {
    const lane = discoveryLanes.get(track.closest("[data-discovery-lane]").dataset.discoveryLane);
    if (lane) {
      lane.left = track.scrollLeft;
      discoveryScroll.set(track, lane.left);
    }
  }
  previousDiscovery?.remove();
  previousCatalog?.remove();
  const sidebarScroll = document.querySelector(".sidebar-scroll")?.scrollTop ?? 0;
  app.innerHTML = `<div class="app-shell ${androidClient ? "android-app" : ""} ${reading && S.reader.focus ? "reader-focus" : ""} ${shortcutsEnabled() ? "" : "touch-shortcuts-off"}">${topbar()}${androidClient ? "" : '<div id="connection-state"></div>'}<main id="workspace" class="workspace ${S.view === "settings" ? "settings-workspace" : ""}" tabindex="-1">${viewHTML(!!previousCatalog)}${drawerHTML()}</main></div>`;
  const catalog = document.getElementById("catalog-scroll");
  if (previousCatalog) {
    catalog.replaceWith(previousCatalog);
    previousCatalog.scrollTop = previousScroll;
    previousCatalog.setAttribute("aria-busy", String(S.loading));
  } else if (catalog) {
    if (previousDiscovery) catalog.querySelector("#library-discovery").replaceWith(previousDiscovery);
    if (animateCatalog) catalog.classList.add("catalog-enter");
  }
  if (S.sidebar) {
    setSidebar(true, false);
    document.querySelector(".sidebar-scroll").scrollTop = sidebarScroll;
  }
  applyAppearance(
    S.view === "settings" && S.settingsDraft ? S.settingsDraft : S.config,
  );
  if (S.view === "settings") paintTypographyPreview(document.getElementById("settings-type-preview"), (S.settingsDraft || S.config).reader);
  updateConnection();
  syncReaderPanelButtons();
  if (S.view === "reader")
    app.querySelector(".reading-surface")?.style.setProperty("--reader-paper", readerPalette(S.config.reader.theme)[0]);
  if (catalogScaleOpen) setCatalogScaleOpen(true);
  focusRestore(before);
  if (S.view === "reader" && S.reader?.chapterData) mountChapter();
  if (S.view === "reader" && S.reader?.mode === "audio") mountAudiobook();
  if (S.view === "reader" && S.reader?.narration) paintNarration(S.reader);
  mountPDFReader();
  if (S.view === "library") {
    if (catalog && !previousCatalog) catalog.scrollTop = keepScroll ? previousScroll : libraryScroll;
    for (const [track, left] of discoveryScroll) track.scrollLeft = left;
    mountLibraryDiscovery();
  }
  if (androidClient) mountAndroidRecommendations();
  if (imageCache.size || S.view === "library") scheduleImageObservation();
}
function topbar() {
  const drawerLabel = esc(`Foliowake · ${tr("Фильтры и навигация", "Filters and navigation", "Сүзгілер мен навигация")}`);
  return `<header class="topbar"><button type="button" class="brand" id="catalog-sidebar-toggle" data-action="toggle-sidebar" aria-label="${drawerLabel}" title="${drawerLabel}" aria-controls="catalog-sidebar" aria-expanded="${S.sidebar}"><img class="brand-mark" src="/brand-icon.png" alt="" width="30" height="30"><span>Foliowake</span></button><nav class="topnav" aria-label="${esc(tr("Основные разделы", "Main navigation", "Негізгі бөлімдер"))}">${[
    ["home", "home"],
    ["library", "book"],
    ["reader", "read"],
    ["notes", "notes"],
    ["collections", "collections"],
    ["stats", "stats"],
    ...(S.lanAdmin ? [["settings", "settings"]] : []),
  ]
    .filter(([view]) => (!S.lanReader || viewAvailable(view)) && (view !== "stats" || !S.config.library.hide_stats))
    .map(
      ([v, ic]) =>
        `<button class="navtab ${S.view === v ? "active" : ""} ${v === "stats" ? "stats-nav" : ""}" data-action="navigate" data-view="${v}" aria-label="${esc(viewLabel(v))}" ${S.view === v ? 'aria-current="page"' : ""}>${icon(ic)}<span>${esc(viewLabel(v))}</span></button>`,
    )
    .join(
      "",
    )}</nav><div class="top-actions">${ib("command", shortcutsEnabled() ? tr("Командная палитра · Ctrl+K", "Command palette · Ctrl+K", "Пәрмендер тақтасы · Ctrl+K") : tr("Командная палитра", "Command palette", "Пәрмендер тақтасы"), "search", "full-action")}${activityBell()}${quickThemeButton()}${ib("fullscreen", tr("Полный экран", "Full screen", "Толық экран"), "fullscreen", "full-action")}</div></header>`;
}
async function updateReadingPreferences(update) {
  const settings = S.lanReader ? structuredClone(S.config) : await api("/settings");
  update(settings);
  if (!S.lanReader) return api("/settings", { method: "PUT", body: settings });
  localStorage.setItem(lanPreferencesKey, JSON.stringify({ theme: settings.appearance.theme, reader: settings.reader }));
  return settings;
}
let quickThemePending = false;
function isDayTheme() {
  const config = S.view === "settings" && S.settingsDraft ? S.settingsDraft : S.config;
  return config.appearance.theme === "sepia";
}
function quickThemeButton() {
  const day = isDayTheme();
  return ib("quick-theme", day ? tr("Ночной режим · графит", "Night theme · graphite", "Түнгі режим · графит") : tr("Дневной режим · сепия", "Day theme · sepia", "Күндізгі режим · сепия"), day ? "moon" : "sun", "", `id="quick-theme" ${quickThemePending ? "disabled" : ""}`);
}
async function toggleQuickTheme() {
  if (quickThemePending) return;
  const theme = isDayTheme() ? "graphite" : "sepia";
  quickThemePending = true;
  const button = document.getElementById("quick-theme");
  const focused = document.activeElement === button;
  if (button) button.disabled = true;
  try {
    const saved = await updateReadingPreferences((settings) => {
      settings.appearance.theme = theme;
    });
    S.config.appearance.theme = saved.appearance.theme;
    if (S.settingsDraft) S.settingsDraft.appearance.theme = saved.appearance.theme;
  } finally {
    quickThemePending = false;
    const current = document.getElementById("quick-theme");
    if (current) current.outerHTML = quickThemeButton();
    if (focused && document.activeElement === document.body)
      document.getElementById("quick-theme")?.focus({ preventScroll: true });
  }
  if (S.view === "settings") {
    if (S.settingsDirty && document.getElementById("settings-json"))
      return applyAppearance(S.settingsDraft);
    return render();
  }
  applyAppearance();
  app.querySelector(".reading-surface")?.style.setProperty("--reader-paper", readerPalette(S.config.reader.theme)[0]);
  const bookStyles = document.getElementById("book-frame")?.contentDocument?.head?.querySelector("style");
  if (bookStyles) bookStyles.textContent = bookCSS();
}
function viewHTML(keepCatalog) {
  switch (S.view) {
    case "library":
      return libraryHTML(keepCatalog) + inspectorHTML();
    case "home":
      return homeHTML();
    case "reader":
      return readerHTML();
    case "settings":
      return onLANSettings() ? lanSettingsHTML() : settingsHTML();
    case "notes":
      return notesHTML();
    case "text-search":
      return textSearchHTML();
    case "authors":
    case "series":
      return directoryHTML(S.view);
    case "series-order":
      return seriesOrderHTML();
    case "collections":
      return collectionsHTML();
    case "sources":
      return sourcesHTML();
    case "jobs":
      return jobsHTML();
    case "stats":
      return statsHTML();
    case "health":
      return healthHTML();
    case "metadata":
      return metadataHTML();
    case "opds":
      return opdsHTML();
    default:
      return libraryHTML();
  }
}
function navItem(section, label, ic, count) {
  return `<button class="navitem ${S.librarySection === section ? "active" : ""}" data-action="library-section" data-section="${section}">${icon(ic)}<span>${esc(label)}</span>${count == null ? "" : `<span class="count">${n(Math.max(0, count))}</span>`}</button>`;
}
function drawerHTML() {
  return `<div id="catalog-drawer" class="catalog-drawer" ${S.sidebar ? "" : "hidden"}><button type="button" class="sidebar-backdrop" data-action="toggle-sidebar" tabindex="-1" aria-label="${esc(tr("Закрыть навигацию и фильтры", "Close navigation and filters", "Навигация мен сүзгілерді жабу"))}"></button>${sidebar()}</div>`;
}
function setSidebar(open, focus = true) {
  S.sidebar = open;
  const drawer = document.getElementById("catalog-drawer");
  const toggle = document.getElementById("catalog-sidebar-toggle");
  if (!drawer || !toggle) return;
  drawer.hidden = !open;
  drawer.querySelector(".sidebar").classList.toggle("drawer-open", open);
  toggle.setAttribute("aria-expanded", String(open));
  for (const sibling of drawer.parentElement.children)
    if (sibling !== drawer) sibling.inert = open;
  if (focus)
    (open ? document.getElementById("catalog-sidebar-close") : toggle)?.focus({ preventScroll: true });
}
function genreLabel(value, supplied) {
  const custom = S.config.library.genre_mapping || {};
  if (Object.prototype.hasOwnProperty.call(custom, value) && custom[value]?.trim())
    return custom[value].trim();
  const key = String(value ?? "").trim();
  const lookup = key.toLowerCase();
  const known = S.schema.genre_labels || {};
  if (supplied && supplied !== value && supplied !== known[lookup]) return supplied;
  const translated = S.schema.genre_translations?.[uiLanguage()] || known;
  if (Object.prototype.hasOwnProperty.call(known, lookup)) return translated[lookup] || known[lookup];
  return key.replace(/^[a-z0-9]+(?:_[a-z0-9]+)+$/i, (code) => code[0].toUpperCase() + code.slice(1).replaceAll("_", " "));
}
function facetLabel(kind, facet) {
  return (kind === "genre" ? genreLabel(facet.value, facet.label) : facet.label || facet.value) ||
    tr("Не определён", "Unknown", "Анықталмаған");
}
function genreChoices() {
  return S.facets.genres.filter(({ value }) => value).map(({ value, label }) => [value, genreLabel(value, label)]);
}
function facetHTML(kind, title, ic, items, limit = 9) {
  return `<details class="sidebar-group" open><summary>${icon(ic)}${esc(title)}${icon("chevron", "chevron")}</summary>${(
    items || []
  )
    .slice(0, limit)
    .map(
      (f) =>
        `<label class="check"><input type="checkbox" data-filter="${kind}" value="${esc(f.value)}" ${(S.filter[kind] || []).includes(f.value) ? "checked" : ""}><span>${esc(facetLabel(kind, f))}</span><small>${n(f.count)}</small></label>`,
    )
    .join(
      "",
    )}${(items || []).length > limit ? `<button class="btn small ghost wide" data-action="filters">${esc(tr("Все значения…", "All values…", "Барлық мәндер…"))}</button>` : ""}</details>`;
}
function sidebarFacetStatus() {
  const fromDevice = androidClient && facetOnline && S.facets.offline === true;
  const status = (message) => `<p class="muted" role="status">${esc(message)}</p>`;
  const device = fromDevice ? status(tr("Показаны значения с устройства", "Showing values from this device", "Құрылғыдағы мәндер көрсетілген")) : "";
  if (facetFailed) return device + status(fromDevice
    ? tr("Фильтры сервера временно недоступны", "Server filters are temporarily unavailable", "Сервер сүзгілері уақытша қолжетімсіз")
    : tr("Не удалось загрузить фильтры", "Could not load filters", "Сүзгілерді жүктеу мүмкін болмады")) +
    btn("retry-facets", tr("Повторить загрузку фильтров", "Retry loading filters", "Сүзгілерді қайта жүктеу"), "refresh", "small ghost", 'id="retry-facets"');
  if (fromDevice) return device + status(tr("Загружаем фильтры сервера…", "Loading server filters…", "Сервер сүзгілері жүктелуде…"));
  if (S.facets.total == null) return `<p class="muted" role="status">${esc(tr("Загружаем фильтры…", "Loading filters…", "Сүзгілер жүктелуде…"))}</p>`;
  if (![S.facets.genres, S.facets.languages, S.facets.formats].some((items) => items.length))
    return `<p class="muted" role="status">${esc(tr("В каталоге пока нет значений фильтров", "No filter values in this library yet", "Каталогта сүзгі мәндері әлі жоқ"))}</p>`;
  if (androidClient && S.filter.device) return status(tr("Фильтры по книгам на устройстве", "Filters for books on this device", "Құрылғыдағы кітап сүзгілері"));
  return "";
}
const sourceFolders = (source) => androidClient ? [] : source?.folders || [];
function sidebar() {
  const online = serverVisible();
  const deviceTotal = S.filter.device ? S.facets.total ?? S.android?.downloaded : S.android?.downloaded;
  const personalSections = S.lanReader ? "" : navItem("reading", tr("Читаю", "Reading", "Оқып жүрмін"), "read", S.stats.reading) +
    (androidClient ? navItem("device", tr("На устройстве", "On this device", "Құрылғыда"), "download", deviceTotal) : "") +
    navItem("planned", tr("Планирую", "To read", "Оқуды жоспарлаймын"), "calendar") + navItem("finished", tr("Прочитано", "Finished", "Оқылды"), "check", S.stats.finished) +
    navItem("favorites", tr("Избранное", "Favorites", "Таңдаулылар"), "heart", S.stats.favorites);
  const disconnected = androidClient && S.android?.connected && !online;
  const localSources = online || !opdsAvailable() ? [] : (offlineDiscoverySources || (onlineDiscoverySources ? [] : S.sources))
    .filter((source) => source.kind === "opds" && source.enabled);
  const sources = online ? S.sources : localSources.concat(disconnected ? (onlineDiscoverySources || [])
    .filter((source) => !localSources.some(({ id }) => id === source.id))
    .map((source) => ({ ...source, unavailable: true })) : []);
  return `<aside id="catalog-sidebar" class="sidebar ${S.sidebar ? "drawer-open" : ""}" aria-label="${esc(tr("Навигация и фильтры", "Navigation and filters", "Навигация және сүзгілер"))}"><div class="sidebar-scroll"><div class="row between sidebar-heading"><strong>${esc(tr("Библиотека", "Library", "Кітапхана"))}</strong>${ib("toggle-sidebar", tr("Закрыть", "Close", "Жабу"), "close", "", 'id="catalog-sidebar-close"')}</div>${S.lanReader && !S.lanAdmin ? "" : `<button type="button" class="navitem ${S.view === "settings" ? "active" : ""}" data-action="navigate" data-view="settings" ${S.view === "settings" ? 'aria-current="page"' : ""}>${icon("settings")}<span>${esc(viewLabel("settings"))}</span></button>`}${canReportCrash() ? `<button type="button" class="navitem" data-action="report-crash">${icon("warning")}<span>${esc(tr("Сообщить о сбое", "Report a crash", "Ақау туралы хабарлау"))}</span></button>` : ""}${navItem("all", tr("Все книги", "All books", "Барлық кітаптар"), "book", allBooksCount())}${navItem("recent", tr("Недавние", "Recently added", "Соңғы қосылғандар"), "clock")}${personalSections}${viewAvailable("authors") ? `<div class="sidebar-group">${btn("navigate", tr("Авторы и серии", "Authors & series", "Авторлар мен сериялар"), "user", "ghost wide", 'data-view="authors"')}</div>` : ""}<div class="sidebar-group"><span class="caps">${esc(tr("Уточнить выбор", "Refine your library", "Нәтижелерді нақтылау"))}</span>${sidebarFacetStatus()}</div>${facetHTML("genre", tr("Жанры", "Genres", "Жанрлар"), "tag", S.facets.genres, 7)}${facetHTML("language", tr("Языки", "Languages", "Тілдер"), "globe", S.facets.languages, 6)}${facetHTML("format", tr("Форматы", "Formats", "Пішімдер"), "file", S.facets.formats, 6)}${(online || sources.length) ? `<details class="sidebar-group" open><summary>${icon("folder")}${esc(tr("Источники", "Sources", "Дереккөздер"))}${icon("chevron", "chevron")}</summary>${sources
    .slice(0, 5)
    .map(
      (s) =>
        `<button class="navitem ${S.filter.source_id === s.id && !S.filter.folder_id ? "active" : ""}" data-action="${s.kind === "opds" ? "browse-opds" : "filter-source"}" data-id="${esc(s.id)}" ${s.unavailable ? "disabled" : ""}>${icon(s.kind === "opds" ? "globe" : "folder")}<span class="truncate">${esc(s.name)}</span></button>` +
        sourceFolders(s).map((folder) => `<button class="navitem source-folder ${S.filter.source_id === s.id && S.filter.folder_id === folder.id ? "active" : ""}" data-action="filter-source" data-id="${esc(s.id)}" data-folder="${esc(folder.id)}">${icon("folder")}<span class="truncate">${esc(folder.label)}</span></button>`).join(""),
    )
    .join(
      "",
    )}${online && viewAvailable("sources") ? btn("navigate", tr("Управление источниками", "Manage sources", "Дереккөздерді басқару"), "plus", "small ghost wide", 'data-view="sources"') : ""}</details>` : ""}</div><div class="sidebar-foot"><span class="dot ${S.offline || disconnected ? "error" : S.jobs.some((j) => j.state === "running") ? "busy" : ""}"></span><span>${esc(disconnected ? tr("Сервер недоступен", "Server unavailable", "Сервер қолжетімсіз") : S.offline ? tr("Нет связи", "Disconnected", "Байланыс жоқ") : S.jobs.some((j) => j.state === "running") ? tr("Обработка в фоне", "Working in background", "Фондық өңдеу") : S.lanReader ? tr("Локальный доступ · чтение", "Local access · reading", "Жергілікті қолжетімділік · оқу") : tr("Всё под рукой", "Your library, at hand", "Кітапхана қолыңызда"))}</span>${online && viewAvailable("health") ? ib("navigate", tr("Состояние коллекции", "Collection health", "Жинақ күйі"), "info", "", 'data-view="health"') : ""}</div></aside>`;
}
function activeChips() {
  const chips = [];
  for (const k of ["language", "format", "genre"])
    for (const v of S.filter[k] || []) {
      const fs =
        k === "language"
          ? S.facets.languages
          : k === "genre"
            ? S.facets.genres
            : S.facets.formats;
      const f = fs?.find((x) => x.value === v);
      chips.push(
        `<button class="chip" data-action="remove-filter" data-key="${k}" data-value="${esc(v)}"><span>${esc(facetLabel(k, f || { value: v }))}</span>${icon("close")}</button>`,
      );
    }
  for (const k of ["source_id", "folder_id", "collection_id", "availability", "author", "series"])
    if (S.filter[k]) {
      let label = S.filter[k];
      if (k === "source_id")
        label = S.sources.find((x) => x.id === label)?.name || label;
      if (k === "folder_id")
        label = sourceFolders(S.sources.find((x) => x.id === S.filter.source_id)).find((folder) => folder.id === label)?.label || tr("Подпапка", "Subfolder", "Ішкі қалта");
      if (k === "collection_id")
        label = S.collections.find((x) => x.id === label)?.name || label;
      if (k === "availability")
        label = tr("Доступность: ", "Availability: ", "Қолжетімділігі: ") + label;
      chips.push(
        `<button class="chip" data-action="remove-filter" data-key="${k}"><span>${esc(label)}</span>${icon("close")}</button>`,
      );
    }
  if (S.filter.rules)
    chips.push(btn("remove-filter", tr("Сложное условие", "Advanced rules", "Күрделі шарт"), "close", "chip", 'data-key="rules"'));
  if (S.filter.hidden_copies)
    chips.push(btn("remove-filter", tr("Скрытые копии", "Hidden copies", "Жасырын көшірмелер"), "close", "chip", 'data-key="hidden_copies"'));
  return chips.join("");
}
function catalogCoverSize() {
  return clamp(Number(localStorage.getItem("libreshelf.coverSize")) || 145, 125, 230);
}
function catalogScaleHTML() {
  const label = tr("Размер обложек", "Cover size", "Мұқаба өлшемі");
  return `<div class="cover-scale">${ib("catalog-scale", label, "grid", "catalog-scale-toggle", 'aria-controls="catalog-scale-panel" aria-expanded="false"')}<label class="catalog-scale-panel" id="catalog-scale-panel">${icon("grid")}<span>${esc(label)}</span><input id="cover-size" type="range" min="125" max="230" value="${catalogCoverSize()}" aria-label="${esc(label)}"></label></div>`;
}
function setCatalogScaleOpen(open, focus = false) {
  const control = document.querySelector(".cover-scale");
  if (!control) return;
  const toggle = control.querySelector(".catalog-scale-toggle");
  control.classList.toggle("scale-open", open);
  toggle.setAttribute("aria-expanded", String(open));
  if (focus) (open ? control.querySelector("#cover-size") : toggle).focus({ preventScroll: true });
}
function libraryHTML(keepCatalog = false) {
  const selection = S.selectedIDs.size;
  const filtersLabel = tr("Все фильтры", "All filters", "Барлық сүзгілер");
  const pageKnown = catalogPageKey === catalogScope(queryString(S.filter));
  const { books, total } = visibleCatalogPage();
  const clearReading = onReadingList() && ((pageKnown && total) || S.stats.reading > 0)
    ? btn("clear-reading-list", tr("Очистить «Читаю»", "Clear reading list", "Оқу тізімін тазалау"), "", "small ghost") : "";
  const chips = activeChips();
  const reset = !clearReading || chips || S.filter.q
    ? btn("reset-filters", tr("Сбросить", "Reset", "Қалпына келтіру"), "", "small ghost") : "";
  return `<section class="catalog-main" aria-label="${esc(tr("Каталог книг", "Book catalog", "Кітаптар каталогы"))}">
    <div class="catalog-toolbar">
      <div class="segmented catalog-wide-action" aria-label="${esc(tr("Вид каталога", "Catalog view", "Каталог көрінісі"))}">${["grid", "list"].map((v) => `<button data-action="catalog-view" data-view="${v}" class="${S.config.library.view === v ? "active" : ""}" aria-label="${esc(v === "grid" ? tr("Обложки", "Covers", "Мұқабалар") : tr("Список", "List", "Тізім"))}">${icon(v)}</button>`).join("")}</div>
      <label class="sr-only hidden" for="catalog-sort">${esc(tr("Сортировка", "Sort", "Сұрыптау"))}</label><select class="toolbar-select" id="catalog-sort" aria-label="${esc(tr("Сортировка", "Sort", "Сұрыптау"))}">${option("added", tr("Недавно добавленные", "Recently added", "Жақында қосылғандар"), S.filter.sort)}${option("title", tr("По названию", "Title", "Атауы бойынша"), S.filter.sort)}${option("author", tr("По автору", "Author", "Авторы бойынша"), S.filter.sort)}${S.lanReader ? "" : option("progress", tr("По прогрессу", "Reading progress", "Оқу барысы бойынша"), S.filter.sort)}${S.filter.series ? option("series", tr("Порядок серии", "Series order", "Сериядағы рет"), S.filter.sort) : ""}</select>
      ${catalogScaleHTML()}
      <div class="searchbox">${icon("search")}<input id="catalog-search" type="search" placeholder="${esc(tr("Поиск по библиотеке", "Search your library", "Кітапханадан іздеу"))}" aria-label="${esc(tr("Название, автор или серия", "Title, author or series", "Атауы, авторы немесе сериясы"))}" value="${esc(S.filter.q)}"><kbd class="keyhint">⌘ F</kbd></div>
      ${S.lanReader ? "" : ib("widgets", widgetsLabel(), "settings", "catalog-wide-action")}
      ${ib("saved-views", tr("Представления", "Saved views", "Сақталған көріністер"), "layers", "catalog-wide-action")}
      ${S.config.library.view === "list" ? ib("table-columns", tr("Столбцы таблицы", "Table columns", "Кесте бағандары"), "list", "catalog-wide-action") : ""}
      ${viewAvailable("text-search") ? ib("navigate", viewLabel("text-search"), "file", "catalog-wide-action", 'data-view="text-search"') : ""}
      <button type="button" class="icon-btn catalog-filters" id="catalog-filters" data-action="filters" title="${esc(filtersLabel)}" aria-label="${esc(filtersLabel)}">${icon("filter")}<span>${esc(tr("Фильтры", "Filters", "Сүзгілер"))}</span></button>
      ${serverVisible() ? ib("advanced-filter", tr("Сложный фильтр", "Advanced filter", "Кеңейтілген сүзгі"), "layers", "catalog-wide-action", 'id="catalog-advanced-filter"') : ""}
      ${S.mobileAccess ? "" : ib("import-files", tr("Импортировать файлы", "Import files", "Файлдарды импорттау"), "plus", "catalog-wide-action")}
      ${S.audiobookFolder && (S.facets.total || S.stats.books) ? ib("import-audiobook-folder", audiobookFolderLabel(), "folder", "catalog-wide-action") : ""}
      ${serverVisible() ? ib("refresh-library", tr("Обновить каталог", "Refresh library", "Каталогты жаңарту"), "refresh", "catalog-wide-action") : ""}
      ${ib("catalog-actions", tr("Действия каталога", "Catalog actions", "Каталог әрекеттері"), "more", "catalog-actions", 'aria-haspopup="menu" aria-expanded="false" aria-controls="context-menu"')}
    </div>
    <div class="filterbar"><div class="catalog-chips">${chips}${selection ? `<span class="chip">${n(selection)} ${esc(tr("выбрано", "selected", "таңдалды"))}</span>` : ""}</div>
      <div class="catalog-filter-actions">${S.filter.rules && !S.filter.folder_id ? btn("save-search", tr("Сохранить условие как полку", "Save rule as a shelf", "Шартты сөре ретінде сақтау"), "collections", "small ghost") : ""}${selection ? `${btn("bulk-collection", tr("На полку", "Add to shelf", "Сөреге қосу"), "collections", "small ghost")}${btn("bulk-favorite", tr("В избранное", "Favorite", "Таңдаулыларға қосу"), "star", "small ghost")}${btn("clear-selection", tr("Снять", "Clear", "Таңдауды алып тастау"), "close", "small ghost")}` : clearReading + reset}</div>
      <span class="result-count" aria-live="polite">${pageKnown ? esc(bookCountLabel(total)) : S.loading ? esc(tr("Загружаем…", "Loading…", "Жүктелуде…")) : ""}</span></div>
    ${androidClient ? '<div id="connection-state"></div>' : ""}
    <div class="catalog-scroll" id="catalog-scroll" aria-busy="${S.loading}"><div id="library-discovery" class="library-discovery"></div>${androidCatalogGrouped() ? "" : `<h2 class="catalog-all-heading">${esc(tr("Все книги", "All books", "Барлық кітаптар"))}</h2>`}${keepCatalog ? "" : catalogContent(books, total)}</div></section>`;
}
function catalogContent(books, total) {
  if (androidCatalogGrouped()) return androidSearchHTML();
  const grid = S.config.library.view !== "list";
  if (S.loading && !books.length)
    return grid ? `<div class="book-grid catalog-placeholder" aria-hidden="true" style="--cover-width:${catalogCoverSize()}px">${`
      <article class="catalog-placeholder-card"><div class="cover-wrap skeleton"></div><div class="book-meta">
        <div class="book-title"><span class="skeleton"></span></div><div class="book-author"><span class="skeleton"></span></div>
        <div class="book-bottom"><span class="skeleton"></span><span class="book-card-actions"><span class="icon-btn"></span></span></div>
      </div></article>`.repeat(12)}</div>`
      : bookTable([], true);
  if (S.error)
    return noData(
      "warning",
      tr("Не удалось открыть каталог", "Could not load your library", "Каталогты ашу мүмкін болмады"),
      S.error,
      btn("refresh-library", tr("Повторить", "Retry", "Қайталау"), "refresh", "primary"),
    );
  if (!books.length)
    return `<div id="catalog-empty">${libraryOPDSHTML() || catalogEmptyHTML()}</div>`;
  return (
    catalogBooksHTML(books, androidClient && !!S.filter.device) +
    `<div class="pagination">${btn("previous-page", tr("Назад", "Previous", "Артқа"), "left", "small", S.filter.offset === 0 ? "disabled" : "")}<span>${n(Math.floor(S.filter.offset / S.filter.limit) + 1)} / ${n(Math.max(1, Math.ceil(total / S.filter.limit)))}</span>${btn("next-page", tr("Далее", "Next", "Келесі"), "right", "small", S.filter.offset + S.filter.limit >= total ? "disabled" : "")}</div>` +
    (!androidClient && S.librarySection === "reading" ? `<div id="reading-recommendations">${recommendationsHTML()}</div>` : "")
  );
}
function catalogEmptyHTML() {
  if (S.librarySection === "reading" && !S.filter.q && !activeChips())
    return noData("read", tr("В списке «Читаю» пока пусто", "Your reading list is empty", "Оқу тізімі әзірге бос"),
      tr("Откройте книгу в библиотеке, чтобы добавить её в этот список.", "Open a book from your library to add it to this list.", "Кітапты осы тізімге қосу үшін оны кітапханадан ашыңыз."),
      btn("library-section", tr("Все книги", "All books", "Барлық кітаптар"), "book", "outline", 'data-section="all"'));
  if (S.filter.source_id && S.jobs.some((job) => job.kind === "scan" && job.source_id === S.filter.source_id &&
    ["queued", "running"].includes(job.state)))
    return noData("refresh", tr("Индексируем книги источника", "Indexing the source", "Дереккөздегі кітаптар индекстелуде"),
      tr("Книги появляются по мере обработки.", "Books appear as they are indexed.", "Кітаптар өңделген сайын көрсетіледі."));
  const exists = Number(S.facets.total || S.stats.books) > 0;
  if (androidClient && (S.filter.device || !S.android?.online) && !S.android?.downloaded && !S.filter.q)
    return noData("book", tr("На устройстве пока нет книг", "No books on this device yet", "Құрылғыда әзірге кітап жоқ"),
      tr("Добавьте файл. Книги из «Читаю» загружаются, когда домашний сервер доступен.", "Add a file. Books in Reading download when your home server is available.", "Файл қосыңыз. Оқу тізіміндегі кітаптар үй сервері қолжетімді болғанда жүктеледі."), androidImportHTML());
  if (!exists && S.mobileAccess)
    return noData("book", tr("В библиотеке пока нет книг", "There are no books yet", "Кітапханада әзірге кітап жоқ"), S.lanReader
      ? tr("Здесь появятся книги из доступных источников домашней библиотеки.", "Books from shared home library sources will appear here.", "Үй кітапханасындағы қолжетімді дереккөздердің кітаптары осында көрсетіледі.")
      : tr("Добавьте книги в настольном Foliowake.", "Add books in the Foliowake desktop app.", "Кітаптарды Foliowake қолданбасының компьютерлік нұсқасында қосыңыз."), audiobookFolderButton());
  return exists
    ? noData(
        "search",
        tr("Пока ничего не нашлось", "No matching books", "Сұрауға сай кітаптар табылмады"),
        tr(
          "Попробуйте другой запрос или снимите часть фильтров. Книги на остальных языках остаются в каталоге.",
          "Try another query or remove a filter. Books in other languages remain in your catalog.", "Басқа сұрау енгізіңіз немесе кейбір сүзгілерді алып тастаңыз. Басқа тілдердегі кітаптар каталогта сақталады.",
        ),
        btn(
          "clear-search",
          tr("Очистить поиск", "Clear search", "Іздеуді тазалау"),
          "close",
          "primary",
        ) +
          btn(
            "all-languages",
            tr("Показать все языки", "Show all languages", "Барлық тілдерді көрсету"),
            "globe",
          ),
      )
    : noData(
        "book",
        tr("Здесь начинается ваша библиотека", "Your library begins here", "Кітапханаңыз осы жерден басталады"),
        tr(
          "Подключите папку с книгами или коллекцию ZIP + INPX. Искать и читать можно уже во время индексации.",
          "Connect a book folder or a ZIP + INPX collection. Search and read while indexing continues.", "Кітаптар қалтасын немесе ZIP + INPX жинағын қосыңыз. Индекстеу кезінде де іздеуге және оқуға болады.",
        ),
        btn(
          "add-source",
          tr("Подключить коллекцию", "Connect collection", "Жинақты қосу"),
          "plus",
          "primary",
        ) +
          btn("import-files", tr("Добавить файлы", "Add files", "Файлдарды қосу"), "download") + audiobookFolderButton() +
          btn(
            "demo",
            tr("Попробовать демоколлекцию", "Try demo library", "Үлгі жинақты көру"),
            "book",
          ),
      );
}

let recommendations = [], recommendationBasis = "";
let androidRecommendations;

function recommendationCards(items, local = false) {
  return `<div class="recommendation-list">${items.map(({ book, reason }) => `<button class="recommendation-book"
    data-action="${touchLayout() ? "inspect-book" : "open-book"}" data-id="${esc(book.id)}" ${local ? 'data-device-copy="true"' : ""}>
    <img src="${cover(book)}" alt="" loading="lazy"><span><strong>${esc(bookTitle(book))}</strong><small>${esc(bookAuthors(book))}</small>
    <small>${esc(reason)}</small></span></button>`).join("")}</div>`;
}
function recommendationsHTML(content = recommendations.length ? recommendationCards(recommendations) : "") {
  if (!content) return "";
  const heading = tr("Что почитать дальше", "What to read next", "Әрі қарай не оқуға болады");
  return `<section class="reading-recommendations" aria-label="${esc(heading)}"><h2>${esc(heading)}</h2>${content}</section>`;
}
function recommendationAnchors(books) {
  return books.slice().sort((a, b) => (b.state?.updated_at || 0) - (a.state?.updated_at || 0)).slice(0, 4);
}
function recommendationLanguages(anchors) {
  return S.filter.language?.length ? S.filter.language : [...new Set(anchors.map((book) => book.metadata?.language).filter((value) => value && value !== "und"))];
}
async function findReadingRecommendations(reading, anchors, languages, signal, scope, publish) {
  const seen = new Set(reading.map(bookTitle).map((title) => title.toLocaleLowerCase()));
  const items = [];
  const same = async (filters, reason) => {
    const base = { status: "unread", availability: "present", language: languages, format: ["fb2", "epub", "mobi", "pdf", "txt", "text"], limit: 12,
      device: scope === "device" ? true : undefined, search_scope: scope };
    const result = await api("/books?" + queryString({ ...base, ...filters }), { signal, activity: "background", reauthenticate: !scope });
    if (signal.aborted) return;
    for (const book of result.items || []) {
      const title = bookTitle(book).toLocaleLowerCase();
      if (seen.has(title)) continue;
      seen.add(title);
      items.push({ book, reason });
      if (items.length === 4) break;
    }
    publish(items);
  };
  const authors = [...new Set(anchors.map((book) => book.metadata?.authors?.[0]).filter(Boolean))].slice(0, 2);
  const genres = [...new Set(anchors.flatMap((book) => book.metadata?.genres || []))].slice(0, 2);
  for (const author of authors) {
    await same({ author }, tr("Тот же автор", "Same author", "Сол автор"));
    if (signal.aborted || items.length >= 4) break;
  }
  if (!signal.aborted && items.length < 4 && genres.length)
    await same({ genre: genres }, tr("Похожий жанр", "Related genre", "Ұқсас жанр"));
  if (!signal.aborted) publish(items);
}
async function loadRecommendations() {
  const anchors = onReadingList() ? recommendationAnchors(S.books) : [];
  const languages = recommendationLanguages(anchors);
  const key = anchors.length ? JSON.stringify([anchors.map((book) => [book.id, book.updated_at]), languages]) : "";
  if (key === recommendationBasis) return;
  recommendationBasis = key;
  const signal = abort("reading-recommendations");
  const refresh = (items) => {
    recommendations = items;
    const panel = document.getElementById("reading-recommendations");
    if (panel) panel.innerHTML = recommendationsHTML();
  };
  refresh([]);
  if (!anchors.length) return;
  try {
    await findReadingRecommendations(S.books, anchors, languages, signal, undefined, refresh);
  } catch {
    if (!signal.aborted && S.view === "library") recommendationBasis = "";
  }
}

function androidRecommendationScope() {
  if (!onReadingList() || androidCatalogGrouped()) return "";
  const { offset, limit, sort, ...filters } = S.filter;
  return queryString({ ...filters, limit: 4 });
}
function androidRecommendationKey() {
  const query = androidRecommendationScope();
  return query ? JSON.stringify([androidSearchAccount(), query, bookStateVersion, S.android?.downloaded]) : "";
}
function paintAndroidRecommendations() {
  const panel = document.getElementById("reading-recommendations");
  if (!panel || androidRecommendations?.key !== androidRecommendationKey()) return;
  const { device, server } = androidRecommendations;
  const ids = new Set((device?.items || []).flatMap(({ book }) => [book.id, book.search_remote_id]));
  const group = (scope, lane) => {
    const local = scope === "device";
    const unavailable = !local && !serverVisible();
    if (!lane && (local || !S.android?.connected)) return "";
    const items = unavailable || !local && device?.loading && !device.items.length
      ? [] : (lane?.items || []).filter(({ book }) => local || !ids.has(book.id));
    const retry = btn("reading-recommendations-retry", tr("Повторить", "Retry", "Қайталау"), "", "small outline", `data-scope="${scope}"`);
    const status = unavailable ? tr("Сервер недоступен", "Server unavailable", "Сервер қолжетімсіз")
      : lane?.loading ? tr("Загрузка…", "Loading…", "Жүктелуде…") : "";
    if (!items.length && !status && !lane?.error) return "";
    return `<div class="stack"><h3>${esc(local ? tr("На устройстве", "On this device", "Осы құрылғыда") : tr("На сервере", "On the server", "Серверде"))}</h3>
      ${items.length ? recommendationCards(items, local) : ""}${status ? `<p role="status">${esc(status)}</p>` : ""}
      ${lane?.error && !unavailable ? `<p role="alert" class="error-box">${esc(lane.error)} ${retry}</p>` : ""}</div>`;
  };
  const html = recommendationsHTML(group("device", device) + group("server", server));
  if (panel.recommendationsHTML !== html) {
    panel.innerHTML = html;
    panel.recommendationsHTML = html;
  }
}
async function loadAndroidRecommendationGroup(scope) {
  const state = androidRecommendations;
  const local = scope === "device";
  if (!state || !local && (!serverVisible() || scope !== "server")) return;
  const signal = abort("reading-recommendations-" + scope);
  const lane = { loading: true, items: state[scope]?.items || [], error: "" };
  state[scope] = lane;
  paintAndroidRecommendations();
  const current = () => !signal.aborted && state === androidRecommendations && state.key === androidRecommendationKey();
  try {
    const filters = androidRecommendationScope() + `&search_scope=${scope}` + (local ? "&device=true" : "");
    const result = await api("/reading/continue?" + filters, { signal, reauthenticate: false, activity: "background" });
    if (!current()) return;
    const reading = result.items || [];
    await findReadingRecommendations(reading, reading, recommendationLanguages(reading), signal, scope, (items) => {
      if (!current()) return;
      lane.items = items;
      paintAndroidRecommendations();
    });
  } catch (error) {
    if (current()) lane.error = error.message;
  } finally {
    if (current()) {
      lane.loading = false;
      paintAndroidRecommendations();
    }
  }
}
function mountAndroidRecommendations() {
  const key = androidRecommendationKey();
  if (key !== (androidRecommendations?.key || "")) {
    controllers.get("reading-recommendations-device")?.abort();
    controllers.get("reading-recommendations-server")?.abort();
    androidRecommendations = key ? { key } : undefined;
  }
  const panel = document.getElementById("reading-recommendations");
  if (!key) {
    panel?.remove();
    return;
  }
  if (!panel) document.getElementById("library-discovery")?.insertAdjacentHTML("afterend", '<div id="reading-recommendations"></div>');
  if (!androidRecommendations.device) fire(loadAndroidRecommendationGroup("device"));
  if (serverVisible()) {
    if (!androidRecommendations.server) fire(loadAndroidRecommendationGroup("server"));
  } else if (androidRecommendations.server) {
    controllers.get("reading-recommendations-server")?.abort();
    delete androidRecommendations.server;
  }
  paintAndroidRecommendations();
}
function comicIssueNumber(metadata) {
  return metadata.series_number || (metadata.series_index > 0 ? String(metadata.series_index) : "");
}
function comicSeriesParts(metadata) {
  const issue = comicIssueNumber(metadata);
  return [
    metadata.series_volume ? `${tr("Том", "Volume", "Том")} ${metadata.series_volume}` : "",
    issue ? `${tr("Выпуск", "Issue", "Шығарылым")} ${issue}` : "",
  ].filter(Boolean);
}
function comicSeriesText(book) {
  if (!isComicFormat(book.format)) return "";
  const metadata = book.metadata || {};
  return [metadata.series, ...comicSeriesParts(metadata)].filter(Boolean).join(" · ");
}
const comicSeriesKey = (name) => name?.normalize("NFC").replace(/[^\p{L}\p{Nd}]+/gu, " ").trim().toLowerCase();

function catalogBooksHTML(books, device) {
  const renderBooks = (items) => S.config.library.view === "list" ? bookTable(items)
    : `<div class="book-grid" style="--cover-width:${catalogCoverSize()}px">${items.map(bookCard).join("")}</div>`;
  const raw = S.filter.q?.trim();
  const query = comicSeriesKey(raw);
  if (!query || /(?:^|\s)[#№]\s*[0-9]{1,16}(?:\.[0-9]{1,16})?\p{L}{0,8}$/u.test(raw)) return renderBooks(books);

  const groups = new Map(), other = [];
  for (const book of books) {
    const group = book.series_group;
    const { series } = book.metadata || {};
    if (!isComicFormat(book.format) || !isComicSeriesGroup(group) || !series ||
      (comicSeriesKey(series) !== query && !book.series_aliases?.some((name) => comicSeriesKey(name) === query))) {
      other.push(book);
      continue;
    }
    if (!groups.has(group)) groups.set(group, []);
    groups.get(group).push(book);
  }
  if (!groups.size) return renderBooks(books);
  return `<div class="stack">${[...groups.values()].map((items) => {
    const [first] = items;
    const { series, series_volume, publisher } = first.metadata;
    const title = [series, comicVolumeLabel(series_volume), publisher].filter(Boolean).join(" · ");
    return `<section class="stack comic-search-group"><h3>${btn("open-series-order", title, "layers", "small ghost", seriesOrderAttrs(first, device))}</h3>${renderBooks(items)}</section>`;
  }).join("")}${other.length ? `<section class="stack"><h3>${esc(tr("Другие результаты", "Other results", "Басқа нәтижелер"))}</h3>${renderBooks(other)}</section>` : ""}</div>`;
}
function audiobookDuration(ms) {
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const seconds = Math.round(ms / 1000);
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  const clock = (value) => String(value).padStart(2, "0");
  return hours ? `${hours}:${clock(minutes)}:${clock(seconds % 60)}` : `${minutes}:${clock(seconds % 60)}`;
}
function audiobookDetails(book) {
  const { narrator, duration_ms } = book.metadata || {};
  return [narrator && `${tr("Читает", "Narrated by", "Диктор:")} ${narrator}`, audiobookDuration(duration_ms)].filter(Boolean).join(" · ");
}
function bookCard(b) {
  const p = progress(b),
    selected = S.selected?.id === b.id || S.selectedIDs.has(b.id);
  const saving = !!bookStateChange(b.id)?.writing;
  const detail = comicSeriesText(b) || audiobookDetails(b);
  return `<article class="book-card ${selected ? "selected" : ""}" aria-busy="${saving}" data-book="${esc(b.id)}" id="book-${esc(b.id)}" tabindex="0" role="group" aria-label="${esc(bookTitle(b) + ". " + bookAuthors(b))}" aria-current="${S.selected?.id === b.id ? "true" : "false"}"><div class="cover-wrap"><img src="${cover(b)}" alt="${esc(tr("Обложка: ", "Cover: ", "Мұқаба: ") + bookTitle(b))}" loading="lazy" decoding="async">${p ? `<span class="cover-progress">${p}%</span>` : ""}${b.index_deleted ? `<span class="cover-mark">${esc(tr("Исключена", "Excluded", "Алып тасталған"))}</span>` : b.availability === "missing" ? `<span class="cover-mark">${esc(tr("Нет файла", "Missing", "Файл жоқ"))}</span>` : ""}<div class="cover-hover">${btn("open-book", p ? tr("Продолжить", "Continue", "Жалғастыру") : tr("Читать", "Read", "Оқу"), "play", "primary small", `data-id="${esc(b.id)}" tabindex="-1"`)}</div></div><div class="book-meta"><div class="book-title" title="${esc(bookTitle(b))}">${esc(bookTitle(b))}</div><div class="book-author" title="${esc(bookAuthors(b))}">${esc(bookAuthors(b) || tr("Автор не указан", "Author unknown", "Автор көрсетілмеген"))}</div>${detail ? `<div class="book-author" title="${esc(detail)}">${esc(detail)}</div>` : ""}<div class="book-bottom"><div class="book-format"><span class="pill">${icon("book")}${esc((b.format || "").toUpperCase())}</span><span class="lang-label">${esc(b.metadata?.language || "")}</span></div><div class="book-card-actions">${ib("favorite", tr("Избранное", "Favorite", "Таңдаулылар"), "star", b.state?.favorite ? "favorite" : "", `data-id="${esc(b.id)}" aria-pressed="${!!b.state?.favorite}" ${saving ? "disabled" : ""}`)}${ib("book-menu", tr("Действия с книгой", "Book actions", "Кітап әрекеттері"), "more", "touch-book-menu", `data-id="${esc(b.id)}"`)}</div></div></div></article>`;
}
function columnLabels() {
  return {
    title: tr("Книга", "Book", "Кітап"), language: tr("Язык", "Language", "Тіл"), format: tr("Формат", "Format", "Пішім"),
    progress: tr("Чтение", "Reading", "Оқу"), year: tr("Год", "Year", "Жыл"), source: tr("Источник", "Source", "Дереккөз"),
  };
}
function tableColumns() {
  return S.config.library.table_columns?.length ? S.config.library.table_columns
    : ["title", "language", "format", "progress"].map((key) => ({ key, width: 0 }));
}
function bookTable(books, loading = false) {
  const columns = tableColumns();
  const labels = columnLabels();
  const widths = columns.map(({ key, width }) => `<col class="list-col-${esc(key)}"${width > 0 ? ` style="width:${clamp(width, 52, 1200)}px"` : ""}>`).join("");
  const headings = columns.map(({ key }) => `<th scope="col" class="list-col-${esc(key)}">${esc(labels[key])}</th>`).join("");
  const rows = loading ? `<tr>${columns.map(({ key }) => `<td class="list-col-${esc(key)}">${key === "title" ?
      '<div class="row list-book"><span class="list-cover skeleton"></span><div class="list-book-copy"><div class="list-title"><span class="skeleton"></span></div><small class="list-author"><span class="skeleton"></span></small></div></div>' :
      '<span class="skeleton"></span>'}</td>`).join("")}<td class="list-col-actions"></td></tr>`.repeat(8)
    : books.map((book) => bookRow(book, columns)).join("");
  return `<table class="book-list${loading ? ' catalog-placeholder" aria-hidden="true' : ""}" style="--cover-width:${catalogCoverSize()}px"><colgroup>${widths}<col class="list-col-actions"></colgroup><thead><tr>${headings}<th scope="col" class="list-col-actions" aria-label="${esc(tr("Действия", "Actions", "Әрекеттер"))}"></th></tr></thead><tbody>${rows}</tbody></table>`;
}
function bookRow(b, columns) {
  const detail = comicSeriesText(b) || audiobookDetails(b);
  const cells = {
    language: esc(b.metadata?.language || "—"),
    format: `<span class="pill">${esc((b.format || "").toUpperCase())}</span>`,
    progress: progress(b) ? `${progress(b)}%` : esc(stateLabel(b.state?.status)),
    year: esc(b.metadata?.year || "—"),
    source: esc(S.sources.find((source) => source.id === b.source_id)?.name || b.source_id || "—"),
  };
  const details = columns.filter(({ key }) => key !== "title").map(({ key }) => `<span>${cells[key]}</span>`).join("");
  cells.title = `<div class="row list-book"><img class="list-cover" src="${cover(b)}" alt="" loading="lazy" decoding="async"><div class="list-book-copy"><div class="list-title" title="${esc(bookTitle(b))}">${esc(bookTitle(b))}</div><small class="list-author truncate" title="${esc(bookAuthors(b))}">${esc(bookAuthors(b))}</small>${detail ? `<small class="list-author truncate" title="${esc(detail)}">${esc(detail)}</small>` : ""}${details ? `<div class="list-book-details">${details}</div>` : ""}</div></div>`;
  const values = columns.map(({ key }) => `<td class="list-col-${esc(key)}">${cells[key]}</td>`).join("");
  const selected = S.selected?.id === b.id;
  return `<tr aria-busy="${!!bookStateChange(b.id)?.writing}" data-book="${esc(b.id)}" id="book-${esc(b.id)}" tabindex="0" class="${selected || S.selectedIDs.has(b.id) ? "selected" : ""}" aria-current="${selected}" aria-label="${esc(bookTitle(b))}">${values}<td class="list-col-actions">${ib("book-menu", tr("Действия", "Actions", "Әрекеттер"), "more", "", `data-id="${esc(b.id)}"`)}</td></tr>`;
}
function columnsForm() {
  const labels = columnLabels();
  const columns = tableColumns();
  const keys = [...new Set([...columns.map((item) => item.key), ...Object.keys(labels)])];
  const rows = keys.map((key, i) => {
    const current = columns.find((column) => column.key === key);
    const visible = `<label class="check"><input name="visible" type="checkbox" value="${key}" ${current ? "checked" : ""} ${key === "title" ? "disabled" : ""}>${esc(labels[key])}</label>`;
    const label = esc(`${tr("Порядок", "Order", "Рет")} ${labels[key]}`);
    const width = esc(`${tr("Ширина", "Width", "Ені")} ${labels[key]}`);
    return `<div class="form-grid">${visible}<input aria-label="${label}" name="order-${key}" type="number" min="1" max="${keys.length}" value="${i + 1}"><input aria-label="${width}" name="width-${key}" type="number" min="52" max="1200" value="${current?.width || ""}" placeholder="${esc(tr("Авто", "Auto", "Автоматты"))}"></div>`;
  }).join("");
  showModal(tr("Столбцы таблицы", "Table columns", "Кесте бағандары"), tr("Порядок слева направо и ширина в пикселях. Пустая ширина подбирается автоматически.", "Order from left to right and width in pixels. Leave a width blank to size it automatically.", "Солдан оңға қарай реті және пиксельмен ені. Ені бос қалса, автоматты түрде таңдалады."), rows,
    async (data) => {
      const selected = ["title", ...data.getAll("visible")];
      selected.sort((a, b) => Number(data.get(`order-${a}`)) - Number(data.get(`order-${b}`)));
      const fresh = await api("/settings");
      fresh.library.table_columns = selected.map((key) => ({ key, width: Number(data.get(`width-${key}`)) || 0 }));
      const saved = await api("/settings", { method: "PUT", body: fresh });
      S.config.library.table_columns = saved.library.table_columns;
      S.settingsDraft = null;
      render();
    }, tr("Сохранить столбцы", "Save columns", "Бағандарды сақтау"), { wide: true });
}
function viewsForm() {
  const views = Object.keys(S.config.library.views || {}).map((name) => `<div class="row between">${btn("apply-view", name, "list", "ghost", `data-name="${esc(name)}"`)}${ib("delete-view", tr("Удалить представление", "Delete view", "Көріністі жою"), "trash", "", `data-name="${esc(name)}"`)}</div>`).join("");
  showModal(tr("Представления", "Saved views", "Сақталған көріністер"), tr("В представление входят вид, плотность, столбцы и сортировка.", "A saved view includes layout, density, columns, and sorting.", "Көрініске орналасуы, тығыздығы, бағандары және сұрыптауы кіреді."), `<div class="stack">${views}${field(tr("Название представления", "View name", "Көрініс атауы"), input("name", "", "text", "required maxlength=64"))}</div>`, async (data) => {
    const name = String(data.get("name")).trim();
    const fresh = await api("/settings");
    const view = { layout: S.config.library.view, density: S.config.appearance.density, sort: S.filter.sort || "added", columns: tableColumns() };
    fresh.library.views = Object.fromEntries([...Object.entries(fresh.library.views || {}), [name, view]]);
    const saved = await api("/settings", { method: "PUT", body: fresh });
    S.config.library.views = saved.library.views;
    S.settingsDraft = null;
    toast(tr("Представление сохранено", "View saved", "Көрініс сақталды"));
  }, tr("Сохранить представление", "Save view", "Көріністі сақтау"));
}
function localBookFile(book) {
  const loc = book.location;
  return loc?.url ? "" : loc?.member || loc?.path?.split(/[\\/]/).at(-1) || "";
}
function bookExcerptButton(book) {
  if (!["fb2", "epub", "mobi", "pdf", "txt", "text"].includes(book.format) || book.location?.url ||
      ["missing", "error", "corrupt", "offline", "unavailable"].includes(book.availability)) return "";
  return btn("book-excerpt", tr("Показать фрагмент", "Show excerpt", "Үзіндіні көрсету"), "read", "small ghost", `data-id="${esc(book.id)}"`);
}
function descriptionCard(book) {
  const description = book.metadata?.description?.trim();
  const failed = book.metadata_state === "failed";
  const basic = book.metadata_state === "basic";
  const label = failed
    ? tr("Не удалось извлечь аннотацию из файла", "Could not extract a description from the file", "Файлдан аңдатпаны алу мүмкін болмады")
    : basic ? tr("Аннотация в файле ещё не проверена", "The file has not been checked for a description", "Файлдағы аңдатпа әлі тексерілген жоқ")
      : tr("Аннотация отсутствует", "No description available", "Аңдатпа жоқ");
  const id = `data-id="${esc(book.id)}"`;
  const actions = bookExcerptButton(book) + (description || S.mobileAccess ? "" :
    `${(basic || failed) && !book.location?.url ? btn("enrich-book", failed ? tr("Повторить извлечение", "Retry extraction", "Алу әрекетін қайталау") : tr("Найти в файле", "Extract from file", "Файлдан алу"), "refresh", "small ghost", id) : ""}${btn("edit-book-metadata", tr("Добавить аннотацию", "Add a description", "Аңдатпа қосу"), "edit", "small ghost", id)}`);
  return `<div class="info-card"><h3>${icon("layers")}${esc(tr("Аннотация", "Description", "Аңдатпа"))}</h3><p class="description">${esc(description || label)}</p>${actions ? `<div class="row wrap">${actions}</div>` : ""}</div>`;
}
async function showBookExcerpt(id) {
  showModal(tr("Фрагмент из книги", "Book excerpt", "Кітаптан үзінді"), null,
    `<p id="book-excerpt-text" class="description" role="status">${esc(tr("Читаем начало книги…", "Reading the start of the book…", "Кітаптың басы оқылуда…"))}</p>`,
    null, undefined, { onCancel: () => controllers.get("book-excerpt")?.abort() });
  const target = document.getElementById("book-excerpt-text");
  const signal = abort("book-excerpt");
  try {
    const result = await api(`/books/${encodeURIComponent(id)}/excerpt`, { signal });
    if (!signal.aborted) target.textContent = result.text || tr("Текстовый фрагмент недоступен", "No text excerpt available", "Мәтін үзіндісі қолжетімсіз");
  } catch (error) {
    if (!signal.aborted) target.textContent = `${tr("Не удалось открыть фрагмент", "Could not open the excerpt", "Үзіндіні ашу мүмкін болмады")}. ${error.message}`;
  }
}
async function showBookCopies(id) {
  showModal(tr("Копии книги", "Book copies", "Кітап көшірмелері"), null,
    `<div id="book-copies" class="stack file-copies" role="status"><p class="description">${esc(tr("Ищем совпадения по файлам и метаданным…", "Looking for file and metadata matches…", "Файлдар мен метадеректер бойынша сәйкестіктер ізделуде…"))}</p></div>`,
    null, undefined, { onCancel: () => controllers.get("book-copies")?.abort() });
  const target = document.getElementById("book-copies");
  const signal = abort("book-copies");
  try {
    const result = await api(`/books/${encodeURIComponent(id)}/copies`, { signal });
    if (signal.aborted) return;
    const items = result.items || [];
    const note = items.length
      ? tr("Файлы совпадают побайтово", "The files match byte for byte", "Файлдар байт бойынша дәл сәйкес келеді")
      : tr("Среди проверенных книг точных копий не найдено", "No exact copies among the checked books", "Тексерілген кітаптар арасынан дәл көшірмелер табылмады");
    const incomplete = result.incomplete ? `<p class="description">${esc(tr("Проверена часть подходящих файлов", "Some candidate files could not be compared", "Сәйкес файлдардың бір бөлігі тексерілді"))}</p>` : "";
    const possible = result.possible || [];
    const possibleIncomplete = result.possible_incomplete ? `<p class="description">${esc(tr("Показана часть совпадений по метаданным", "Showing some of the metadata matches", "Метадеректер бойынша сәйкестіктердің бір бөлігі көрсетілген"))}</p>` : "";
    const openCopy = (book) => {
      const attrs = `data-id="${esc(book.id)}"`;
      const hidden = result.hidden?.includes(book.id);
      const change = androidClient ? "" : btn("copy-visibility", hidden ? tr("Вернуть в библиотеку", "Restore to library", "Кітапханаға қайтару") : tr("Скрыть из библиотеки", "Hide from library", "Кітапханада жасыру"), hidden ? "refresh" : "close", "small ghost", `${attrs} data-origin="${esc(id)}" data-hidden="${!hidden}"`);
      return `<div class="row wrap">${btn("inspect-copy", localBookFile(book) || bookTitle(book), "file", "outline", attrs)}${change}</div>`;
    };
    target.innerHTML = `<section class="stack" aria-label="${esc(tr("Точные копии", "Exact copies", "Дәл көшірмелер"))}"><p class="description">${esc(note)}</p>${incomplete}${items.map(openCopy).join("")}</section>${possible.length || possibleIncomplete ? `<section class="stack" aria-label="${esc(tr("Совпадения по метаданным", "Metadata matches", "Метадеректер бойынша сәйкестіктер"))}"><h3>${esc(tr("Возможные копии", "Possible copies", "Ықтимал көшірмелер"))}</h3>${possibleIncomplete}${possible.map((book) => {
      const metadata = book.metadata || {};
      const details = [S.sources.find((source) => source.id === book.source_id)?.name, book.format?.toUpperCase(), fileSize(book.size), metadata.series, metadata.series_number || metadata.series_index, metadata.publisher, metadata.year, metadata.isbn].filter(Boolean);
      return `<div class="stack">${openCopy(book)}<small>${esc(details.join(" · "))}</small></div>`;
    }).join("")}</section>` : ""}`;
  } catch (error) {
    if (!signal.aborted) target.textContent = `${tr("Не удалось сравнить файлы", "Could not compare the files", "Файлдарды салыстыру мүмкін болмады")}. ${error.message}`;
  }
}
let androidInspection;
function inspectorDeviceBook() {
  if (androidInspection && androidInspection.id === S.selected?.id && androidInspection.account === androidSearchAccount())
    return androidInspection.book;
}

function audiobookOfflineAction(book) {
  if (!androidClient || !S.android?.audiobook_downloads || !["mp3", "m4b", "audiobook"].includes(book.format)) return "";
  if (inspectorDeviceBook() || S.filter.device)
    return `<p class="muted">${esc(tr("Сохранено на устройстве", "Saved on this device", "Құрылғыда сақталды"))}</p>`;
  if (!S.android.online || book.index_deleted ||
      ["missing", "error", "corrupt", "offline", "unavailable", "remote"].includes(book.availability)) return "";
  return btn("save-audiobook-offline", tr("Сохранить офлайн", "Save offline", "Офлайнға сақтау"), "download", "outline",
    `data-id="${esc(book.id)}"`);
}
function showAudiobookDownload(book) {
  const path = "/android/audiobook-download/" + encodeURIComponent(book.id);
  const account = androidSearchAccount(), inspection = androidInspection;
  const label = tr("Скачивание аудиокниги", "Audiobook download", "Аудиокітапты жүктеп алу");
  let timer, busy = false;
  showModal(label, bookTitle(book), `<div class="stack" id="audiobook-download">
    <p role="status"></p>
    <progress aria-label="${esc(label)}" hidden></progress><small hidden></small>
    <div class="row wrap">
      <button type="button" class="btn outline" data-download-cancel hidden>${esc(tr("Отменить скачивание", "Cancel download", "Жүктеп алудан бас тарту"))}</button>
      <button type="button" class="btn outline" data-download-retry hidden>${esc(tr("Повторить", "Retry", "Қайталау"))}</button>
    </div>
  </div>`, null, undefined, { cancelText: tr("Закрыть", "Close", "Жабу"), onCancel: () => clearTimeout(timer) });
  const panel = layer.querySelector("#audiobook-download");
  const status = panel.querySelector("[role=status]"), bar = panel.querySelector("progress"), size = panel.querySelector("small");
  const cancel = panel.querySelector("[data-download-cancel]"), retry = panel.querySelector("[data-download-retry]");
  const live = () => panel.isConnected && account === androidSearchAccount();
  async function request(method) {
    if (busy || !live()) return;
    clearTimeout(timer);
    busy = true;
    cancel.disabled = retry.disabled = true;
    if (method === "POST") status.textContent = tr("Подготавливаем скачивание…", "Preparing the download…", "Жүктеп алуға дайындалып жатыр…");
    try {
      const result = await withRequestTimeout(6000, (signal) => fetch(path, { method, signal, cache: "no-store" }));
      const download = await result.json().catch(() => null);
      if (!live()) return;
      const errorMessage = tr("Не удалось загрузить аудиокнигу", "Could not download the audiobook", "Аудиокітапты жүктеу мүмкін болмады");
      if (!result.ok) throw apiResponseError(result, download?.error ? download : { error: errorMessage }, tr);
      if (method === "POST" && !download) throw new Error(errorMessage);
      const state = download?.state;
      const active = state === "downloading" || state === "cancelling";
      const message = ({
        downloading: tr("Скачиваем на устройство…", "Saving to this device…", "Құрылғыға жүктеліп жатыр…"),
        cancelling: tr("Отменяем скачивание…", "Cancelling the download…", "Жүктеп алу тоқтатылып жатыр…"),
        ready: tr("Сохранено на устройстве", "Saved on this device", "Құрылғыда сақталды"),
        failed: download?.error ? localizeAPIError(download, tr) : errorMessage,
      })[state] || tr("Скачивание отменено", "Download cancelled", "Жүктеп алу тоқтатылды");
      if (status.textContent !== message) status.textContent = message;
      bar.hidden = size.hidden = !active || !(download?.total > 0);
      if (!bar.hidden) {
        bar.max = download.total;
        bar.value = download.bytes;
        size.textContent = `${fileSize(download.bytes)} / ${fileSize(download.total)}`;
      }
      cancel.hidden = state !== "downloading";
      retry.hidden = active || state === "ready";
      if (active) timer = setTimeout(() => void request("GET"), 1000);
      if (state === "ready") {
        void refreshAndroidStatus();
        if (inspection?.id === book.id) {
          const local = await api(`/books/${encodeURIComponent(book.id)}?device=true`, {
            reauthenticate: false, trackConnection: false,
          }).catch(() => null);
          if (local?.id === book.id && inspection === androidInspection && S.selected?.id === book.id) {
            inspection.book = local;
            updateInspector();
          }
        }
      }
    } catch (error) {
      if (!live()) return;
      status.textContent = error.name === "AbortError"
        ? tr("Устройство не ответило. Попробуйте ещё раз.", "The device did not respond. Try again.", "Құрылғы жауап бермеді. Қайталап көріңіз.")
        : error.message;
      cancel.hidden = bar.hidden = size.hidden = true;
      retry.hidden = false;
    } finally {
      busy = cancel.disabled = retry.disabled = false;
    }
  }
  cancel.addEventListener("click", () => void request("DELETE"));
  retry.addEventListener("click", () => void request("POST"));
  void request("POST");
}

function inspectorHTML() {
  const b = visibleBookState(S.selected);
  if (!b)
    return `<aside class="inspector"><div class="empty-state" style="min-height:80%;padding:20px"><div class="empty-icon">${icon("book")}</div><h2 style="font-size:18px">${esc(tr("История за каждой обложкой", "A story behind every cover", "Әр мұқабаның өз тарихы бар"))}</h2><p>${esc(tr("Выберите книгу, чтобы узнать больше и начать читать.", "Select a book to learn more and start reading.", "Мәліметтерді білу және оқуды бастау үшін кітапты таңдаңыз."))}</p><small>${esc(tr("Двойной щелчок открывает ридер", "Double-click opens the reader", "Екі рет шерткенде оқу экраны ашылады"))}</small></div></aside>`;
  const m = b.metadata || {},
    p = progress(b);
  const isComic = isComicFormat(b.format);
  const seriesLabel = isComic ? comicSeriesParts(m).join(" · ") : m.series_index || m.series_number || "";
  const detailsEdit = !S.mobileAccess || S.metadataEdit
    ? btn("edit-metadata", tr("Изменить сведения", "Edit metadata", "Мәліметтерді өзгерту"), "edit", "small ghost") : "";
  const metadataActions = S.mobileAccess ? detailsEdit : `${btn("metadata-candidates", tr("Найти обложку и описание", "Find cover & description", "Мұқаба мен сипаттаманы табу"), "search", "small ghost", `data-id="${esc(b.id)}"`)}${detailsEdit}${btn("metadata-history", tr("История метаданных", "Metadata history", "Метадеректер тарихы"), "clock", "small ghost", `data-id="${esc(b.id)}"`)}`;
  return `<aside class="inspector ${S.inspector ? "drawer-open" : ""}" aria-label="${esc(tr("Сведения о книге", "Book information", "Кітап туралы мәліметтер"))}"><div class="row between" style="margin-bottom:13px"><span class="caps">${esc(tr("В вашей библиотеке", "In your library", "Кітапханаңызда"))}</span>${ib("close-inspector", tr("Закрыть сведения", "Close details", "Мәліметтерді жабу"), "close", "drawer-close")}</div>${importPreview?.id === b.id ? `<section class="info-card" aria-label="${esc(tr("Предпросмотр импорта", "Import preview", "Импортты алдын ала қарау"))}">${importPreviewActions(b, importPreview)}</section>` : ""}<div class="inspect-hero"><img class="inspect-cover" src="${cover(b)}" alt="${esc(bookTitle(b))}"><div class="grow"><h2>${esc(bookTitle(b))}</h2><div class="inspect-author">${esc(bookAuthors(b) || tr("Автор не указан", "Author unknown", "Автор көрсетілмеген"))}</div><div class="inspect-formats">${(
    m.genres || []
  )
    .slice(0, 3)
    .map(
      (g) =>
        `<span class="pill blue">${esc(genreLabel(g, S.facets.genres.find(({ value }) => value === g)?.label))}</span>`,
    )
    .join(
      "",
    )}</div><div class="row wrap"><span class="pill">${icon("book")}${esc((b.format || "").toUpperCase())}</span><small>${esc(m.language || "—")} · ${fileSize(b.size)}</small></div>${S.lanReader ? "" : `<div class="rating" aria-label="${esc(tr("Моя оценка", "My rating", "Менің бағам"))}">${[1, 2, 3, 4, 5].map((v) => `<button class="${Number(b.state?.rating) >= v ? "rated" : ""}" data-action="rate" data-rating="${v}" aria-label="${v} / 5" title="${v} / 5">${icon("star")}</button>`).join("")}</div>`}</div></div><div class="info-card"><div class="row between"><strong style="font-size:12px">${esc(tr("Прогресс чтения", "Reading progress", "Оқу барысы"))}</strong><small>${p}%</small></div><div class="progress-track"><span style="width:${p}%"></span></div><div class="row between"><small>${esc(stateLabel(b.state?.status))}</small>${b.state?.position?.page ? `<small>${esc(tr("Страница", "Page", "Бет"))} ${n(b.state.position.page)}</small>` : b.state?.position?.chapter != null ? `<small>${esc(tr("Глава", "Chapter", "Тарау"))} ${n(b.state.position.chapter + 1)}</small>` : ""}</div></div><div class="inspect-actions">${btn("open-book", p ? tr("Продолжить чтение", "Continue reading", "Оқуды жалғастыру") : tr("Начать чтение", "Start reading", "Оқуды бастау"), "play", "primary", `data-id="${esc(b.id)}"`)}${textEncodingButton(b, true)}${ib("add-to-collection", tr("В коллекцию", "Add to collection", "Жинаққа қосу"), "collections")}${ib("book-menu", tr("Действия с книгой", "Book actions", "Кітап әрекеттері"), "more", "", `data-id="${esc(b.id)}"`)}</div><div class="availability"><span class="dot ${["missing", "error", "corrupt"].includes(b.availability) ? "error" : ""}"></span>${esc(statusText(b))}</div>${audiobookOfflineAction(b)}${b.index_deleted ? `<div class="info-box">${icon("info")}<span>${esc(tr("Помечена удалённой в INPX. Это не означает удаления файла.", "Marked deleted in INPX. The physical file may still be available.", "INPX ішінде жойылған деп белгіленген. Файл дискіде әлі де болуы мүмкін."))}</span></div>` : ""}${descriptionCard(b)}${
    S.selectedAnnotations.length
      ? `<div class="info-card"><h3>${icon("bookmark")}${esc(tr("Закладки и заметки", "Bookmarks & notes", "Бетбелгілер мен жазбалар"))}<span class="badge">${n(S.selectedAnnotations.length)}</span></h3>${S.selectedAnnotations
          .slice(0, 4)
          .map(
            (a) =>
              `<button class="navitem" data-action="goto-annotation" data-id="${esc(a.id)}" style="font-size:11px;padding-left:0">${icon(a.kind === "bookmark" ? "bookmark" : "notes")}<span class="truncate">${esc(a.title || a.text || tr("Закладка", "Bookmark", "Бетбелгі"))}</span></button>`,
          )
          .join("")}</div>`
      : ""
  }${m.series || isComic && seriesLabel ? `<div class="info-card"><h3>${icon("layers")}${esc(tr("Серия", "Series", "Серия"))}</h3><div class="row wrap between">${m.series ? `<span>${esc(m.series)}</span>` : ""}${seriesLabel ? `<span class="pill">${esc(seriesLabel)}</span>` : ""}</div>${m.series ? btn("open-series-order", tr("Порядок серии", "Series reading order", "Сериядағы рет"), "list", "small outline", seriesOrderAttrs(b)) + btn("search-series", tr("Все книги серии", "Find this series", "Серияның барлық кітаптары"), "layers", "small ghost") + btn("series-next", tr("Следующая книга серии", "Next book in series", "Сериядағы келесі кітап"), "right", "small ghost", `data-id="${esc(b.id)}"`) : ""}</div>` : ""}<div class="info-card"><h3>${icon("file")}${esc(tr("О файле", "File details", "Файл туралы"))}</h3>${[
    [tr("Язык", "Language", "Тіл"), m.language],
    [tr("Длительность", "Duration", "Ұзақтығы"), audiobookDuration(m.duration_ms)],
    [tr("Диктор", "Narrator", "Диктор"), m.narrator],
    [tr("Издательство", "Publisher", "Баспа"), m.publisher],
    [tr("Год", "Year", "Жыл"), m.year],
    ["ISBN", m.isbn],
    [tr("Имя файла", "File name", "Файл атауы"), localBookFile(b)],
    [tr("Номер INPX", "INPX number", "INPX нөмірі"), b.library_id],
    [tr("Добавлена", "Added", "Қосылған күні"), date(b.added_at)],
  ]
    .filter(([, value]) => value)
    .map(
      ([label, value]) =>
        `<div class="meta-line"><span>${esc(label)}</span><span>${esc(value)}</span></div>`,
    )
    .join(
      "",
    )}<div class="meta-line"><span>${esc(tr("Источник", "Source", "Дереккөз"))}</span><span>${esc(S.sources.find((x) => x.id === b.source_id)?.name || b.source_id || "—")}</span></div>${metadataOrigin(b)}${!S.lanReader && localBookFile(b) && b.size > 0 ? btn("book-copies", tr("Найти копии", "Find copies", "Көшірмелерді табу"), "layers", "small ghost", `data-id="${esc(b.id)}"`) : ""}${metadataActions}</div></aside>`;
}
let catalogRequests = 0;
let catalogRefreshQueued = false;
let libraryFocus = "";
let catalogDirty = false;
let emptyCatalogFilter = "";
let catalogPageKey = "";
const catalogConnection = () => JSON.stringify([S.android?.online, S.android?.connected, S.android?.auth_mode]);
const catalogScope = (filter) => JSON.stringify([filter, catalogConnection(), authToken]);
let overallCatalogCount, overallCountRequest;

function catalogCountQuery(filters) {
  const params = new URLSearchParams(queryString(filters, false));
  params.sort();
  return params.toString();
}

function overallCatalogQuery() {
  const filters = { ...S.filter };
  if (["reading", "planned", "finished"].includes(S.librarySection) && filters.status === S.librarySection) delete filters.status;
  if (S.librarySection === "favorites") delete filters.favorite;
  return catalogCountQuery(filters);
}

const overallCountScope = (query) => JSON.stringify([catalogScope(query), bookStateVersion]);

function allBooksCount() {
  const query = overallCatalogQuery();
  if (query === catalogCountQuery(S.filter) && catalogPageKey === catalogScope(queryString(S.filter)))
    return visibleCatalogPage().total;
  const scope = overallCountScope(query);
  return overallCatalogCount?.scope === scope ? overallCatalogCount.total : undefined;
}

async function refreshAllBooksCount() {
  const query = overallCatalogQuery();
  if (query === catalogCountQuery(S.filter) && !androidCatalogGrouped()) {
    // Общий каталог уже запрашивает итог по этим условиям вместе со страницей.
    controllers.get("all-books-count")?.abort();
    overallCountRequest = undefined;
    return;
  }
  const scope = overallCountScope(query);
  if (overallCountRequest === scope) return;
  overallCountRequest = scope;
  const signal = abort("all-books-count");
  const params = new URLSearchParams(query);
  params.set("limit", "1");
  try {
    const result = await api("/books?" + params, { signal, activity: "background" });
    if (!signal.aborted && scope === overallCountScope(overallCatalogQuery()) && Number.isInteger(result?.total)) {
      overallCatalogCount = { scope, total: result.total };
      updateOverviewView();
    }
  } catch {
    // При сбое сохраняется последнее подтверждённое значение для тех же условий.
  } finally {
    if (!signal.aborted) overallCountRequest = undefined;
  }
}

let androidLibrarySearch;
const androidSearchAccount = () => JSON.stringify([discoveryAccount(), S.android?.connected, S.android?.auth_mode]);
const androidCatalogGrouped = () => androidClient && S.view === "library" && !S.filter.device &&
  !!(S.filter.collection_id || S.filter.q?.trim());
const androidSearchShelf = () => S.filter.collection_id && S.collections.find(({ id }) => id === S.filter.collection_id);
function androidSearchKey() {
  return androidCatalogGrouped()
    ? JSON.stringify([androidSearchAccount(), queryString({ ...S.filter, q: S.filter.q?.trim() }, false)]) : "";
}
function stopAndroidSearch() {
  if (!androidLibrarySearch) return;
  for (const group of androidLibrarySearch.groups) group.controller?.abort();
  androidLibrarySearch = null;
  S.loading = false;
}
function isbnSearchKey(metadata) {
  let isbn = String(metadata?.isbn || "").toUpperCase().replace(/[\s-]/g, "");
  if (/^\d{9}[\dX]$/.test(isbn) && [...isbn].reduce((sum, digit, i) =>
    sum + (digit === "X" ? 10 : Number(digit)) * (10 - i), 0) % 11 === 0) {
    isbn = "978" + isbn.slice(0, 9);
    isbn += (10 - [...isbn].reduce((sum, digit, i) => sum + Number(digit) * (i % 2 ? 3 : 1), 0) % 10) % 10;
  }
  return /^97[89]\d{10}$/.test(isbn) &&
    [...isbn].reduce((sum, digit, i) => sum + Number(digit) * (i % 2 ? 3 : 1), 0) % 10 === 0 ? isbn : "";
}
function androidSearchBooks(search) {
  const [device, server] = search.groups;
  const localIDs = new Set();
  const local = device.items.filter(({ id, search_remote_id }) => {
    const duplicate = localIDs.has(id) || localIDs.has(search_remote_id);
    localIDs.add(id);
    if (search_remote_id) localIDs.add(search_remote_id);
    return !search.collectionID || !duplicate;
  });
  const localISBN = search.collectionID ? null : new Set(local.map((book) => isbnSearchKey(book.metadata)).filter(Boolean));
  return [local, search.online && serverVisible() && device.ready
    ? server.items.filter((book) => !localIDs.has(book.id) && !search.onDeviceIDs?.has(book.id) &&
      !localISBN?.has(isbnSearchKey(book.metadata))) : []];
}
function androidSearchHTML() {
  const search = androidLibrarySearch;
  if (!search || search.key !== androidSearchKey()) return "";
  const rows = androidSearchBooks(search);
  const groupHTML = search.groups.map((group, index) => {
    const books = rows[index].map(visibleBookState).filter((book) => stateMatchesCatalog(book.state));
    const available = group.id === "device" || search.online && serverVisible();
    const title = group.id === "device" ? tr("На устройстве", "On this device", "Осы құрылғыда") : tr("На сервере", "On the server", "Серверде");
    const attrs = `data-search-target="${group.id}"`;
    const waitingForDevice = group.id === "server" && !search.groups[0].ready;
    const loading = group.pending || waitingForDevice;
    const status = !available ? search.shelfStatus || tr("Сервер недоступен", "Server unavailable", "Сервер қолжетімсіз")
      : group.error ? group.error
      : waitingForDevice && !group.pending ? tr("Ждём книги на устройстве…", "Waiting for books on this device…", "Құрылғыдағы кітаптарды күтіп тұрмыз…")
      : loading ? (search.collectionID ? tr("Загружаем книги…", "Loading books…", "Кітаптар жүктеліп жатыр…") : tr("Ищем…", "Searching…", "Ізделуде…"))
      : books.length ? "" : tr("Совпадений нет", "No matches", "Сәйкестік табылмады");
    const cards = books.length && catalogBooksHTML(books, group.id === "device");
    const pager = available && (group.offset > 0 || group.offset + group.limit < group.total)
      ? `<div class="pagination">
        ${btn("search-group-page", tr("Назад", "Previous", "Артқа"), "left", "small", `${attrs} data-delta="-1" ${!group.offset || group.pending ? "disabled" : ""}`)}
        <span>${n(Math.floor(group.offset / group.limit) + 1)} / ${n(Math.max(1, Math.ceil(group.total / group.limit)))}</span>
        ${btn("search-group-page", tr("Далее", "Next", "Келесі"), "right", "small", `${attrs} data-delta="1" ${group.offset + group.limit >= group.total || group.pending ? "disabled" : ""}`)}
      </div>` : "";
    return `<section class="stack" data-search-group="${group.id}" aria-busy="${!!loading}">
      <h2>${esc(title)}</h2>
      ${status ? `<p class="muted" role="status">${esc(status)}</p>` : ""}
      ${available && group.error ? btn("search-group-page", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline", `${attrs} data-delta="0"`) : ""}
      ${cards || ""}${pager}
    </section>`;
  });
  const opds = androidSearchShelf() || librarySearchQuery() ? `<div id="catalog-opds" data-search-group="opds">${androidOPDSSearchHTML()}</div>` : "";
  return `<div class="stack">${groupHTML.join("")}${opds}</div>`;
}
function androidOPDSSearchHTML() {
  const shelf = androidSearchShelf();
  const status = shelf && !shelf.query && !librarySearchQuery()
    ? tr("Введите запрос, чтобы найти книги во внешних каталогах.", "Enter a query to find books in external catalogs.", "Сыртқы каталогтардан кітап табу үшін сұрау енгізіңіз.")
    : opdsAvailable() && !S.sourcesReady ? tr("Загружаем источники…", "Loading sources…", "Дереккөздер жүктеліп жатыр…")
    : tr("Нет доступных каталогов", "No catalogs available", "Қолжетімді каталогтар жоқ");
  return libraryOPDSHTML() || `<section class="stack"><h2>OPDS</h2><p class="muted">${esc(status)}</p></section>`;
}
async function fetchAndroidSearchGroup(search, group, offset = group.offset) {
  if (group.pending || search.key !== androidSearchKey() || group.id === "server" && !(search.online && serverVisible())) return;
  const controller = group.controller = new AbortController();
  group.pending = true;
  group.error = "";
  let params = new URLSearchParams(queryString({ ...S.filter, q: S.filter.q?.trim(), limit: pageSize(), offset }));
  const legacyShelf = group.id === "device" && S.android?.offline_writes === false && androidSearchShelf();
  if (legacyShelf?.query && !legacyShelf.sync_pending && !legacyShelf.sync_conflict) {
    // Старый сервер не передаёт снимки полок в локальный каталог.
    params.delete("collection_id");
    params = new URLSearchParams(queryString({ ...parseQuery(legacyShelf.query), ...parseQuery(params) }));
  }
  params.set("search_scope", group.id);
  if (group.id === "device") params.set("device", "true");
  const active = () => androidLibrarySearch === search && search.key === androidSearchKey() && !controller.signal.aborted;
  const stateVersion = bookStateVersion;
  try {
    const result = await api("/books?" + params, { signal: controller.signal, activity: "catalog" });
    if (!active() || stateVersion !== bookStateVersion) return;
    group.items = result.items || [];
    group.total = result.total || 0;
    group.limit = result.limit || pageSize();
    group.offset = result.offset ?? offset;
    if (search.collectionID && group.id === "device") {
      search.removedMembers = new Set(result.removed_members || []);
      search.onDeviceIDs = new Set(result.on_device_ids || []);
    }
  } catch (error) {
    if (active()) group.error = error.message;
  } finally {
    if (active()) {
      group.pending = false;
      group.ready = true;
      // Удалённая локально книга не должна вернуться из прежней страницы сервера после подтверждения записи.
      if (search.removedMembers?.size) {
        const server = search.groups[1];
        server.items = server.items.filter((book) => !search.removedMembers.has(book.id));
      }
      S.books = androidSearchBooks(search).flat();
      S.loading = search.groups.some((part) => part.pending);
      const selected = S.books.find((book) => book.id === S.selected?.id);
      if (selected) S.selected = selected;
      render({ keepScroll: true });
    }
  }
}
function loadAndroidSearch(reset, interactive) {
  const key = androidSearchKey(), uploads = S.android?.imports?.sent || 0;
  const shelf = androidSearchShelf();
  const shelfStatus = shelf?.query ? collectionSyncMessage(shelf) : "";
  const online = serverVisible() && !shelfStatus;
  let search = androidLibrarySearch;
  const fresh = !search || search.key !== key;
  if (fresh) {
    stopAndroidSearch();
    controllers.get("books")?.abort();
    const groups = ["device", "server"].map((id) => ({ id, items: [], limit: pageSize(), offset: 0, total: 0, pending: false }));
    search = androidLibrarySearch = { key, groups, online, downloaded: S.android?.downloaded, stateVersion: bookStateVersion,
      collectionID: S.filter.collection_id, shelfRevision: S.android?.shelf_revision, uploads };
    S.books = [];
    S.total = 0;
    S.error = "";
    catalogPageKey = "";
    S.selectedIDs.clear();
    if (reset) libraryScroll = 0;
  }
  const [device, server] = search.groups;
  const wasOnline = search.online;
  search.online = online;
  if (shelfStatus && !search.shelfStatus) Object.assign(server, { items: [], total: 0, offset: 0, error: "" });
  search.shelfStatus = shelfStatus;
  const shelfChanged = search.collectionID && search.shelfRevision !== S.android?.shelf_revision;
  const refreshShelf = search.collectionID && interactive;
  const resultsChanged = search.stateVersion !== bookStateVersion || search.uploads !== uploads || shelfChanged;
  if (resultsChanged) {
    search.stateVersion = bookStateVersion;
    search.uploads = uploads;
    search.shelfRevision = S.android?.shelf_revision;
    for (const group of search.groups) {
      group.controller?.abort();
      group.pending = false;
    }
  }
  if (fresh || resultsChanged || refreshShelf || search.downloaded !== S.android?.downloaded) {
    search.downloaded = S.android?.downloaded;
    fire(fetchAndroidSearchGroup(search, device));
  }
  if (!online && wasOnline) {
    server.controller?.abort();
    server.pending = false;
    S.books = device.items;
  }
  if (online && (fresh || resultsChanged || refreshShelf || !wasOnline)) fire(fetchAndroidSearchGroup(search, server));
  S.loading = search.groups.some((group) => group.pending);
  catalogDirty = false;
  render({ keepScroll: !fresh });
  if (S.sidebar) fire(refreshAllBooksCount());
  searchLibraryOPDS();
}
async function loadBooks({ reset = false, background = false, interactive = false } = {}) {
  if (androidClient) {
    mountAndroidRecommendations();
    if (selectFacetScope()) fire(refreshFacets());
  }
  if (androidCatalogGrouped()) return loadAndroidSearch(reset, interactive);
  stopAndroidSearch();
  if (background && catalogRequests) {
    catalogRefreshQueued = true;
    return;
  }
  const keepCatalog = !!document.getElementById("catalog-scroll") && (catalogPageKey !== "" || S.books.length > 0);
  const previousBooks = S.books;
  S.filter.limit = pageSize();
  if (reset) {
    S.filter.offset = 0;
    libraryScroll = 0;
    S.selectedIDs.clear();
  }
  if (libraryOPDS?.query !== libraryOPDSQuery()) stopLibraryOPDS();
  S.loading = !background || !S.books.length;
  S.error = "";
  if (S.view === "library" && !background) render({ keepCatalog });
  if (S.sidebar) fire(refreshAllBooksCount());
  const filter = queryString(S.filter);
  const connection = catalogConnection();
  const stateVersion = bookStateVersion;
  catalogRequests++;
  const signal = abort("books");
  const isCurrent = () => !signal.aborted && stateVersion === bookStateVersion && connection === catalogConnection() && filter === queryString(S.filter);
  const fetchPage = () => api("/books?" + filter, { signal, activity: background ? "background" : "catalog" });
  try {
    const result = await fetchPage().catch((error) => {
      if (!isCurrent() || S.view !== "library" || catalogPageKey === catalogScope(filter) ||
        (error.status !== 504 && error.code !== "timeout")) throw error;
      return fetchPage();
    });
    if (!isCurrent()) return;
    catalogPageKey = catalogScope(filter);
    S.books = result.items || [];
    S.total = result.total || 0;
    const query = catalogCountQuery(S.filter);
    if (query === overallCatalogQuery()) overallCatalogCount = { scope: overallCountScope(query), total: S.total };
    catalogDirty = false;
    S.loading = false;
    if (S.selected) {
      const b = S.books.find((b) => b.id === S.selected.id);
      if (b) S.selected = b;
    }
    if (!S.selected && S.books.length)
      fire(selectBook(S.books[0].id, false));
    if (S.view === "library") {
      emptyCatalogFilter = S.total === 0 ? filter : "";
      searchLibraryOPDS();
      const changed = previousBooks.length !== S.books.length || previousBooks.some((record, index) => record.id !== S.books[index]?.id);
      render({ animateCatalog: !background && changed, keepScroll: background });
    }
    if (!androidClient) fire(loadRecommendations());
  } catch (e) {
    if (e.name === "AbortError" || !isCurrent()) return;
    S.loading = false;
    const folderUnavailable = S.filter.folder_id && e.status === 404;
    if (folderUnavailable) {
      S.books = [];
      S.total = 0;
      S.selected = null;
      S.selectedIDs.clear();
      catalogPageKey = "";
    } else if (catalogPageKey === catalogScope(filter)) {
      if (S.view === "library" && !background) render({ keepScroll: true });
      if (S.view === "library" && interactive)
        toast(tr("Каталог не обновился. Показан последний загруженный список.", "Could not refresh the catalog. Showing the last loaded page.", "Каталог жаңартылмады. Соңғы жүктелген тізім көрсетілуде."), "error");
      return;
    }
    catalogDirty = true;
    S.error = folderUnavailable
      ? tr("Папка больше недоступна. Снимите фильтр или выберите другую папку.", "This folder is no longer available. Clear the filter or choose another folder.", "Қалта енді қолжетімсіз. Сүзгіні алып тастаңыз немесе басқа қалтаны таңдаңыз.")
      : e.message;
    emptyCatalogFilter = "";
    searchLibraryOPDS();
    if (S.view === "library") render({ keepScroll: background });
  } finally {
    catalogRequests--;
    if (!catalogRequests && catalogRefreshQueued) {
      catalogRefreshQueued = false;
      if (S.view === "library") fire(loadBooks({ background: true }));
      else catalogDirty = true;
    }
  }
}
const facetCache = new Map();
let facetAccount, facetOnline, facetRequest, facetFailed = false;

function selectFacetScope() {
  const account = JSON.stringify([discoveryAccount(), S.android?.connected, S.android?.auth_mode]);
  const online = serverVisible() && !(androidClient && S.filter.device);
  if (account === facetAccount && online === facetOnline) return false;
  controllers.get("overview-facets")?.abort();
  facetRequest = null;
  if (account !== facetAccount) facetCache.clear();
  facetAccount = account;
  facetOnline = online;
  S.facets = facetCache.get(online) || facetCache.get(false) || emptyFacets();
  facetFailed = false;
  return true;
}

function refreshFacets() {
  selectFacetScope();
  if (facetRequest) return facetRequest;
  const online = facetOnline;
  const signal = abort("overview-facets");
  const fetchFacets = (server) => api(server ? "/facets" : "/facets?device=true", { signal });
  const accept = (result, server) => {
    if (signal.aborted || !Number.isInteger(result?.total) ||
      ![result.genres, result.languages, result.formats].every(Array.isArray)) return false;
    if (androidClient && (result.offline === true) === server) {
      if (server === online) fire(refreshAndroidStatus());
      return false;
    }
    facetCache.set(server, result);
    if (server === online || !facetCache.has(online)) S.facets = result;
    return true;
  };
  if (facetFailed) {
    facetFailed = false;
    updateOverviewView();
  }
  const local = androidClient && online && !facetCache.has(true)
    ? fetchFacets(false).then((result) => {
        if (accept(result, false) && S.facets === result) updateOverviewView();
      }).catch(() => {})
    : null;
  const primary = fetchFacets(online).catch((error) => {
    if (!signal.aborted && androidClient && online && [408, 504].includes(error.status)) return fetchFacets(online);
    throw error;
  }).then((result) => {
    if (!signal.aborted) facetFailed = !accept(result, online);
  }).catch(() => {
    if (!signal.aborted) facetFailed = true;
  });
  facetRequest = Promise.allSettled([primary, local]).finally(() => {
    if (signal.aborted) return;
    facetRequest = null;
    updateOverviewView();
  });
  return facetRequest;
}

function updateOverviewView() {
  if (S.sidebar || S.view === "library") {
    const panel = document.querySelector(".sidebar");
    const focused = document.activeElement;
    const scroll = panel?.querySelector(".sidebar-scroll").scrollTop ?? 0;
    const focusedInside = panel?.contains(focused);
    const filter = focused?.dataset?.filter;
    if (panel) panel.outerHTML = sidebar();
    const sidebarScroll = document.querySelector(".sidebar-scroll");
    if (sidebarScroll) sidebarScroll.scrollTop = scroll;
    if (focusedInside) {
      const target = filter
        ? [...sidebarScroll.querySelectorAll("[data-filter]")]
          .find((el) => el.dataset.filter === filter && el.value === focused.value)
        : document.getElementById(focused.id || "catalog-sidebar-close");
      target?.focus({ preventScroll: true });
    }
  }
  if (!S.sidebar && ["stats", "health"].includes(S.view))
    render();
}

let collectionsVersion = 0;
let displayedShelfRevision = 0;
const deletingCollections = new Set();
const collectionsAccount = () => androidClient ? androidSearchAccount() : discoveryAccount();
const collectionDeleteKey = (id) => JSON.stringify([collectionsAccount(), id]);
function acceptCollectionRevision(result) {
  const revision = result?.shelf_revision;
  if (!androidClient || !Number.isInteger(revision)) return true;
  if (revision < Math.max(displayedShelfRevision, S.android?.shelf_revision ?? 0)) return false;
  displayedShelfRevision = revision;
  return true;
}

async function refreshCollections() {
  const online = S.android?.online, auth = collectionsAccount(), version = collectionsVersion;
  const signal = abort("overview-collections");
  const result = await api("/collections", { signal }).catch(() => null);
  if (!result || signal.aborted || online !== S.android?.online || auth !== collectionsAccount() ||
      version !== collectionsVersion || !acceptCollectionRevision(result)) return;
  const items = result.items || [];
  if (JSON.stringify(items) === JSON.stringify(S.collections)) return;
  S.collections = items;
  updateCollectionsView();
  if (androidCatalogGrouped() && S.filter.collection_id) fire(loadBooks({ background: true }));
}

// Фасеты и сводные счётчики поступают независимо от первой страницы каталога.
async function refreshOverview() {
  const online = S.android?.online, auth = discoveryAccount();
  const stateVersion = bookStateVersion;
  await Promise.allSettled([refreshFacets(), ...(S.lanReader ? [] : [refreshCollections()]),
    ...(S.lanReader ? ["sources"] : ["stats", ...(opdsAvailable() ? ["sources"] : [])]).map(async (key) => {
      const signal = abort("overview-" + key);
      let result;
      try {
        result = await api("/" + key, { signal });
      } catch (error) {
        if (key === "sources" && !signal.aborted && online === S.android?.online && auth === discoveryAccount()) {
          discoverySourcesFailed = true;
          mountLibraryDiscovery();
        }
        throw error;
      }
      if (signal.aborted || online !== S.android?.online || auth !== discoveryAccount()) return;
      if (key === "stats") {
        if (stateVersion !== bookStateVersion) return;
        if ([...bookStateChanges.values()].some((change) => change.scope === bookStateScope() && (change.writing || online))) {
          const { reading, finished, favorites } = S.stats;
          result = { ...result, reading, finished, favorites };
        }
      }
      if (key === "sources") {
        const previous = S.sources;
        const items = result.items || [];
        discoverySourcesFailed = false;
        if (androidClient && (!online || result.offline === true)) {
          offlineDiscoverySources = items;
          S.sources = online && onlineDiscoverySources ? onlineDiscoverySources : items;
        } else {
          S.sources = onlineDiscoverySources = items;
          if (offlineDiscoverySources) offlineDiscoverySources = offlineDiscoverySources.filter((saved) =>
            S.sources.some((source) => source.enabled && source.id === saved.id && (!source.url || source.url === saved.url)));
        }
        S.sourcesReady = true;
        if (S.view === "sources" && JSON.stringify(previous) !== JSON.stringify(S.sources))
          updateSourceSection("source-cards", sourceCardsHTML());
        searchLibraryOPDS();
        mountLibraryDiscovery();
      } else S[key] = result;
      updateOverviewView();
    }),
  ]);
}
function updateInspector() {
  const inspector = document.querySelector(".inspector");
  if (inspector) inspector.outerHTML = inspectorHTML();
}
const mobileNavigation = () => androidClient || touchLayout();
function trackMobileInspector() {
  if (mobileNavigation() && S.view === "library" && !history.state?.mobileInspector)
    history.pushState({ ...history.state, view: "library", mobileInspector: true }, "");
}
function closeInspector(fromHistory = false) {
  S.inspector = false;
  updateInspector();
  if (!fromHistory && history.state?.mobileInspector) history.back();
}
async function refreshRetainedInspectorNotes(device = false) {
  const inspection = androidInspection;
  const previous = S.selectedAnnotations;
  const current = () => S.view === "library" && S.inspector && androidInspection === inspection &&
    inspectorDeviceBook() && serverVisible() !== device && S.selectedAnnotations === previous;
  if (!current()) return;
  const signal = abort("inspect-notes");
  const path = device ? "/annotations?" + new URLSearchParams({ notes_scope: "device", book_id: inspection.id })
    : "/books/" + encodeURIComponent(inspection.id) + "/annotations";
  try {
    const notes = await api(path, { signal, reauthenticate: false, trackConnection: false });
    if (notes && !signal.aborted && current()) {
      S.selectedAnnotations = notes.items || [];
      updateInspector();
    }
  } catch (error) {
    if (error.name !== "AbortError") console.warn("Annotations unavailable", error.message);
  }
}

async function resetAndroidInspector(keepDevice = false) {
  controllers.get("inspect-notes")?.abort();
  controllers.get("cover-inspector")?.abort();
  S.selectedAnnotations = [];
  const inspection = androidInspection;
  if (keepDevice && S.inspector && inspection && inspection.id === S.selected?.id) {
    if (inspection.pending) await inspection.pending;
    if (androidInspection !== inspection || !S.inspector || serverVisible()) return;
    const local = inspectorDeviceBook();
    if (local) {
      S.selected = local;
      updateInspector();
      await refreshRetainedInspectorNotes(true);
      return;
    }
  }
  controllers.get("select")?.abort();
  androidInspection = null;
  S.selected = null;
  S.inspector = false;
  updateInspector();
}

async function selectBook(id, drawer = true, deviceBook = null) {
  const signal = abort("select"), notesSignal = abort("inspect-notes");
  const account = androidClient ? androidSearchAccount() : null;
  const current = () => !signal.aborted && (!androidClient || account === androidSearchAccount());
  const path = "/books/" + encodeURIComponent(id);
  const b = deviceBook || S.books.find((x) => x.id === id) || await api(path, { signal });
  if (!current()) return;
  androidInspection = androidClient && drawer ? { id, account, book: deviceBook } : null;
  const inspection = androidInspection;
  if (inspection && !deviceBook) {
    inspection.pending = api(path + "?device=true", { signal, reauthenticate: false, trackConnection: false })
      .then((local) => { if (local?.id === id) inspection.book = local; }, () => {})
      .finally(() => { inspection.pending = null; });
  }
  S.selected = b;
  S.selectedAnnotations = [];
  S.inspector = drawer;
  if (drawer) trackMobileInspector();
  if (S.view === "library") {
    for (const card of document.querySelectorAll(".catalog-main [data-book]")) {
      const current = card.dataset.book === id;
      card.classList.toggle("selected", current || S.selectedIDs.has(card.dataset.book));
      card.setAttribute("aria-current", String(current));
    }
    updateInspector();
  }
  if (inspection?.pending) await inspection.pending;
  if (!current() || S.lanReader || notesSignal.aborted) return;
  try {
    const notes = await api(path + "/annotations", { signal: notesSignal });
    if (current() && !notesSignal.aborted && S.selected?.id === id) {
      S.selectedAnnotations = notes.items || [];
      if (S.view === "library") updateInspector();
    }
  } catch (e) {
    if (e.name !== "AbortError")
      console.warn("Annotations unavailable", e.message);
  }
}
function replaceBook(b) {
  if (!b?.id) return;
  const before = S.reader?.book.id === b.id ? S.reader.book : S.books.find((item) => item.id === b.id) || (S.selected?.id === b.id && S.selected);
  if (before && (before.state?.status !== b.state?.status || before.state?.position?.content_id !== b.state?.position?.content_id))
    discoveryRevision++;
  S.books = S.books.map((x) => (x.id === b.id ? b : x));
  for (const group of androidLibrarySearch?.groups || [])
    group.items = group.items.map((item) => item.id === b.id ? { ...b, search_remote_id: item.search_remote_id } : item);
  if (S.selected?.id === b.id) S.selected = b;
  if (S.reader?.book.id === b.id) S.reader.book = b;
}
const bookStateChanges = new Map();
const bookStateDefaults = { status: "unread", favorite: false, rating: 0 };
// Время запуска запроса каталога определяет, допустим ли его снимок после записи.
let bookStateVersion = 0;
const bookStateScope = () => JSON.stringify([discoveryAccount(), S.android?.connected, S.android?.auth_mode]);

function bookStateChange(id) {
  const change = bookStateChanges.get(id);
  return change && change.scope === bookStateScope() ? change : undefined;
}

function visibleBookState(book) {
  if (book && S.lanReader) {
    const position = readLocalJSON(lanPositionKey(book.id));
    return position ? { ...book, state: { ...book.state, status: "reading", position } } : book;
  }
  const change = book && bookStateChange(book.id);
  return change ? { ...book, state: { ...book.state, ...change.values } } : book;
}

function stateMatchesCatalog(state) {
  return (!S.filter.status || (state?.status || "unread") === S.filter.status) &&
    (!S.filter.favorite || !!state?.favorite);
}

function visibleCatalogPage() {
  if (!bookStateChanges.size) return { books: S.books, total: S.total };
  const books = S.books.flatMap((book) => {
    const visible = visibleBookState(book);
    return visible === book || stateMatchesCatalog(visible.state) ? [visible] : [];
  });
  return { books, total: Math.max(0, S.total - (S.books.length - books.length)) };
}

function adjustBookCounters(before, after) {
  for (const [key, test] of [["reading", (state) => state.status === "reading"],
    ["finished", (state) => state.status === "finished"], ["favorites", (state) => !!state.favorite]]) {
    if (Number.isInteger(S.stats[key])) S.stats[key] += Number(test(after)) - Number(test(before));
  }
}

function renderBookState() {
  if (S.view === "library") render({ keepScroll: true });
  else updateOverviewView();
}

function commitBookState(updated) {
  replaceBook(updated);
  if (catalogPageKey !== catalogScope(queryString(S.filter)) || stateMatchesCatalog(updated.state)) return;
  const rows = S.books.filter((book) => book.id !== updated.id);
  S.total = Math.max(0, S.total - (S.books.length - rows.length));
  S.books = rows;
}

async function writeBookState(id, patch, reauthenticate = true) {
  const oldChange = bookStateChange(id);
  if (oldChange?.writing) return;
  const current = visibleBookState(S.books.find((book) => book.id === id) ||
    (S.selected?.id === id && S.selected) || (S.reader?.book.id === id && S.reader.book));
  const before = { ...bookStateDefaults, ...current?.state };
  const fieldNames = Object.keys(bookStateDefaults).filter((key) => key in patch);
  const values = Object.fromEntries(fieldNames.map((key) => [key, patch[key]]));
  const after = { ...before, ...values };
  const change = { scope: bookStateScope(), writing: true, values: { ...oldChange?.values, ...values } };
  bookStateChanges.set(id, change);
  if (current) {
    adjustBookCounters(before, after);
    renderBookState();
  }
  try {
    const updated = await api(`/books/${encodeURIComponent(id)}/state`, { method: "PATCH", body: patch, reauthenticate });
    if (change.scope !== bookStateScope()) return;
    if (current) adjustBookCounters(after, updated.state);
    if (androidClient && S.android?.connected && updated.state_pending) {
      // Снимки сервера могут содержать старый статус до синхронизации локальной правки.
      change.writing = false;
      change.checkFrom = androidStatusRequest + 1;
      for (const key of Object.keys(change.values)) change.values[key] = updated.state[key];
      replaceBook(updated);
    } else {
      bookStateChanges.delete(id);
      commitBookState(updated);
    }
    return { updated, previous: Object.fromEntries(fieldNames.map((key) => [key, before[key]])) };
  } catch (error) {
    if (change.scope === bookStateScope()) {
      if (current) adjustBookCounters(after, before);
      if (oldChange) bookStateChanges.set(id, oldChange);
      else bookStateChanges.delete(id);
    }
    throw error;
  } finally {
    if (change.scope === bookStateScope()) {
      bookStateVersion++;
      renderBookState();
    } else if (bookStateChanges.get(id) === change) bookStateChanges.delete(id);
  }
}

function refreshBookState() {
  if (S.view === "library") fire(loadBooks({ background: true }));
  else catalogDirty = true;
  fire(refreshOverview());
}

async function changeBookState(id, patch, undoable = true) {
  try {
    const saved = await writeBookState(id, patch);
    if (saved && patch.status && saved.updated.state.status !== "reading") closeReadingInspector([id]);
    if (saved && undoable) toast(tr("Сохранено", "Saved", "Сақталды"), "success", () => changeBookState(id, saved.previous, false));
    return saved?.updated;
  } finally {
    refreshBookState();
  }
}

let readingListBusy = false;
const readingListChunk = 200;
const onReadingList = () => S.view === "library" && S.librarySection === "reading";

function closeReadingInspector(removed) {
  if (onReadingList() && removed.includes(S.selected?.id)) {
    closeInspector();
    S.selected = null;
    S.selectedAnnotations = [];
  }
}

async function readingListIDs(path, query, ids) {
  let total, offset = 0;
  do {
    const page = await api(`${path}?${queryString({ ...query, include_deleted: true, limit: readingListChunk, offset })}`,
      { reauthenticate: false });
    if (!page.items?.length) return;
    total ??= page.total;
    for (const book of page.items) ids.add(book.id);
    offset += page.items.length;
  } while (offset < total);
}

async function changeReadingList(ids, status) {
  const updated = [], failures = [];
  const base = status === "unread" ? "reading" : "unread";
  for (let offset = 0; offset < ids.length; offset += 6) {
    const results = await Promise.allSettled(ids.slice(offset, offset + 6).map((id) =>
      writeBookState(id, { status, status_base: base }, false)));
    for (const result of results) {
      if (result.status === "rejected") failures.push(result.reason);
      else if (result.value) updated.push(result.value.updated.id);
    }
    if (failures.some((error) => !error.status || error.status === 401 || error.status === 403 || error.status >= 500)) break;
  }
  if (onReadingList() && updated.length) {
    if (status === "unread") closeReadingInspector(updated);
    if (S.filter.offset && !visibleCatalogPage().books.length) S.filter.offset = 0;
  }
  refreshBookState();
  if (ids.length === 1 && failures.length) throw failures[0];
  const count = n(updated.length);
  const message = failures.length
    ? `${tr("Обновлено книг", "Books updated", "Жаңартылған кітаптар")}: ${count}. ${tr("Часть изменений не применена.", "Some changes could not be applied.", "Кейбір өзгерістер қолданылмады.")}`
    : status === "unread"
      ? `${tr("Убрано из «Читаю»", "Removed from Reading", "«Оқып жүрмін» тізімінен алынды")}: ${count}`
      : `${tr("Возвращено в «Читаю»", "Restored to Reading", "«Оқып жүрмін» тізіміне қайтарылды")}: ${count}`;
  const undo = status === "unread" && updated.length ? () => changeReadingList(updated, "reading") : undefined;
  toast(message, failures.length ? "error" : "success", undo);
}

function clearReadingList() {
  if (!onReadingList() || readingListBusy) return;
  const local = androidClient && !S.android?.online;
  const detail = local
    ? tr("Книги на этом устройстве получат статус «Не начато». Продолжить с сохранённого места можно из библиотеки.",
      "Books on this device will be marked as unread. You can resume from the saved position in your library.", "Осы құрылғыдағы кітаптарға «Басталмаған» күйі беріледі. Кітапханадағы сақталған жерден оқуды жалғастыруға болады.")
    : tr("Книги из раздела получат статус «Не начато». Продолжить с сохранённого места можно из библиотеки.",
      "Books in Reading will be marked as unread. You can resume from the saved position in your library.", "Бөлімдегі кітаптарға «Басталмаған» күйі беріледі. Кітапханадағы сақталған жерден оқуды жалғастыруға болады.");
  showModal(tr("Очистить список «Читаю»?", "Clear the reading list?", "«Оқып жүрмін» тізімі тазартылсын ба?"), detail, "", async () => {
    if (readingListBusy) return;
    readingListBusy = true;
    try {
      const ids = new Set();
      if (!local) await readingListIDs("/reading/continue", {}, ids);
      if (androidClient) await readingListIDs("/books", { device: true, status: "reading" }, ids);
      await changeReadingList([...ids], "unread");
    } finally {
      readingListBusy = false;
    }
  }, tr("Очистить список", "Clear list", "Тізімді тазарту"));
}
function rememberLibrary(bookID) {
  if (S.view !== "library") return;
  libraryScroll = document.getElementById("catalog-scroll")?.scrollTop || 0;
  libraryFocus = bookID ? "book-" + bookID : document.activeElement?.id || "";
}
function recordView(view, bookID) {
  const next = view === "series-order" && S.seriesOrder ? seriesOrderHash(S.seriesOrder.scope) : "#" + view;
  lastLocation = next;
  const state = { view, bookID };
  if (mobileNavigation()) {
    state.mobileSection = view !== "library" || history.state?.mobileSection === true;
    if (history.state?.mobileSection || history.state?.mobileInspector) {
      history.replaceState(state, "", next);
      return;
    }
  }
  if (location.hash !== next || history.state?.bookID !== bookID)
    history.pushState(state, "", next);
}
async function navigate(view, record = true) {
  if (!viewAvailable(view)) view = "library";
  if (onLANSettings() && view !== "settings") resetLANSettings();
  if (S.sidebar) setSidebar(false);
  if (view !== "reader" || !S.reader?.opening) cancelReaderOpening();
  if (view === "reader" && !S.reader) {
    const id = S.selected?.id || localStorage.getItem("libreshelf.lastBook");
    if (id) return openBook(id, undefined, record);
    S.view = "reader";
    if (record) recordView(view);
    render();
    return;
  }
  if (view !== "library") rememberLibrary();
  if (S.view === "reader" && view !== "reader") {
    const generation = readerGeneration;
    S.reader?.audioPlayer?.pause();
    await stopNarration(S.reader);
    await saveReaderPosition();
    if (generation !== readerGeneration) return;
  }
  if (S.view === "settings" && S.settingsDirty && view !== "settings") {
    showModal(
      tr("Есть несохранённые изменения", "Unsaved changes", "Сақталмаған өзгерістер бар"),
      tr(
        "Сохранить настройки перед переходом?",
        "Save settings before leaving?", "Басқа бөлімге өтпес бұрын баптаулар сақталсын ба?",
      ),
      `<p class="muted">${esc(tr("Можно сохранить изменения или остаться в настройках.", "Save your changes or stay in settings.", "Өзгерістерді сақтауға немесе баптауларда қалуға болады."))}</p>`,
      async () => {
        await saveSettings();
        S.view = view;
        if (record) recordView(view, view === "reader" ? S.reader?.book.id : undefined);
        S.settingsDirty = false;
        render();
        fire(enterView(view));
      },
      tr("Сохранить и перейти", "Save and continue", "Сақтау және өту"),
    );
    return;
  }
  S.view = view;
  closeMenu();
  if (record) recordView(view, view === "reader" ? S.reader?.book.id : undefined);
  if (view === "settings" && !S.settingsDraft)
    S.settingsDraft = structuredClone(S.config);
  render();
  await enterView(view);
  if (view === "library" && S.view === "library")
    document.getElementById(libraryFocus)?.focus({ preventScroll: true });
}
async function enterView(view) {
  switch (view) {
    case "library":
      if (catalogDirty || S.facets.total == null) fire(refreshOverview());
      if ((catalogDirty || !S.books.length) && !S.loading) await loadBooks();
      break;
    case "reader":
      if (hasReaderFocus()) fire(loadJobs());
      break;
    case "home":
      await loadHome();
      break;
    case "notes":
      await loadAnnotations();
      break;
    case "text-search":
      await Promise.all([refreshOverview(), loadTextSearch()]);
      if (S.view === "text-search") render();
      break;
    case "authors":
    case "series":
      await loadDirectory(view);
      break;
    case "series-order":
      await loadSeriesOrder();
      break;
    case "sources":
    case "collections":
    case "stats":
    case "health":
      await refreshOverview();
      break;
    case "jobs":
      await loadJobs();
      break;
    case "settings":
      if (onLANSettings()) return updateLANSession();
      if (!S.schema.groups?.length) {
        await loadSettingsSchema();
        render();
      }
      if (S.settingsGroup === "server") await mobileServerCall("Status");
      break;
    case "metadata":
      await loadMetadataBooks();
      break;
  }
}

let androidHome;
const homeFilters = () => queryString({ ...libraryPreferences(S.config.library), limit: 6 });
const androidHomeKey = () => JSON.stringify([androidSearchAccount(), homeFilters()]);
const homeBookPath = (key, filters) => key === "reading" ? `/reading/continue?${filters}` : `/books?count=false&${filters}`;

function androidHomeBooksHTML(key) {
  const state = androidHome?.key === androidHomeKey() ? androidHome[key] : null;
  const device = state?.device;
  const localIDs = new Set((device?.items || []).flatMap((book) => [book.id, book.search_remote_id]));
  const group = (scope) => {
    const local = scope === "device";
    const lane = state?.[scope];
    const available = local || serverVisible();
    const loading = available && (!lane || lane.loading || !local && !device?.items && !device?.error);
    const error = available && lane?.error;
    const books = local ? device?.items : available && !loading ? lane?.items?.filter((book) => !localIDs.has(book.id)) : null;
    const actions = books?.map((book) => btn("open-book", bookTitle(book), "book", "outline",
      `data-id="${esc(book.id)}" ${local ? 'data-device-copy="true"' : ""}`)).join("");
    const status = !available ? tr("Сервер недоступен", "Server unavailable", "Сервер қолжетімсіз")
      : loading ? tr("Загрузка…", "Loading…", "Жүктелуде…")
      : error ? "" : actions ? "" : tr("Пока нет книг.", "No books yet.", "Әзірге кітаптар жоқ.");
    return `<section aria-busy="${loading}"><h3>${esc(local ? tr("На устройстве", "On this device", "Осы құрылғыда") : tr("На сервере", "On the server", "Серверде"))}</h3>
      ${actions ? `<div class="home-books row wrap">${actions}</div>` : ""}
      ${status ? `<p role="status" class="muted">${esc(status)}</p>` : ""}
      ${error ? `<p role="alert" class="error-box">${esc(error)} ${btn("refresh-home", tr("Повторить", "Retry", "Қайталау"), "", "",
        `data-section="${key}" data-scope="${scope}"`)}</p>` : ""}</section>`;
  };
  return `<div class="stack">${group("device")}${S.android?.connected || serverVisible() ? group("server") : ""}</div>`;
}

const homeWidgetLabels = () => ({
  reading: tr("Продолжить чтение", "Continue reading", "Оқуды жалғастыру"),
  recent: tr("Последние поступления", "Recent arrivals", "Соңғы түскен кітаптар"),
  collections: tr("Закреплённые коллекции", "Pinned shelves", "Бекітілген сөрелер"),
});
const widgetsLabel = () => tr("Настроить виджеты", "Customize widgets", "Виджеттерді баптау");
function widgetsForm() {
  const library = S.config.library;
  const checks = (name, labels, selected) => Object.entries(labels).map(([key, label]) =>
    `<label class="check"><input type="checkbox" name="${name}" value="${key}" ${selected(key) ? "checked" : ""}><span>${esc(label)}</span></label>`).join("");
  const home = homeWidgetLabels();
  const discovery = Object.fromEntries(Object.entries(discoveryLabels).map(([key, label]) => [key, tr(...label)]));
  showModal(widgetsLabel(), "", `<div class="stack"><h3>${esc(viewLabel("home"))}</h3>${checks("home", home, (key) => library.home_sections?.includes(key))}<h3>${esc(viewLabel("library"))}</h3>${checks("discovery", discovery, (key) => !library.hidden_discovery?.includes(key))}</div>`, async (data) => {
    const fresh = await api("/settings");
    const selected = data.getAll("home");
    fresh.library.home_sections = [...new Set([...(fresh.library.home_sections || []).filter((key) => selected.includes(key)), ...selected])];
    fresh.library.hidden_discovery = Object.keys(discovery).filter((key) => !data.getAll("discovery").includes(key));
    const saved = await api("/settings", { method: "PUT", body: fresh });
    Object.assign(S.config.library, { home_sections: saved.library.home_sections, hidden_discovery: saved.library.hidden_discovery });
    S.settingsDraft = null;
    if (S.view === "home") fire(loadHome());
    else render();
  }, tr("Сохранить", "Save", "Сақтау"));
}
function homeSectionHTML(key) {
  const labels = homeWidgetLabels();
  if (androidClient && key !== "collections")
    return `<section class="panel" id="home-${esc(key)}"><h2>${esc(labels[key])}</h2>${androidHomeBooksHTML(key)}</section>`;
  const items = S.home[key];
  const actions = items?.map((item) => key === "collections"
    ? btn("open-collection", item.name, "collections", "outline", `data-id="${esc(item.id)}"`)
    : btn("open-book", bookTitle(item), "book", "outline", `data-id="${esc(item.id)}"`)).join("");
  const error = S.home.errors?.[key];
  const status = error ? `<p role="alert" class="error-box">${esc(error)} ${btn("refresh-home", tr("Повторить", "Retry", "Қайталау"))}</p>` : "";
  const content = actions ? `<div class="home-books row wrap">${actions}</div>` : items
    ? `<p class="muted">${esc(key === "collections" ? tr("Закрепите полку в разделе коллекций.", "Pin a shelf from Collections.", "Сөрені жинақтар бөлімінде бекітіңіз.") : tr("Пока нет книг.", "No books yet.", "Әзірге кітаптар жоқ."))}</p>`
    : error ? "" : `<p role="status" class="muted">${esc(tr("Загрузка…", "Loading…", "Жүктеліп жатыр…"))}</p>`;
  return `<section class="panel" id="home-${esc(key)}"><h2>${esc(labels[key])}</h2>${content}${status}</section>`;
}

function homeHTML() {
  const sections = (S.config.library.home_sections || []).map(homeSectionHTML).join("");
  return `<section class="page"><div class="page-inner">${sectionTitle(viewLabel("home"), "", (!S.lanReader ? btn("widgets", widgetsLabel(), "settings", "outline") : "") + btn("navigate", tr("Открыть библиотеку", "Open library", "Кітапхананы ашу"), "book", "primary", 'data-view="library"'))}<div class="stack">${sections}</div></div></section>`;
}

function paintHomeSection(key) {
  const panel = S.view === "home" && document.getElementById(`home-${key}`);
  if (panel) panel.outerHTML = homeSectionHTML(key);
}

async function loadAndroidHomeBooks(key, filters, onlyScope) {
  const account = androidHomeKey();
  if (androidHome?.key !== account) androidHome = { key: account };
  const state = (androidHome[key] ||= {});
  const scopes = onlyScope ? [onlyScope] : ["device", "server"];
  await Promise.all(scopes.map(async (scope) => {
    const signal = abort(`home-${key}-${scope}`);
    const local = scope === "device";
    const loading = local || serverVisible();
    const lane = { items: local ? state[scope]?.items : undefined, loading, error: "" };
    state[scope] = lane;
    paintHomeSection(key);
    if (!loading) return;
    const current = () => !signal.aborted && androidHome[key] === state && androidHomeKey() === account;
    const path = homeBookPath(key, filters) + `&search_scope=${scope}` + (local ? "&device=true" : "");
    try {
      const result = await api(path, { signal, reauthenticate: false });
      if (current()) lane.items = result.items || [];
    } catch (error) {
      if (current()) lane.error = error.message;
    }
    if (!current()) return;
    lane.loading = false;
    paintHomeSection(key);
  }));
}

async function loadHome(section, scope) {
  const filters = homeFilters();
  if (section && scope) return loadAndroidHomeBooks(section, filters, scope);
  const home = S.home;
  home.errors = {};
  if (S.view === "home") render();
  const pins = S.config.library.pinned_shelves || [];
  const sections = S.config.library.home_sections || [];
  const version = collectionsVersion, auth = collectionsAccount();
  await Promise.all(sections.map(async (key) => {
    if (androidClient && key !== "collections") return loadAndroidHomeBooks(key, filters);
    const signal = abort(`home-${key}`);
    const current = () => !signal.aborted && (key !== "collections" || version === collectionsVersion && auth === collectionsAccount());
    try {
      let items = [];
      if (key === "collections") {
        if (pins.length) {
          const result = await api("/collections", { signal });
          if (!current() || !acceptCollectionRevision(result)) return;
          S.collections = result.items;
          items = S.collections.filter((collection) => pins.includes(collection.id));
        }
      } else {
        items = (await api(homeBookPath(key, filters), { signal })).items || [];
      }
      if (current()) home[key] = items;
    } catch (error) {
      if (current()) home.errors[key] = error.message;
    }
    if (current()) paintHomeSection(key);
  }));
}

// Формы настроек строятся по серверной схеме; расширенные значения сохраняют JSON-структуру.
const groupIcons = {
  appearance: "palette",
  library: "library",
  reader: "read",
  indexing: "refresh",
  storage: "database",
  pdf: "file",
  network: "globe",
  server: "code",
  sources: "folder",
  languages: "globe",
  genres: "tag",
  advanced: "code",
};
const groupLabels = {
  appearance: ["Внешний вид", "Appearance", "Сыртқы көрініс"],
  library: ["Библиотека", "Library", "Кітапхана"],
  reader: ["Чтение", "Reading", "Оқу"],
  indexing: ["Индексация", "Indexing", "Индекстеу"],
  storage: ["Данные и кеш", "Storage & cache", "Деректер мен кэш"],
  pdf: ["Обработка PDF", "PDF tools", "PDF құралдары"],
  network: ["Сеть и метаданные", "Network & metadata", "Желі және метадеректер"],
  server: ["Сервер", "Server", "Сервер"],
  sources: ["Источники", "Sources", "Дереккөздер"],
  languages: ["Языки книг", "Book languages", "Кітап тілдері"],
  genres: ["Жанры", "Genres", "Жанрлар"],
  advanced: ["Редактор JSON", "JSON editor", "JSON өңдегіші"],
};
const appearanceThemes = {
  graphite: ["Графит", "Graphite", "Графит"],
  light: ["Светлая", "Light", "Ашық"],
  sepia: ["Сепия", "Sepia", "Сепия"],
  gruvbox: ["Gruvbox", "Gruvbox", "Gruvbox"],
  monochrome: ["Монохромная", "Monochrome", "Монохромды"],
  eink: ["Электронные чернила (E‑Ink)", "E‑Ink", "Электрондық сия (E‑Ink)"],
};
const appearanceFields = {
  "library.home_sections": {
    label: ["Разделы главной", "Home widgets", "Басты бет виджеттері"],
    description: ["Доступны reading, recent и collections", "Available: reading, recent and collections", "Қолжетімді: reading, recent және collections"],
  },
  "library.hidden_discovery": {
    label: ["Скрытые подборки", "Hidden selections", "Жасырылған топтамалар"],
    description: ["Настраиваются через виджеты главной", "Customize through the widgets dialog", "Виджеттерді баптау арқылы өзгертіледі"],
  },
  "appearance.theme": {
    label: ["Тема", "Theme", "Тақырып"],
    choices: appearanceThemes,
  },
  "appearance.accent": {
    label: ["Акцент", "Accent", "Екпін түсі"],
    choices: { blue: ["Синий", "Blue", "Көк"], amber: ["Янтарный", "Amber", "Сары"], green: ["Зелёный", "Green", "Жасыл"] },
  },
  "appearance.density": {
    label: ["Плотность", "Density", "Тығыздық"],
    choices: { comfortable: ["Обычная", "Comfortable", "Қалыпты"], compact: ["Компактная", "Compact", "Ықшам"] },
  },
  "appearance.ui_scale": { label: ["Масштаб", "Interface scale", "Интерфейс масштабы"] },
  "appearance.language": {
    label: ["Язык интерфейса", "Interface language", "Интерфейс тілі"],
    choices: {
      system: ["Как в системе", "System language", "Жүйе тілі"],
      en: ["English", "English", "English"],
      ru: ["Русский", "Русский", "Русский"],
      kk: ["Қазақша", "Қазақша", "Қазақша"],
    },
  },
  "appearance.reduce_motion": {
    label: ["Уменьшить движение", "Reduce motion", "Қозғалысты азайту"],
    description: ["Отключает декоративную анимацию", "Turns off decorative animations", "Сәндік анимацияны өшіреді"],
  },
};
const schemaTranslations = {
  "library.languages": { label: ["Preferred languages", "Таңдаулы тілдер"], description: ["An empty list shows every language", "Бос тізім барлық табылған тілді көрсетеді"] },
  "library.show_deleted": { label: ["Show books marked as deleted", "Жойылды деп белгіленген кітаптарды көрсету"], description: ["Does not determine whether a file physically exists", "Файлдың нақты бар-жоғын анықтамайды"] },
  "library.show_missing": { label: ["Show unavailable files", "Қолжетімсіз файлдарды көрсету"], description: ["The catalog remains available with storage disconnected", "Тасымалдағыш ажыратылғанда каталог қолжетімді болып қалады"] },
  "library.view": { label: ["Catalog view", "Каталог көрінісі"] },
  "library.table_columns": { label: ["Table columns", "Кесте бағандары"], description: ["Set column order and width in the library", "Бағандардың реті мен ені кітапханада бапталады"] },
  "library.views": { label: ["Saved views", "Сақталған көріністер"], description: ["Views preserve layout and sorting", "Көріністер безендіру мен сұрыптауды сақтайды"] },
  "library.start_screen": { label: ["Start screen", "Бастапқы экран"] },
  "library.pinned_shelves": { label: ["Pinned shelves", "Бекітілген сөрелер"], description: ["Shelves can also be pinned in Collections", "Сөрелерді топтамалар бөлімінде де бекітуге болады"] },
  "library.hide_stats": { label: ["Hide statistics", "Статистиканы жасыру"] },
  "library.page_size": { label: ["Books per page", "Бір беттегі кітап саны"] },
  "library.genre_mapping": { label: ["Genre names", "Жанр атаулары"], description: ["Original codes are preserved; only display labels change", "Бастапқы кодтар сақталады, тек көрсетілетін атаулар өзгереді"] },
  "reader.font_family": { label: ["Font family", "Қаріп гарнитурасы"], description: ["Font name for book text. Roboto Flex is built into the app.", "Кітап мәтінінің қаріп атауы. Roboto Flex қолданбаға кірістірілген."] },
  "reader.font_size": { label: ["Font size", "Қаріп өлшемі"] },
  "reader.line_height": { label: ["Line spacing", "Жоларалық интервал"] },
  "reader.word_spacing": { label: ["Word spacing, % of font size", "Сөзаралық интервал, қаріп өлшемінің %-ы"] },
  "reader.word_stretch": { label: ["Word stretch, %", "Сөздерді созу, %"] },
  "reader.font_weight": { label: ["Font weight", "Қаріп қалыңдығы"], description: ["Available steps: −1, −½, 0, +½, +1, +1½ and +3.", "Қолжетімді қадамдар: −1, −½, 0, +½, +1, +1½ және +3."] },
  "reader.font_rendering": { label: ["Font rendering", "Қаріпті көрсету"] },
  "reader.kerning": { label: ["Kerning", "Кернинг"] },
  "reader.high_contrast": { label: ["High text contrast", "Мәтіннің жоғары контрасты"], description: ["Increases the contrast of text, links and quotes on the book page.", "Кітап бетіндегі мәтіннің, сілтемелердің және дәйексөздердің контрастын күшейтеді."] },
  "reader.alignment": { label: ["Text alignment", "Мәтінді туралау"] },
  "reader.width": { label: ["Text width", "Мәтін ені"] },
  "reader.full_width": { label: ["Use full available width", "Бүкіл қолжетімді енді пайдалану"], description: ["Uses all available width in the graphical reader", "Графикалық оқу режиміндегі бүкіл қолжетімді енді пайдаланады"] },
  "reader.theme": { label: ["Page theme", "Бет тақырыбы"] },
  "reader.flow": { label: ["Reading mode", "Оқу режимі"] },
  "reader.pdf_dpi": { label: ["PDF resolution", "PDF ажыратымдылығы"] },
  "reader.text_encoding": { label: ["TXT encoding", "TXT кодтауы"] },
  "reader.remember_position": { label: ["Remember reading position", "Оқу орнын сақтау"], description: ["Automatically saves a stable reading position", "Оқу орнын автоматты түрде сақтайды"] },
  "indexing.workers": { label: ["Parallel tasks", "Параллель тапсырмалар"] },
  "indexing.batch_size": { label: ["Records per transaction", "Транзакциядағы жазбалар саны"] },
  "indexing.extract_visible_covers": { label: ["Extract visible covers", "Көрінетін мұқабаларды шығару"], description: ["Local books are processed in the background while browsing a shelf", "Сөрені қарау кезінде жергілікті кітаптар фондық режимде өңделеді"] },
  "indexing.enrich_on_import": { label: ["Extract metadata after import", "Импорттан кейін метадеректерді шығару"], description: ["Opens files in the background after the catalog is available", "Каталог қолжетімді болғаннан кейін файлдар фондық режимде ашылады"] },
  "indexing.watch_interval_seconds": { label: ["Scan interval, seconds", "Тексеру аралығы, секунд"] },
  "storage.cache_mb": { label: ["Document cache, MB", "Құжаттар кэші, МБ"] },
  "storage.cover_cache_mb": { label: ["Cover cache, MB", "Мұқабалар кэші, МБ"] },
  "storage.max_book_mb": { label: ["Maximum file size, MB", "Файлдың ең үлкен өлшемі, МБ"] },
  "storage.max_resource_mb": { label: ["Single resource limit, MB", "Бір ресурс шегі, МБ"] },
  "storage.max_open_documents": { label: ["Documents in memory", "Жадтағы құжаттар саны"] },
  "storage.max_total_resource_mb": { label: ["Resources per book, MB", "Бір кітаптың ресурстары, МБ"] },
  "storage.max_archive_entries": { label: ["ZIP entries", "ZIP жазбаларының саны"] },
  "storage.max_chapters": { label: ["Chapters per book", "Бір кітаптағы тараулар саны"] },
  "storage.max_pdf_pages": { label: ["PDF pages", "PDF беттерінің саны"] },
  "storage.max_open_archives": { label: ["Open ZIP archives", "Ашық ZIP мұрағаттары"] },
  "pdf.text_command": { label: ["pdftotext", "pdftotext"], description: ["Path to the text extraction program", "Мәтінді шығару бағдарламасының жолы"] },
  "pdf.info_command": { label: ["pdfinfo", "pdfinfo"], description: ["Path to the PDF information program", "PDF мәліметтерін алу бағдарламасының жолы"] },
  "pdf.render_command": { label: ["pdftoppm", "pdftoppm"], description: ["Path to the page rendering program", "Беттерді көрсету бағдарламасының жолы"] },
  "pdf.timeout_seconds": { label: ["Timeout, seconds", "Күту шегі, секунд"] },
  "network.timeout_seconds": { label: ["Timeout, seconds", "Күту шегі, секунд"] },
  "network.max_download_mb": { label: ["Maximum download, MB", "Жүктеудің ең үлкен өлшемі, МБ"] },
  "network.metadata_endpoint": { label: ["Metadata server", "Метадеректер сервері"], description: ["Open Library API or compatible server", "Open Library API немесе үйлесімді сервер"] },
  "network.cover_endpoint": { label: ["Cover server", "Мұқабалар сервері"], description: ["Open Library Covers API", "Open Library Covers API"] },
  "network.metadata_interval_ms": { label: ["Metadata request interval, ms", "Метадеректер сұрауының аралығы, мс"] },
  "network.allow_remote_metadata": { label: ["Allow external metadata", "Сыртқы метадеректерге рұқсат беру"], description: ["Additional providers use this permission", "Қосымша провайдерлер осы рұқсатты пайдаланады"] },
  "server.address": { label: ["Address", "Мекенжай"], description: ["Accessible only from this computer by default", "Әдепкіде тек осы компьютерден қолжетімді"] },
  "server.allow_remote": { label: ["Remote access", "Қашықтан қол жеткізу"], description: ["Requires an access token; TLS is provided by an external reverse proxy", "Қол жеткізу токені қажет; TLS-ті сыртқы кері прокси қамтамасыз етеді"] },
  "server.token": { label: ["Access token", "Қол жеткізу токені"], description: ["At least 24 characters for remote access", "Қашықтан қол жеткізу үшін кемінде 24 таңба"] },
  "sources": { label: ["Source definitions", "Дереккөз анықтамалары"], description: ["Can also be edited in the dedicated source forms", "Бөлек дереккөз нысандарында да өзгертуге болады"] },
};
const groupDescriptions = {
  appearance: ["Appearance and accessibility", "Сыртқы көрініс және қолжетімділік"],
  library: ["Languages, genres and initial filters", "Тілдер, жанрлар және бастапқы сүзгілер"],
  reader: ["Typography and navigation", "Типографика және навигация"],
  indexing: ["Background workload", "Фондық операциялардың жүктемесі"],
  storage: ["Memory and cache limits", "Жад пен кэш шектері"],
  pdf: ["Replaceable Poppler backend", "Ауыстырылатын Poppler қозғалтқышы"],
  network: ["External catalogs and downloads", "Сыртқы каталогтар және жүктеп алулар"],
  server: ["Local and remote access", "Жергілікті және қашықтан қол жеткізу"],
  sources: ["INPX, folders, ZIP and OPDS", "INPX, бумалар, ZIP және OPDS"],
};
function localizedSetting(field) {
  const text = appearanceFields[field.path];
  const schema = schemaTranslations[field.path];
  if (!text && !schema) return field;
  return {
    ...field,
    label: text ? tr(...text.label) : tr(field.label, ...schema.label),
    description: text?.description ? tr(...text.description) : schema?.description ? tr(field.description, ...schema.description) : field.description,
    options: field.options?.map((option) => {
      const value = typeof option === "object" ? option.value : option;
      const choice = text?.choices?.[value];
      return choice ? { value, label: tr(...choice) } : option;
    }),
  };
}
const mobileServerState = { current: null, pending: false, error: "", address: "", port: 7410 };
const canManageLocalServer = () => location.protocol === "http:" &&
  ["127.0.0.1", "localhost"].includes(location.hostname) && typeof window.mygo?.call === "function";
const mobileServerError = (detail) => localizeAPIError({ code: "mobile_server", error: detail }, tr);
async function showAndroidConflicts() {
  const response = await fetch("/android/conflicts", { cache: "no-store" }).catch(() => null);
  if (!response?.ok) throw new Error(tr("Не удалось загрузить изменения", "Could not load changes", "Өзгерістерді жүктеу мүмкін болмады"));
  const { items } = await response.json();
  const caption = [tr("На устройстве", "On this device", "Осы құрылғыда"), tr("На сервере", "On the server", "Серверде")];
  const value = (item, side) => {
    if (item.kind === "collection") {
      const shelf = item[side + "_collection"];
      return shelf ? [shelf.name, shelf.description].filter(Boolean).join(" · ") : tr("Коллекция удалена", "Collection removed", "Жинақ жойылған");
    }
    if (item.kind === "annotation") {
      const note = item[side + "_note"];
      return note ? [note.title, note.text, note.position?.quote].filter(Boolean).join(" · ") || tr("Закладка", "Bookmark", "Бетбелгі") : tr("Запись удалена", "Entry removed", "Жазба жойылған");
    }
    const state = item[side + "_state"], position = state?.position || item[side];
    const paged = ["pdf", "djvu", "cbr", "cbz"].includes(item.format);
    const location = !position ? "—" : paged && position.page
      ? `${tr("Страница", "Page", "Бет")} ${n(position.page)}`
      : `${tr("Глава", "Chapter", "Тарау")} ${n((position.chapter || 0) + 1)}`;
    const progress = position ? `${n(Math.round((position.fraction || 0) * 100))}%` : "";
    return [location, progress, state?.status ? stateLabel(state.status) : "", state?.favorite ? tr("В избранном", "Favorite", "Таңдаулы") : "", state?.rating ? state.rating + "/5" : ""].filter(Boolean).join(" · ");
  };
  showModal(tr("Изменения на двух устройствах", "Changes on two devices", "Екі құрылғыдағы өзгерістер"), "", `<div class="stack">${items.map((item) => `<article class="panel stack"><strong>${esc(item.title)}</strong>${item.kind === "study_note"
    ? btn("study-note-edit", tr("Сверить конспект", "Review study note", "Конспектіні салыстыру"), "notes", "outline", `data-id="${esc(item.collection_id)}" data-note="${esc(item.id)}"`)
    : ["local", "server"].map((side, i) => `<div><small>${esc(caption[i])}</small><p>${esc(value(item, side))}</p>${btn("android-keep-change", i === 0 ? tr("Оставить вариант устройства", "Keep device version", "Құрылғыдағы нұсқаны сақтау") : tr("Оставить вариант сервера", "Keep server version", "Сервердегі нұсқаны сақтау"), "check", "small outline", `data-id="${esc(item.id)}" data-keep="${side}"`)}</div>`).join("")}</article>`).join("")}</div>`);
}
function importStage(progress) {
  return progress?.total > 0 && progress.bytes >= progress.total
    ? tr("Ждём подтверждения сервера", "Waiting for server confirmation", "Сервердің растауын күтіп тұрмыз")
    : tr("Отправляем книгу…", "Uploading a book…", "Кітап жіберіліп жатыр…");
}
function androidImportStatusLines(status) {
  const imports = status?.imports;
  if (!imports?.pending) return [];
  return [
    tr("Книг ждут отправки", "Books waiting to upload", "Жіберуді күтіп тұрған кітаптар") + ` · ${n(imports.pending)}`,
    !status.connected ? tr("Подключите домашний сервер для синхронизации оригиналов.", "Connect a home server to sync original files.", "Түпнұсқа файлдарды синхрондау үшін үй серверіне қосылыңыз.") : "",
    imports.auth ? tr("Сервер отклонил вход. Проверьте настройки подключения.", "The server denied access. Check your connection settings.", "Сервер кіруге рұқсат бермеді. Қосылым баптауларын тексеріңіз.")
      : status.connected && !status.online ? tr("Отправка продолжится после восстановления соединения.", "Uploads resume when the connection returns.", "Байланыс қалпына келгенде жіберу жалғасады.") : "",
    status.online && status.offline_writes === false ? tr("Обновите сервер, чтобы включить отправку книг.", "Update the server to enable book uploads.", "Кітаптарды жіберу үшін серверді жаңартыңыз.") : "",
    imports.active ? importStage(status.import_progress) : "",
    imports.retry ? tr("Отправка не завершилась. Повторим автоматически.", "The upload did not finish. Retrying automatically.", "Жіберу аяқталмады. Әрекет автоматты түрде қайталанады.") : "",
    imports.rejected ? tr("Сервер отклонил файлы. Проверьте его версию, поддерживаемые форматы и размер файлов.", "The server rejected files. Check its version, supported formats, and file sizes.", "Сервер файлдарды қабылдамады. Сервер нұсқасын, қолдау көрсетілетін пішімдерді және файл өлшемдерін тексеріңіз.") + ` · ${n(imports.rejected)}` : "",
    imports.access ? tr("Сервер запретил отправку. Проверьте подключение в настройках.", "The server denied uploads. Check your connection settings.", "Сервер файл жіберуге рұқсат бермеді. Қосылым баптауларын тексеріңіз.") + ` · ${n(imports.access)}` : "",
    imports.file ? tr("Не удалось прочитать оригинал на устройстве. Проверьте файл.", "Could not read the original on this device. Check the file.", "Осы құрылғыдағы түпнұсқаны оқу мүмкін болмады. Файлды тексеріңіз.") + ` · ${n(imports.file)}` : "",
  ].filter(Boolean);
}
function externalReadersHTML() {
  const language = uiLanguage();
  const folder = language === "en" ? "" : language + "/";
  const target = androidClient || canManageLocalServer() ? "" : 'target="_blank"';
  const guide = tr("Подключить Picco", "Connect Picco", "Picco құрылғысын қосу");
  const description = tr(
    "С FolioInk на BOOX Picco можно читать главы и сноски по домашней сети. Включите гостевое чтение на сервере. Для сохранения книг на карту привяжите читалку по HTTPS.",
    "Use FolioInk on BOOX Picco to read chapters and footnotes over your home network. Enable guest reading on the server. Pair over HTTPS to save books to the SD card.",
    "BOOX Picco құрылғысында FolioInk арқылы тараулар мен түсіндірмелерді үй желісінде оқыңыз. Серверде қонақ ретінде оқуды қосыңыз. Кітаптарды жад картасына сақтау үшін құрылғыны HTTPS арқылы байланыстырыңыз."
  );
  return `<section class="panel settings-section stack"><h3>${esc(tr("Внешние читалки", "External readers", "Сыртқы оқу құрылғылары"))}</h3>
    ${S.opdsPublication ? btn("opds-publication", tr("Каталог OPDS", "OPDS catalogue", "OPDS каталогы"), "book", "outline") : ""}
    <p class="muted">${esc(description)}</p>
    <div class="row wrap">
      <a class="btn outline" href="https://mak-alex.github.io/folioink/${esc(folder)}" ${target} rel="noopener noreferrer">FolioInk ${icon("external")}</a>
      <a class="btn ghost" href="https://github.com/mak-alex/folioink/wiki/${esc(language.toUpperCase())}-FolioWake" ${target} rel="noopener noreferrer">${esc(guide)} ${icon("external")}</a>
    </div></section>`;
}

function mobileServerHTML() {
  if (androidClient) {
    const status = S.android;
    const label = status?.online ? tr("Сервер подключён", "Server connected", "Сервер қосылды")
      : status?.connected ? tr("Офлайн · сервер недоступен", "Offline · server unavailable", "Офлайн · сервер қолжетімсіз")
        : status?.server_found ? tr("Найден сервер Foliowake в локальной сети", "Foliowake server found on this network", "Жергілікті желіден Foliowake сервері табылды")
          : tr("Работа на устройстве", "Reading on this device", "Осы құрылғыда оқу");
    const imports = status?.imports;
    const importStatus = androidImportStatusLines(status).map((line) => `<p class="muted">${esc(line)}</p>`).join("");
    return `<section id="android-server-settings" class="panel settings-section stack"><h3>${esc(tr("Домашний сервер", "Home server", "Үй сервері"))}</h3><p role="status">${esc(label)}</p>
      ${status?.downloaded ? `<p class="muted">${esc(tr("Книг на устройстве", "Books on this device", "Осы құрылғыдағы кітаптар"))} · ${n(status.downloaded)}</p>` : ""}
      ${importStatus}
      ${status?.pending > (imports?.pending || 0) ? `<p class="muted">${esc(tr("Изменений ждут синхронизации", "Changes pending sync", "Синхрондауды күтіп тұрған өзгерістер"))} · ${n(status.pending - (imports?.pending || 0))}</p>` : ""}
      ${status?.conflicts ? btn("android-conflicts", tr("Сравнить изменения", "Compare changes", "Өзгерістерді салыстыру") + ` · ${n(status.conflicts)}`, "refresh", "small outline") : ""}
      <a class="btn outline" href="/android/connect">${icon("globe")}${esc(status?.connected ? tr("Настроить подключение", "Manage connection", "Қосылымды басқару") : tr("Подключить сервер", "Connect a server", "Серверге қосылу"))}</a>
      ${status?.connected ? `<a class="btn outline" href="/android/migrate-server">${esc(tr("Сменить адрес сервера", "Change server address", "Сервер мекенжайын өзгерту"))}</a><a class="btn ghost" href="/android/disconnect">${esc(tr("Отключиться", "Disconnect", "Ажырату"))}</a>` : ""}${btn("android-share-app", tr("Поделиться приложением", "Share Foliowake", "Foliowake қолданбасын бөлісу"), "share", "outline")}
      ${status?.online && status.device_invites ? btn("device-invite", tr("Пригласить устройство", "Invite a device", "Құрылғыны шақыру"), "plus", "outline") : ""}
      ${status?.online && status.device_admin ? btn("device-list", tr("Подключённые устройства", "Connected devices", "Қосылған құрылғылар"), "globe", "outline") : ""}<div id="android-update-option">${androidUpdateHTML()}</div></section>`;
  }
  if (!canManageLocalServer()) return androidDownloadHTML();
  const { current, pending, error, address, port } = mobileServerState;
  const addresses = current?.addresses || [];
  const heading = `<h3>${esc(tr("Доступ с телефона", "Phone access", "Телефоннан қол жеткізу"))}</h3>`;
  const detail = error || current?.error;
  const feedback = detail && mobileServerError(detail);
  const controls = current?.running
    ? `${field(tr("Адрес для телефона", "Address for phone", "Телефонға арналған мекенжай"), input("mobile-url", current.url, "text", 'id="mobile-server-url" readonly'))}
      ${field(tr("Токен подключения", "Access token", "Кіру токені"), input("mobile-token", current.token, "text", 'id="mobile-server-token" readonly autocomplete="off" spellcheck="false"'))}
      <img src="${esc(current.qr)}" alt="${esc(tr("QR для входа с телефона", "QR to sign in from phone", "Телефоннан кіруге арналған QR"))}" width="192" height="192" style="max-width:100%;height:auto">
      ${current.secure_url ? `<details><summary>${esc(tr("Защищённый вход для семьи", "Secure family sign-in", "Отбасына арналған қорғалған кіру"))}</summary>
        ${field(tr("Адрес HTTPS", "HTTPS address", "HTTPS мекенжайы"), input("secure-url", current.secure_url, "text", 'id="mobile-secure-url" readonly'))}
        ${field(tr("Отпечаток сервера", "Server fingerprint", "Сервер таңбасы"), input("secure-pin", current.fingerprint, "text", 'id="mobile-secure-pin" readonly'))}
        <img src="${esc(current.secure_qr)}" alt="${esc(tr("QR защищённого адреса", "Secure address QR", "Қорғалған мекенжайдың QR коды"))}" width="192" height="192" style="max-width:100%;height:auto">
        ${field(tr("Ссылка для входа в APK", "Sign-in link for the app", "Қолданбаға кіру сілтемесі"), input("secure-entry", current.secure_url + "/#" + new URLSearchParams({ pin: current.fingerprint }), "text", 'id="mobile-secure-entry" readonly'))}
        <div class="row wrap">${btn("mobile-server-copy", tr("Копировать ссылку для входа", "Copy sign-in link", "Кіру сілтемесін көшіру"), "copy", "outline", 'data-target="mobile-secure-entry"')}${btn("profile-invite", tr("Пригласить читателя", "Invite a reader", "Оқырманды шақыру"), "plus", "outline")}${btn("owner-secure-qr", tr("Защищённый QR владельца", "Secure owner QR", "Иесінің қорғалған QR коды"), "key", "outline")}</div></details>
      <div class="row wrap">${btn("device-invite", tr("Пригласить устройство", "Invite a device", "Құрылғыны шақыру"), "plus", "primary")}${btn("device-list", tr("Подключённые устройства", "Connected devices", "Қосылған құрылғылар"), "globe", "outline")}</div>` : current.secure_error ? `<p class="error-box">${esc(mobileServerError(current.secure_error))}</p>` : ""}
      <div class="row wrap">${btn("mobile-server-copy", tr("Копировать адрес", "Copy address", "Мекенжайды көшіру"), "copy", "outline", 'data-target="mobile-server-url"')}${btn("mobile-server-copy", tr("Копировать токен", "Copy token", "Токенді көшіру"), "copy", "outline", 'data-target="mobile-server-token"')}${btn("mobile-server-stop", tr("Остановить сервер", "Stop server", "Серверді тоқтату"), "stop", "outline", pending ? "disabled" : "")}</div>`
    : `${field(tr("Адрес локальной сети", "Local network address", "Жергілікті желі мекенжайы"), `<select id="mobile-server-address">${option("0.0.0.0", tr("Все локальные интерфейсы", "All local interfaces", "Барлық жергілікті интерфейстер"), address || "0.0.0.0")}${addresses.map((value) => option(value, value, address)).join("")}</select>`)}
      ${field(tr("Порт", "Port", "Порт"), input("mobile-port", port, "number", 'id="mobile-server-port" min="0" max="65535"'), tr("0 — свободный порт выбирается автоматически", "0 lets the system select a free port", "0 — бос порт автоматты түрде таңдалады"))}
      ${current && !addresses.length ? `<p class="muted">${esc(tr("Подключите компьютер к локальной сети IPv4.", "Connect this computer to a local IPv4 network.", "Компьютерді жергілікті IPv4 желісіне қосыңыз."))}</p>` : ""}
      <div class="row wrap">${btn("mobile-server-start", tr("Запустить сервер", "Start server", "Серверді іске қосу"), "play", "primary", pending ? "disabled" : "")}${btn("mobile-server-refresh", tr("Проверить адреса", "Refresh addresses", "Мекенжайларды қайта тексеру"), "refresh", "ghost", pending ? "disabled" : "")}</div>`;
  return `<section class="panel settings-section stack">${heading}<p class="muted">${esc(tr("Подключите телефон к той же доверенной сети Wi-Fi. Откройте адрес и введите токен или отсканируйте QR. Соединение работает по HTTP.", "Connect your phone to the same trusted Wi-Fi network. Open the address and enter the token or scan the QR. This connection uses HTTP.", "Телефонды сол сенімді Wi-Fi желісіне қосыңыз. Мекенжайды ашып, токенді енгізіңіз немесе QR кодын сканерлеңіз. Қосылым HTTP арқылы жұмыс істейді."))}</p>${feedback ? `<p class="error-box" role="alert">${esc(feedback)}</p>` : ""}<p role="status">${esc(pending ? tr("Подождите…", "Please wait…", "Күте тұрыңыз…") : current?.running ? tr("Сервер запущен", "Server running", "Сервер іске қосылды") : tr("Сервер остановлен", "Server stopped", "Сервер тоқтатылды"))}</p>${controls}</section>`;
}
async function mobileServerCall(action, ...args) {
  if (!canManageLocalServer() || mobileServerState.pending) return;
  const state = mobileServerState;
  state.pending = true;
  state.error = "";
  if (S.view === "settings" && S.settingsGroup === "server") render();
  try {
    state.current = await window.mygo.call("MobileServer." + action, ...args);
  } catch (error) {
    state.error = error.message || String(error);
  } finally {
    state.pending = false;
    if (S.view === "settings" && S.settingsGroup === "server") render();
  }
}
async function mobileServerQR(action, ...args) {
  try {
    return await window.mygo.call("MobileServer." + action, ...args);
  } catch (error) {
    throw new Error(mobileServerError(error.message || String(error)), { cause: error });
  }
}
async function copyMobileServerValue(id) {
  const field = document.getElementById(id);
  if (!field) return;
  try {
    await navigator.clipboard.writeText(field.value);
    toast(tr("Скопировано", "Copied", "Көшірілді"));
  } catch {
    field.focus();
    field.select();
  }
}
async function shareAndroidBook(id, archive = false) {
  const response = await withRequestTimeout(archive ? 48000 : 8500, (signal) => fetch("/android/share", {
    method: "POST", cache: "no-store", signal,
    headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" },
    body: JSON.stringify({ kind: archive ? "book-zip" : "book-file", id }),
  }));
  if (response.ok) return;
  const error = await response.json().catch(() => null);
  if (!archive && error?.code === "book_not_local" && S.android?.online) return showAndroidShare("book", id);
  throw apiResponseError(response, error, tr);
}
const androidNearbyAvailable = () => androidClient && S.android && Object.prototype.hasOwnProperty.call(S.android, "nearby_transfer");
const nearbyJob = () => S.android?.nearby_transfer;
const nearbyActive = (job = nearbyJob()) => !!job && !["done", "failed", "cancelled"].includes(job.phase);
const nearbyTitle = () => tr("Передача книги рядом", "Nearby book transfer", "Кітапты жақын маңда тасымалдау");
function nearbyStatus(job) {
  if (!job) return "";
  return {
    starting: tr("Устанавливаем связь…", "Connecting…", "Байланыс орнатылуда…"),
    waiting: tr("Ждём второе устройство", "Waiting for the other device", "Екінші құрылғыны күтеміз"),
    awaiting_consent: tr("Ждём согласия получателя", "Waiting for the recipient to accept", "Алушының келісімін күтеміз"),
    offered: tr("Книга готова к получению", "A book is ready to receive", "Кітап алуға дайын"),
    transferring: job.sending ? tr("Отправляем книгу", "Sending book", "Кітап жіберілуде") : tr("Получаем книгу", "Receiving book", "Кітап алынуда"),
    saving: job.sending ? tr("Получатель проверяет и сохраняет книгу", "The recipient is verifying and saving the book", "Алушы кітапты тексеріп, сақтауда") : tr("Проверяем и сохраняем книгу", "Verifying and saving book", "Кітап тексеріліп, сақталуда"),
    stopping: tr("Останавливаем передачу…", "Stopping transfer…", "Тасымалдау тоқтатылуда…"),
    done: job.sending ? tr("Получатель сохранил книгу", "The recipient saved the book", "Алушы кітапты сақтады") : tr("Книга сохранена", "Book saved", "Кітап сақталды"),
    cancelled: tr("Передача отменена", "Transfer cancelled", "Тасымалдау тоқтатылды"),
    failed: tr("Передача не завершена", "Transfer did not finish", "Тасымалдау аяқталмады"),
  }[job.phase] || "";
}
function nearbyProgressHTML(job) {
  if (!job || !["awaiting_consent", "transferring", "saving", "stopping", "done"].includes(job.phase) ||
      !Number.isSafeInteger(job.total) || job.total <= 0 || !Number.isSafeInteger(job.bytes)) return "";
  return `<progress class="android-import-progress" data-nearby-progress max="${job.total}" value="0" aria-label="${esc(tr("Подтверждённые байты", "Confirmed bytes", "Расталған байттар"))}"></progress><p class="muted" data-nearby-bytes></p>`;
}
function paintNearbyProgress(section, job) {
  const meter = section.querySelector("[data-nearby-progress]");
  if (!meter) return;
  const bytes = clamp(job.bytes, 0, job.total);
  meter.value = bytes;
  section.querySelector("[data-nearby-bytes]").textContent = `${Math.floor(100 * bytes / job.total)}% · ${n(bytes)} / ${n(job.total)} ${tr("байт", "bytes", "байт")}`;
}
function nearbyGuideHTML(instruction) {
  return `<p>${esc(tr("Подключите оба устройства к одной сети Wi-Fi или к точке доступа телефона. Интернет не нужен.", "Connect both devices to the same Wi-Fi network or a phone hotspot. Internet access is not required.", "Екі құрылғыны бір Wi-Fi желісіне немесе телефонның кіру нүктесіне қосыңыз. Интернет қажет емес."))}</p><p>${esc(instruction)}</p><p class="muted">${esc(tr("Если системная камера не открывает Foliowake, используйте встроенный сканер. Не отправляйте одноразовое приглашение в Google Lens или поиск.", "If the system camera does not open Foliowake, use the built-in scanner. Do not send the one-time invitation to Google Lens or search.", "Жүйелік камера Foliowake қолданбасын ашпаса, кірістірілген сканерді пайдаланыңыз. Бір реттік шақыруды Google Lens немесе іздеу қызметіне жібермеңіз."))}</p>`;
}
function paintNearbyTransfer() {
  const job = nearbyJob();
  const active = nearbyActive(job);
  const summary = job ? `<p role="status">${esc(nearbyStatus(job))}</p>${job.error ? `<div class="error-box" role="alert">${esc(localizeAPIError(job, tr))}</div>` : ""}` : "";
  const activity = document.getElementById("activity-nearby-transfer");
  if (activity) {
    const retry = job?.phase === "failed" && job.sending && job.source_book_id
      ? btn("android-nearby", tr("Повторить отправку", "Retry sending", "Жіберуді қайталау"), "share", "outline small", `data-id="${esc(job.source_book_id)}"`)
      : "";
    const open = btn("android-nearby", active ? tr("Открыть передачу", "Open transfer", "Тасымалдауды ашу") : tr("Получить рядом", "Receive nearby", "Жақын маңнан алу"), "share", "outline small");
    const markup = `<h3>${esc(nearbyTitle())}</h3>${summary}${nearbyProgressHTML(job)}<div class="row wrap">${retry}${open}</div>`;
    if (activity.nearbyMarkup !== markup) {
      activity.nearbyMarkup = markup;
      activity.innerHTML = markup;
    }
    paintNearbyProgress(activity, job);
  }
  const panel = document.getElementById("nearby-transfer");
  if (!panel) return;
  const key = JSON.stringify([job?.id, job?.phase, job?.title, job?.total, job?.qr, panel.nearbyAddresses]);
  if (panel.nearbyKey !== key) {
    panel.nearbyKey = key;
    const command = (name, label, style = "outline") => btn("android-nearby-control", label, "", style,
      `data-command="${name}"${active ? ` data-job="${esc(job.id)}"` : ""}`);
    if (active) {
      const qr = job.phase === "waiting" && /^data:image\/png;base64,[A-Za-z0-9+/]+=*$/.test(job.qr || "")
        ? `${nearbyGuideHTML(job.sending
          ? tr("На втором устройстве откройте Foliowake → «Фоновые задачи» → «Получить рядом» → «Сканировать QR-код».", "On the other device, open Foliowake → Background tasks → Receive nearby → Scan QR code.", "Екінші құрылғыда Foliowake → «Фондық тапсырмалар» → «Жақын маңнан алу» → «QR кодын сканерлеу» тармағын ашыңыз.")
          : tr("На втором устройстве откройте Foliowake, выберите скачанную книгу → «Передать в Foliowake рядом» → «Сканировать QR-код».", "On the other device, open Foliowake, select a downloaded book → Send to nearby Foliowake → Scan QR code.", "Екінші құрылғыда Foliowake қолданбасын ашып, жүктеп алынған кітапты таңдаңыз → «Жақын маңдағы Foliowake қолданбасына жіберу» → «QR кодын сканерлеу»."))}<img class="share-qr" src="${esc(job.qr)}" width="224" height="224" alt="${esc(tr("QR-код передачи книги", "Book transfer QR code", "Кітап тасымалдау QR коды"))}">
          ${field(tr("Одноразовое приглашение", "One-time invitation", "Бір реттік шақыру"), input("nearby", job.link, "text", 'id="nearby-invitation" readonly spellcheck="false"'))}
          ${btn("mobile-server-copy", tr("Копировать приглашение", "Copy invitation", "Шақыруды көшіру"), "", "outline", 'data-target="nearby-invitation"')}` : "";
      const offer = job.phase === "offered" && !job.sending;
      panel.innerHTML = `${job.title ? `<strong>${esc(job.title)}</strong>` : ""}${offer ? `<p class="muted">${esc((job.format || "").toUpperCase())} · ${fileSize(job.total)}</p>` : ""}${summary}${qr}${nearbyProgressHTML(job)}
        <div class="row wrap">${offer ? command("accept", tr("Принять", "Accept", "Қабылдау"), "primary") + command("decline", tr("Отклонить", "Decline", "Қабылдамау"))
          : job.phase !== "stopping" ? command("cancel", tr("Отменить передачу", "Cancel transfer", "Тасымалдаудан бас тарту")) : ""}</div>`;
    } else {
      const addresses = panel.nearbyAddresses;
      const pasted = panel.querySelector("[data-nearby-link]")?.value || "";
      const address = addresses?.length > 1
        ? field(tr("Адрес в локальной сети", "Local network address", "Жергілікті желідегі мекенжай"), `<select data-nearby-address>${addresses.map(ip => option(ip, ip, "")).join("")}</select>`) : "";
      const scan = "/android/nearby-scan" + (panel.dataset.sourceBook ? "?book=" + encodeURIComponent(panel.dataset.sourceBook) : "");
      panel.innerHTML = `${summary}${nearbyGuideHTML(tr("Покажите свой QR-код или нажмите «Сканировать QR-код» прямо в Foliowake.", "Show your QR code or tap Scan QR code directly in Foliowake.", "Өз QR кодыңызды көрсетіңіз немесе QR кодын тікелей Foliowake ішінде сканерлеңіз."))}
        ${address}<div class="row wrap">${addresses?.length ? command("host", tr("Показать QR-код", "Show QR code", "QR кодын көрсету"), "primary") : ""}<a class="btn outline" href="${esc(scan)}">${esc(tr("Сканировать QR-код", "Scan QR code", "QR кодын сканерлеу"))}</a></div>
        ${addresses && !addresses.length ? `<p class="muted">${esc(tr("Подключитесь к Wi-Fi, чтобы показать QR-код.", "Connect to Wi-Fi to show a QR code.", "QR кодын көрсету үшін Wi-Fi желісіне қосылыңыз."))}</p>` : ""}
        ${field(tr("Вставить приглашение", "Paste invitation", "Шақыруды енгізу"), input("nearby", pasted, "text", 'data-nearby-link maxlength="512" spellcheck="false" autocomplete="off"'))}
        ${command("join", tr("Подключиться по приглашению", "Connect with invitation", "Шақыру арқылы қосылу"))}`;
    }
  }
  paintNearbyProgress(panel, job);
}
function showNearbyTransfer(id = "") {
  if (!androidNearbyAvailable()) return;
  if (nearbyActive()) id = nearbyJob().source_book_id || "";
  showModal(nearbyTitle(), id ? tr("Отправить книгу", "Send a book", "Кітап жіберу") : tr("Получить книгу", "Receive a book", "Кітап алу"),
    `<section id="nearby-transfer" class="stack" data-source-book="${esc(id)}"></section>`, null, undefined, { cancelText: tr("Готово", "Done", "Дайын") });
  const panel = document.getElementById("nearby-transfer");
  paintNearbyTransfer();
  fire(withRequestTimeout(3000, async (signal) => {
    const query = id ? "?book=" + encodeURIComponent(id) : "";
    const result = await fetch("/android/nearby" + query, { cache: "no-store", signal, headers: { "X-LibreShelf-Client": "android" } });
    if (!result.ok || !panel.isConnected) return;
    const { addresses, invitation } = await result.json();
    panel.nearbyAddresses = addresses;
    paintNearbyTransfer();
    const field = panel.querySelector("[data-nearby-link]");
    if (invitation && field && !field.value) field.value = invitation;
  }));
}
async function controlNearbyTransfer(element) {
  const panel = element.closest("#nearby-transfer");
  if (!panel || !androidNearbyAvailable()) return;
  const action = element.dataset.command;
  const body = { action };
  if (action === "host") {
    Object.assign(body, { book: panel.dataset.sourceBook, address: panel.querySelector("[data-nearby-address]")?.value || panel.nearbyAddresses?.[0] });
  } else if (action === "join") {
    const link = panel.querySelector("[data-nearby-link]").value.trim();
    if (!link) throw new Error(tr("Вставьте приглашение второго устройства.", "Paste the invitation from the other device.", "Екінші құрылғының шақыруын енгізіңіз."));
    Object.assign(body, { book: panel.dataset.sourceBook, link });
  } else {
    body.job = element.dataset.job;
  }
  element.disabled = true;
  try {
    const result = await withRequestTimeout(5000, (signal) => fetch("/android/nearby", {
      method: "POST", cache: "no-store", signal, headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" },
      body: JSON.stringify(body),
    }));
    if (!result.ok) throw apiResponseError(result, await result.json().catch(() => null), tr);
  } finally {
    element.disabled = false;
    await refreshAndroidStatus();
  }
}
function openNearbyBook() {
  const job = nearbyJob();
  if (S.loading || job?.phase !== "done" || job.sending || !/^[0-9a-f]{32}$/.test(job.book_id || "") ||
      sessionStorage.getItem("libreshelf.nearbyOpened") === job.id) return;
  sessionStorage.setItem("libreshelf.nearbyOpened", job.id);
  if (document.getElementById("nearby-transfer") || document.getElementById("activity-nearby-transfer")) closeModal(false);
  if (job.error) toast(job.error, "error");
  fire(openBook(job.book_id, undefined, true, 0, { localCopy: true }));
}
async function showAndroidShare(kind, id) {
  if (!androidClient || kind !== "app" && !S.android?.online) return;
  const request = id ? { kind, id } : { kind };
  const share = await withRequestTimeout(7000, async (signal) => {
    const response = await fetch("/android/share?" + new URLSearchParams(request), { cache: "no-store", signal });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error);
    return result;
  });
  const link = new URL(share.url);
  if (!/^https?:$/.test(link.protocol) || link.username || link.password || link.hash ||
      !/^data:image\/png;base64,[A-Za-z0-9+/]+=*$/.test(share.qr)) {
    throw new Error(tr("Ссылка для отправки недоступна", "Share link unavailable", "Бөлісу сілтемесі қолжетімсіз"));
  }
  const appSite = kind === "app", apk = kind === "apk";
  const book = id && (S.books.find((item) => item.id === id) || (S.selected?.id === id && S.selected));
  const caption = appSite ? tr("Сайт Foliowake", "Foliowake website", "Foliowake сайты")
    : apk ? tr("Скачивание APK Foliowake", "Foliowake APK download", "Foliowake APK жүктеп алу") : tr("Ссылка на книгу", "Book link", "Кітап сілтемесі");
  const description = appSite ? tr("Отсканируйте QR-код, чтобы открыть сайт и выбрать сборку для своего устройства.", "Scan the QR code to open the website and choose a download for your device.", "Сайтты ашып, құрылғыңызға арналған жинақты таңдау үшін QR кодын сканерлеңіз.")
    : apk ? tr("Отсканируйте QR-код с другого телефона в той же локальной сети.", "Scan this QR code with another phone on the same local network.", "Сол жергілікті желідегі басқа телефонмен QR кодын сканерлеңіз.") + (link.protocol === "https:"
    ? " " + tr("Браузер может запросить подтверждение сертификата домашнего сервера.", "The browser may ask you to trust the home server certificate.", "Браузер үй серверінің сертификатын растауды сұрауы мүмкін.") : "")
    : tr("Ссылка откроет книгу у читателя с доступом к этой библиотеке в локальной сети.", "Readers with access to this library can open the book on the local network.", "Сілтеме жергілікті желідегі осы кітапханаға қол жеткізе алатын оқырманға кітапты ашады.");
  showModal(appSite ? tr("Поделиться приложением", "Share Foliowake", "Foliowake қолданбасын бөлісу")
    : apk ? tr("Поделиться APK", "Share APK", "APK файлымен бөлісу") : tr("Поделиться книгой", "Share book", "Кітаппен бөлісу"),
    book ? bookTitle(book) : "",
    `<div class="stack"><p>${esc(description)}</p><img class="share-qr" src="${esc(share.qr)}" width="224" height="224" alt="${esc(caption)}">
      ${field(caption, input("share-link", link.href, "text", 'id="android-share-url" readonly spellcheck="false"'))}
      ${btn("mobile-server-copy", tr("Копировать ссылку", "Copy link", "Сілтемені көшіру"), "copy", "outline", 'data-target="android-share-url"')}</div>`,
    () => withRequestTimeout(8500, async (signal) => {
      const result = await fetch("/android/share", {
        method: "POST", signal,
        headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" },
        body: JSON.stringify(request),
      });
      if (!result.ok) throw apiResponseError(result, await result.json().catch(() => null), tr);
    }), tr("Отправить ссылку", "Send link", "Сілтемені жіберу"), { cancelText: tr("Готово", "Done", "Дайын") });
}
async function androidDeviceShare(invitation) {
  return withRequestTimeout(7500, async (signal) => {
    const response = await fetch("/android/share", {
      method: "POST", cache: "no-store", signal,
      headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" },
      body: JSON.stringify(invitation ? { kind: "device", invitation } : { kind: "device" }),
    });
    if (!response.ok) throw apiResponseError(response, await response.json().catch(() => null), tr);
    return response.status === 204 ? undefined : response.json();
  });
}
async function showDeviceInvite() {
  if (androidClient && !S.android?.device_invites) {
    showModal(tr("Приглашение устройства", "Device invitation", "Құрылғыны шақыру"), "", `<p>${esc(tr(
      "Создайте приглашение на компьютере в разделе «Настройки → Сервер». Чтобы отправлять приглашения с телефона, подключите его через защищённый QR владельца в том же разделе.",
      "Create an invitation on the computer under Settings → Server. To send invitations from this phone, connect it with the secure owner QR there.", "Компьютерде «Баптаулар → Сервер» бөлімінде шақыру жасаңыз. Телефоннан шақыру жіберу үшін оны сол бөлімдегі иесінің қорғалған QR коды арқылы қосыңыз."
    ))}</p>`, null, undefined, { cancelText: tr("Готово", "Done", "Дайын") });
    return;
  }
  if (!androidClient && !canManageLocalServer()) return;
  const share = androidClient ? await androidDeviceShare() : await mobileServerQR("DeviceInviteQR", (await profileRequest("device-invites", {}, tr)).invite);
  const invitation = new URL(share.url);
  const browserInvitation = invitation.protocol === "http:" && invitation.pathname === "/connect/device" && !invitation.search && invitation.hash.length > 1;
  const legacyInvitation = invitation.protocol === "libreshelf:" && invitation.host === "device" && !invitation.hash;
  const apk = share.apk ? new URL(share.apk) : null;
  if ((!browserInvitation && !legacyInvitation) || invitation.username || invitation.password ||
      !/^data:image\/png;base64,[A-Za-z0-9+/]+=*$/.test(share.qr) ||
      apk && (!/^https?:$/.test(apk.protocol) || apk.username || apk.password || apk.hash || apk.search || apk.pathname !== "/downloads/libreshelf.apk")) {
    throw new Error(tr("Приглашение недоступно", "Invitation unavailable", "Шақыру қолжетімсіз"));
  }
  const label = tr("Ссылка-приглашение", "Invitation link", "Шақыру сілтемесі");
  showModal(tr("Приглашение устройства", "Device invitation", "Құрылғыны шақыру"),
    tr("Действует 15 минут. На новом устройстве появится отдельный профиль для коллекций, заметок и прогресса.", "Valid for 15 minutes. The new device gets its own profile for collections, notes, and reading progress.", "15 минут жарамды. Жаңа құрылғыда жинақтар, жазбалар және оқу барысына арналған жеке профиль пайда болады."),
    `<div class="stack"><p>${esc(browserInvitation ? tr(
      "Отсканируйте QR обычной камерой в той же сети Wi-Fi. На странице приглашения нажмите «Открыть Foliowake». Если приложения ещё нет, скачайте APK с этой страницы, установите его и вернитесь к приглашению.",
      "Scan the QR code with your camera on the same Wi-Fi network. On the invitation page, tap Open Foliowake. If you need the app, download and install the APK from that page, then return to the invitation.", "Сол Wi-Fi желісінде QR кодын кәдімгі камерамен сканерлеңіз. Шақыру бетінде «Foliowake ашу» түймесін басыңыз. Қолданба әлі орнатылмаған болса, осы беттен APK файлын жүктеп, орнатып, шақыруға қайта оралыңыз."
    ) : tr(
      "В той же сети Wi-Fi откройте приглашение из сообщения или отсканируйте QR в настройках сервера в Foliowake. Ссылку также можно вставить в поле адреса сервера.",
      "On the same Wi-Fi network, open the invitation from your message or scan the QR code in Foliowake server settings. You can also paste the link in the server address field.", "Сол Wi-Fi желісінде хабарламадағы шақыруды ашыңыз немесе Foliowake сервер баптауларында QR кодын сканерлеңіз. Сілтемені сервер мекенжайы өрісіне де қоюға болады."
    ))}</p><img class="share-qr" src="${esc(share.qr)}" width="224" height="224" alt="${esc(label)}">
    ${field(label, input("device-invite-link", invitation.href, "text", 'id="device-invite-url" readonly spellcheck="false"'))}
    ${apk ? field(tr("Скачать APK", "Download APK", "APK жүктеп алу"), input("device-invite-apk", apk.href, "text", 'id="device-invite-apk" readonly spellcheck="false"')) : ""}
    <div class="row wrap">${btn("mobile-server-copy", tr("Копировать приглашение", "Copy invitation", "Шақыруды көшіру"), "copy", "outline", 'data-target="device-invite-url"')}
    ${apk ? btn("mobile-server-copy", tr("Копировать адрес APK", "Copy APK address", "APK мекенжайын көшіру"), "copy", "outline", 'data-target="device-invite-apk"') : ""}
    ${androidClient ? btn("android-share-apk-only", tr("Поделиться только APK", "Share APK only", "Тек APK файлымен бөлісу"), "download", "ghost") : ""}</div></div>`,
    androidClient ? () => androidDeviceShare(invitation.href) : null,
    apk ? tr("Отправить APK и приглашение", "Send APK and invitation", "APK пен шақыруды жіберу") : tr("Отправить приглашение", "Send invitation", "Шақыру жіберу"), { cancelText: tr("Готово", "Done", "Дайын") });
}
async function showDeviceList() {
  const devices = await profileRequest("devices", undefined, tr);
  showModal(tr("Подключённые устройства", "Connected devices", "Қосылған құрылғылар"), "",
    devices.length ? `<div class="stack">${devices.map((device) => `<div class="row wrap"><strong>${esc(device.nickname)}</strong>
      ${btn("device-revoke", tr("Отозвать доступ", "Revoke access", "Қолжетімділікті қайтарып алу"), "key", "small outline", `data-id="${esc(device.id)}" data-name="${esc(device.nickname)}"`)}</div>`).join("")}</div>`
      : `<p class="muted">${esc(tr("Устройств, подключённых по приглашению, пока нет.", "No devices have joined with an invitation yet.", "Шақыру бойынша қосылған құрылғылар әзірге жоқ."))}</p>`, null,
    undefined, { cancelText: tr("Готово", "Done", "Дайын") });
}
async function showOwnerQR() {
  const { qr } = await mobileServerQR("OwnerQR");
  showModal(tr("Защищённый QR владельца", "Secure owner QR", "Иесінің қорғалған QR коды"),
    tr("Код открывает полный доступ к библиотеке. Отсканируйте его со своего устройства.", "This code grants full library access. Scan it from your own device.", "Код кітапханаға толық қол жеткізуге мүмкіндік береді. Оны өз құрылғыңызбен сканерлеңіз."),
    `<img class="share-qr" src="${esc(qr)}" width="224" height="224" alt="${esc(tr("QR владельца", "Owner QR", "Иесінің QR коды"))}">`, null,
    undefined, { cancelText: tr("Готово", "Done", "Дайын") });
}
const profileSettingsAvailable = () => androidClient ? !!S.android?.online : location.protocol === "https:";
async function loadProfileSettings() {
  if (!profileSettingsAvailable()) return;
  S.profile = androidClient && S.android?.auth_mode === "token"
    ? { id: "owner" } : await profileRequest("profile").catch(() => null);
  if (S.view === "settings" && S.settingsGroup === "account") render();
}
async function inviteNewReader() {
  const current = mobileServerState.current;
  if (!current?.secure_url || !canManageLocalServer()) return;
  const invite = await profileRequest("invites", {}, tr);
  const link = new URL(current.secure_url);
  link.hash = new URLSearchParams({ pin: current.fingerprint, invite: invite.invite }).toString();
  const qr = await window.mygo.call("MobileServer.InviteQR", invite.invite).catch(() => null);
  showModal(
    tr("Приглашение для читателя", "Reader invitation", "Оқырманға шақыру"),
    tr("Действует 24 часа и открывает регистрацию одной учётной записи.", "Valid for 24 hours and redeemable for one account.", "24 сағат жарамды және бір есептік жазба тіркеуге арналған."),
    field(tr("Ссылка для регистрации", "Registration link", "Тіркелу сілтемесі"), input("invite-url", link.href, "text", 'id="profile-invite-url" readonly')) +
      (qr?.qr ? `<img width="224" height="224" alt="${esc(tr("QR приглашения", "Invitation QR", "Шақырудың QR коды"))}" src="${esc(qr.qr)}">` : "") +
      btn("mobile-server-copy", tr("Копировать ссылку", "Copy link", "Сілтемені көшіру"), "copy", "outline", 'data-target="profile-invite-url"'),
    null,
  );
}
function settingsHTML() {
  const draft = S.settingsDraft || S.config;
  const defaults = [
    "appearance",
    "reader",
    "languages",
    "library",
    "genres",
    "indexing",
    "storage",
    "pdf",
    "network",
    "server",
    "sources",
    "advanced",
  ];
  const fromSchema = new Set((S.schema.groups || []).map((g) => g.id));
  const groups = [...new Set([...defaults, ...fromSchema])].filter((id) =>
    !fromSchema.size || fromSchema.has(id) || ["languages", "genres"].includes(id) || id === "advanced" && fromSchema.has("server"))
    .filter((id) => !androidClient || ["appearance", "reader", "languages", "library", "server"].includes(id));
  if (profileSettingsAvailable()) groups.push("account");
  const label = (id) => id === "account" ? tr("Учётная запись", "Account", "Есептік жазба") : groupLabels[id] ? tr(...groupLabels[id]) : S.schema.groups.find((group) => group.id === id)?.title || id;
  return `<aside class="settings-nav" aria-label="${esc(tr("Разделы настроек", "Settings sections", "Баптаулар бөлімдері"))}">
    <div class="searchbox">${icon("search")}<input id="settings-search" placeholder="${esc(tr("Найти настройку…", "Find a setting…", "Баптауды табу…"))}" aria-label="${esc(tr("Поиск настроек", "Search settings", "Баптаулардан іздеу"))}" value="${esc(S.settingsSearch)}"></div>
    <select id="settings-group-picker" aria-label="${esc(tr("Разделы настроек", "Settings sections", "Баптаулар бөлімдері"))}">${groups.map((id) => option(id, label(id), S.settingsGroup)).join("")}</select>
    <div class="settings-groups">${groups.map((id) => `<button class="navitem ${S.settingsGroup === id ? "active" : ""}" data-action="settings-group" data-group="${esc(id)}" title="${esc(label(id))}">${icon(groupIcons[id] || "settings")}<span>${esc(label(id))}</span></button>`).join("")}${shortcutsEnabled() ? btn("shortcuts", tr("Горячие клавиши", "Keyboard shortcuts", "Пернетақта тіркесімдері"), "key", "small ghost wide") : ""}</div>
    ${S.releaseVersion ? btn("release-check", tr("Обновления", "Updates", "Жаңартулар"), "refresh", "small ghost wide") : ""}
    ${S.shtormInstall ? btn("shtorm-install", tr("Серверные голоса", "Server voices", "Сервер дауыстары"), "headphones", "small ghost wide") : ""}
    ${S.lanReaderPolicy ? btn("lan-reader-policy", tr("Источники веб-читалки по HTTP", "Sources for reading over HTTP", "HTTP арқылы оқуға арналған дереккөздер"), "folder", "small ghost wide") : ""}
    ${S.opdsPublication && S.mobileAccess ? btn("opds-publication", tr("Каталог OPDS", "OPDS catalogue", "OPDS каталогы"), "book", "small ghost wide") : ""}
  </aside><section class="page" id="settings-page"><div class="page-inner">${sectionTitle(S.settingsSearch ? tr("Результаты поиска", "Search results", "Іздеу нәтижелері") : S.settingsGroup === "appearance" ? tr("Сделайте библиотеку своей", "Make your library your own", "Кітапханаңызды өзіңізге ыңғайлаңыз") : label(S.settingsGroup), tr("Ваши предпочтения доступны и в графическом, и в терминальном интерфейсе.", "Your preferences are shared by the graphical and terminal interfaces.", "Баптауларыңыз графикалық интерфейсте де, терминалда да қолжетімді."))}<div class="settings-layout"><div>${settingsContent(draft)}</div><aside class="settings-preview"><div class="panel"><h3>${esc(tr("Предварительный просмотр", "Live preview", "Алдын ала қарау"))}</h3><div class="theme-preview ${esc(draft.appearance.theme)}" style="height:150px"><div class="mini-sidebar"><i></i><i></i><i></i><i></i></div><div class="mini-content"><i class="mini-book" style="height:95px"></i><i class="mini-book" style="height:107px"></i><i class="mini-book" style="height:90px"></i></div></div><div class="preview-book" id="settings-type-preview"><h3>${esc(tr("Глава первая", "Chapter one", "Бірінші тарау"))}</h3><p>${esc(tr("Был тихий летний вечер. Воздух пах нагретой за день землёй, а над полями медленно гас золотистый свет.", "It was a quiet summer evening. Warm earth scented the air as golden light slowly faded over the fields.", "Жаздың тынық кеші еді. Күндіз қызған жердің иісі аңқып, дала үстіндегі алтын сәуле біртіндеп сөніп бара жатты."))}</p></div></div></aside></div>${S.settingsError ? `<div id="settings-error" class="error-box">${esc(S.settingsError)}</div>` : ""}${S.settingsGroup !== "account" || S.settingsDirty ? `<footer class="settings-footer"><small>${esc(S.settingsDirty ? tr("Есть несохранённые изменения", "You have unsaved changes", "Сақталмаған өзгерістер бар") : tr("Изменения применяются после сохранения", "Changes take effect when saved", "Өзгерістер сақтағаннан кейін қолданылады"))}</small>${btn("settings-discard", tr("Отменить изменения", "Discard changes", "Өзгерістерден бас тарту"), "undo", "ghost")}${btn("settings-save", tr("Сохранить настройки", "Save settings", "Баптауларды сақтау"), "check", "primary")}</footer>` : ""}</div></section>`;
}
function settingsContent(draft) {
  if (S.settingsSearch) {
    const q = S.settingsSearch.toLowerCase();
    const fields = (S.schema.groups || [])
      .filter((g) => !androidClient || ["appearance", "reader", "library"].includes(g.id))
      .flatMap((g) => g.fields || [])
      .flatMap((field) => {
        const localized = localizedSetting(field);
        const terms = [field.path, field.label, field.description, localized.label, localized.description,
          ...(localized.options || []).flatMap((option) => [option.value ?? option, option.label])];
        return terms.join(" ").toLowerCase().includes(q) ? [localized] : [];
      });
    return `<div class="panel">${fields.length ? fields.map((f) => settingField(f, draft)).join("") : `<p class="muted">${esc(tr("Ничего не найдено. Попробуйте «шрифт», «кеш» или название параметра.", "No settings found. Try “font”, “cache”, or a setting name.", "Ештеңе табылмады. «Қаріп», «кэш» немесе баптау атауын енгізіп көріңіз."))}</p>`}</div>`;
  }
  const id = S.settingsGroup;
  if (id === "account" && profileSettingsAvailable()) return profilePanel(tr, S.profile, androidClient, btn);
  if (id === "server" && androidClient) return mobileServerHTML() + externalReadersHTML();
  if (id === "advanced")
    return `<div class="info-box">${icon("code")}<span>${esc(tr("Полная конфигурация. Проверка значений выполняется сервером; ошибка не стирает введённый текст.", "Complete configuration. Values are validated by the server; errors preserve your edits.", "Толық конфигурация. Мәндерді сервер тексереді; қате болса да енгізілген мәтін сақталады."))}</span></div><div style="margin-top:18px">${field(tr("Конфигурация JSON", "JSON configuration", "JSON конфигурациясы"), `<textarea class="json-editor" id="settings-json" spellcheck="false" aria-label="JSON">${esc(JSON.stringify(draft, null, 2))}</textarea>`)}</div>`;
  if (id === "languages")
    return `<div class="panel"><h3>${esc(tr("Показывать книги на выбранных языках", "Show books in these languages", "Таңдалған тілдердегі кітаптарды көрсету"))}</h3><p class="muted" style="font-size:12px">${esc(tr("Список получен из вашей коллекции. Если ничего не выбрано, показываются все языки. Остальные книги остаются в каталоге.", "Languages are discovered in your collection. Select none to show all languages. Other books remain indexed.", "Тізім жинағыңыздан алынды. Ештеңе таңдалмаса, барлық тілдегі кітаптар көрсетіледі. Қалған кітаптар каталогта сақталады."))}</p>${S.facets.languages.map((f) => `<label class="check"><input type="checkbox" data-preferred-language="${esc(f.value)}" ${(draft.library.languages || []).includes(f.value) ? "checked" : ""}><span>${esc(f.label || f.value || tr("Не определён", "Unknown", "Анықталмаған"))}</span><small>${n(f.count)}</small></label>`).join("") || `<p class="muted">${esc(tr("Языки появятся после подключения коллекции.", "Languages will appear after you connect a collection.", "Жинақты қосқаннан кейін тілдер пайда болады."))}</p>`}<div class="divider"></div>${field(tr("Дополнительные коды языков", "Additional language codes", "Қосымша тіл кодтары"), input("languages-extra", (draft.library.languages || []).join(", "), "text", 'id="settings-languages"'), tr("Например: ru, en. Можно оставить поле пустым.", "For example: ru, en. Leave empty for all languages.", "Мысалы: ru, en. Өрісті бос қалдыруға болады."))}</div>`;
  if (id === "genres") {
    const mapping = draft.library.genre_mapping || {};
    const keys = [
      ...new Set([
        ...Object.keys(mapping),
        ...S.facets.genres.map((x) => x.value),
      ]),
    ].sort();
    return `<div class="panel"><h3>${esc(tr("Понятные названия жанров", "Meaningful genre names", "Түсінікті жанр атаулары"))}</h3><p class="muted" style="font-size:12px">${esc(tr("Исходный код остаётся в книге. Вы меняете только название, которое показывает библиотека.", "Original genre codes remain in your books. You only change the library’s display labels.", "Бастапқы код кітапта сақталады. Тек кітапханада көрсетілетін атауды өзгертесіз."))}</p><table class="mapping-table"><thead><tr><th>${esc(tr("Исходный код", "Original code", "Бастапқы код"))}</th><th>${esc(tr("Название в библиотеке", "Library label", "Кітапханадағы атауы"))}</th></tr></thead><tbody>${keys.map((k) => `<tr><td><code>${esc(k)}</code></td><td><input data-genre-key="${esc(k)}" value="${esc(mapping[k] || "")}" placeholder="${esc(genreLabel(k))}" aria-label="${esc(k)}"></td></tr>`).join("")}</tbody></table><div class="divider"></div>${btn("add-genre", tr("Добавить соответствие", "Add mapping", "Сәйкестік қосу"), "plus", "outline")}</div>`;
  }
  if (id === "sources")
    return `<div class="info-box">${icon("folder")}<span>${esc(tr("Добавление, пути и обновление источников доступны в отдельном рабочем разделе. Полная конфигурация также доступна в редакторе JSON.", "Manage source paths and scanning in the dedicated workspace. The full configuration is also available in the JSON editor.", "Дереккөздерді қосу, жолдарын өзгерту және жаңарту бөлек бөлімде қолжетімді. Толық конфигурация JSON өңдегішінде де қолжетімді."))}</span></div>${btn("navigate", tr("Открыть источники", "Open sources", "Дереккөздерді ашу"), "folder", "primary", 'data-view="sources"')}`;
  let html = id === "server" ? mobileServerHTML() : "";
  if (id === "server" && S.opdsPublication) html += externalReadersHTML();
  if (id === "storage") {
    html = `<div class="panel"><h3>${esc(tr("Резервная копия", "Backup", "Сақтық көшірме"))}</h3><div class="row wrap">${btn("backup-save", tr("Скачать резервную копию", "Download backup", "Сақтық көшірмені жүктеп алу"), "download", "outline")}${btn("backup-restore", tr("Восстановить профиль", "Restore profile", "Профильді қалпына келтіру"), "undo", "outline")}</div></div>`;
  }
  if (id === "appearance") {
    html = `<h3>${esc(tr("Тема оформления", "Appearance theme", "Безендіру тақырыбы"))}</h3><div class="theme-grid">${Object.entries(appearanceThemes)
      .map(
        ([v, labels]) =>
          `<button class="theme-card ${draft.appearance.theme === v ? "selected" : ""}" data-action="set-theme" data-theme="${v}" aria-pressed="${draft.appearance.theme === v}"><div class="theme-preview ${v}"><div class="mini-sidebar"><i></i><i></i><i></i><i></i></div><div class="mini-content"><i class="mini-book"></i><i class="mini-book"></i><i class="mini-book"></i></div></div><span class="theme-name">${esc(tr(...labels))}</span>${draft.appearance.theme === v ? `<span class="checkmark">${icon("check")}</span>` : ""}</button>`,
      )
      .join("")}</div>`;
  }
  let group = S.schema.groups?.find((g) => g.id === id);
  const fallbackFields = Object.entries(draft[id] || {}).map(([k, v]) => ({
    path: `${id}.${k}`,
    label: k,
    type:
      typeof v === "boolean"
        ? "boolean"
        : typeof v === "number"
          ? "number"
          : Array.isArray(v)
            ? "array"
            : typeof v === "object"
              ? "object"
              : "string",
  }));
  const fields = (group?.fields || fallbackFields).filter(
    (f) =>
      !(id === "appearance" && f.path === "appearance.theme") &&
      !(
        id === "library" &&
        ["library.genre_mapping", "library.languages"].includes(f.path)
      ),
  );
  const description = group?.description && groupDescriptions[id] ? tr(group.description, ...groupDescriptions[id]) : group?.description;
  return (
    html +
    `<section class="panel settings-section">${description ? `<p class="muted" style="font-size:12px">${esc(description)}</p>` : ""}${fields.map((f) => settingField(localizedSetting(f), draft)).join("") || `<p class="muted">${esc(tr("Схема настроек загружается…", "Loading settings schema…", "Баптау сұлбасы жүктелуде…"))}</p>`}</section>`
  );
}
function settingField(f, draft) {
  const value = getPath(draft, f.path);
  let control;
  let type = f.type || typeof value;
  const attrs = `data-setting="${esc(f.path)}" data-type="${esc(type)}" id="setting-${esc(f.path.replaceAll(".", "-"))}"`;
  if (f.path === "reader.font_weight") {
    control = `<select ${attrs} aria-label="${esc(f.label)}">${readerWeights.map(([weight, label]) => option(weight, label, value ?? 0)).join("")}</select>`;
  } else if (f.options?.length) {
    const labels = f.path === "library.start_screen" ? {
      library: tr("Библиотека", "Library", "Кітапхана"), home: tr("Главная", "Home", "Басты бет"), continue: tr("Продолжить чтение", "Continue reading", "Оқуды жалғастыру"),
    } : Object.fromEntries(Object.entries(readerChoices[f.path] || {}).map(([v, label]) => [v, tr(...label)]));
    control = `<select ${attrs} aria-label="${esc(f.label)}">${f.options.map((o) => (typeof o === "object" ? option(o.value, o.label || o.value, value) : option(o, labels[o] || o, value))).join("")}</select>`;
  } else if (type === "boolean" || type === "bool") {
    control = `<input type="checkbox" ${attrs} ${value ? "checked" : ""} aria-label="${esc(f.label)}">`;
  } else if (["integer", "number", "int", "float"].includes(type)) {
    control = `<input type="number" ${attrs} value="${esc(value ?? "")}" ${f.min != null ? `min="${f.min}"` : ""} ${f.max != null ? `max="${f.max}"` : ""} step="${["integer", "int"].includes(type) ? 1 : "any"}" aria-label="${esc(f.label)}">`;
  } else if (
    ["array", "object", "map", "json"].includes(type) ||
    Array.isArray(value) ||
    typeof value === "object"
  ) {
    control = `<textarea ${attrs} data-json="true" rows="3" spellcheck="false" aria-label="${esc(f.label)}">${esc(JSON.stringify(value ?? (type === "array" ? [] : {}), null, 2))}</textarea>`;
  } else
    control = `<input type="${type === "password" ? "password" : "text"}" ${attrs} value="${esc(value ?? "")}" aria-label="${esc(f.label)}">`;
  return `<label class="setting-row"><span class="setting-description"><strong>${esc(f.label || f.path)} ${f.restart ? `<span class="pill warn">${esc(tr("После перезапуска", "Restart required", "Қайта іске қосқаннан кейін"))}</span>` : ""}</strong>${f.description ? `<small>${esc(f.description)}</small>` : ""}<small><code>${esc(f.path)}</code></small></span><span class="setting-control">${control}</span></label>`;
}
function setDraft(path, value) {
  S.settingsDraft ||= structuredClone(S.config);
  setPath(S.settingsDraft, path, value);
  S.settingsDirty = true;
  S.settingsError = "";
  if (path.startsWith("appearance.")) applyAppearance(S.settingsDraft);
}
function libraryPreferences(library) {
  return {
    language: [...(library.languages || [])],
    include_deleted: !!library.show_deleted,
    availability: library.show_missing ? "" : "present",
  };
}
function restoreBackupForm() {
  let verified;
  let checkedTarget = "";
  showModal(
    tr("Восстановить профиль", "Restore profile", "Профильді қалпына келтіру"),
    tr("Выберите копию и каталог профиля на этом компьютере.", "Choose a backup and a profile directory on this computer.", "Осы компьютердегі сақтық көшірме мен профиль бумасын таңдаңыз."),
    `<div class="stack">${field(tr("Резервная копия", "Backup file", "Сақтық көшірме файлы"), '<input type="file" name="backup" accept=".json,application/json" required>')}
    <div role="status" id="backup-summary"></div>${field(tr("Режим восстановления", "Restore mode", "Қалпына келтіру режимі"), `<select name="mode">${option("new", tr("Новый профиль", "New profile", "Жаңа профиль"), "new")}${option("merge", tr("Объединить с закрытым профилем", "Merge into a closed profile", "Жабық профильмен біріктіру"))}${option("replace", tr("Заменить закрытый профиль", "Replace a closed profile", "Жабық профильді ауыстыру"))}</select>`)}${field(tr("Абсолютный путь нового профиля", "Absolute path for the new profile", "Жаңа профильдің абсолютті жолы"), input("target", "", "text", "required"))}<button class="btn outline" type="button" id="backup-check-target" hidden>${esc(tr("Проверить профиль", "Preview target profile", "Профильді тексеру"))}</button><p role="status" id="backup-conflicts"></p></div>`,
    async (data) => {
      if (!verified || picker.files[0] !== verified)
        throw new Error(tr("Сначала дождитесь проверки состава копии.", "Wait for the backup preview first.", "Алдымен сақтық көшірмені тексеру аяқталғанша күтіңіз."));
      if (data.get("mode") !== "new" && String(data.get("target")).trim() !== checkedTarget)
        throw new Error(tr("Сначала проверьте выбранный профиль и конфликты.", "Preview conflicts in the selected profile first.", "Алдымен таңдалған профиль мен ондағы қайшылықтарды тексеріңіз."));
      const result = await api("/backup/restore", { method: "POST", body: data });
      toast(result.previous_profile
        ? `${tr("Профиль восстановлен. Предыдущий сохранён в", "Profile restored. The previous profile is saved in", "Профиль қалпына келтірілді. Алдыңғы профиль мына жерде сақталды:")} ${result.previous_profile}`
        : tr("Профиль восстановлен. Откройте приложение с новым каталогом данных.", "Profile restored. Open the app with the new data directory.", "Профиль қалпына келтірілді. Қолданбаны жаңа деректер бумасымен ашыңыз."));
    },
    tr("Восстановить", "Restore", "Қалпына келтіру"),
    { onCancel: () => controllers.get("backup-preview")?.abort() },
  );
  const form = layer.querySelector("form");
  const picker = layer.querySelector('[name="backup"]');
  const mode = form.elements.mode;
  const target = form.elements.target;
  const summary = document.getElementById("backup-summary");
  const checkTarget = document.getElementById("backup-check-target");
  const conflicts = document.getElementById("backup-conflicts");
  const clearTarget = () => {
    checkedTarget = "";
    conflicts.textContent = "";
    controllers.get("backup-target")?.abort();
  };
  target.addEventListener("input", clearTarget);
  mode.addEventListener("change", () => {
    clearTarget();
    checkTarget.hidden = mode.value === "new";
    target.closest("label").querySelector("span").textContent = mode.value === "new"
      ? tr("Абсолютный путь нового профиля", "Absolute path for the new profile", "Жаңа профильдің абсолютті жолы")
      : tr("Абсолютный путь закрытого профиля", "Absolute path for the closed profile", "Жабық профильдің абсолютті жолы");
  });
  picker.addEventListener("change", async () => {
    verified = undefined;
    clearTarget();
    const file = picker.files[0];
    if (!file) {
      summary.textContent = "";
      return;
    }
    summary.textContent = tr("Проверяем копию…", "Checking backup…", "Сақтық көшірме тексерілуде…");
    const body = new FormData();
    body.set("backup", file);
    try {
      const result = await api("/backup/inspect", { method: "POST", body, signal: abort("backup-preview") });
      if (picker.files[0] !== file) return;
      verified = file;
      summary.textContent = `${tr("Позиций чтения", "Reading positions", "Оқу орындары")} ${n(result.reading_states)} · ${tr("Заметок и закладок", "Notes and bookmarks", "Жазбалар мен бетбелгілер")} ${n(result.annotations)} · ${tr("Коллекций", "Collections", "Жинақтар")} ${n(result.collections)} · ${tr("Обложек", "Covers", "Мұқабалар")} ${n(result.covers)}`;
    } catch (error) {
      if (error.name !== "AbortError") summary.textContent = error.message;
    }
  });
  checkTarget.addEventListener("click", async () => {
    if (!verified || !target.reportValidity()) return;
    const path = target.value.trim();
    clearTarget();
    conflicts.textContent = tr("Проверяем профиль…", "Inspecting profile…", "Профиль тексерілуде…");
    const body = new FormData();
    body.set("backup", verified);
    body.set("target", path);
    try {
      const result = await api("/backup/inspect", { method: "POST", body, signal: abort("backup-target") });
      if (!result.target_exists) {
        conflicts.textContent = tr("Профиль по этому пути отсутствует.", "There is no profile at this path.", "Бұл жолда профиль жоқ.");
        return;
      }
      checkedTarget = path;
      const c = result.conflicts;
      const summary = `${tr("Конфликты", "Conflicts", "Қайшылықтар")} · ${tr("позиции", "positions", "оқу орындары")} ${n(c.reading_states)} · ${tr("заметки", "notes", "жазбалар")} ${n(c.annotations)} · ${tr("полки", "shelves", "сөрелер")} ${n(c.collections)} · ${tr("метаданные и обложки", "metadata and covers", "метадеректер мен мұқабалар")} ${n(c.manual_metadata + c.covers)}${c.settings ? ` · ${tr("настройки различаются", "settings differ", "баптаулар әртүрлі")}` : ""}`;
      conflicts.textContent = mode.value === "replace"
        ? `${summary}. ${tr("При замене прежний профиль сохранится для отката.", "Replacing keeps the previous profile for recovery.", "Ауыстырған кезде алдыңғы профиль кейін қалпына келтіру үшін сақталады.")}`
        : summary;
    } catch (error) {
      if (error.name !== "AbortError") conflicts.textContent = error.message;
    }
  });
}
async function saveSettings() {
  if (
    S.settingsGroup === "advanced" &&
    document.getElementById("settings-json")
  ) {
    try {
      S.settingsDraft = JSON.parse(
        document.getElementById("settings-json").value,
      );
    } catch (e) {
      S.settingsError = tr("Некорректный JSON: ", "Invalid JSON: ", "Жарамсыз JSON: ") + e.message;
      throw new Error(S.settingsError);
    }
  }
  if (!S.settingsDraft) return;
  const invalid = [...document.querySelectorAll("[data-setting]")].find(
    (x) => !x.checkValidity(),
  );
  if (invalid) {
    invalid.reportValidity();
    throw new Error(
      tr(
        "Исправьте ошибку в поле настроек.",
        "Correct the invalid setting field.", "Баптау өрісіндегі қатені түзетіңіз.",
      ),
    );
  }
  if (!S.mobileAccess && S.settingsGroup !== "advanced") {
    const current = await api("/settings");
    S.settingsDraft.sources = current.sources;
  }
  const saved = await api("/settings", {
    method: "PUT",
    body: S.settingsDraft,
  });
  const previousPreferences = libraryPreferences(S.config.library);
  const previousSize = pageSize();
  rememberStartupLanguage(saved.appearance.language);
  S.config = saved;
  S.settingsDraft = structuredClone(saved);
  S.settingsDirty = false;
  S.settingsError = "";
  let changed = previousSize !== pageSize();
  S.filter.limit = pageSize();
  for (const [key, value] of Object.entries(libraryPreferences(saved.library))) {
    const prior = JSON.stringify(previousPreferences[key]);
    if (prior !== JSON.stringify(value) && prior === JSON.stringify(S.filter[key] ?? "")) {
      S.filter[key] = value;
      changed = true;
    }
  }
  if (changed) {
    S.filter.offset = 0;
    libraryScroll = 0;
    catalogDirty = true;
  }
  applyAppearance();
  render();
  toast(tr("Настройки сохранены", "Settings saved", "Баптаулар сақталды"));
  await refreshOverview();
}
const comicAliasesLabel = () => tr("Варианты названий серий комиксов", "Comic series aliases", "Комикс сериялары атауларының нұсқалары");
const comicAliasLines = (rules = []) => rules.map((rule) => rule.variant + " => " + rule.series).join("\n");
function comicAliasesField(source) {
  return field(comicAliasesLabel(), `<textarea name="comic_series_aliases" rows="3">${esc(comicAliasLines(source.comic_series_aliases || []))}</textarea>`,
    tr("По одному соответствию на строке: вариант => название серии. Для подтверждения названия повторите его с обеих сторон. Обновление по именам заполнит пропуски у добавленных выпусков и уточнит названия, взятые из имён файлов.", "One pair per line: alias => series name. Repeat a name on both sides to confirm it. Applying filenames fills gaps in existing issues and updates series names inferred from filenames.", "Әр жолға бір сәйкестік жазыңыз: нұсқа => серия атауы. Атауды растау үшін оны екі жаққа да жазыңыз. Файл атаулары бойынша жаңарту қосылған шығарылымдардағы бос мәліметтерді толтырады және файл атауларынан алынған серия атауларын нақтылайды."));
}
function parseComicAliasLines(text) {
  return String(text || "").split(/\r?\n/).map((line) => line.trim()).filter(Boolean).map((line) => {
    const separator = line.indexOf("=>");
    return { variant: separator < 0 ? line : line.slice(0, separator).trim(), series: separator < 0 ? "" : line.slice(separator + 2).trim() };
  });
}
function sourceComicAliasesForm(source) {
  if (!source?.comic_alias_access) return;
  const id = `data-id="${esc(source.id)}"`;
  const scan = source.enabled ? btn("scan-source-comic-aliases", tr("Обновить по именам файлов", "Apply to filenames", "Файл атаулары бойынша жаңарту"), "refresh", "outline", id) : "";
  showModal(comicAliasesLabel(), source.name, `<div class="stack">${comicAliasesField(source)}${scan}</div>`, async (data) => {
    await api(`/sources/${encodeURIComponent(source.id)}/comic-aliases`, {
      method: "PUT", body: { comic_series_aliases: parseComicAliasLines(data.get("comic_series_aliases")) },
    });
    await refreshOverview();
    toast(tr("Варианты серий сохранены", "Series aliases saved", "Серия атауларының нұсқалары сақталды"));
  });
}
function sourceForm(source = {}) {
  let reviewed;
  const payloadFor = (data) => ({
    id: source.id,
    name: String(data.get("name") || "").trim(),
    kind: source.kind || data.get("kind"),
    path: String(data.get("path") || "").trim(),
    archive_root: String(data.get("archive_root") || "").trim(),
    url: String(data.get("url") || "").trim(),
    enabled: data.has("enabled"),
    recursive: data.has("recursive"),
    include_deleted: data.has("include_deleted"),
    maintain_inpx: data.has("maintain_inpx"),
    comic_series_aliases: parseComicAliasLines(data.get("comic_series_aliases")),
    extensions: String(data.get("extensions") || "").split(/[,\s]+/).filter(Boolean).map((extension) => extension.replace(/^\./, "")),
    max_pages: Math.max(1, Number(data.get("max_pages")) || 10),
  });
  const moved = (payload) => payload.path !== (source.path || "") || payload.archive_root !== (source.archive_root || "");
  const maintainedIndexes = `<div class="full" data-source-files hidden>
    <label class="check"><input type="checkbox" name="maintain_inpx" aria-describedby="maintain-inpx-hint" ${source.maintain_inpx ? "checked" : ""}><span>${esc(tr("Обновлять индексы INPX автоматически", "Keep INPX indexes up to date", "INPX индекстерін автоматты түрде жаңарту"))}</span></label>
    <small id="maintain-inpx-hint" class="muted">${esc(tr("Для папки книг. Два файла, books.inpx и comics.inpx, сохраняются в профиле Foliowake.", "For a book folder. Foliowake saves books.inpx and comics.inpx in its profile.", "Кітаптар бумасы үшін. Foliowake books.inpx және comics.inpx файлдарын өз профилінде сақтайды."))}</small>
    ${comicAliasesField(source)}
  </div>`;
  showModal(
    source.id
      ? tr("Изменить источник", "Edit source", "Дереккөзді өзгерту")
      : tr("Подключить коллекцию", "Connect a collection", "Жинақты қосу"),
    tr(
      "Файлы останутся на своих местах. Каталог станет доступен во время обработки.",
      "Your files stay where they are. The catalog becomes available during indexing.", "Файлдарыңыз өз орындарында қалады. Каталог индекстеу кезінде қолжетімді болады.",
    ),
    `<div class="form-grid">${field(tr("Название", "Name", "Атауы"), input("name", source.name || "", "text", 'required placeholder="' + esc(tr("Моя библиотека", "My library", "Менің кітапханам")) + '"'))}${field(tr("Тип источника", "Source type", "Дереккөз түрі"), `<select name="kind" id="source-kind" ${source.id ? "disabled" : ""}>${source.id ? "" : option("auto", tr("Определить автоматически", "Detect automatically", "Автоматты түрде анықтау"), "auto")}${option("inpx", "ZIP + INPX", source.kind)}${option("files", tr("Папка с книгами", "Book folder", "Кітаптар бумасы"), source.kind)}${option("opds", tr("Каталог OPDS", "OPDS catalog", "OPDS каталогы"), source.kind)}</select>`)}<div class="full" data-source-local>${field(tr("Путь к папке или файлу INPX", "Folder or INPX file path", "Бума немесе INPX файлының жолы"), input("path", source.path || "", "text", 'placeholder="/Users/alex/Books"'), tr("Абсолютный путь на компьютере, где запущено приложение.", "Absolute path on the computer running Foliowake.", "Foliowake іске қосылған компьютердегі абсолютті жол."))}</div><div class="full" data-source-inpx>${field(tr("Папка с ZIP-архивами", "ZIP archive folder", "ZIP мұрағаттары бумасы"), input("archive_root", source.archive_root || "", "text", 'placeholder="/Users/alex/Books/archives"'), tr("Оставьте пустым, если архивы находятся рядом с INPX.", "Leave empty if archives are next to the INPX file.", "Мұрағаттар INPX файлының жанында болса, бос қалдырыңыз."))}</div><div class="full" data-source-opds>${field(tr("Адрес каталога", "Catalog URL", "Каталог мекенжайы"), input("url", source.url || "", "url", 'placeholder="https://example.org/opds"'))}</div><label class="check"><input type="checkbox" name="enabled" ${source.enabled !== false ? "checked" : ""}><span>${esc(tr("Источник включён", "Source enabled", "Дереккөз қосулы"))}</span></label><label class="check" data-source-local><input type="checkbox" name="recursive" ${source.recursive !== false ? "checked" : ""}><span>${esc(tr("Включая вложенные папки", "Include subfolders", "Ішкі бумаларды қоса"))}</span></label>${maintainedIndexes}<label class="check full"><input type="checkbox" name="include_deleted" ${source.include_deleted ? "checked" : ""}><span>${esc(tr("Включать записи с пометкой удаления INPX", "Include INPX entries marked as deleted", "INPX ішінде жойылған деп белгіленген жазбаларды қосу"))}</span></label><div class="full">${field(tr("Расширения файлов", "File extensions", "Файл кеңейтімдері"), input("extensions", (source.extensions || []).join(", "), "text", 'placeholder="fb2, epub, pdf, txt"'), tr("Пустое поле — все поддерживаемые форматы.", "Leave empty for all supported formats.", "Барлық қолдау көрсетілетін пішімдер үшін бос қалдырыңыз."))}</div><div data-source-opds>${field(tr("Предел страниц OPDS", "OPDS page limit", "OPDS беттерінің шегі"), input("max_pages", source.max_pages || 10, "number", 'min="1" max="1000"'))}</div></div><div class="stack"><button id="source-check" class="btn outline" type="button">${esc(tr("Проверить источник", "Preview source", "Дереккөзді тексеру"))}</button><div id="source-preview" role="status"></div></div>`,
    async (data) => {
      const payload = payloadFor(data);
      const needsReview = !source.id || moved(payload) || payload.url !== (source.url || "");
      if (needsReview && (!reviewed?.summary.can_save || reviewed.input !== JSON.stringify(payload)))
        throw new Error(tr("Сначала проверьте выбранный источник.", "Preview the selected source first.", "Алдымен таңдалған дереккөзді тексеріңіз."));
      const location = needsReview ? reviewed.summary.definition : payload;
      const definition = { ...payload, kind: location.kind, path: location.path, archive_root: location.archive_root, url: location.url };
      if (definition.maintain_inpx && needsReview && reviewed.summary.type !== "directory")
        throw new Error(tr("Для автоматического обновления INPX укажите папку.", "Choose a folder to keep INPX indexes up to date.", "INPX индекстерін автоматты түрде жаңарту үшін буманы көрсетіңіз."));
      const path = source.id ? `/sources/${encodeURIComponent(source.id)}` : "/sources";
      let result;
      if (source.id && source.kind !== "opds" && moved(payload)) {
        result = await api(path + "/rebind", { method: "POST", body: { path: definition.path, archive_root: definition.archive_root } });
        if (result.scan_error) {
          S.pendingScans.set(source.id, result.scan_error);
          if (S.view === "sources") updateSourceSection("source-cards", sourceCardsHTML());
        }
        const settings = ["name", "enabled", "recursive", "include_deleted", "extensions", "max_pages"];
        if (definition.maintain_inpx !== Boolean(result.source.maintain_inpx) ||
          JSON.stringify(definition.comic_series_aliases) !== JSON.stringify(result.source.comic_series_aliases || []) ||
          settings.some((key) => JSON.stringify(definition[key] ?? null) !== JSON.stringify(result.source[key] ?? null)))
          await api(path, { method: "PUT", body: { ...definition, path: result.source.path, archive_root: result.source.archive_root } });
        fire(loadJobs());
      } else {
        result = await api(path, { method: source.id ? "PUT" : "POST", body: definition });
      }
      await refreshOverview();
      toast(tr("Источник сохранён", "Source saved", "Дереккөз сақталды"));
      if (!source.id && definition.kind !== "opds") await startScan(result.id);
    },
    source.id ? tr("Сохранить", "Save", "Сақтау") : tr("Подключить", "Connect", "Қосылу"),
    { onCancel: () => controllers.get("source-preview")?.abort() },
  );
  const form = layer.querySelector("form");
  const check = document.getElementById("source-check");
  const output = document.getElementById("source-preview");
  form.addEventListener("input", () => {
    reviewed = undefined;
    output.replaceChildren();
    controllers.get("source-preview")?.abort();
  });
  check.addEventListener("click", async () => {
    const payload = payloadFor(new FormData(form));
    const input = JSON.stringify(payload);
    const signal = abort("source-preview");
    reviewed = undefined;
    output.textContent = tr("Проверяем источник…", "Checking source…", "Дереккөз тексерілуде…");
    try {
      const summary = await api("/sources/preview", { method: "POST", body: payload.kind === "opds" ? { ...payload, id: undefined } : payload, signal });
      if (input !== JSON.stringify(payloadFor(new FormData(form)))) return;
      reviewed = { input, summary };
      const lines = [summary.can_save ? tr("Источник проверен", "Source checked", "Дереккөз тексерілді") : tr("Требуется уточнение", "Source needs attention", "Нақтылау қажет")];
      if (summary.definition.path) lines.push(summary.definition.path);
      if (summary.checked) lines.push(`${tr("Совпало", "Matched", "Сәйкес келгені")} ${n(summary.matched)} ${tr("из", "of", "/")} ${n(summary.checked)}`);
      if (summary.archives_present || summary.archives_missing) lines.push(`${tr("Архивов найдено", "Archives found", "Табылған мұрағаттар")} ${n(summary.archives_present)} · ${tr("Отсутствует", "Missing", "Жоқ")} ${n(summary.archives_missing)}`);
      if (summary.limited) lines.push(tr("Проверена часть коллекции.", "Only part of the collection was checked.", "Жинақтың бір бөлігі тексерілді."));
      for (const warning of summary.warnings || []) lines.push(warning);
      output.textContent = lines.join(" · ");
      showComicSourceAmbiguities(output, summary, input === initialInput);
      if (!summary.can_save) for (const path of summary.inpx_candidates || []) {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "btn small outline";
        button.textContent = path;
        button.onclick = () => {
          form.elements.kind.value = "inpx";
          form.elements.path.value = path;
          updateSourceFields();
          check.click();
        };
        output.append(button);
      }
    } catch (error) {
      if (!signal.aborted) output.textContent = error.message;
    }
  });
  updateSourceFields();
  const initialInput = JSON.stringify(payloadFor(new FormData(form)));
}

function showComicSourceAmbiguities(output, summary, canEdit) {
  const issues = summary.comic_ambiguities || [];
  if (!issues.length) return;
  const box = document.createElement("section");
  box.className = "stack";
  const heading = tr("Неоднозначные имена комиксов", "Ambiguous comic filenames", "Комикс файлдарының екіұшты атаулары");
  const coverage = summary.comic_ambiguity_count > issues.length
    ? tr(`Показаны ${n(issues.length)} из ${n(summary.comic_ambiguity_count)} найденных в выборке.`, `Showing ${n(issues.length)} of ${n(summary.comic_ambiguity_count)} found in the sample.`, `Іріктемеде табылған ${n(summary.comic_ambiguity_count)} жазбаның ${n(issues.length)}-і көрсетілген.`)
    : "";
  const hint = !canEdit && issues.some((item) => item.book_id)
    ? tr("Сохраните настройки источника перед правкой выпуска.", "Save the source settings before editing an issue.", "Шығарылымды өңдемес бұрын дереккөз баптауларын сақтаңыз.")
    : tr("После индексации сведения можно уточнить в карточке выпуска.", "After indexing, you can edit the issue details.", "Индекстеуден кейін мәліметтерді шығарылым карточкасында нақтылауға болады.");
  box.innerHTML = `<h3>${esc(heading)}</h3><small>${esc([hint, coverage].filter(Boolean).join(" "))}</small><ul class="stack">${issues.map((item) => {
    const location = [item.archive, item.file].filter(Boolean).join(" → ");
    const volumes = (item.volumes || []).join(" / ");
    const reason = {
      volume_conflict: tr(`Разные номера тома (${volumes})`, `Conflicting volume numbers (${volumes})`, `Том нөмірлері әртүрлі (${volumes})`),
      issue_range: tr("Диапазон выпусков", "Issue range", "Шығарылымдар ауқымы"),
      multiple_issues: tr("Несколько номеров выпуска", "Multiple issue numbers", "Бірнеше шығарылым нөмірі"),
    }[item.reason];
    const edit = canEdit && item.book_id ? btn("edit-book-metadata", tr("Уточнить сведения", "Edit details", "Мәліметтерді нақтылау"), "edit", "small outline", `data-id="${esc(item.book_id)}" data-source-preview`) : "";
    return `<li><div>${esc(location)}</div><small>${esc(reason || "")}</small><div class="row wrap">${edit}<button type="button" class="btn ghost small" data-skip-comic>${esc(tr("Пропустить", "Skip", "Өткізіп жіберу"))}</button></div></li>`;
  }).join("")}</ul>`;
  box.addEventListener("click", (event) => {
    if (!event.target.closest("[data-skip-comic]")) return;
    const row = event.target.closest("li");
    const sibling = row.nextElementSibling || row.previousElementSibling;
    row.remove();
    if (!sibling) box.remove();
    (sibling?.querySelector("[data-skip-comic]") || document.getElementById("source-check"))?.focus();
  });
  output.append(box);
}

function updateSourceFields() {
  const type = document.getElementById("source-kind")?.value;
  if (!type) return;
  const maintainedIndexes = layer.querySelector("[data-source-files]");
  maintainedIndexes.hidden = type !== "files";
  for (const field of maintainedIndexes.querySelectorAll("input,textarea")) field.disabled = maintainedIndexes.hidden;
  layer
    .querySelectorAll("[data-source-local]")
    .forEach((el) => (el.hidden = type === "opds"));
  layer
    .querySelectorAll("[data-source-inpx]")
    .forEach((el) => (el.hidden = type !== "inpx"));
  layer
    .querySelectorAll("[data-source-opds]")
    .forEach((el) => (el.hidden = type !== "opds"));
}
function sourceCardActions(source) {
  const id = `data-id="${esc(source.id)}"`;
  if (!S.mobileAccess) return ib("source-menu", tr("Действия с источником", "Source actions", "Дереккөз әрекеттері"), "more", "", id);
  if (androidClient) return "";
  return (source.inpx_access ? ib("source-inpx", tr("Индексы INPX", "INPX indexes", "INPX индекстері"), "download", "", id) : "") +
    (source.comic_alias_access ? ib("source-comic-aliases", comicAliasesLabel(), "edit", "", id) : "");
}
function sourceCardsHTML() {
  return S.sources.length ? `<div class="cards">${S.sources.map((s) => `<article class="source-card"><div class="row"><span class="source-icon">${icon(s.kind === "opds" ? "globe" : "folder")}</span><div class="grow"><h3>${esc(s.name)}</h3><small>${esc(s.kind === "inpx" ? "ZIP + INPX" : s.kind === "opds" ? "OPDS" : tr("Папка с книгами", "Book folder", "Кітаптар бумасы"))}</small></div>${sourceCardActions(s)}</div><p class="source-path">${esc(s.kind === "opds" ? s.url : s.path)}</p>${S.pendingScans.has(s.id) ? `<div class="error-box">${esc(S.pendingScans.get(s.id))}</div>` : ""}<div class="row between"><span class="pill ${s.health === "offline" ? "warn" : s.enabled ? "blue" : ""}">${esc(!s.enabled ? tr("Отключён", "Disabled", "Өшірілген") : { online: tr("Доступен", "Available", "Қолжетімді"), offline: tr("Недоступен", "Unavailable", "Қолжетімсіз"), scanning: tr("Обновляется", "Scanning", "Индекстеліп жатыр"), unknown: tr("Не проверен", "Not checked", "Тексерілмеген") }[s.health] || tr("Включён", "Enabled", "Қосулы"))}</span>${s.kind === "opds" ? "" : btn("show-source-books", tr("Показать книги", "Show books", "Кітаптарды көрсету"), "book", "small ghost", `data-id="${esc(s.id)}"`)}${(s.kind === "opds" ? !s.enabled : S.mobileAccess) ? "" : btn(s.kind === "opds" ? "browse-opds" : "scan-source", s.kind === "opds" ? tr("Открыть каталог", "Browse catalog", "Каталогты ашу") : tr("Обновить", "Scan", "Жаңарту"), "refresh", "small outline", `data-id="${esc(s.id)}"`)}</div></article>`).join("")}</div>` : noData("folder", tr("Подключите первую коллекцию", "Connect your first collection", "Алғашқы жинақты қосыңыз"), tr("Исходные архивы и книги не нужно распаковывать вручную.", "There is no need to manually unpack your archives.", "Архивтер мен кітаптарды қолмен ашудың қажеті жоқ."), S.mobileAccess ? "" : btn("add-source", tr("Добавить источник", "Add source", "Дереккөз қосу"), "plus", "primary"));
}
function sourceRecentJobsHTML(jobs = S.jobs) {
  return jobs.slice(0, 4).map(jobHTML).join("") || `<p class="muted">${esc(tr("После подключения здесь появится ход обработки.", "Indexing activity will appear here after connecting a source.", "Дереккөзді қосқаннан кейін өңдеу барысы осында көрсетіледі."))}</p>`;
}
function sourcesHTML() {
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Всё начинается с источника", "Your books begin here", "Кітапхана дереккөзден басталады"), tr("Локальные папки, ZIP + INPX и сетевые каталоги в одной библиотеке.", "Local folders, ZIP + INPX collections and network catalogs in one library.", "Жергілікті бумалар, ZIP + INPX және желілік каталогтар бір кітапханада."), S.mobileAccess ? "" : btn("scan-all", tr("Обновить всё", "Scan all", "Барлығын жаңарту"), "refresh") + btn("import-files", tr("Импорт файлов", "Import files", "Файлдарды импорттау"), "download") + btn("add-source", tr("Добавить источник", "Add source", "Дереккөз қосу"), "plus", "primary"))}<div class="info-box" style="margin-bottom:24px">${icon("info")}<span>${esc(tr("Сначала появляется каталог. Проверка файлов и извлечение обложек выполняются отдельно. Прогресс чтения и заметки сохраняются при обновлении.", "The catalog appears first. File verification and cover extraction are separate steps. Updates preserve reading progress and notes.", "Алдымен каталог көрсетіледі. Файлдарды тексеру мен мұқабаларды алу бөлек орындалады. Жаңарту кезінде оқу орны мен жазбалар сақталады."))}</span></div><div id="source-cards">${sourceCardsHTML()}</div><div class="section-title"><h2>${esc(tr("Последние задачи", "Recent tasks", "Соңғы тапсырмалар"))}</h2>${btn("navigate", tr("Все задачи", "All tasks", "Барлық тапсырма"), "right", "small ghost", 'data-view="jobs"')}</div><div id="source-jobs">${sourceRecentJobsHTML()}</div></div></section>`;
}
function updateSourceSection(id, html) {
  const section = document.getElementById(id);
  if (!section) return;
  const focused = document.activeElement;
  section.innerHTML = html;
  if (focused && !focused.isConnected) focusRestore({ element: focused, id: focused.id });
}
function jobHTML(j, controls = !S.mobileAccess) {
  const labels = {
    queued: tr("В очереди", "Queued", "Кезекте"),
    running: tr("Выполняется", "Running", "Орындалып жатыр"),
    paused: tr("На паузе", "Paused", "Кідіртілді"),
    completed: tr("Готово", "Completed", "Аяқталды"),
    cancelled: tr("Отменено", "Cancelled", "Тоқтатылды"),
    failed: tr("Ошибка", "Failed", "Қате"),
  };
  const active = ["queued", "running", "paused"].includes(j.state),
    pct =
      j.total > 0 ? Math.round(clamp(j.processed / j.total, 0, 1) * 100) : 0;
  const title = j.title || j.kind;
  const phase = j.phase ? tr(j.phase_ru || j.phase, j.phase_en || j.phase, j.phase_kk || j.phase) : labels[j.state];
  const message = j.message || "";
  const localizedMessage = j.error || tr(message, j.message_en || message, j.message_kk || message);
  return `<article class="job"><div class="row"><span class="source-icon" style="width:34px;height:34px">${icon(j.state === "completed" ? "check" : j.state === "failed" ? "warning" : j.state === "paused" ? "pause" : "refresh")}</span><div class="grow"><h3>${esc(tr(title, j.title_en || title, j.title_kk || title))}</h3><div class="job-message">${esc(phase)}</div></div><span class="pill ${j.state === "failed" ? "warn" : ""}">${esc(labels[j.state] || j.state)}</span><div class="job-controls">${active && controls ? (j.kind === "narration-install" ? "" : ib(j.state === "paused" ? "resume-job" : "pause-job", j.state === "paused" ? tr("Продолжить", "Resume", "Жалғастыру") : tr("Пауза", "Pause", "Кідірту"), j.state === "paused" ? "play" : "pause", "", `data-id="${esc(j.id)}"`)) + ib("cancel-job", tr("Отменить задачу", "Cancel task", "Тапсырманы тоқтату"), "close", "", `data-id="${esc(j.id)}"`) : ""}</div></div>${active ? `<div class="progress-track ${!j.total ? "indeterminate" : ""}"><span style="width:${j.total ? pct : 35}%"></span></div>` : ""}<div class="row between" style="margin-top:9px"><span class="job-message">${esc(localizedMessage)}</span><small>${j.total ? `${n(j.processed)} / ${n(j.total)}` : j.processed ? n(j.processed) : ""}</small></div></article>`;
}
function jobsHTML() {
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Библиотека становится лучше", "Your library is taking shape", "Кітапхана толығып жатыр"), tr("Фоновые задачи продолжаются, пока вы ищете книги и читаете.", "Background tasks continue while you browse and read.", "Кітап іздеу мен оқу кезінде тапсырмалар фондық режимде орындала береді."), btn("refresh-jobs", tr("Обновить", "Refresh", "Жаңарту"), "refresh") + btn("navigate", tr("Источники", "Sources", "Дереккөздер"), "folder", "outline", 'data-view="sources"'))}${S.jobs.length ? S.jobs.map((job) => jobHTML(job)).join("") : noData("check", tr("Всё спокойно", "All caught up", "Барлық тапсырма аяқталды"), tr("Сейчас нет задач. Вы можете обновить источники или извлечь недостающие обложки.", "No tasks yet. Scan a source or extract missing covers.", "Қазір тапсырма жоқ. Дереккөздерді жаңартуға немесе жетіспейтін мұқабаларды алуға болады."), S.mobileAccess ? "" : btn("scan-all", tr("Обновить источники", "Scan sources", "Дереккөздерді жаңарту"), "refresh", "primary"))}</div></section>`;
}
// Появление обложек не блокирует каталог; опрашиваются только видимые базовые записи.
let lastCoverRefresh = 0,
  coverRefreshPending = false;
function visibleElement(element, viewport = null) {
  if (!element) return false;
  const rect = element.getBoundingClientRect();
  const bounds = viewport?.getBoundingClientRect() || {
    top: 0,
    left: 0,
    right: innerWidth,
    bottom: innerHeight,
  };
  return (
    rect.width > 0 &&
    rect.height > 0 &&
    rect.bottom > Math.max(0, bounds.top) &&
    rect.top < Math.min(innerHeight, bounds.bottom) &&
    rect.right > Math.max(0, bounds.left) &&
    rect.left < Math.min(innerWidth, bounds.right)
  );
}
function needsCoverRefresh(book) {
  return (
    book?.metadata_state === "basic" &&
    !(book.location?.url && !book.location?.path && !book.location?.archive) &&
    !["missing", "error", "corrupt", "offline", "unavailable"].includes(
      book.availability,
    )
  );
}
async function refreshVisibleCovers() {
  if (
    !S.config.indexing?.extract_visible_covers ||
    S.view !== "library" ||
    S.loading ||
    catalogRequests ||
    coverRefreshPending ||
    Date.now() - lastCoverRefresh < 2000
  )
    return;
  const ready = S.lanReader ? new Set([...imageCache.values()]
    .filter((cover) => cover.book && cover.metadataState && cover.metadataState !== "basic")
    .map((cover) => cover.book.id)) : null;
  const needsRefresh = (book) => needsCoverRefresh(book) && (!ready || ready.has(book.id));
  const books = new Map(S.books.map((book) => [book.id, book]));
  const viewport = document.getElementById("catalog-scroll");
  const visible = [...document.querySelectorAll("[data-book]")].some(
    (element) =>
      needsRefresh(books.get(element.dataset.book)) &&
      visibleElement(element, viewport),
  );
  const inspectorID =
    needsRefresh(S.selected) &&
    visibleElement(document.querySelector(".inspect-cover"))
      ? S.selected.id
      : "";
  if (!visible && !inspectorID) return;
  const inspectorAccount = androidClient ? androidSearchAccount() : null;
  lastCoverRefresh = Date.now();
  coverRefreshPending = true;
  try {
    if (visible) await loadBooks({ background: true });
    if (
      inspectorID &&
      (!visible || !S.books.some((book) => book.id === inspectorID))
    ) {
      const signal = abort("cover-inspector");
      const updated = await api("/books/" + encodeURIComponent(inspectorID), { signal });
      if (!signal.aborted && S.selected?.id === inspectorID && (!androidClient || inspectorAccount === androidSearchAccount())) {
        replaceBook(updated);
        const panel =
          S.view === "library" && document.querySelector(".inspector");
        if (panel) panel.outerHTML = inspectorHTML();
      }
    }
  } finally {
    coverRefreshPending = false;
  }
}
let lastImportRefresh = 0;
function scanProgress(jobs) {
  return jobs.filter((job) => job.kind === "scan" && job.state === "running")
    .map((job) => `${job.id}:${job.phase}:${job.processed}`).join("|");
}
function hasReaderFocus() {
  return S.view === "reader" && !!S.reader?.session && document.visibilityState === "visible" && document.hasFocus();
}
async function loadJobs() {
  if (!serverVisible() || S.lanReader) return;
  const result = await api("/jobs", { activity: hasReaderFocus() ? "reading" : undefined });
  const previousJobs = S.jobs;
  const beforeProgress = scanProgress(previousJobs);
  const previous = new Map(previousJobs.map((job) => [job.id, job.state]));
  S.jobs = result.items || [];
  refreshINPXJobCards(previousJobs);
  const currentProgress = scanProgress(S.jobs);
  if (S.view === "jobs") render();
  else {
    if (S.view === "sources") {
      const recent = sourceRecentJobsHTML();
      if (recent !== sourceRecentJobsHTML(previousJobs)) updateSourceSection("source-jobs", recent);
    }
    paintActivityBell();
  }
  if (S.jobs.some((job) =>
    ["completed", "failed", "cancelled"].includes(job.state) && previous.get(job.id) !== job.state,
  )) {
    fire(refreshImportedBook());
    catalogDirty = true;
    if (S.view !== "home" || S.sidebar) fire(refreshOverview());
    if (S.view === "library") await loadBooks({ background: true });
    if (S.view === "text-search") await loadTextSearch({ background: true });
    if (S.view === "metadata") await loadMetadataBooks();
  } else if (
    S.view === "library" &&
    !S.loading &&
    currentProgress &&
    beforeProgress !== currentProgress &&
    Date.now() - lastImportRefresh > 2000
  ) {
    lastImportRefresh = Date.now();
    fire(loadBooks({ background: true }));
  }
}
async function startScan(id, route = "scan") {
  await api(`/sources/${encodeURIComponent(id)}/${route}`, {
    method: "POST",
    body: {},
  });
  if (S.pendingScans.delete(id) && S.view === "sources") updateSourceSection("source-cards", sourceCardsHTML());
  toast(
    tr(
      "Обновление запущено. Каталог остаётся доступен.",
      "Scanning started. Your catalog remains available.",
      "Индекстеу басталды. Каталог қолжетімді.",
    ),
  );
  await loadJobs();
}

const textSearchPageSize = 30;
const directoryPageSize = 30;
function directoryHTML(view) {
  const directory = S[view];
  const tabs = `<div class="segmented">${["authors", "series"].map((name) => btn("navigate", viewLabel(name), "", name === view ? "active" : "ghost", `data-view="${name}" ${name === view ? 'aria-current="page"' : ""}`)).join("")}</div>`;
  const list = directory.items.map((item, i) => {
    const comic = isComicSeriesGroup(item.series_group);
    const group = comic ? [comicVolumeLabel(item.volume), item.publisher, item.language, item.example_title].filter(Boolean).join(" · ")
      : [item.author, item.language].filter(Boolean).join(" · ");
    const count = comic
      ? `${n(item.count)} ${tr({ one: "выпуск", few: "выпуска" }[russianBookCount.select(item.count)] || "выпусков", item.count === 1 ? "issue" : "issues", "шығарылым")}`
      : bookCountLabel(item.count);
    return `<article class="directory-row panel row wrap">${btn("directory-open", item.name, view === "authors" ? "user" : "book", "ghost", `data-index="${i}"`)}${view === "series" ? `<span>${esc(group)}</span>` : btn("directory-author-series", tr("Серии автора", "Author’s series", "Автордың сериялары"), "layers", "small outline", `data-index="${i}"`)}<span class="muted">${esc(count)}</span></article>`;
  }).join("");
  return `<section class="page"><div class="page-inner">${sectionTitle(viewLabel(view), "", tabs)}${directory.author ? `<div class="row wrap"><span>${esc(directory.author)}</span>${btn("directory-all-series", tr("Все серии", "All series", "Барлық серия"), "close", "small ghost")}</div>` : ""}<form class="row" id="directory-form"><input id="directory-query" class="grow" type="search" name="q" value="${esc(directory.draft ?? directory.query)}" aria-label="${esc(view === "authors" ? tr("Имя автора", "Author name", "Автордың аты") : tr("Название серии", "Series name", "Серия атауы"))}" maxlength="2048"><button class="btn primary" type="submit">${esc(tr("Найти", "Search", "Іздеу"))}</button></form>${S.config.library.languages?.length && (directory.allLanguages || (!list && !directory.loading && !directory.error)) ? `<div class="row wrap" style="margin:10px 0">${btn("directory-toggle-language", directory.allLanguages ? tr("Вернуть мои языки", "Use preferred languages", "Таңдаулы тілдеріме қайту") : tr("Показать все языки", "Show all languages", "Барлық тілдерді көрсету"), "globe", "small outline")}</div>` : ""}${directory.error ? `<div class="error-box">${esc(directory.error)} ${btn("directory-retry", tr("Повторить", "Retry", "Қайталау"))}</div>` : directory.loading ? `<p role="status">${esc(tr("Загрузка…", "Loading…", "Жүктелуде…"))}</p>` : `<div class="stack">${list || `<p>${esc(tr("Совпадений нет.", "No matches.", "Сәйкестік табылмады."))}</p>`}</div>`}${directory.total > directoryPageSize ? `<div class="pagination">${btn("directory-page", tr("Назад", "Previous", "Артқа"), "left", "small", directory.offset === 0 ? "disabled" : 'data-delta="-1"')}${n(directory.offset + 1)}–${n(Math.min(directory.total, directory.offset + directoryPageSize))} / ${n(directory.total)}${btn("directory-page", tr("Далее", "Next", "Келесі"), "right", "small", directory.offset + directoryPageSize >= directory.total ? "disabled" : 'data-delta="1"')}</div>` : ""}</div></section>`;
}

async function loadDirectory(view) {
  const directory = S[view];
  const signal = abort("directory-" + view);
  directory.loading = true;
  directory.error = "";
  if (S.view === view) render();
  try {
    const inherited = libraryPreferences(S.config.library);
    if (directory.allLanguages) inherited.language = [];
    const page = await api(`/${view}?` + queryString({ ...inherited, q: directory.query, author: directory.author, offset: directory.offset, limit: directoryPageSize }), { signal });
    directory.items = page.items || [];
    directory.total = page.total || 0;
  } catch (error) {
    if (!signal.aborted) directory.error = error.message;
  } finally {
    if (!signal.aborted) {
      directory.loading = false;
      if (S.view === view) render();
    }
  }
}

const seriesOrderPageSize = 36;
const isComicSeriesGroup = (group) => !!group && group !== "books";
const comicVolumeLabel = (volume) => volume ? `${tr("Том", "Volume", "Том")} ${volume}` : tr("Том не указан", "No volume listed", "Том көрсетілмеген");

function seriesScope(book) {
  const metadata = book.metadata || {};
  const group = book.series_group || (isComicFormat(book.format) ? "" : "books");
  return { name: metadata.series || "", author: isComicSeriesGroup(group) ? "" : metadata.authors?.[0] || "", language: metadata.language || "",
    group, volume: metadata.series_volume || "", publisher: metadata.publisher || "",
    device: androidClient && !!book.device_book };
}

function seriesOrderAttrs(book, device) {
  const scope = seriesScope(book);
  return `data-series="${esc(scope.name)}" data-author="${esc(scope.author)}" data-language="${esc(scope.language)}" data-series-group="${esc(scope.group)}" data-volume="${esc(scope.volume)}" data-publisher="${esc(scope.publisher)}" data-discovery-device="${device ?? scope.device}"`;
}

function seriesOrderHash(scope) {
  const params = new URLSearchParams({ name: scope.name, author: scope.author, lang: scope.language });
  if (scope.allAuthors && !isComicSeriesGroup(scope.group)) params.set("all_authors", "1");
  if (scope.device) params.set("device", "1");
  if (scope.group) params.set("group", scope.group);
  if (scope.volume) params.set("volume", scope.volume);
  if (scope.publisher && isComicSeriesGroup(scope.group)) params.set("publisher", scope.publisher);
  return "#series-order?" + params;
}

function seriesOrderFromHash(hash) {
  if (!hash.startsWith("#series-order?")) return null;
  const params = new URLSearchParams(hash.slice("#series-order?".length));
  const name = params.get("name");
  if (!name?.trim() || name.length > 2048) return null;
  return { name, author: params.get("author") || "", language: params.get("lang") || "", allAuthors: params.get("all_authors") === "1",
    group: params.get("group") || "", volume: params.get("volume") || "", publisher: params.get("publisher") || "",
    device: androidClient && params.get("device") === "1" };
}

function prepareSeriesOrder(scope, back = "series") {
  if (S.seriesOrder && seriesOrderHash(S.seriesOrder.scope) === seriesOrderHash(scope)) return;
  S.seriesOrder = { scope, back, offset: 0, page: null, error: "" };
}

function openSeriesOrder(scope) {
  if (!scope.name) return;
  const back = S.view === "series-order" ? S.seriesOrder?.back : S.view === "library" ? "library" : "series";
  prepareSeriesOrder(scope, back);
  return navigate("series-order");
}

async function loadSeriesOrder(offset = S.seriesOrder?.offset || 0) {
  const order = S.seriesOrder;
  if (!order) return;
  const { scope } = order;
  const params = new URLSearchParams({ series: scope.name, limit: seriesOrderPageSize, offset });
  if (scope.group) params.set("series_group", scope.group);
  if (!scope.allAuthors && !isComicSeriesGroup(scope.group)) params.set("series_author", scope.author);
  if (scope.language) params.set("series_language", scope.language);
  const preferences = libraryPreferences(S.config.library);
  if (preferences.availability) params.set("availability", preferences.availability);
  if (preferences.include_deleted) params.set("include_deleted", "true");
  order.offset = offset;
  order.error = "";
  order.loading = true;
  const signal = abort("series-order");
  if (S.view === "series-order") render();
  try {
    order.page = scope.device ? await discoveryDeviceRequest("/android/series/order?" + params, signal) : await api("/series/order?" + params, { signal });
  } catch (error) {
    if (!signal.aborted) order.error = error.message;
  } finally {
    if (!signal.aborted) {
      order.loading = false;
      if (S.view === "series-order" && order === S.seriesOrder) render();
    }
  }
}

function seriesEntryLabel(book) {
  const metadata = book.metadata || {};
  if (isComicFormat(book.format)) {
    return comicSeriesParts(metadata).join(" · ") || tr("Номер выпуска не указан", "No issue number", "Шығарылым нөмірі көрсетілмеген");
  }
  const label = metadata.series_index > 0 ? n(metadata.series_index) : metadata.series_number;
  return label ? `${tr("Том", "Volume", "Том")} ${label}` : tr("Номер не указан", "No volume number", "Нөмірі көрсетілмеген");
}

function seriesOrderHTML() {
  const order = S.seriesOrder;
  if (!order) return directoryHTML("series");
  const { scope, page } = order;
  const comic = isComicSeriesGroup(scope.group);
  const back = order.back === "library" ? tr("К библиотеке", "Back to library", "Кітапханаға") : tr("Все серии", "All series", "Барлық сериялар");
  const links = btn("navigate", back, "left", "outline", `data-view="${order.back}"`) +
    (!comic && (scope.author || !scope.allAuthors) ? btn("series-order-authors", scope.allAuthors
      ? tr("Выбранный автор", "Selected author", "Таңдалған автор") : tr("Все авторы серии", "All authors in this series", "Серияның барлық авторлары"), "user", "outline",
      `aria-pressed="${!!scope.allAuthors}"`) : "") +
    btn("series-order-library", tr("Открыть в библиотеке", "Open in library", "Кітапханада ашу"), "book", "ghost");
  const scopeLabel = [scope.device ? tr("На устройстве", "On this device", "Құрылғыда") : "", comic ? comicVolumeLabel(scope.volume) : scope.allAuthors ? tr("Все авторы", "All authors", "Барлық авторлар") : scope.author, comic ? scope.publisher : "",
    scope.language?.toUpperCase()].filter(Boolean).join(" · ");
  const header = sectionTitle(scope.name, scopeLabel, links);
  let body;
  if (order.error) {
    body = `<div class="error-box" role="alert">${esc(order.error)} ${btn("series-order-page", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline", 'data-delta="0"')}</div>`;
  } else if (order.loading || !page) {
    body = `<p role="status">${esc(tr("Загрузка…", "Loading…", "Жүктелуде…"))}</p>`;
  } else {
    const start = page.start;
    const repeated = new Set(page.repeated_numbers || []);
    const read = (book, startHere = false) => {
      if (book.index_deleted || book.index_present === false || ["missing", "corrupt", "error"].includes(book.availability))
        return `<span class="muted">${esc(statusText(book))}</span>`;
      return btn("open-book", startHere ? tr("Начать с этой книги", "Start here", "Осы кітаптан бастау")
        : progress(book) ? tr("Продолжить", "Continue", "Жалғастыру") : tr("Читать", "Read", "Оқу"), "play",
        startHere ? "primary" : "small outline", `data-id="${esc(book.id)}"`);
    };
    const startDescription = start?.availability === "unknown"
      ? tr("Файл ещё не проверен.", "The file is unverified.", "Файл әлі тексерілген жоқ.")
      : isComicFormat(start?.format)
        ? tr("Первый доступный пронумерованный выпуск в этой выдаче.", "First available numbered issue in these results.", "Осы тізімдегі нөмірі бар алғашқы қолжетімді шығарылым.")
        : tr("Первый доступный пронумерованный том в этой выдаче.", "First available numbered volume in these results.", "Осы тізімдегі нөмірі бар алғашқы қолжетімді том.");
    const suggestion = start ? `<section class="panel series-order-start">
      <img src="${cover(start)}" alt="" loading="lazy">
      <div><h2>${esc(tr("С чего начать", "Where to start", "Неден бастау керек"))}</h2>
      <strong>${esc(bookTitle(start))}</strong>
      <p class="muted">${esc(seriesEntryLabel(start))} · ${esc(startDescription)}</p>
      ${read(start, true)}</div></section>` : page.total ? `<p class="muted">${esc(tr("Каталожных номеров недостаточно, чтобы предложить, с чего начать.", "There are not enough catalog numbers to suggest where to start.", "Неден бастау керегін ұсыну үшін каталогтағы нөмірлер жеткіліксіз."))}</p>` : "";
    const items = (page.items || []).map((book) => `<li class="series-order-book panel">
      <img src="${cover(book)}" alt="" loading="lazy" decoding="async">
      <div><span class="muted">${esc(seriesEntryLabel(book))}</span>
      <h3>${esc(bookTitle(book))}</h3><p>${esc(bookAuthors(book))}</p>
      ${repeated.has(book.metadata?.series_index) ? `<small class="muted">${esc(tr("У этого номера несколько записей", "Several entries share this volume number", "Бұл нөмірге бірнеше жазба сәйкес келеді"))}</small>` : ""}</div>
      <div class="row wrap series-order-actions">${read(book)}${!S.mobileAccess ? ib("edit-book-metadata", isComicFormat(book.format)
        ? tr("Изменить сведения о выпуске", "Edit issue details", "Шығарылым мәліметтерін өзгерту")
        : tr("Изменить сведения о томе", "Edit volume details", "Том мәліметтерін өзгерту"),
        "edit", "", `data-id="${esc(book.id)}"`) : ""}</div></li>`).join("");
    const previous = order.offset > 0;
    const next = order.offset + seriesOrderPageSize < page.total;
    const pagination = previous || next ? `<div class="pagination">
      ${btn("series-order-page", tr("Назад", "Previous", "Артқа"), "left", "small outline", previous ? 'data-delta="-1"' : "disabled")}
      <span>${n(order.offset + 1)}–${n(Math.min(order.offset + seriesOrderPageSize, page.total))} / ${n(page.total)}</span>
      ${btn("series-order-page", tr("Далее", "Next", "Келесі"), "right", "small outline", next ? 'data-delta="1"' : "disabled")}</div>` : "";
    body = items ? `${suggestion}<section><h2>${esc(tr("Порядок по данным каталога", "Order in this catalog", "Каталог бойынша реті"))}</h2>
      <ul class="series-order-list">${items}</ul>${pagination}</section>` : `<p>${esc(tr("Книги серии не найдены.", "This series has no matching books.", "Серия кітаптары табылмады."))}</p>`;
  }
  return `<section class="page"><div class="page-inner stack series-order-view">${header}${body}</div></section>`;
}

function openDirectoryBooks(view, item) {
  const language = S[view].allLanguages ? { language: [] } : {};
  return openCatalogScope(view === "authors" ? { ...language, author: item.name, sort: "title" }
    : { ...language, series: item.name, series_group: item.series_group, series_language: item.language, sort: "series",
      series_author: isComicSeriesGroup(item.series_group) ? undefined : item.author || "", ...(item.device ? { device: true } : {}) });
}
function openCatalogScope(scope) {
  S.filter = {
    ...libraryPreferences(S.config.library),
    q: "", genre: [], format: [], offset: 0, sort: "added",
    ...scope,
  };
  S.librarySection = "all";
  if (S.view !== "library") {
    controllers.get("books")?.abort();
    S.loading = false;
    S.books = [];
    S.total = 0;
    catalogPageKey = "";
  }
  S.selectedIDs.clear();
  S.selected = null;
  libraryScroll = 0;
  libraryFocus = "";
  catalogDirty = true;
  return S.view === "library" ? loadBooks() : navigate("library");
}

function textSearchHTML() {
  const s = S.textSearch;
  const scope = `<div class="segmented" aria-label="${esc(tr("Область поиска", "Search scope", "Іздеу ауқымы"))}">${btn("navigate", tr("Книги", "Books", "Кітаптар"), "book", "", 'data-view="library"')}${btn("navigate", tr("Текст", "Text", "Мәтін"), "file", "active", 'data-view="text-search" aria-current="page"')}${btn("navigate", tr("Заметки", "Notes", "Жазбалар"), "notes", "", 'data-view="notes"')}</div>`;
  const sources = S.sources.filter((source) => ["files", "inpx"].includes(source.kind));
  const chooseSource = `<select id="text-search-source" aria-label="${esc(tr("Источник", "Source", "Дереккөз"))}">${option("", tr("Все источники", "All sources", "Барлық дереккөздер"), s.source)}${sources.map((source) => option(source.id, source.name, s.source)).join("")}</select>`;
  const chooseShelf = S.collections.length ? `<select id="text-search-collection" aria-label="${esc(tr("Полка", "Shelf", "Сөре"))}">${option("", tr("Все полки", "All shelves", "Барлық сөрелер"), s.collection)}${S.collections.map((collection) => option(collection.id, collection.name, s.collection)).join("")}</select>` : "";
  const index = !S.mobileAccess && s.coverage && s.coverage.unindexed > 0 && (s.source || s.collection)
    ? btn("text-index", tr("Индексировать тексты", "Index book text", "Кітап мәтіндерін индекстеу"), "refresh", "outline")
    : "";
  const coverage = s.coverage ? `${tr("Обработано", "Processed", "Өңделді")} ${n(s.coverage.indexed + s.coverage.no_text)} ${tr("из", "of", "ішінен")} ${n(s.coverage.eligible)} · ${tr("Нет текста", "No text", "Мәтін жоқ")} ${n(s.coverage.no_text)}` : "";
  const results = s.items.map((item, i) => `<article class="panel"><h2>${btn("text-search-open", item.title, "book", "ghost", `data-index="${i}"`)}</h2><p>${esc(item.excerpt)}</p><small>${esc(item.position.page ? `${tr("Страница", "Page", "Бет")} ${item.position.page}` : `${tr("Глава", "Chapter", "Тарау")} ${item.position.chapter + 1}`)}</small></article>`).join("");
  const notes = s.notes.map((note) => `<article class="panel"><h3>${btn("goto-annotation", note.title || note.book_title, "notes", "ghost", `data-id="${esc(note.id)}"`)}</h3><p>${esc(note.text)}</p><small>${esc(note.book_title)}</small></article>`).join("");
  const noteResults = s.collection && s.query ? `<div class="stack"><h2>${esc(tr("Заметки на полке", "Shelf notes", "Сөредегі жазбалар"))}</h2>${notes || `<p>${esc(tr("В заметках совпадений нет.", "No matches in notes.", "Жазбаларда сәйкестік табылмады."))}</p>`}</div>` : "";
  return `<section class="page"><div class="page-inner">${sectionTitle(viewLabel("text-search"), "", scope)}<div class="row wrap">${chooseSource}${chooseShelf}${index}</div><div role="status" class="muted">${esc(coverage)}</div><form class="row" id="text-search-form"><input id="text-search-query" class="grow" type="search" name="q" value="${esc(s.draft ?? s.query)}" aria-label="${esc(s.collection ? tr("Тексты и заметки полки", "Shelf text and notes", "Сөредегі мәтіндер мен жазбалар") : tr("Текст всех книг", "Book text", "Барлық кітаптың мәтіні"))}" maxlength="2048"><button class="btn primary" type="submit">${esc(tr("Найти", "Search", "Іздеу"))}</button></form>${s.error ? `<div class="error-box">${esc(s.error)} ${btn("text-search-retry", tr("Повторить", "Retry", "Қайталау"))}</div>` : s.loading ? `<div role="status">${esc(tr("Загрузка…", "Loading…", "Жүктеліп жатыр…"))}</div>` : `<div class="stack">${results || (s.query ? `<p>${esc(tr("В индексированных текстах совпадений нет.", "No matches in the indexed text.", "Индекстелген мәтіндерде сәйкестік табылмады."))}</p>` : "")}${noteResults}</div>`}${s.total > textSearchPageSize ? `<div class="pagination">${btn("text-search-page", tr("Назад", "Previous", "Артқа"), "left", "small", s.offset === 0 ? "disabled" : 'data-delta="-1"')}${n(s.offset + 1)}–${n(Math.min(s.total, s.offset + textSearchPageSize))} / ${n(s.total)}${btn("text-search-page", tr("Далее", "Next", "Келесі"), "right", "small", s.offset + textSearchPageSize >= s.total ? "disabled" : 'data-delta="1"')}</div>` : ""}</div></section>`;
}

function selectTextSearchScope(source, collection) {
  Object.assign(S.textSearch, { source, collection, offset: 0, coverage: null });
  return S.view === "text-search" ? loadTextSearch() : navigate("text-search");
}

async function loadTextSearch({ background = false } = {}) {
  const s = S.textSearch;
  const signal = abort("text-search");
  const scope = { source_id: s.source, collection_id: s.collection };
  const query = new URLSearchParams({ ...scope, q: s.query, limit: textSearchPageSize, offset: s.offset });
  const noteQuery = new URLSearchParams({ collection_id: s.collection, q: s.query, kind: "note" });
  s.loading = true;
  s.error = "";
  if (S.view === "text-search") render();
  try {
    const [coverage, hits, notes] = await Promise.all([
      api("/text-index?" + new URLSearchParams(scope), { signal }),
      s.query ? api("/text-search?" + query, { signal, activity: background ? "background" : undefined }) : { items: [], total: 0 },
      s.query && s.collection ? api("/annotations?" + noteQuery, { signal }) : { items: [] },
    ]);
    if (signal.aborted) return;
    if (scope.collection_id && (coverage.collection_id !== scope.collection_id ||
      (s.query && (hits.collection_id !== scope.collection_id || notes.collection_id !== scope.collection_id)))) {
      throw new Error(tr("Сервер не подтвердил поиск в этой полке.", "The server did not confirm the selected shelf for this search.", "Сервер осы сөредегі іздеуді растамады."));
    }
    s.coverage = coverage;
    s.items = hits.items || [];
    s.notes = notes.items || [];
    s.total = hits.total || 0;
  } catch (error) {
    if (!signal.aborted) s.error = error.message;
  } finally {
    if (!signal.aborted) {
      s.loading = false;
      if (S.view === "text-search") render();
    }
  }
}
async function collectionForm(c = {}) {
  if (!androidClient && S.facets.total == null) {
    const view = S.view;
    await refreshFacets();
    if (S.view !== view) return;
  }
  const { rules, sort, ...retained } = parseQuery(c.query || "");
  for (const key of ["limit", "offset"]) delete retained[key];
  if (retained.include_deleted === "false") delete retained.include_deleted;
  const facets = (items) => items.filter((item) => item.value).map((item) => [item.value, item.label || item.value]);
  const formats = [...new Set(["fb2", "epub", "mobi", "pdf", "txt", ...S.facets.formats.map((item) => item.value).filter(Boolean)])];
  const choices = {
    language: facets(S.facets.languages),
    genre: genreChoices(),
    format: formats.map((format) => [format, format.toUpperCase()]),
    status: ["unread", "reading", "planned", "finished"].map((status) => [status, stateLabel(status)]),
    source_id: S.sources.map((source) => [source.id, source.name]),
    collection_id: S.collections.map((shelf) => [shelf.id, shelf.name]),
    availability: [["present", tr("Файл доступен", "Available", "Файл қолжетімді")], ["missing", tr("Файл отсутствует", "Missing", "Файл жоқ")], ["unknown", tr("Не проверено", "Unverified", "Тексерілмеген")], ["offline", tr("Источник отключён", "Source offline", "Дереккөз ажыратылған")]],
  };
  const retainedLabels = {
    q: tr("Поиск", "Search", "Іздеу"), language: tr("Язык", "Language", "Тіл"), genre: tr("Жанр", "Genre", "Жанр"),
    format: tr("Формат", "Format", "Пішім"), status: tr("Статус", "Status", "Күйі"), source_id: tr("Источник", "Source", "Дереккөз"),
    collection_id: tr("Полка", "Shelf", "Сөре"), availability: tr("Доступность", "Availability", "Қолжетімділігі"),
    author: tr("Автор", "Author", "Автор"), series: tr("Серия", "Series", "Серия"), series_author: tr("Автор серии", "Series author", "Серия авторы"),
    series_language: tr("Язык серии", "Series language", "Серия тілі"), favorite: tr("Избранное", "Favorite", "Таңдаулылар"),
    include_deleted: tr("Включая исключённые в INPX", "Include excluded books", "INPX тізімінен алынып тасталған кітаптарды қосу"), index_deleted: tr("Исключена в INPX", "Excluded in INPX", "INPX тізімінен алынып тасталған"),
  };
  const labelValue = (key, value) => key === "genre" ? `«${genreLabel(value)}»` : `«${choices[key]?.find(([id]) => id === value)?.[1] ?? (value === "true" ? tr("Да", "Yes", "Иә") : value === "false" ? tr("Нет", "No", "Жоқ") : value || tr("Не указан", "Unspecified", "Көрсетілмеген"))}»`;
  const sorts = [["added", tr("Недавно добавленные", "Recently added", "Жақында қосылғандар")], ["title", tr("По названию", "Title", "Атауы бойынша")], ["author", tr("По автору", "Author", "Авторы бойынша")], ["progress", tr("По прогрессу", "Reading progress", "Оқу барысы бойынша")], ["series", tr("Порядок серии", "Series order", "Сериядағы рет")], ["recent", tr("По недавнему чтению", "Recently read", "Соңғы оқылғандар")]];
  let readRules;
  const buildQuery = (data) => queryString({ ...retained, sort: data.get("sort"), rules: data.has("use-rules") ? readRules() : undefined }, false);
  showModal(c.id ? tr("Изменить коллекцию", "Edit collection", "Жинақты өзгерту") : tr("Новая коллекция", "New collection", "Жаңа жинақ"), null,
    `<div class="stack">
      ${field(tr("Название", "Name", "Атауы"), input("name", c.name || "", "text", 'required maxlength="120"'))}
      ${field(tr("Описание", "Description", "Сипаттамасы"), `<textarea name="description" rows="2">${esc(c.description || "")}</textarea>`)}
      <fieldset class="collection-types"><legend>${esc(tr("Тип коллекции", "Collection type", "Жинақ түрі"))}</legend>
        <label class="check"><input type="radio" name="type" value="manual" ${c.query ? "" : "checked"}><span>${esc(tr("Обычная полка", "Regular shelf", "Кәдімгі сөре"))}</span></label>
        <label class="check"><input type="radio" name="type" value="smart" ${c.query ? "checked" : ""}><span>${esc(tr("Умная коллекция", "Smart collection", "Ақылды жинақ"))}</span></label>
      </fieldset>
      <section id="collection-conditions" class="stack" ${c.query ? "" : "hidden"}>
        <p class="muted">${esc(tr("Например, условие «Формат равен EPUB» автоматически добавляет книги этого формата.", "For example, the rule ‘Format equals EPUB’ automatically includes books in that format.", "Мысалы, «Пішімі EPUB-қа тең» шарты осы пішімдегі кітаптарды автоматты түрде қосады."))}</p>
        <div class="row wrap" id="collection-retained"></div>
        <label class="check"><input type="checkbox" name="use-rules" id="collection-use-rules" ${rules || !c.query ? "checked" : ""}><span>${esc(tr("Подбирать по условиям", "Match by rules", "Шарттар бойынша таңдау"))}</span></label>
        <div id="collection-rules"></div>
        ${field(tr("Сортировка", "Sort", "Сұрыптау"), `<select name="sort">${sorts.map(([id, label]) => option(id, label, sort || "added")).join("")}</select>`)}
        <div class="row wrap catalog-rule-preview"><button id="collection-preview" class="btn outline" type="button">${esc(androidClient ? tr("Предпросмотр на устройстве", "Preview on device", "Құрылғыда алдын ала қарау") : tr("Предпросмотр выдачи", "Preview results", "Нәтижелерді алдын ала қарау"))}</button><span id="collection-result" role="status"></span></div>
      </section>
    </div>`, async (data) => {
      const auth = collectionsAccount();
      const saved = await api(c.id ? `/collections/${encodeURIComponent(c.id)}` : "/collections", {
        method: c.id ? "PATCH" : "POST",
        body: { name: String(data.get("name")).trim(), description: String(data.get("description") || ""), query: data.get("type") === "smart" ? buildQuery(data) : "" },
      });
      if (auth !== collectionsAccount()) return;
      collectionsVersion++;
      controllers.get("collection-preview")?.abort();
      S.collections = [...S.collections.filter((collection) => collection.id !== saved.id), saved]
        .sort((first, second) => first.name.localeCompare(second.name));
      updateCollectionsView();
      void refreshCollections();
      const message = androidClient && saved.sync_pending ? tr("Сохранено на устройстве", "Saved on this device", "Құрылғыда сақталды") : tr("Коллекция сохранена", "Collection saved", "Жинақ сақталды");
      toast(message, "success", () => openSavedCollection(S.collections.find((collection) => collection.id === saved.id) || saved),
        tr("Открыть коллекцию", "Open collection", "Жинақты ашу"));
    }, undefined, { wide: true, className: "catalog-filter-modal", onCancel: () => controllers.get("collection-preview")?.abort() });
  const form = document.getElementById("modal-form");
  const editor = document.getElementById("collection-rules");
  const retainedFilters = document.getElementById("collection-retained");
  const conditions = document.getElementById("collection-conditions");
  const enableRules = document.getElementById("collection-use-rules");
  readRules = mountRuleEditor(editor, rules ? JSON.parse(rules) : { op: "and", children: [{ op: "eq", field: "genre", value: "" }] }, tr, choices, genreLabel);
  const draw = () => {
    conditions.hidden = form.elements.type.value !== "smart";
    editor.hidden = !enableRules.checked;
    retainedFilters.innerHTML = Object.entries(retained).map(([key, values]) => `<button class="chip" data-shelf-filter="${esc(key)}" type="button">${esc(`${retainedLabels[key] || tr("Сохранённый фильтр", "Saved filter", "Сақталған сүзгі")} ${[values].flat().map((value) => labelValue(key, value)).join(", ")}`)}${icon("close")}</button>`).join("");
  };
  retainedFilters.addEventListener("click", (event) => {
    const button = event.target.closest("[data-shelf-filter]");
    if (!button) return;
    delete retained[button.dataset.shelfFilter];
    draw();
  });
  form.addEventListener("change", (event) => {
    if (["type", "use-rules"].includes(event.target.name)) draw();
  });
  draw();
  bindRulePreview("collection-preview", "collection-result", form, () => buildQuery(new FormData(form)), androidClient);
}

function openSavedCollection(collection) {
  if (!collection) return;
  const query = collection.query && parseQuery(collection.query);
  const filters = androidClient && query ? {
    collection_id: collection.id,
    sort: query.sort || "added",
    include_deleted: query.include_deleted === "true",
    device: query.device === "true" || undefined,
  } : query || { collection_id: collection.id };
  delete filters.limit;
  delete filters.offset;
  return openCatalogScope({ language: [], include_deleted: false, availability: "", ...filters });
}
function collectionSyncMessage(collection) {
  if (collection.sync_conflict) return tr("Не удалось синхронизировать коллекцию", "Could not sync the collection", "Жинақты синхрондау мүмкін болмады");
  if (collection.sync_pending && S.android?.connected) return tr("Ожидает синхронизации", "Waiting to sync", "Синхрондауды күтуде");
  return "";
}
function collectionsListHTML() {
  if (!S.collections.length) return noData("collections", tr("Место для ваших подборок", "Make room for your collections", "Жинақтарыңызға орын ашыңыз"), tr("Собирайте любимые книги на полках или сохраняйте поисковые условия в умные подборки.", "Gather favorites on shelves or save search filters as smart collections.", "Сүйікті кітаптарыңызды сөрелерге жинаңыз немесе іздеу сүзгілерін ақылды жинақ ретінде сақтаңыз."), btn("new-collection", tr("Создать первую полку", "Create your first shelf", "Алғашқы сөрені жасау"), "plus", "primary"));
  return `<div class="cards">${S.collections.map((c) => {
    const deleting = deletingCollections.has(collectionDeleteKey(c.id));
    const attrs = `data-id="${esc(c.id)}" ${deleting ? 'aria-disabled="true"' : ""}`;
    const status = deleting ? tr("Удаляем…", "Deleting…", "Жойылуда…") : c.query ? tr("Умная подборка", "Smart collection", "Ақылды жинақ") : tr("Полка", "Shelf", "Сөре");
    const sync = collectionSyncMessage(c);
    return `<article class="collection-card" data-collection-id="${esc(c.id)}">${ib("collection-menu", tr("Действия с коллекцией", "Collection actions", "Жинақ әрекеттері"), "more", "", attrs)}<div class="collection-art" aria-hidden="true"><span></span><span></span><span></span><span></span></div><button class="collection-open" data-action="open-collection" ${attrs}>${esc(c.name)}</button><p>${esc(c.description || tr("Ваша личная книжная полка", "Your personal bookshelf", "Жеке кітап сөреңіз"))}</p>${sync ? `<small class="muted">${esc(sync)}</small>` : ""}<div class="row between">${c.query ? "" : `<small>${esc(bookCountLabel(c.count))}</small>`}<span class="pill ${c.query ? "blue" : ""}" ${deleting ? 'role="status"' : ""}>${esc(status)}</span>${btn("toggle-home-shelf", (S.config.library.pinned_shelves || []).includes(c.id) ? tr("Открепить", "Unpin", "Бекітуден шығару") : tr("Закрепить", "Pin", "Бекіту"), "", "small ghost", attrs)}</div></article>`;
  }).join("")}</div>`;
}

function collectionsHTML() {
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Книги, собранные вами", "Books brought together by you", "Өзіңіз жинаған кітаптар"), tr("Для работы, нового увлечения или тихого вечера.", "For work, a new interest, or a quiet evening.", "Жұмысқа, жаңа әуестікке немесе тыныш кешке арналған."), btn("new-collection", tr("Создать коллекцию", "New collection", "Жинақ жасау"), "plus", "primary"))}<div id="collections-list">${collectionsListHTML()}</div></div></section>`;
}

const studyNotesPath = (shelf, note = "") => "/collections/" + encodeURIComponent(shelf) +
  "/study-notes" + (note ? "/" + encodeURIComponent(note) : "");
const studyNotesAccount = () => androidClient ? androidSearchAccount() : discoveryAccount();
const studyNotesAvailable = () => !S.lanReader && (!androidClient || S.android?.study_notes);

async function showStudyNotes(shelf) {
  const collection = S.collections.find((c) => c.id === shelf && !c.query);
  if (!studyNotesAvailable() || !collection) return;
  const profile = studyNotesAccount();
  const attrs = `data-id="${esc(shelf)}"`;
  const load = async (term, form) => {
    const path = studyNotesPath(shelf) + "?" + new URLSearchParams({ q: term });
    const signal = abort("study-note-search");
    let result;
    try {
      result = await api(path, { signal, reauthenticate: false });
    } catch (error) {
      if (signal.aborted) return;
      throw error;
    }
    if (signal.aborted || !form.isConnected || profile !== studyNotesAccount()) return;
    form.querySelector("#study-note-results").innerHTML =
      (result.cached ? `<p class="muted">${esc(tr("Показаны конспекты, открытые или созданные на этом устройстве.", "Showing study notes opened or created on this device.", "Осы құрылғыда ашылған немесе жасалған конспектілер көрсетілген."))}</p>` : "") +
      (result.items.length ? result.items.map((item) => {
        const status = item.sync_conflict ? tr("Нужна сверка", "Review conflict", "Салыстыру қажет")
          : item.sync_pending ? tr("Ждёт отправки", "Waiting to sync", "Синхрондауды күтіп тұр") : "";
        return btn("study-note-edit", [item.title, status].filter(Boolean).join(" · "), "notes", "outline", attrs + ` data-note="${esc(item.id)}"`);
      }).join("") : `<p role="status">${esc(tr("Конспекты не найдены", "No study notes found", "Конспектілер табылмады"))}</p>`);
  };
  showModal(tr("Учебные конспекты", "Study notes", "Оқу конспектілері"), collection.name,
    `<div class="stack">${field(tr("Поиск по заголовку и тексту", "Search title and text", "Тақырып пен мәтіннен іздеу"), input("q", "", "search"))}
      ${btn("study-note-edit", tr("Новый конспект", "New study note", "Жаңа конспект"), "plus", "outline", attrs)}
      <div class="stack" id="study-note-results" aria-live="polite"></div></div>`,
    (values, form) => load(values.get("q"), form),
    tr("Найти", "Search", "Іздеу"), { keepOpen: true });
  const form = layer.querySelector("form");
  await load("", form);
}

async function showStudyNoteEditor(shelf, noteID, origin) {
  if (!studyNotesAvailable()) return;
  const profile = studyNotesAccount();
  const path = studyNotesPath(shelf, noteID);
  const note = noteID ? await api(path, { reauthenticate: false }) : {};
  if (profile !== studyNotesAccount() || origin && !origin.isConnected) return;
  const attrs = `data-id="${esc(shelf)}" data-note="${esc(noteID || "")}"`;
  const citations = (items) => (items || []).map((c) => `<blockquote class="description">${esc(c.quote)}
    <footer>${esc([c.author, c.book_title].filter(Boolean).join(" · "))}
      ${btn("study-note-source", tr("Открыть источник", "Open source", "Дереккөзді ашу"), "right", "small ghost", `data-id="${esc(c.annotation_id)}"`)}</footer></blockquote>`).join("");
  const remote = note.server_note;
  const changedQuote = note.sync_conflict === "study_quote_conflict";
  const canResolve = note.sync_conflict && (remote || changedQuote && !note.revision);
  const readonly = note.sync_conflict && !canResolve;
  const reviewedBody = remote && remote.body !== note.body ? [note.body, remote.body].filter(Boolean).join("\n\n") : note.body || "";
  const notice = remote ? `<section class="panel stack"><h3>${esc(tr("Версия на сервере", "Server version", "Сервердегі нұсқа"))}</h3>
    <strong>${esc(remote.title)}</strong><p style="white-space:pre-wrap">${esc(remote.body)}</p>${citations(remote.citations)}</section>`
    : note.sync_conflict && !canResolve ? `<p role="status">${esc(tr("Серверная версия недоступна. Черновик сохранён и доступен для экспорта.", "The server version is unavailable. Your draft is saved and can be exported.", "Сервердегі нұсқа қолжетімсіз. Нобай сақталды, оны экспорттауға болады."))}</p>`
    : note.sync_pending && !canResolve ? `<p role="status">${esc(tr("Черновик сохранён на устройстве и ждёт отправки.", "Your draft is saved on this device and waiting to sync.", "Нобай құрылғыда сақталды және синхрондауды күтіп тұр."))}</p>` : "";
  const resolution = canResolve ? `<label class="check"><input type="checkbox" name="resolve" value="${changedQuote ? "quote_as_text" : "merge"}" required>
    <span>${esc(changedQuote ? tr("Сохранить исходную офлайн-цитату в тексте", "Keep the original offline quote as text", "Құрылғыдағы бастапқы дәйексөзді мәтінде сақтау")
      : tr("Подтверждаю объединение текста и цитат", "I confirm the merge of text and quotes", "Мәтін мен дәйексөздерді біріктіруді растаймын"))}</span></label>` : "";
  const citationHint = androidClient
    ? tr("Ссылка на сохранённую на устройстве цитату из «Заметок».", "A link to a quote saved on this device in Notes.", "Осы құрылғыдағы «Жазбалар» бөлімінде сақталған дәйексөзге сілтеме.")
    : tr("Вставьте ссылку, скопированную у цитаты в «Заметках».", "Paste a link copied from a quote in Notes.", "«Жазбалар» бөліміндегі дәйексөзден көшірілген сілтемені қойыңыз.");
  showModal(noteID ? tr("Изменить конспект", "Edit study note", "Конспектіні өңдеу") : tr("Новый конспект", "New study note", "Жаңа конспект"), "",
    `<div class="stack">${notice}
      ${note.sync_conflict ? `<h3>${esc(tr("Черновик на устройстве", "Draft on this device", "Құрылғыдағы нобай"))}</h3>` : ""}
      ${field(tr("Заголовок", "Title", "Тақырып"), input("title", note.title || "", "text", `required maxlength=512 ${readonly ? "readonly" : ""}`))}
      ${field(tr("Текст", "Text", "Мәтін"), `<textarea name="body" rows="8" maxlength="131072" ${readonly ? "readonly" : ""}>${esc(reviewedBody)}</textarea>`)}
      ${note.sync_pending ? "" : field(tr("Ссылка на цитату", "Link to quote", "Дәйексөз сілтемесі"), input("citation", ""), citationHint)}
      ${citations(note.citations)}${resolution}
      ${noteID ? btn("study-note-markdown", tr("Экспорт Markdown", "Export Markdown", "Markdown экспорты"), "download", "outline", attrs) : ""}</div>`,
    readonly ? null : async (form, element) => {
      if (profile !== studyNotesAccount()) return;
      const link = String(form.get("citation") || "").trim();
      const citationID = link ? annotationLinkID(link) : "";
      if (link && !citationID) throw new Error(tr("Вставьте ссылку на цитату из этой библиотеки", "Paste a quote link from this library", "Осы кітапханадағы дәйексөздің сілтемесін қойыңыз"));
      const body = { title: form.get("title"), body: form.get("body"), citation_id: citationID, revision: remote?.revision || note.revision || 0 };
      if (note.draft_version) body.draft_version = note.draft_version;
      if (canResolve) body.resolve = form.get("resolve");
      await api(path, { method: noteID ? "PATCH" : "POST", reauthenticate: false,
        body });
      if (androidClient && profile === studyNotesAccount()) {
        toast(tr("Черновик сохранён на устройстве", "Draft saved on this device", "Нобай құрылғыда сақталды"));
        fire(refreshAndroidStatus());
      }
      if (element.isConnected && profile === studyNotesAccount()) await showStudyNotes(shelf);
    }, undefined, { wide: true });
  const form = layer.querySelector("form");
  form.studyNote = { profile, note };
}

function updateCollectionsView(animate = false) {
  const list = document.getElementById("collections-list");
  if (!list) return;
  const focused = list.contains(document.activeElement) ? document.activeElement : null;
  const appearance = S.config.appearance;
  const motion = animate && appearance.theme !== "eink" && !appearance.reduce_motion && !matchMedia("(prefers-reduced-motion: reduce)").matches;
  const positions = motion ? new Map([...list.querySelectorAll(".collection-card")].map((card) =>
    [card.dataset.collectionId, card.getBoundingClientRect()])) : null;
  list.innerHTML = collectionsListHTML();
  if (focused) {
    focusRestore({ element: focused, id: focused.id });
    if (document.activeElement === document.body) list.querySelector(".collection-open, [data-action='new-collection']")?.focus({ preventScroll: true });
  }
  if (!positions) return;
  list.querySelector(".empty-state")?.animate?.([{ opacity: 0 }, { opacity: 1 }], { duration: 180 });
  for (const card of list.querySelectorAll(".collection-card")) {
    const previous = positions.get(card.dataset.collectionId);
    if (!previous) continue;
    const current = card.getBoundingClientRect();
    const x = previous.x - current.x, y = previous.y - current.y;
    if (x || y) card.animate?.([{ transform: `translate(${x}px, ${y}px)` }, { transform: "none" }], { duration: 180, easing: "ease-out" });
  }
}

async function removeCollection(id) {
  const auth = collectionsAccount(), key = collectionDeleteKey(id);
  if (deletingCollections.has(key)) return;
  deletingCollections.add(key);
  updateCollectionsView();
  try {
    await api("/collections/" + encodeURIComponent(id), { method: "DELETE" });
  } catch (error) {
    deletingCollections.delete(key);
    if (auth !== collectionsAccount()) return;
    updateCollectionsView();
    throw error;
  }
  deletingCollections.delete(key);
  if (auth !== collectionsAccount()) return;
  collectionsVersion++;
  S.collections = S.collections.filter((collection) => collection.id !== id);
  const pinned = S.config.library.pinned_shelves || [];
  S.home.collections = S.collections.filter((collection) => pinned.includes(collection.id));
  if (S.home.errors) delete S.home.errors.collections;
  const home = document.getElementById("home-collections");
  if (home) home.outerHTML = homeSectionHTML("collections");
  if (S.filter.collection_id === id) {
    delete S.filter.collection_id;
    catalogDirty = true;
    if (S.view === "library") fire(loadBooks({ reset: true }));
  }
  updateCollectionsView(true);
  void refreshCollections();
}

async function addToCollection(ids) {
  if (!S.collections.length) await refreshOverview();
  const shelves = S.collections.filter((c) => !c.query);
  if (!shelves.length) {
    collectionForm();
    toast(
      tr(
        "Сначала создайте обычную полку, затем добавьте книги.",
        "Create a regular shelf first, then add your books.", "Алдымен кәдімгі сөре жасап, содан кейін кітаптарды қосыңыз.",
      ),
    );
    return;
  }
  showModal(
    tr("Добавить в коллекцию", "Add to collection", "Жинаққа қосу"),
    bookCountLabel(ids.length),
    field(
      tr("Выберите полку", "Choose a shelf", "Сөрені таңдаңыз"),
      `<select name="collection_id">${shelves.map((c) => option(c.id, c.name, shelves[0].id)).join("")}</select>`,
    ),
    async (data) => {
      const auth = collectionsAccount();
      const id = String(data.get("collection_id"));
      await api(`/collections/${encodeURIComponent(id)}/books`, {
        method: "POST",
        body: { book_ids: ids },
      });
      if (auth !== collectionsAccount()) return;
      collectionsVersion++;
      toast(tr("Книги добавлены на полку", "Books added to your shelf", "Кітаптар сөреге қосылды"));
      await refreshOverview();
    },
    tr("Добавить", "Add", "Қосу"),
  );
}
function annotationFilters() {
  const query = new URLSearchParams();
  if (S.notesQuery) query.set("q", S.notesQuery);
  if (S.notesKind) query.set("kind", S.notesKind);
  if (S.notesTag) query.set("tag", S.notesTag);
  return query;
}
let androidNotes = null;
const notesKey = () => JSON.stringify([androidSearchAccount(), annotationFilters().toString()]);

async function loadAnnotations() {
  if (androidClient) return loadAndroidNotes();
  const signal = abort("annotations");
  S.notesLoading = true;
  if (S.view === "notes") render();
  try {
    const result = await api("/annotations?" + annotationFilters(), { signal });
    if (!signal.aborted) S.annotations = result.items || [];
  } catch (e) {
    if (e.name !== "AbortError") throw e;
  } finally {
    if (!signal.aborted) {
      S.notesLoading = false;
      if (S.view === "notes") render();
    }
  }
}

async function loadAndroidNotes(source) {
  const key = notesKey();
  const previous = androidNotes?.key === key ? androidNotes : null;
  const loadDevice = source !== "server" || !previous;
  const loadServer = source !== "device" || !previous;
  const state = androidNotes = previous || { key, server: [] };
  const serverSignal = loadServer && abort("annotations-server");
  const stale = (signal) => signal.aborted || androidNotes !== state || key !== notesKey() || S.view !== "notes";
  const paint = () => {
    mergeAndroidNotes(state);
    S.annotations = [...state.visibleDevice, ...state.visibleServer];
    if (S.view === "notes") render();
  };

  if (loadServer) {
    state.server = [];
    state.serverError = "";
    state.loadingServer = serverVisible();
  }
  if (loadDevice) {
    const signal = abort("annotations-device");
    const query = annotationFilters();
    query.set("notes_scope", "device");
    state.deviceError = "";
    state.loadingDevice = true;
    state.deviceRequest = api("/annotations?" + query, { signal }).then((result) => {
      if (!stale(signal)) state.device = result;
    }, (error) => {
      if (!stale(signal)) state.deviceError = error.message;
    }).finally(() => {
      if (stale(signal)) return;
      state.deviceRequest = null;
      state.loadingDevice = false;
      paint();
    });
  }
  paint();
  await state.deviceRequest;
  if (!loadServer || stale(serverSignal) || !state.loadingServer) return;
  const query = annotationFilters();
  query.set("notes_scope", "server");
  try {
    const result = await api("/annotations?" + query, { signal: serverSignal, reauthenticate: false });
    if (!stale(serverSignal)) state.server = result.items || [];
  } catch (error) {
    if (!stale(serverSignal)) state.serverError = error.message;
  } finally {
    if (!stale(serverSignal)) {
      state.loadingServer = false;
      paint();
    }
  }
}

function mergeAndroidNotes(state) {
  const device = new Map();
  for (const item of state.device?.items || []) {
    if (!device.has(item.id)) device.set(item.id, item);
  }
  const pending = new Set(state.device?.pending_ids);
  state.visibleServer = state.server.filter((item) => {
    if (pending.has(item.id)) return false;
    const local = device.get(item.id);
    return !local || item.updated_at > local.updated_at;
  });
  for (const item of state.visibleServer) device.delete(item.id);
  state.visibleDevice = [...device.values()];
}

const reviewAccount = () => androidClient ? androidSearchAccount() : discoveryAccount();

async function editReviewCard(id) {
  const item = S.annotations.find((a) => a.id === id);
  if (!item || S.view !== "notes") return;
  const profile = reviewAccount();
  const review = item.review || { question: "", answer: item.text || item.position?.quote || "", due_at: 0, step: 0 };
  showModal(tr("Карточка для повторения", "Review card", "Қайталауға арналған карточка"), item.book_title || "",
    `<div class="stack">${field(tr("Вопрос", "Question", "Сұрақ"), `<textarea name="question" rows="3" maxlength="8192" required>${esc(review.question)}</textarea>`)}${field(tr("Ответ", "Answer", "Жауап"), `<textarea name="answer" rows="5" maxlength="32768" required>${esc(review.answer)}</textarea>`)}</div>`,
    async (form) => {
      if (profile !== reviewAccount()) return;
      await saveReviewCard(item, { ...review, question: String(form.get("question")), answer: String(form.get("answer")) });
      if (profile === reviewAccount() && S.view === "notes") await loadAnnotations();
    }, undefined, { className: "review-card-editor" });
}

function saveReviewCard(item, review) {
  return api("/annotations/" + encodeURIComponent(item.id), {
    method: "PATCH", body: { review, updated_at_base: item.updated_at }, reauthenticate: false,
  }).catch((error) => {
    if (error.name === "AbortError") throw error;
    throw new Error(`${tr("Не удалось сохранить карточку", "Could not save the card", "Карточканы сақтау мүмкін болмады")}. ${error.message}`, { cause: error });
  });
}

let reviewQueue;
async function showReviewQueue() {
  if (layer.firstChild) closeModal();
  const state = reviewQueue = {
    cards: [], reviewed: new Set(), profile: reviewAccount(), filters: annotationFilters(), revealed: false, loading: true,
  };
  const signal = abort("review-queue");
  const due = (items) => items.filter((item) => item.review && item.review.due_at <= Date.now() && !state.reviewed.has(item.id))
    .sort((a, b) => a.review.due_at - b.review.due_at || a.id.localeCompare(b.id));
  const load = (scope = "") => {
    const query = new URLSearchParams(state.filters);
    query.set("cards", "true");
    if (scope) query.set("notes_scope", scope);
    return api("/annotations?" + query, { signal, reauthenticate: false });
  };
  showModal(tr("Повторение карточек", "Review cards", "Карточкаларды қайталау"), "",
    '<div class="stack" id="review-queue"></div>', null, undefined, {
      cancelText: tr("Закрыть", "Close", "Жабу"), onCancel: () => {
        if (reviewQueue === state) {
          reviewQueue = null;
          controllers.get("review-queue")?.abort();
        }
      },
    });
  paintReviewQueue(state);
  try {
    if (androidClient) {
      const notes = { device: await load("device"), server: [] };
      mergeAndroidNotes(notes);
      state.cards = due(notes.visibleDevice);
      state.loading = false;
      if (serverVisible() && !signal.aborted && state.profile === reviewAccount()) {
        state.loadingServer = true;
        paintReviewQueue(state);
        try {
          const result = await load("server");
          if (!serverVisible()) return;
          notes.server = result.items || [];
          mergeAndroidNotes(notes);
          const current = (state.revealed || state.busy) && state.cards[0];
          state.cards = due([...notes.visibleDevice, ...notes.visibleServer]);
          if (current) state.cards = [current, ...state.cards.filter((item) => item.id !== current.id)];
        } catch {
          state.message = tr("Карточки сервера недоступны", "Server cards are unavailable", "Сервердегі карточкалар қолжетімсіз");
        }
      }
    } else {
      const result = await load();
      state.cards = due(result.items || []);
    }
  } catch (error) {
    state.message = `${tr("Не удалось загрузить карточки", "Could not load the cards", "Карточкаларды жүктеу мүмкін болмады")}. ${error.message}`;
  } finally {
    state.loading = state.loadingServer = false;
    if (!signal.aborted) paintReviewQueue(state);
  }
}

function paintReviewQueue(state, focus = false) {
  const output = document.getElementById("review-queue");
  if (!output || reviewQueue !== state || state.profile !== reviewAccount()) return;
  const item = state.cards[0];
  const focused = output.contains(document.activeElement) && document.activeElement.dataset;
  const exportButton = (scope, label) => btn("export-review-cards", label, "download", "small outline", `data-scope="${scope}"`);
  const exportActions = androidClient
    ? exportButton("device", tr("Anki TSV с устройства", "Device Anki TSV", "Құрылғыдан Anki TSV")) +
      (serverVisible() && !state.loadingServer && !state.message ? exportButton("server", tr("Anki TSV с сервера", "Server Anki TSV", "Серверден Anki TSV")) : "")
    : exportButton("", tr("Экспорт Anki TSV", "Export Anki TSV", "Anki TSV экспорты"));
  const textStyle = 'style="white-space:pre-wrap;overflow-wrap:anywhere"';
  output.setAttribute("aria-busy", String(Boolean(state.loading || state.busy)));
  output.innerHTML = `${state.message ? `<p role="status">${esc(state.message)}</p>` : ""}
    ${(state.loading || state.loadingServer) && !item ? `<p role="status">${esc(tr("Загружаем карточки…", "Loading cards…", "Карточкалар жүктеліп жатыр…"))}</p>` : item ? `
      <p class="muted">${esc(tr("К повторению", "Due", "Қайталау керек"))} · ${n(state.cards.length)}</p>
      <h3 ${textStyle}>${esc(item.review.question)}</h3>
      ${item.tags?.length ? `<p class="muted">${esc(item.tags.join(", "))}</p>` : ""}
      ${state.revealed ? `<p ${textStyle}>${esc(item.review.answer)}</p><div class="row wrap">
        ${btn("review-grade", tr("Повторить позже", "Review later", "Кейін қайталау"), "", "outline", state.busy ? "disabled" : "")}
        ${btn("review-grade", tr("Запомнил", "Remembered", "Есте сақтадым"), "", "primary", state.busy ? 'data-remembered="true" disabled' : 'data-remembered="true"')}</div>`
        : btn("review-reveal", tr("Показать ответ", "Show answer", "Жауапты көрсету"), "", "primary")}
      ${btn("review-source", tr("Открыть источник", "Open source", "Дереккөзді ашу"), "right", "small ghost")}
    ` : !state.message ? `<p role="status">${esc(tr("Карточек к повторению пока нет", "No cards due yet", "Қайталауға арналған карточкалар әзірге жоқ"))}</p>` : ""}
    ${!state.loading && !state.busy ? `<div class="row wrap">${exportActions}</div>` : ""}`;
  if (focus) (output.querySelector("[data-action='review-grade'], [data-action='review-reveal'], [data-action='export-review-cards']") || layer.querySelector("button"))?.focus();
  else if (focused?.action) Array.from(output.querySelectorAll("button")).find(({ dataset }) =>
    dataset.action === focused.action && dataset.remembered === focused.remembered && dataset.scope === focused.scope)?.focus();
}

async function gradeReviewCard(remembered) {
  const state = reviewQueue, item = state?.cards[0];
  if (!item || state.profile !== reviewAccount() || !state.revealed || state.busy) return;
  const step = remembered ? Math.min(item.review.step + 1, 5) : 0;
  const delay = remembered ? [1, 3, 7, 14, 30][step - 1] * 86400000 : 600000;
  state.busy = true;
  paintReviewQueue(state);
  try {
    await saveReviewCard(item, { ...item.review, step, due_at: Date.now() + delay });
    state.reviewed.add(item.id);
    state.cards = state.cards.filter((card) => card.id !== item.id);
    state.revealed = false;
    if (state.profile === reviewAccount() && S.view === "notes") fire(loadAnnotations());
  } finally {
    state.busy = false;
    paintReviewQueue(state, true);
  }
}

const annotationLinkPattern = /^[a-f0-9]{32}$/;
function annotationBrowserBase() {
  return androidClient || window.mygo?.call ? "" : location.origin + location.pathname;
}

function annotationLink(id, base) {
  return base ? base + "#annotation=" + id : `libreshelf://annotation/${id}`;
}

function annotationLinkID(link) {
  const native = "libreshelf://annotation/";
  if (link.startsWith(native)) {
    const id = link.slice(native.length);
    return annotationLinkPattern.test(id) ? id : "";
  }
  let url;
  try {
    url = new URL(link, location.href);
  } catch {
    return "";
  }
  const id = url.hash.startsWith("#annotation=") ? url.hash.slice(12) : "";
  return url.protocol === location.protocol && url.host === location.host && url.pathname === location.pathname &&
    !url.search && !url.username && !url.password && annotationLinkPattern.test(id) ? id : "";
}

async function copyAnnotationLink(id) {
  if (!annotationLinkPattern.test(id)) return;
  const link = annotationLink(id, annotationBrowserBase());
  try {
    await navigator.clipboard.writeText(link);
    toast(tr("Ссылка на запись скопирована", "Annotation link copied", "Жазба сілтемесі көшірілді"));
  } catch {
    showModal(tr("Ссылка на запись", "Annotation link", "Жазба сілтемесі"), null,
      field(tr("Скопируйте ссылку", "Copy this link", "Осы сілтемені көшіріңіз"), input("annotation-link", link, "text", 'readonly id="annotation-link-copy"')),
      null, undefined);
    const input = document.getElementById("annotation-link-copy");
    input?.focus();
    input?.select();
  }
}

async function annotationQuoteText(id, base) {
  const query = new URLSearchParams({ format: "markdown" });
  if (base) query.set("annotation_base", base);
  const response = await rawAPI(`/api/v1/annotations/${id}?${query}`);
  const mediaType = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
  if (mediaType === "text/markdown") return response.text();
  // Старый сервер возвращает JSON даже при запросе Markdown.
  const note = mediaType === "application/json" ? await response.json() : null;
  if (note?.id !== id || !annotationLinkPattern.test(note.book_id) || !note.position?.quote)
    throw new Error(tr("Не удалось получить текст цитаты", "Could not load the quote", "Дәйексөз мәтінін жүктеу мүмкін болмады"));
  const book = await api(`/books/${note.book_id}`, { reauthenticate: false }).catch(() => null);
  const chapter = (note.position.chapter || 0) + 1;
  const page = note.position.page || (book?.format === "pdf" ? chapter : 0);
  const place = page ? `${tr("Страница", "Page", "Бет")} ${page}` : `${tr("Глава", "Chapter", "Тарау")} ${chapter}`;
  const source = [bookAuthors(book), book?.metadata?.title || note.book_title, place].filter(Boolean).join(" · ");
  return [note.position.quote, note.text, source, annotationLink(id, base)].filter(Boolean).join("\n\n");
}

async function copyAnnotationQuote(id) {
  if (!annotationLinkPattern.test(id)) return;
  const profile = discoveryAccount();
  const quote = annotationQuoteText(id, annotationBrowserBase()).then((text) => {
    if (profile !== discoveryAccount()) throw new DOMException("", "AbortError");
    return text;
  });
  try {
    if (window.ClipboardItem && navigator.clipboard?.write) {
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": quote.then((text) => new Blob([text], { type: "text/plain" })) })]);
    } else {
      await navigator.clipboard?.writeText(await quote);
      if (!navigator.clipboard) throw new Error();
    }
    if (profile === discoveryAccount()) toast(tr("Цитата с источником скопирована", "Quote and source copied", "Дәйексөз дереккөзімен бірге көшірілді"));
  } catch {
    if (profile !== discoveryAccount()) {
      await quote.catch(() => {});
      return;
    }
    const text = await quote;
    showModal(tr("Цитата с источником", "Quote and source", "Дәйексөз және дереккөзі"), null,
      field(tr("Скопируйте цитату", "Copy this quote", "Осы дәйексөзді көшіріңіз"), `<textarea readonly id="annotation-quote-copy" rows="9">${esc(text)}</textarea>`),
      null, undefined);
    const area = document.getElementById("annotation-quote-copy");
    area.focus();
    area.select();
  }
}

function annotationLinkForm() {
  showModal(tr("Открыть ссылку на запись", "Open an annotation link", "Жазба сілтемесін ашу"), null,
    field(tr("Ссылка", "Link", "Сілтеме"), input("annotation-link", "", "text", 'required maxlength="2048"')),
    async (data) => {
      const id = annotationLinkID(String(data.get("annotation-link") || "").trim());
      if (!id) throw new Error(tr("Вставьте ссылку на запись из этой библиотеки", "Paste an annotation link from this library", "Осы кітапханадағы жазбаның сілтемесін қойыңыз"));
      await openAnnotationLink(id);
    },
    tr("Открыть", "Open", "Ашу"),
  );
}

async function openAnnotationLink(id) {
  const signal = abort("annotation-link"), profile = discoveryAccount(), view = S.view, reader = S.reader;
  try {
    const a = await api(`/annotations/${encodeURIComponent(id)}`, { signal, reauthenticate: false });
    if (signal.aborted || profile !== discoveryAccount() || view !== S.view || reader !== S.reader) return;
    if (a?.id !== id || !annotationLinkPattern.test(a.book_id)) throw new Error();
    await openBook(a.book_id, a, true, 0, { linkedAnnotation: true });
  } catch {
    if (!signal.aborted && profile === discoveryAccount())
      toast(tr("Запись недоступна в этой библиотеке или профиле", "This annotation is unavailable in this library or profile", "Бұл жазба осы кітапханада немесе профильде қолжетімсіз"), "error");
  }
}

function takeAnnotationLink() {
  if (!location.hash.startsWith("#annotation=")) return "";
  const id = annotationLinkID(location.href);
  history.replaceState(history.state, "", location.pathname + location.search + "#" + S.view);
  lastLocation = location.hash;
  if (!id) toast(tr("Некорректная ссылка на запись", "Invalid annotation link", "Жазба сілтемесі жарамсыз"), "error");
  return id;
}

function annotationHTML(a, compact = false) {
  return `<article class="annotation"><div class="annotation-actions">${ib("edit-annotation", tr("Изменить запись", "Edit annotation", "Жазбаны өңдеу"), "edit", "", `data-id="${esc(a.id)}"`)}${ib("delete-annotation", tr("Удалить заметку", "Delete annotation", "Жазбаны жою"), "trash", "", `data-id="${esc(a.id)}"`)}</div><h3 class="row">${icon(a.kind === "bookmark" ? "bookmark" : a.kind === "highlight" ? "quote" : "notes")}<span>${esc(a.title || { bookmark: tr("Закладка", "Bookmark", "Бетбелгі"), note: tr("Заметка", "Note", "Жазба"), highlight: tr("Выделение", "Highlight", "Белгіленген үзінді") }[a.kind] || "")}</span></h3>${!compact ? `<div class="annotation-book">${esc(a.book_title || "")}</div>` : ""}${a.position?.quote ? `<blockquote style="border-color:${esc(["blue", "yellow", "green", "pink"].includes(a.color) ? { blue: "#2f8cff", yellow: "#e6b563", green: "#76c9a3", pink: "#db81b8" }[a.color] : "var(--accent)")}">${esc(a.position.quote)}</blockquote>` : ""}${a.text ? `<p>${esc(a.text)}</p>` : ""}${a.tags?.length ? `<div class="row wrap">${a.tags.map((tag) => btn("filter-note-tag", tag, "tag", "small ghost", `data-tag="${esc(tag)}"`)).join("")}</div>` : ""}<footer><span>${date(a.created_at)}</span>${a.position?.quote ? ib("copy-annotation-quote", tr("Копировать цитату с источником", "Copy quote and source", "Дәйексөзді дереккөзімен бірге көшіру"), "quote", "", `data-id="${esc(a.id)}"`) : ""}${S.view === "notes" ? btn("edit-review-card", a.review ? tr("Изменить карточку", "Edit card", "Карточканы өңдеу") : tr("Сделать карточку", "Make card", "Карточка жасау"), "", "small ghost", `data-id="${esc(a.id)}"`) : ""}${ib("copy-annotation-link", tr("Копировать ссылку на запись", "Copy annotation link", "Жазба сілтемесін көшіру"), "copy", "", `data-id="${esc(a.id)}"`)}${btn("goto-annotation", a.position?.page ? `${tr("Стр.", "Page", "Бет")} ${a.position.page}` : `${tr("Глава", "Chapter", "Тарау")} ${(a.position?.chapter || 0) + 1}`, "right", "small ghost", `data-id="${esc(a.id)}"`)}</footer></article>`;
}
function androidNotesHTML() {
  const state = androidNotes?.key === notesKey() ? androidNotes : null;
  const group = (label, items, busy, message, retry) =>
    `<section class="stack" aria-busy="${busy}"><h2>${esc(label)}</h2>${items.length ? `<div class="cards">${items.map((item) => annotationHTML(item)).join("")}</div>` : ""}
      ${message ? `<p class="muted" role="status">${esc(message)}</p>` : ""}
      ${retry ? btn(retry, tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline") : ""}</section>`;
  const device = state?.visibleDevice || [];
  const loading = tr("Загружаем заметки…", "Loading notes…", "Жазбалар жүктеліп жатыр…");
  const empty = tr("Нет заметок по этим условиям", "No matching notes", "Сәйкес жазбалар табылмады");
  const localBusy = !state || state.loadingDevice;
  return `<div class="stack">${group(tr("На устройстве", "On this device", "Осы құрылғыда"), device, localBusy,
    state?.deviceError || (localBusy ? loading : device.length ? "" : empty), state?.deviceError && "reload-device-notes")}
    ${S.android?.connected ? group(tr("Домашний сервер", "Home server", "Үй сервері"), state?.visibleServer || [], !!state?.loadingServer,
      state?.serverError || (!serverVisible() ? tr("Сервер недоступен", "Server unavailable", "Сервер қолжетімсіз") :
        localBusy || state?.loadingServer ? loading : state?.visibleServer?.length ? "" : empty),
      state?.serverError && "reload-server-notes") : ""}</div>`;
}
function notesHTML() {
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Мысли, которые хочется сохранить", "Thoughts worth keeping", "Сақтағыңыз келетін ойлар"), tr("Закладки, цитаты и заметки с точным местом в книге.", "Bookmarks, quotes and notes linked to their place in the book.", "Бетбелгілер, дәйексөздер және жазбалар кітаптағы нақты орынға байланыстырылған."), btn("review-queue", tr("Повторить карточки", "Review cards", "Карточкаларды қайталау"), "", "primary") + btn("export-notes-md", tr("Экспорт Markdown", "Export Markdown", "Markdown экспорты"), "download") + btn("export-notes-json", "JSON", "code", "outline") + btn("open-annotation-link", tr("Открыть ссылку", "Open link", "Сілтемені ашу"), "right", "outline"))}<div class="filters-inline"><div class="searchbox" style="margin-left:0;max-width:520px">${icon("search")}<input type="search" id="notes-search" value="${esc(S.notesQuery)}" placeholder="${esc(tr("Поиск по заметкам", "Search your notes", "Жазбалардан іздеу"))}" aria-label="${esc(tr("Поиск по заметкам", "Search notes", "Жазбалардан іздеу"))}"></div><input type="text" id="notes-tag" value="${esc(S.notesTag)}" placeholder="${esc(tr("Фильтр по тегу", "Filter by tag", "Тег бойынша сүзу"))}" aria-label="${esc(tr("Фильтр по тегу", "Filter by tag", "Тег бойынша сүзу"))}"><select id="notes-kind" aria-label="${esc(tr("Тип заметки", "Annotation type", "Жазба түрі"))}">${option("", tr("Все записи", "All annotations", "Барлық жазба"), S.notesKind)}${option("bookmark", tr("Закладки", "Bookmarks", "Бетбелгілер"), S.notesKind)}${option("note", tr("Заметки", "Notes", "Жазбалар"), S.notesKind)}${option("highlight", tr("Цитаты", "Highlights", "Дәйексөздер"), S.notesKind)}</select><span class="result-count">${n(androidClient && androidNotes?.key !== notesKey() ? 0 : S.annotations.length)}</span></div>${androidClient ? androidNotesHTML() : S.notesLoading ? `<div class="center" style="padding:50px"><span class="spinner"></span></div>` : S.annotations.length ? `<div class="cards">${S.annotations.map((a) => annotationHTML(a)).join("")}</div>` : noData("notes", tr("Хорошие мысли не потеряются", "Keep a thought close", "Маңызды ойларды сақтаңыз"), tr("Выделите фрагмент в ридере, оставьте заметку или поставьте закладку. Всё появится здесь.", "Highlight a passage, leave a note, or add a bookmark while reading. It will appear here.", "Оқу кезінде үзіндіні белгілеңіз, жазба қалдырыңыз немесе бетбелгі қойыңыз. Олар осы жерде көрінеді."), btn("navigate", tr("Выбрать книгу", "Choose a book", "Кітап таңдау"), "book", "primary", 'data-view="library"'))}</div></section>`;
}
function statsHTML() {
  const entries = [
    ["books", "book", tr("Книг в каталоге", "Books in your catalog", "Каталогтағы кітаптар")],
    ["reading", "read", tr("Сейчас читаю", "Currently reading", "Қазір оқып жүрмін")],
    ["finished", "check", tr("Прочитано", "Books finished", "Оқылған кітаптар")],
    ["favorites", "star", tr("В избранном", "Favorites", "Таңдаулылар")],
    ["notes", "notes", tr("Закладок и заметок", "Bookmarks & notes", "Бетбелгілер мен жазбалар")],
    ["collections", "collections", tr("Коллекций", "Collections", "Жинақтар")],
    ["sources", "folder", tr("Источников", "Sources", "Дереккөздер")],
    ["missing", "warning", tr("Отсутствующих файлов", "Missing files", "Табылмаған файлдар")],
  ];
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Ваша библиотека в цифрах", "Your library in numbers", "Кітапханаңыздың статистикасы"), tr("Только ваши книги и отметки — без обязательных целей и напоминаний.", "Your books and reading activity, with no mandatory goals or reminders.", "Міндетті мақсаттар мен еске салуларсыз кітаптарыңыз бен оқу белсенділігіңізді көріңіз."), btn("refresh-overview", tr("Обновить", "Refresh", "Жаңарту"), "refresh"))}<div class="stat-grid">${entries.map(([k, ic, label]) => `<div class="stat-card">${icon(ic)}<div class="stat-value">${n(S.stats[k])}</div><div class="stat-label">${esc(label)}</div></div>`).join("")}</div><div class="form-grid"><div class="panel"><h3>${esc(tr("Языки вашей коллекции", "Languages in your collection", "Жинағыңыздағы тілдер"))}</h3><div class="stat-bars">${S.facets.languages
    .slice(0, 8)
    .map(
      (f) =>
        `<div class="stat-bar"><span class="truncate">${esc(f.label || f.value)}</span><div class="progress-track"><span style="width:${S.facets.total ? clamp((f.count / S.facets.total) * 100, 0, 100) : 0}%"></span></div><span>${n(f.count)}</span></div>`,
    )
    .join(
      "",
    )}</div></div><div class="panel"><h3>${esc(tr("Форматы", "Formats", "Пішімдер"))}</h3><div class="stat-bars">${S.facets.formats.map((f) => `<div class="stat-bar"><span>${esc(f.label || f.value)}</span><div class="progress-track"><span style="width:${S.facets.total ? clamp((f.count / S.facets.total) * 100, 0, 100) : 0}%"></span></div><span>${n(f.count)}</span></div>`).join("")}</div></div></div></div></section>`;
}
function healthHTML() {
  const enabledSources = S.sources.filter((source) => source.enabled);
  const offline = enabledSources.filter((source) => source.health === "offline").length;
  const unchecked = enabledSources.filter((source) => source.health === "unknown").length;
  const sourceNote = S.sourcesReady
    ? unchecked > 0
      ? `${tr("Ещё не проверено в этом запуске", "Not checked this session", "Осы сеанста әлі тексерілмеген")}: ${n(unchecked)}`
      : tr("По проверкам текущего запуска", "Based on checks this session", "Осы сеанстағы тексерулер бойынша")
    : tr("Получаем состояние источников…", "Loading source status…", "Дереккөздердің күйі жүктеліп жатыр…");
  const cards = [
    [
      "missing",
      "warning",
      tr("Файлов не найдено", "Files not found", "Табылмаған файлдар"),
      S.stats.missing,
      tr("По последней проверке", "As of the last check", "Соңғы тексеру бойынша"),
    ],
    ["unverified", "clock", tr("Файлов ещё не проверено", "Files not yet verified", "Әлі тексерілмеген файлдар"), S.stats.unverified],
    [
      "offline",
      "folder",
      tr("Недоступных источников", "Unavailable sources", "Қолжетімсіз дереккөздер"),
      S.sourcesReady ? offline : null,
      sourceNote,
    ],
    [
      "deleted",
      "info",
      tr("Пометок удаления в INPX", "INPX deletion flags", "INPX жүйесіндегі жою белгілері"),
      S.stats.deleted,
      tr("Файлы могут оставаться в архивах", "Files may still be in their archives", "Файлдар мұрағаттарда сақталуы мүмкін"),
    ],
  ];
  return `<section class="page"><div class="page-inner">${sectionTitle(tr("Состояние коллекции", "Collection health", "Жинақ күйі"), tr("Наличие файлов, доступность источников и пометки INPX учитываются отдельно.", "File presence, source availability and INPX flags are tracked separately.", "Файлдардың бар-жоғы, дереккөздердің қолжетімділігі және INPX белгілері бөлек есептеледі."), S.mobileAccess ? "" : btn("scan-all", tr("Проверить источники", "Scan sources", "Дереккөздерді тексеру"), "refresh", "primary"))}<div class="stat-grid">${cards
    .map(
      ([v, ic, label, count, detail]) =>
        `<button class="stat-card" data-action="health-filter" data-value="${v}" style="text-align:left">${icon(ic)}<div class="stat-value">${count == null ? "—" : n(count)}</div><div class="stat-label">${esc(label)}</div>${detail ? `<small class="muted">${esc(detail)}</small>` : ""}</button>`,
    )
    .join(
      "",
    )}</div><div class="info-box">${icon("info")}<span>${esc(tr("Проверка наличия в ZIP сверяет список файлов архива. Состояние источника обновляется при проверке в текущем запуске. Результаты проверки файлов, заметки и прогресс сохраняются между запусками.", "ZIP presence checks use the archive’s file list. Source status updates when a check runs in the current session. File check results, notes and reading progress are kept between sessions.", "ZIP мұрағатындағы файлдар оның мазмұн тізімімен салыстырылады. Дереккөздің күйі осы сеанста тексеру кезінде жаңарады. Файлдарды тексеру нәтижелері, жазбалар және оқу барысы сеанстар арасында сақталады."))}</span></div>${S.mobileAccess ? "" : `<div class="section-title"><h2>${esc(tr("Обложки и описания", "Covers & descriptions", "Мұқабалар мен сипаттамалар"))}</h2></div><div class="panel health-metadata"><div class="row between wrap"><p class="muted" style="margin:0;font-size:12px">${esc(tr("Откройте список книг без обложки или описания. Встроенные сведения можно извлечь из файлов.", "View books that lack a cover or description. Extract embedded metadata from the source files.", "Мұқабасы немесе сипаттамасы жоқ кітаптардың тізімін ашыңыз. Кірістірілген мәліметтерді файлдардан алуға болады."))}</p>${btn("navigate", tr("Показать книги с пропусками", "Show books with missing metadata", "Мәліметтері толық емес кітаптарды көрсету"), "image", "outline", 'data-view="metadata"')}</div></div>`}</div></section>`;
}
const metadataPageSize = 60;
const missingMetadataRule = JSON.stringify({ op: "or", children: ["has_description", "has_cover"].map((field) => ({ op: "eq", field, value: false })) });
async function loadMetadataBooks(offset = S.metadataPage.requestedOffset ?? S.metadataPage.offset) {
  const page = S.metadataPage;
  page.requestedOffset = offset;
  page.loading = true;
  page.error = "";
  const signal = abort("metadata-books");
  if (S.view === "metadata") render();
  try {
    const res = await api("/books?" + queryString({ rules: missingMetadataRule, sort: "added", limit: metadataPageSize, offset }), { signal });
    if (signal.aborted) return;
    if (offset > 0 && offset >= res.total) return loadMetadataBooks(Math.max(0, Math.floor((res.total - 1) / metadataPageSize) * metadataPageSize));
    S.metadataBooks = res.items || [];
    page.total = res.total;
    page.offset = offset;
  } catch (error) {
    if (signal.aborted) return;
    page.error = error.message;
  }
  page.loading = false;
  page.requestedOffset = null;
  if (S.view === "metadata") render();
}
function metadataHTML() {
  const { total, offset, loading, error } = S.metadataPage;
  const pagination = total > metadataPageSize ? `<div class="pagination">${btn("metadata-page", tr("Назад", "Previous", "Артқа"), "left", "small", !offset || loading ? "disabled" : 'data-delta="-1"')}<span>${n(offset + 1)}–${n(Math.min(total, offset + metadataPageSize))} / ${n(total)}</span>${btn("metadata-page", tr("Далее", "Next", "Келесі"), "right", "small", offset + metadataPageSize >= total || loading ? "disabled" : 'data-delta="1"')}</div>` : "";
  const cards = S.metadataBooks.map((b) => {
    const id = `data-id="${esc(b.id)}"`;
    const missingDescription = !b.metadata?.description?.trim();
    const localExtraction = !b.location?.url && b.metadata_state !== "enriched";
    return `<div class="panel" style="padding:12px"><img src="${cover(b)}" alt="${esc(bookTitle(b))}" style="width:100%;aspect-ratio:2/3;object-fit:contain;border-radius:6px" loading="lazy"><h3 style="margin:10px 0 5px;font-size:12px">${esc(bookTitle(b))}</h3><small>${esc(bookAuthors(b))}</small><div class="stack" style="gap:6px;margin-top:10px">${!b.cover_source && !b.metadata?.cover_id ? `<small>${esc(tr("Обложка по шаблону", "Template cover", "Үлгі бойынша мұқаба"))}</small>` : ""}${missingDescription ? `<small>${esc(tr("Нет аннотации", "No description", "Аңдатпа жоқ"))}</small>${bookExcerptButton(b)}` : ""}${localExtraction ? btn("enrich-book", tr("Извлечь из файла", "Extract from file", "Файлдан алу"), "refresh", "small outline", id) : ""}${btn("metadata-candidates", tr("Найти в сети", "Find online", "Интернеттен табу"), "search", "small ghost", id)}${btn("edit-book-metadata", tr("Изменить", "Edit", "Өзгерту"), "edit", "small ghost", id)}</div></div>`;
  }).join("");
  const content = error ? noData("warning", tr("Не удалось проверить метаданные", "Could not check metadata", "Метадеректерді тексеру мүмкін болмады"), error, btn("metadata-page", tr("Повторить", "Retry", "Қайталау"), "refresh", "primary"))
    : loading ? `<p role="status">${esc(tr("Проверяем каталог…", "Checking the catalog…", "Каталог тексерілуде…"))}</p>`
      : cards ? `<div class="book-grid" style="--cover-width:155px">${cards}</div>`
        : noData("check", tr("Пропусков нет", "No missing metadata", "Жетіспейтін мәліметтер жоқ"), tr("У всех книг в каталоге есть обложка и описание.", "All catalog books have a cover and description.", "Каталогтағы барлық кітаптардың мұқабасы мен сипаттамасы бар."));
  return `<section class="page"><div class="page-inner">${sectionTitle(viewLabel("metadata"), tr("Книги без обложки или описания. Извлечение работает с исходными файлами.", "Books without a cover or description. Extraction uses the source files.", "Мұқабасы немесе сипаттамасы жоқ кітаптар. Мәліметтер түпнұсқа файлдардан алынады."), btn("enrich-all", tr("Обработать до 100 книг", "Process up to 100 books", "100 кітапқа дейін өңдеу"), "refresh", "primary"))}${pagination}${content}</div></section>`;
}
async function browseOPDS(id, request = {}, history = [], firstPage) {
  if (!opdsAvailable()) return;
  const source = S.sources.find((s) => s.id === id) || (S.opds?.source.id === id ? S.opds.source : null);
  if (source?.kind !== "opds" || !source.enabled) return;
  const previous = S.opds?.source?.id === id ? S.opds : null;
  const catalog = S.opds = {
    source, request, history, feed: null, offset: 0, loading: true, error: "",
    searchable: previous?.searchable || false,
    modes: previous?.modes || [],
    mode: request.mode ?? previous?.mode,
    term: request.query ?? request.term ?? (request.url ? previous?.term || "" : ""),
  };
  S.view = "opds";
  S.sidebar = false;
  recordView("opds");
  render();
  try {
    const signal = abort("opds");
    const feed = firstPage || await fetchOPDS(id, request, signal);
    if (S.opds !== catalog) return;
    catalog.feed = feed;
    const count = opdsSections(feed).length + (feed.entries?.length || 0);
    catalog.offset = Math.min(request.offset || 0, Math.max(0, Math.floor((count - 1) / opdsPageSize) * opdsPageSize));
    catalog.searchable ||= !!feed.search;
    catalog.modes = feed.search_modes || catalog.modes;
  } catch (e) {
    if (e.name === "AbortError" || S.opds !== catalog) return;
    catalog.error = e.message;
  } finally {
    catalog.loading = false;
    if (S.opds === catalog && S.view === "opds") render();
  }
}
function fetchOPDS(id, request, signal) {
  const query = request.query ? { q: request.query, mode: request.mode || "" } : { url: request.url || "" };
  return api(`/sources/${encodeURIComponent(id)}/browse?${new URLSearchParams(query)}`, { signal });
}
function followOPDS(request) {
  const { source, history, request: current, offset } = S.opds;
  return browseOPDS(source.id, request, [...history.slice(-49), { ...current, offset }]);
}
function opdsLink(link, title, iconName, css = "small outline", source = "") {
  return btn("opds-link", title, iconName, css, `data-url="${esc(link.url)}" ${source}`);
}
const opdsDownloads = new Set();
const opdsDownloadKey = (id, url) => `${id}\n${url}`;
const opdsSections = feed => (feed?.links || []).filter(({ rel }) => !["search", "start", "next", "previous", "prev", "up", "last", "first"].some((control) => (rel || "").split(/\s+/).includes(control)));
const opdsPageSize = 60;
const opdsSearchPreviewSize = 12;
const opdsShelfCatalogLimit = 128;
const opdsSearchWorkers = 3;
const opdsRequestLimit = opdsSearchWorkers + 1;

const discoveryLabels = {
  opds: ["Новинки OPDS", "New in OPDS", "OPDS жаңалықтары"], genres: ["По жанру", "By genre", "Жанр бойынша"],
  series: ["По серии", "Series to discover", "Серия бойынша"], next: ["Следующая в серии", "Next in the series", "Сериядағы келесі кітап"],
};
const discoveryLanes = new Map();
const discoveryPageCache = new Map();
const discoveryCacheTTL = 15 * 60_000;
let discoveryRevision = 0, preferredDiscoverySource = "";
let onlineDiscoverySources = null, offlineDiscoverySources = null, discoverySourcesFailed = false;
const discoveryAccount = () => JSON.stringify([authToken, S.profile?.id]);
const discoveryRemoteAvailable = () => serverVisible() && (androidClient || !S.offline && navigator.onLine !== false);

function cancelHiddenWidgets() {
  for (const name of S.config.library.hidden_discovery || []) {
    const lane = discoveryLanes.get(name);
    lane?.controller.abort();
    lane?.device?.controller.abort();
    discoveryLanes.delete(name);
  }
  for (const name of ["reading", "recent", "collections"]) {
    if (S.config.library.home_sections?.includes(name)) continue;
    controllers.get(`home-${name}`)?.abort();
    if (androidClient) for (const scope of ["device", "server"]) controllers.get(`home-${name}-${scope}`)?.abort();
  }
}

function clearLibraryDiscovery() {
  for (const lane of discoveryLanes.values()) {
    lane.controller.abort();
    lane.device?.controller.abort();
  }
  discoveryLanes.clear();
  discoveryPageCache.clear();
  onlineDiscoverySources = null;
  offlineDiscoverySources = null;
  discoverySourcesFailed = false;
  for (const track of document.querySelectorAll("#library-discovery .discovery-track")) track.replaceChildren();
}

function interruptDiscoveryLane(lane) {
  if (!lane.loading) return;
  lane.controller.abort();
  lane.controller = new AbortController();
  lane.loading = false;
  lane.retry = true;
}

function discoveryVisible() {
  const { q, format, genre, offset, device, status, favorite, source_id, collection_id, author, series, rules, index_deleted } = S.filter;
  return !S.lanReader && S.view === "library" && S.librarySection === "all" &&
    !q?.trim() && !format?.length && !genre?.length && !offset && !device && !status &&
    !favorite && !source_id && !collection_id && !author && !series && !rules && !index_deleted;
}

function discoverySources() {
  if (!opdsAvailable()) return [];
  const sources = serverVisible() ? (onlineDiscoverySources || offlineDiscoverySources) : offlineDiscoverySources;
  return (sources || []).filter((source) => source.kind === "opds" && source.enabled);
}

function discoveryCard(book, subtitle = bookAuthors(book), device = false) {
  return `<button type="button" class="discovery-card" data-action="discovery-book" data-id="${esc(book.id)}" data-discovery-device="${device}">
    <img class="discovery-cover" src="${cover(book)}" alt="" loading="lazy" decoding="async">
    <strong>${esc(bookTitle(book))}</strong><small>${esc(subtitle)}</small></button>`;
}

function discoveryArtwork(entry) {
  const images = (entry.links || []).filter(({ rel }) => /^(?:https?:\/\/opds-spec\.org\/(?:image|thumbnail)|x-stanza-cover-image(?:-thumbnail)?)$/i.test(rel));
  const url = (images.find(({ rel }) => rel.endsWith("thumbnail")) || images[0])?.url;
  if (!/^https:\/\/flibusta\.is\/i\/[^?#]+\.(jpe?g|png|webp)(?:\?|$)/i.test(url || "")) return icon("book");
  return `${icon("book")}<img src="${esc(url)}" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer">`;
}

const discoveryBookKey = (book) => book.remote_id || book.id;

function discoveryEntries(lane) {
  if (lane.name === "opds") return lane.items.map((item, index) => ({ item, key: item.key || index, index }));
  const entries = new Map();
  const remoteItems = !lane.device || lane.device.resolved ? lane.items : [];
  for (const [items, device] of [[lane.device?.items || [], true], [remoteItems, false]]) {
    for (const item of items) {
      const metadata = item.book.metadata || {};
      let key = discoveryBookKey(item.book);
      if (lane.name !== "genres" && item.book.series_group) {
        key = item.book.series_group;
      } else if (lane.name !== "genres" && metadata.series) {
        const localKey = JSON.stringify([metadata.series, metadata.language, metadata.authors?.[0] || ""]);
        key = device || entries.has(localKey) ? localKey : JSON.stringify([metadata.series, metadata.language]);
      }
      if (!entries.has(key)) entries.set(key, { item, key, device, volumes: new Map() });
      if (lane.name !== "next") continue;
      const { volumes } = entries.get(key);
      for (const book of item.books?.length ? item.books : [item.book]) {
        if (item.book.series_group && book.series_group !== item.book.series_group) continue;
        if (!volumes.has(discoveryBookKey(book))) volumes.set(discoveryBookKey(book), { book, device });
      }
    }
  }
  return [...entries.values()];
}

function discoveryEntryHTML(lane, { item, index, device, volumes }) {
  if (lane.name === "opds") {
    const title = item.metadata?.title || "—";
    return `<button type="button" class="discovery-card" data-action="discovery-opds-details" data-index="${index}">
      <span class="discovery-cover discovery-artwork">${discoveryArtwork(item)}</span>
      <strong>${esc(title)}</strong><small>${esc(item.metadata?.authors?.join(", ") || "")}</small></button>`;
  }
  const series = item.book.metadata?.series;
  const genre = genreLabel(item.genre, item.genre_label);
  if (lane.name === "genres") return discoveryCard(item.book, [bookAuthors(item.book), genre].filter(Boolean).join(" · "), device);
  const seriesAttrs = `${seriesOrderAttrs(item.book, device)} data-all-authors="${!device}"`;
  if (lane.name === "series") return `<button type="button" class="discovery-card" data-action="open-series-order" ${seriesAttrs}>
    <img class="discovery-cover" src="${cover(item.book)}" alt="" loading="lazy" decoding="async">
    <strong>${esc(series || bookTitle(item.book))}</strong><small>${esc(genre || bookAuthors(item.book))}</small></button>`;
  const sorted = [...volumes.values()].sort((a, b) =>
    (a.book.metadata?.series_index || Infinity) - (b.book.metadata?.series_index || Infinity));
  return `<section class="discovery-series"><h3>${btn("open-series-order", series || bookTitle(item.book), "layers", "small ghost", seriesAttrs)}</h3>
    <div class="discovery-volumes">${sorted.map(({ book, device }) => discoveryCard(book, seriesEntryLabel(book), device)).join("")}</div></section>`;
}

function updateDiscoveryTrack(track, lane, newScope) {
  if (newScope) track.replaceChildren();
  const left = newScope ? lane.left : track.scrollLeft;
  const prior = new Map([...track.children].map((node) => [node.discoveryKey, node]));
  const boundary = track.getBoundingClientRect().left;
  const anchor = left > 0 ? [...prior.values()].find((node) => node.getBoundingClientRect().right > boundary) : null;
  const anchorOffset = anchor?.getBoundingClientRect().left ?? 0;
  let position = track.firstElementChild;
  for (const entry of discoveryEntries(lane)) {
    const html = discoveryEntryHTML(lane, entry);
    const old = prior.get(entry.key);
    let node = old;
    if (old?.discoveryHTML !== html) {
      const template = document.createElement("template");
      template.innerHTML = html;
      node = template.content.firstElementChild;
      node.discoveryKey = entry.key;
      node.discoveryHTML = html;
      if (old) {
        old.replaceWith(node);
        if (position === old) position = node;
      }
    }
    if (node !== position) track.insertBefore(node, position);
    position = node.nextElementSibling;
    prior.delete(entry.key);
  }
  for (const node of prior.values()) node.remove();
  scheduleImageObservation();
  if (!track.closest(".library-discovery").hidden) {
    const updatedAnchor = anchor && [...track.children].find((node) => node.discoveryKey === anchor.discoveryKey);
    track.scrollLeft = updatedAnchor ? track.scrollLeft + updatedAnchor.getBoundingClientRect().left - anchorOffset : left;
    lane.left = track.scrollLeft;
  }
}

function opdsErrorMessage(error, fallback = error) {
  return /x509: certificate has expired or is not yet valid/i.test(error || "")
    ? tr("Сертификат внешнего каталога истёк или ещё не действует. Проверьте дату устройства и повторите позже.", "The external catalog certificate has expired or is not yet valid. Check your device date and try again later.", "Сыртқы каталог сертификатының мерзімі өткен немесе ол әлі жарамсыз. Құрылғының күнін тексеріп, кейінірек қайталаңыз.")
    : fallback;
}
function discoveryPlaceholder(lane, attrs, loading, error) {
  if (error) return ["warning", lane.name === "opds"
    ? opdsErrorMessage(error, tr("Не удалось загрузить новинки OPDS. Проверьте подключение к интернету.", "Could not load new OPDS releases. Check your internet connection.", "OPDS жаңалықтарын жүктеу мүмкін болмады. Интернет қосылымын тексеріңіз."))
    : tr("Не удалось загрузить подборку", "Could not load this selection", "Топтаманы жүктеу мүмкін болмады"),
    btn("discovery-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline", attrs) + (lane.name === "opds" ? btn("widgets", widgetsLabel(), "settings", "small ghost") : "")];
  if (loading) return ["clock", lane.name === "opds" ? tr("Загружаем новинки OPDS…", "Loading new OPDS releases…", "OPDS жаңалықтары жүктеліп жатыр…")
    : tr("Загружаем подборку…", "Loading selection…", "Топтама жүктеліп жатыр…")];
  if (lane.name === "opds") {
    const mayLoad = androidClient && opdsAvailable() || discoveryRemoteAvailable();
    if (!mayLoad) return ["globe", tr("Новинки OPDS появятся, когда каталог будет доступен", "OPDS releases appear when a catalog is reachable", "Каталог қолжетімді болғанда OPDS жаңалықтары көрсетіледі")];
    if (!lane.source && discoverySourcesFailed) return ["warning", tr("Не удалось открыть список каталогов OPDS", "Could not open the OPDS catalog list", "OPDS каталогтар тізімін ашу мүмкін болмады"),
      btn("discovery-sources-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline")];
    if (!lane.source && !(serverVisible() ? onlineDiscoverySources : offlineDiscoverySources)) return ["clock", tr("Проверяем каталоги OPDS…", "Checking OPDS catalogs…", "OPDS каталогтары тексеріліп жатыр…")];
    if (!lane.source) return ["globe", tr("Подключите каталог OPDS, чтобы увидеть новинки", "Connect an OPDS catalog to see new releases", "Жаңалықтарды көру үшін OPDS каталогын қосыңыз"),
      discoveryRemoteAvailable() ? btn("navigate", tr("Источники", "Sources", "Дереккөздер"), "folder", "small outline", 'data-view="sources"') : ""];
    return ["book", tr("В этом каталоге пока нет ленты новинок", "This catalog has no new releases feed yet", "Бұл каталогта әзірге жаңалықтар таспасы жоқ")];
  }
  if (!lane.available && !lane.device?.items.length && lane.device) return ["book", lane.name === "next"
    ? tr("На устройстве нет следующих томов", "There are no upcoming volumes on this device", "Құрылғыда келесі томдар жоқ")
    : tr("На устройстве пока нет новых книг по вашим жанрам", "No new on-device books match your genres yet", "Құрылғыда жанрларыңызға сай жаңа кітаптар әзірге жоқ")];
  if (!lane.available) return ["clock", tr("Подборка появится при подключении к серверу", "This selection will be available when the server is connected", "Серверге қосылғанда топтама көрсетіледі")];
  return ["book", lane.name === "next"
    ? tr("Пока нет доступных продолжений серий", "No upcoming volumes are available yet", "Сериялардың қолжетімді жалғасы әзірге жоқ")
    : tr("Пока нет новых книг по жанрам из вашей истории чтения", "No new books match the genres in your reading history yet", "Оқу тарихыңыздағы жанрларға сай жаңа кітаптар әзірге жоқ")];
}

function paintDiscoveryLane(lane) {
  const root = document.getElementById("library-discovery");
  if (!root || discoveryLanes.get(lane.name) !== lane) return;
  let section = root.querySelector(`[data-discovery-lane="${lane.name}"]`);
  const title = tr(...discoveryLabels[lane.name]);
  const attrs = `data-lane="${lane.name}"`;
  if (!section) {
    const html = `<section class="discovery-lane" data-discovery-lane="${lane.name}" aria-labelledby="discovery-title-${lane.name}">
      <div class="discovery-heading"><h2 id="discovery-title-${lane.name}">${esc(title)}</h2>
        <div class="discovery-arrows">${ib("discovery-scroll", tr("Прокрутить влево", "Scroll left", "Солға айналдыру"), "left", "", `${attrs} data-delta="-1" disabled`)}${ib("discovery-scroll", tr("Прокрутить вправо", "Scroll right", "Оңға айналдыру"), "right", "", `${attrs} data-delta="1"`)}</div></div>
      <div class="discovery-body"><div class="discovery-track" aria-label="${esc(title)}"></div>
        <div class="discovery-placeholder" aria-live="polite" hidden></div></div>
      <div class="discovery-message" aria-live="polite"></div></section>`;
    const order = Object.keys(discoveryLabels);
    const next = [...root.children].find((el) => order.indexOf(el.dataset.discoveryLane) > order.indexOf(lane.name));
    if (next) next.insertAdjacentHTML("beforebegin", html);
    else root.insertAdjacentHTML("beforeend", html);
    section = root.querySelector(`[data-discovery-lane="${lane.name}"]`);
  }
  let track = section.querySelector(".discovery-track");
  const newScope = section.discoveryLane !== lane;
  const changed = newScope || section.discoveryItems !== lane.items || section.discoveryDeviceItems !== lane.device?.items ||
    section.discoveryDeviceResolved !== lane.device?.resolved;
  if (newScope) {
    section.querySelector("h2").textContent = title;
    if (section.discoveryLane) {
      // У нового источника собственная область прокрутки, поэтому события прежней ленты не переносятся.
      const nextTrack = track.cloneNode(false);
      track.replaceWith(nextTrack);
      track = nextTrack;
    }
    track.setAttribute("aria-label", title);
  }
  if (changed) {
    updateDiscoveryTrack(track, lane, newScope);
    section.discoveryLane = lane;
    section.discoveryItems = lane.items;
    section.discoveryDeviceItems = lane.device?.items;
    section.discoveryDeviceResolved = lane.device?.resolved;
  }
  if (lane.name === "opds") {
    const sources = discoverySources();
    const select = section.querySelector("#discovery-opds-source");
    if (!lane.available) {
      if (select) select.disabled = true;
    } else if (sources.length <= 1) select?.remove();
    else {
      const list = JSON.stringify(sources.map(({ id, name }) => [id, name]));
      if (select?.dataset.sources !== list) {
        select?.remove();
        section.querySelector("h2").insertAdjacentHTML("afterend", `<select id="discovery-opds-source" data-sources="${esc(list)}" aria-label="${esc(tr("Источник новинок OPDS", "OPDS source for new books", "OPDS жаңалықтарының дереккөзі"))}">${sources.map((source) => option(source.id, source.name, lane.source.id)).join("")}</select>`);
      } else select.disabled = false;
    }
  }
  const empty = !track.children.length;
  const loading = lane.loading || lane.device?.loading;
  const error = (lane.available && lane.error) || lane.device?.error;
  track.tabIndex = empty ? -1 : 0;
  const placeholder = section.querySelector(".discovery-placeholder");
  if (empty) {
    const [symbol, label, action = ""] = discoveryPlaceholder(lane, attrs, loading, error);
    const content = `${icon(symbol)}<span>${esc(label)}</span>${action}`;
    if (placeholder.innerHTML !== content) placeholder.innerHTML = content;
  }
  placeholder.hidden = !empty;
  if (track.dataset.available !== String(lane.available) || changed) {
    track.dataset.available = String(lane.available);
    for (const button of track.querySelectorAll("button")) button.setAttribute("aria-disabled", String(!lane.available && button.dataset.discoveryDevice !== "true"));
  }
  if (lane.name === "opds") for (const button of layer.querySelectorAll("[data-opds-discovery]"))
    button.setAttribute("aria-disabled", String(!lane.available || button.dataset.opdsDiscovery !== lane.seed));
  const status = section.querySelector(".discovery-message");
  const message = empty ? "" : error ? `<span>${esc(tr("Не удалось обновить подборку", "Could not refresh this selection", "Топтаманы жаңарту мүмкін болмады"))}</span>${btn("discovery-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline", attrs)}`
    : loading ? esc(tr("Загружаем…", "Loading…", "Жүктелуде…"))
      : !lane.available && lane.items.length ? esc(tr("Книги с сервера недоступны офлайн", "Server books are unavailable offline", "Сервердегі кітаптар офлайн қолжетімсіз"))
        : lane.name === "opds" && lane.catalogURL ? btn("discovery-opds-catalog", tr("Открыть каталог новинок", "Open new releases catalog", "Жаңалықтар каталогын ашу"), "right", "small ghost")
        : lane.name === "genres" || lane.name === "series" ? esc(tr("По жанрам книг, которые вы читаете или уже прочитали", "Based on the genres of books you are reading or have finished", "Оқып жатқан немесе оқып болған кітаптарыңыздың жанрлары бойынша")) : "";
  if (status.innerHTML !== message) status.innerHTML = message;
  syncDiscoveryArrows(track, lane);
}

function syncDiscoveryArrows(track, lane) {
  const section = track.closest("[data-discovery-lane]");
  section.querySelector('[data-delta="-1"]').disabled = track.scrollLeft < 2;
  section.querySelector('[data-delta="1"]').disabled =
    (track.scrollLeft + track.clientWidth >= track.scrollWidth - 2) && ![lane, lane.device].some((feed) => feed?.available && feed.more && !feed.loading);
}

async function discoveryDeviceRequest(path, signal) {
  const response = await fetch(path, { signal, cache: "no-store", headers: { Accept: "application/json" } });
  const data = await response.json();
  if (!response.ok) throw new Error(data?.error || tr("Не удалось открыть подборку на устройстве", "Could not open the on-device selection", "Құрылғыдағы топтаманы ашу мүмкін болмады"));
  return data;
}

async function discoverOPDSPage(source, url, signal) {
  const key = JSON.stringify([authToken, S.profile?.id, S.android?.online, source.id, source.url, url]);
  const cached = discoveryPageCache.get(key);
  if (cached?.until > Date.now()) return cached.feed;
  const feed = await fetchOPDS(source.id, { url }, signal);
  if (signal.aborted) throw signal.reason || new DOMException("", "AbortError");
  const links = opdsSections(feed);
  const recent = links.find(({ rel }) => /(?:^|\s)https?:\/\/opds-spec\.org\/sort\/new(?:\s|$)/i.test(rel || "")) ||
    links.find(({ title }) => /^(?:все\s+)?новинки$|^новые поступления$|^(?:all )?new (?:arrivals|books|releases)$|^recently added$/i.test(title?.trim() || ""));
  const entries = new Map();
  for (const item of feed.entries || []) {
    if (!entries.has(item.key)) entries.set(item.key, item);
    if (entries.size > opdsPageSize) break;
  }
  const preview = { url: feed.url, next: feed.next, recent: recent?.url, entries: [...entries.values()] };
  if (discoveryPageCache.size >= 12) discoveryPageCache.delete(discoveryPageCache.keys().next().value);
  discoveryPageCache.set(key, { feed: preview, until: Date.now() + discoveryCacheTTL });
  return preview;
}

function discoveryOPDSLink(lane, address) {
  if (!address || !lane.opdsOrigin) return "";
  const link = opdsAddress(address, lane.opdsOrigin);
  return link?.origin === lane.opdsOrigin ? link.href : "";
}

function opdsAddress(address, base) {
  try {
    const url = new URL(address, base);
    if (["http:", "https:"].includes(url.protocol) && !url.username && !url.password) return url;
  } catch {}
  return null;
}

async function firstOPDSReleases(lane, signal) {
  let url = "";
  const visited = new Set();
  for (let depth = 0; depth < 3; depth++) {
    visited.add(url);
    const feed = await discoverOPDSPage(lane.source, url, signal);
    if (!depth) {
      lane.opdsOrigin = opdsAddress(lane.source.url || feed.url || "")?.origin || "";
    }
    if (depth > 0 && feed.entries?.length) return feed;
    const next = discoveryOPDSLink(lane, feed.recent);
    if (feed.entries?.length && next === feed.url) return feed;
    if (!next || visited.has(next)) return depth === 0 ? {} : feed;
    url = next;
  }
  return {};
}

function loadDiscoveryLane(lane) {
  return Promise.all([loadDiscoveryFeed(lane, lane), lane.device && loadDiscoveryFeed(lane, lane.device)]);
}

async function loadDiscoveryFeed(lane, feed) {
  if (!feed.available || (!feed.more && !feed.replacing) || feed.loading || !discoveryVisible()) return;
  feed.loading = true;
  feed.retry = false;
  feed.error = "";
  paintDiscoveryLane(lane);
  const parent = feed.controller;
  const controller = new AbortController();
  const cancel = () => controller.abort();
  parent.signal.addEventListener("abort", cancel, { once: true });
  const timer = setTimeout(() => controller.abort(new DOMException(tr("Каталог не ответил вовремя", "The catalog took too long to respond", "Каталог уақытында жауап бермеді"), "TimeoutError")), feed === lane ? 12_000 : 2500);
  const signal = controller.signal;
  const isCurrent = () => !parent.signal.aborted && feed.controller === parent && discoveryLanes.get(lane.name) === lane;
  const replace = feed.replacing;
  const request = { ...feed, cursor: replace ? "" : feed.cursor, offset: replace ? 0 : feed.offset, pages: new Set(replace ? [] : feed.pages) };
  const items = replace ? [] : feed.items;
  const remaining = (lane.name === "next" ? 12 : opdsPageSize) - items.length;
  let batch = [];
  try {
    if (lane.name === "opds") {
      const page = request.cursor ? await discoverOPDSPage(request.source, request.cursor, signal) : await firstOPDSReleases(request, signal);
      if (!isCurrent()) return;
      if (request.cursor) request.pages.add(request.cursor);
      const seen = new Set(items.map((item) => item.key));
      batch = (page.entries || []).filter((item) => {
        if (seen.has(item.key)) return false;
        seen.add(item.key);
        return true;
      });
      const url = discoveryOPDSLink(request, page.url || request.cursor);
      request.cursor = discoveryOPDSLink(request, page.next);
      request.more = !!request.cursor && !request.pages.has(request.cursor) && request.pages.size < 48;
      request.catalogURL = (batch.length > remaining || (batch.length === remaining && request.more)) ? url : "";
    } else {
      const query = queryString({ lane: lane.name, seed: feed.seed, offset: request.offset, limit: 12,
        language: S.filter.language, availability: S.filter.availability });
      const page = feed === lane ? await api(`/discovery?${query}`, { signal }) : await discoveryDeviceRequest(`/android/discovery?${query}`, signal);
      if (!isCurrent()) return;
      batch = page.items || [];
      request.offset += batch.length;
      request.more = batch.length > 0 && request.offset < page.total;
    }
    const { offset, cursor, more, pages, opdsOrigin, catalogURL } = request;
    Object.assign(feed, { offset, cursor, more: more && batch.length < remaining, pages, opdsOrigin, catalogURL,
      items: [...items, ...batch.slice(0, remaining)], replacing: false });
  } catch (error) {
    if (isCurrent()) feed.error = error.message;
  } finally {
    clearTimeout(timer);
    parent.signal.removeEventListener("abort", cancel);
    if (isCurrent()) {
      feed.loading = false;
      if (feed !== lane) feed.resolved = true;
      if (!androidClient && !discoveryRemoteAvailable()) mountLibraryDiscovery();
      else paintDiscoveryLane(lane);
    }
  }
}

function mountLibraryDiscovery() {
  const root = document.getElementById("library-discovery");
  if (!root) return;
  if (S.lanReader) {
    root.hidden = true;
    return;
  }
  const reveal = root.hidden && discoveryVisible();
  root.hidden = !discoveryVisible();
  const auth = discoveryAccount(), online = S.android?.online, language = uiLanguage();
  const scope = JSON.stringify([auth, language, S.filter.language, S.filter.availability]);
  const remote = discoveryRemoteAvailable(), opdsReachable = remote || androidClient && !online && opdsAvailable();
  const sources = discoverySources();
  const preferredSource = sources.find((item) => item.id === preferredDiscoverySource) ||
    sources.find((item) => item.id === "flibusta-opds" || /^https:\/\/flibusta\.is\/opds\/?$/.test(item.url || "")) || sources[0];
  const currentSource = opdsReachable ? preferredSource : null;
  for (const name of Object.keys(discoveryLabels)) {
    let lane = discoveryLanes.get(name);
    if (S.config.library.hidden_discovery?.includes(name)) {
      root.querySelector(`[data-discovery-lane="${name}"]`)?.remove();
      continue;
    }
    const source = name === "opds" ? currentSource || (!remote && lane?.auth === auth && lane.items.length ? lane.source : null) : null;
    const available = name === "opds" ? !!currentSource : remote;
    const sourceURL = source?.url || (lane?.auth === auth && lane.source?.id === source?.id ? lane.source?.url : "") || "";
    const key = name === "opds" ? JSON.stringify([auth, language, source?.id, sourceURL]) : scope;
    if (lane && lane.key !== key) {
      lane.controller.abort();
      lane.device?.controller.abort();
      discoveryLanes.delete(name);
      lane = null;
    }
    if (lane) {
      if (name === "opds") lane.source = source && { ...source, url: sourceURL };
      if (lane.online !== online || lane.available !== available) interruptDiscoveryLane(lane);
      lane.online = online;
      lane.available = available;
    } else {
      const feed = (available) => ({ available, items: [], more: true, loading: false, offset: 0, cursor: "",
        seed: Math.random().toString(36).slice(2), pages: new Set(), controller: new AbortController(), until: Date.now() + discoveryCacheTTL, revision: discoveryRevision });
      lane = { ...feed(available), name, key, auth, online, source: source && { ...source, url: sourceURL }, left: 0,
        device: androidClient && name !== "opds" ? { ...feed(true), downloaded: S.android?.downloaded } : null };
      discoveryLanes.set(name, lane);
    }
    paintDiscoveryLane(lane);
    if (reveal) root.querySelector(`[data-discovery-lane="${name}"] .discovery-track`).scrollLeft = lane.left;
    for (const feed of [lane, lane.device].filter(Boolean)) {
      const changedDownloads = feed !== lane && feed.downloaded !== S.android?.downloaded;
      if (!root.hidden && feed.available && (changedDownloads || feed.until <= Date.now() || (name !== "opds" && feed.revision !== discoveryRevision))) {
        interruptDiscoveryLane(feed);
        feed.replacing = feed.retry = true;
        feed.until = Date.now() + discoveryCacheTTL;
        feed.revision = discoveryRevision;
        if (feed !== lane) feed.downloaded = S.android?.downloaded;
      }
      if (feed.retry || (!feed.items.length && !feed.error)) fire(loadDiscoveryFeed(lane, feed));
    }
  }
}

let libraryOPDS;
const opdsShelf = () => androidCatalogGrouped() && androidSearchShelf();
const opdsShelfKey = (shelf) => shelf ? JSON.stringify([androidSearchKey(), shelf.query, serverVisible()]) : "";
function librarySearchQuery() {
  const { q, device, status, favorite, source_id, collection_id, author, series, rules, availability, index_deleted } = S.filter;
  if (opdsShelf()) return q?.trim() || "";
  return S.view === "library" && S.librarySection === "all" &&
    !device && !status && !favorite && !source_id && !collection_id && !author && !series && !rules && !availability && !index_deleted ? q?.trim() || "" : "";
}
const libraryOPDSQuery = () => opdsAvailable() ? librarySearchQuery() : "";
const groupedOPDS = () => !!androidLibrarySearch && androidLibrarySearch.key === androidSearchKey();
function stopLibraryOPDS() {
  libraryOPDS?.controller.abort();
  libraryOPDS = null;
}
function updateLibraryOPDSContent() {
  const grouped = document.getElementById("catalog-opds");
  if (grouped && groupedOPDS()) {
    grouped.innerHTML = androidOPDSSearchHTML();
    return;
  }
  const panel = document.getElementById("catalog-empty");
  if (panel) panel.innerHTML = libraryOPDSHTML() || catalogEmptyHTML();
}
function searchLibraryOPDS(retry = false) {
  const query = libraryOPDSQuery();
  const shelf = opdsShelf(), shelfKey = opdsShelfKey(shelf);
  const grouped = groupedOPDS();
  const confirmed = grouped || emptyCatalogFilter === queryString(S.filter);
  const eligible = opdsAvailable() && (query || shelf?.query) && runeLength(query) <= 256 && confirmed
    ? S.sources.filter(source => source.kind === "opds" && source.enabled) : [];
  const sources = shelf ? eligible.slice(0, opdsShelfCatalogLimit) : eligible;
  if (!sources.length) {
    if (libraryOPDS && (libraryOPDS.query !== query || !emptyCatalogFilter || confirmed)) {
      stopLibraryOPDS();
      updateLibraryOPDSContent();
    }
    return;
  }
  const account = grouped ? androidSearchAccount() : null;
  const key = JSON.stringify([query, grouped ? account : serverVisible(), shelfKey, sources.map(source => [source.id, source.name, source.url])]);
  let search = libraryOPDS;
  const same = search?.key === key;
  if (same) {
    if (!retry || search.loading) return;
  } else {
    stopLibraryOPDS();
    const results = sources.map(source => ({ source, mode: "books", feed: null, failed: false }));
    const filter = shelf?.query ? opdsShelfRules(parseQuery(shelf.query), S.filter) : null;
    search = libraryOPDS = { query, key, account, shelfKey, filter, grouped, controller: new AbortController(), results,
      limitedSources: sources.length < eligible.length };
  }
  const { results } = search;
  const queue = retry && same ? results.filter((result) => result.failed) : [...results];
  if (!queue.length) return;
  search.loading = true;
  updateLibraryOPDSContent();
  async function searchSources() {
    while (queue.length && activeLibraryOPDS(search)) {
      const result = queue.shift();
      await loadLibraryOPDSResult(search, result, result.request || { query });
    }
  }
  void Promise.all(queue.slice(0, opdsSearchWorkers).map(searchSources)).then(() => {
    if (!activeLibraryOPDS(search)) return;
    search.loading = false;
    updateLibraryOPDSContent();
  });
}
function activeLibraryOPDS(search) {
  return libraryOPDS === search && opdsAvailable() && !search.controller.signal.aborted && search.query === libraryOPDSQuery() &&
    search.shelfKey === opdsShelfKey(opdsShelf()) && (!search.grouped || search.account === androidSearchAccount());
}
async function loadLibraryOPDSResult(search, result, request) {
  const { controller, grouped, filter } = search;
  result.pending = true;
  result.failed = false;
  result.request = request;
  updateLibraryOPDSContent();
  try {
    const find = () => fetchOPDS(result.source.id, { ...request, mode: result.mode }, controller.signal);
    let feed = await find();
    if (!activeLibraryOPDS(search)) return;
    if (request.query && !feed.entries?.length && result.mode === "books" && feed.search_modes?.includes("authors")) {
      result.mode = "authors";
      feed = await find();
      if (!activeLibraryOPDS(search)) return;
    }
    const entries = feed.entries || [];
    const links = opdsSections(feed);
    if (filter) {
      result.feed = filterLibraryOPDSShelfPage(search, result, feed, entries, links);
      result.page = (result.page || 0) + 1;
    } else {
      if (grouped && entries.length + links.length <= opdsPageSize) {
        const size = new TextEncoder().encode(JSON.stringify(feed)).byteLength;
        if (size + (search.firstPageSize || 0) <= 512 * 1024) {
          result.firstPage = feed;
          search.firstPageSize = size + (search.firstPageSize || 0);
        }
      }
      result.feed = { entries: entries.slice(0, opdsSearchPreviewSize), links: links.slice(0, opdsSearchPreviewSize),
        more: !!feed.next || entries.length > opdsSearchPreviewSize || links.length > opdsSearchPreviewSize };
    }
  } catch {
    if (activeLibraryOPDS(search)) result.failed = true;
  } finally {
    result.pending = false;
    if (activeLibraryOPDS(search)) updateLibraryOPDSContent();
  }
}
function filterLibraryOPDSShelfPage(search, result, feed, records, sections) {
  const missing = new Set();
  const entries = [], links = [];
  const encoder = new TextEncoder();
  let remaining = Math.floor(512 * 1024 / search.results.length);
  let limited = records.length > opdsPageSize || sections.length > opdsSearchPreviewSize;
  function fits(item) {
    const size = encoder.encode(JSON.stringify(item)).length;
    if (size > remaining) {
      limited = true;
      return false;
    }
    remaining -= size;
    return true;
  }
  const next = feed.next && feed.next !== feed.url && feed.next !== result.request.url && fits(feed.next) ? feed.next : "";
  const previous = feed.links?.find(({ rel }) => (rel || "").split(/\s+/).some((part) => part === "prev" || part === "previous"))?.url;
  for (const record of records.slice(0, opdsPageSize)) {
    const variants = (record.links || []).filter((link) => link.format && search.filter.matches(record, link, result.source.id, missing));
    if (variants.length) {
      const item = { ...record, links: variants };
      if (fits(item)) entries.push(item);
    }
  }
  for (const section of sections.slice(0, opdsSearchPreviewSize)) if (fits(section)) links.push(section);
  return { entries, links, next, previous: previous && fits(previous) ? previous : "", limited, missing };
}

function shelfOPDSResult(search, element) {
  if (!search?.filter || !activeLibraryOPDS(search)) return null;
  const result = search.results.find(({ source }) => source.id === element.dataset.opdsSource);
  return result && Number(element.dataset.opdsShelfPage) === (result.page || 0) ? result : null;
}
const opdsSlotsFull = (search) => search.results.filter(({ pending }) => pending).length >= opdsRequestLimit;
async function followShelfOPDS(element, retry = false) {
  const search = libraryOPDS;
  const result = shelfOPDSResult(search, element);
  if (!result || result.pending || opdsSlotsFull(search)) return;
  // При ошибке повторяем только страницу этого каталога.
  const request = retry ? result.request : { url: element.dataset.url || "" };
  if (!request) return;
  return loadLibraryOPDSResult(search, result, request);
}
function libraryOPDSHTML() {
  const search = libraryOPDS;
  const grouped = groupedOPDS();
  if (!search || !activeLibraryOPDS(search) ||
    (grouped ? search.account !== androidSearchAccount() : emptyCatalogFilter !== queryString(S.filter))) return "";
  const waitingForDevice = grouped && !androidLibrarySearch.groups[0].ready;
  const waitingMessage = tr("Ждём книги на устройстве…", "Waiting for books on this device…", "Құрылғыдағы кітаптарды күтіп тұрмыз…");
  const scoped = !!search.filter, opdsBusy = scoped && opdsSlotsFull(search);
  const localISBN = new Set(grouped ? androidSearchBooks(androidLibrarySearch).flat().map((book) => isbnSearchKey(book.metadata)).filter(Boolean) : []);
  const seenEntries = new Set();
  const seenURLs = new Set();
  const found = search.results.flatMap(({ source, feed, mode, failed, pending, page, request }) => {
    if (!scoped && !feed) return [];
    const origin = `data-opds-source="${esc(source.id)}" data-mode="${mode}"${scoped ? ` data-opds-shelf-page="${page || 0}"` : ""}`;
    const navigation = origin + (scoped && (pending || opdsBusy) ? " disabled" : "");
    const books = waitingForDevice ? "" : opdsBooksHTML(source.id, feed, origin, 0, grouped ? (entry) => {
      const { language, genres } = entry.metadata || {};
      if (!scoped && (S.filter.language?.length && language && !S.filter.language.includes(language) ||
        S.filter.genre?.length && genres?.length && !genres.some((genre) => S.filter.genre.includes(genre)) ||
        S.filter.format?.length && !entry.links?.some((link) => S.filter.format.includes(link.format)))) return false;
      const key = entry.key ? JSON.stringify([source.id, entry.key]) : "";
      const firstLink = entry.links?.find((link) => link.format)?.url;
      const url = scoped ? firstLink : entry.location?.url || firstLink;
      const isbn = isbnSearchKey(entry.metadata);
      if (seenEntries.has(key) || seenURLs.has(url) || localISBN.has(isbn)) return false;
      if (key) seenEntries.add(key);
      if (url) seenURLs.add(url);
      if (isbn) localISBN.add(isbn);
      return true;
    } : undefined);
    const sections = (feed?.links || []).map(link => opdsLink(link, link.title || tr("Открыть раздел", "Open section", "Бөлімді ашу"), "folder", "small outline", navigation));
    if (scoped) {
      if (request?.url || request?.query) sections.push(btn("opds-shelf-root", tr("К началу каталога", "Back to catalog start", "Каталог басына оралу"), "left", "small ghost", navigation));
      if (feed?.previous) sections.push(opdsLink({ url: feed.previous }, tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), "left", "small outline", navigation));
      if (feed?.next) sections.push(opdsLink({ url: feed.next }, tr("Следующая страница", "Next page", "Келесі бет"), "right", "small outline", navigation));
      if (feed?.limited) sections.push(btn("browse-opds", tr("Открыть каталог", "Open catalog", "Каталогты ашу"), "book", "small ghost", `data-id="${esc(source.id)}"`));
      if (failed) sections.push(btn("opds-shelf-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small outline", navigation));
      const loading = pending || !feed && !failed;
      const waiting = waitingForDevice && !!feed?.entries.length;
      const status = loading ? tr("Загружаем страницу…", "Loading page…", "Бет жүктеліп жатыр…")
        : failed ? tr("Не удалось загрузить страницу.", "Could not load the page.", "Бетті жүктеу мүмкін болмады.")
        : waiting ? waitingMessage
        : feed?.limited ? tr("Показана часть страницы каталога.", "Showing part of the catalog page.", "Каталог бетінің бір бөлігі ғана көрсетілді.")
        : !books ? tr("На этой странице совпадений нет.", "No matches on this page.", "Бұл бетте сәйкестік табылмады.") : "";
      return [`<section class="panel stack" aria-busy="${loading || waiting}"><h3>${esc(source.name)}</h3>
        ${status ? `<p role="status" class="muted">${esc(status)}</p>` : ""}${books}
        ${sections.length ? `<div class="row wrap">${sections.join("")}</div>` : ""}</section>`];
    }
    if (!books && !sections.length) return [];
    const more = feed.more ? btn("opds-show-search", tr("Все результаты каталога", "All catalog results", "Каталогтың барлық нәтижелері"), "right", "small ghost", origin) : "";
    return [`<section class="panel stack"><h3>${esc(source.name)}</h3>${books}${sections.length || more ? `<div class="row wrap">${sections.join("")}${more}</div>` : ""}</section>`];
  });
  if (search.filter) {
    const labels = { ...ruleFieldLabels(tr), collection_id: tr("Полка", "Shelf", "Сөре"), rules: tr("Условия полки", "Shelf rules", "Сөре шарттары"),
      q: tr("Сохранённый запрос", "Saved search", "Сақталған іздеу"),
      series_author: tr("Автор серии", "Series author", "Серия авторы"), series_language: tr("Язык серии", "Series language", "Серия тілі"),
      series_group: tr("Группа серии", "Series group", "Серия тобы"), hidden_copies: tr("Скрытые копии", "Hidden copies", "Жасырын көшірмелер") };
    const unavailable = new Set([...search.filter.unsupported, ...search.results.flatMap(({ feed }) => [...(feed?.missing || [])])]);
    const warning = unavailable.size ? `<p class="muted" role="status">${esc(tr("В OPDS нельзя проверить некоторые условия", "Some conditions could not be checked in OPDS", "OPDS каталогында кейбір шарттарды тексеру мүмкін болмады"))}: ${esc([...unavailable].map((field) => labels[field] || field).join(", "))}</p>` : "";
    const limit = search.limitedSources ? `<p class="muted">${esc(tr("Проверена часть каталогов.", "Only some catalogs were checked.", "Каталогтардың бір бөлігі ғана тексерілді."))}</p>` : "";
    return `<section class="library-opds stack"><h2>OPDS</h2>${warning}${limit}${found.join("")}</section>`;
  }
  const failed = search.results.filter(result => result.failed).map(result => result.source.name);
  const status = waitingForDevice && search.results.some(({ feed }) => feed?.entries.length)
    ? waitingMessage
    : search.loading ? tr("Ищем в подключённых OPDS…", "Searching connected OPDS catalogs…", "Қосылған OPDS каталогтарынан іздеп жатырмыз…")
    : !found.length && failed.length < search.results.length ? tr("В проверенных OPDS совпадений нет.", "No matches in the OPDS catalogs checked.", "Тексерілген OPDS каталогтарынан сәйкестік табылмады.") : "";
  const warning = failed.length && !search.loading ? `<p class="muted">${esc(tr("Не удалось проверить", "Could not check", "Тексеру мүмкін болмады"))}: ${esc(failed.join(", "))} ${btn("opds-search-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "small ghost")}</p>` : "";
  return `<section class="library-opds stack"><h2>${esc(found.length ? tr("Найдено в OPDS", "Found in OPDS", "OPDS каталогынан табылды") : tr("Поиск в OPDS", "OPDS search", "OPDS бойынша іздеу"))}</h2>${status ? `<p role="status" class="muted">${esc(status)}</p>` : ""}${found.join("")}${warning}</section>`;
}

function opdsBooksHTML(sourceID, feed, origin = "", offset = 0, visible) {
  const inDiscovery = origin.includes("data-opds-discovery");
  return (feed?.entries || []).map((entry, i) => {
    if (visible && !visible(entry)) return "";
    const index = i + offset;
    const { title, description, authors } = entry.metadata || {};
    const formats = [];
    const related = [];
    for (const [linkIndex, link] of (entry.links || []).entries()) {
      if (link.format) {
        const busy = opdsDownloads.has(opdsDownloadKey(sourceID, link.url));
        formats.push(btn("opds-acquire", `${tr("Скачать", "Download", "Жүктеп алу")} ${link.format.toUpperCase()}`, "download", "small outline", `${origin} data-index="${index}" data-link="${linkIndex}" ${busy ? "disabled" : ""}`));
      } else if (!inDiscovery && link.title && link.type?.includes("atom+xml")) {
        related.push(opdsLink(link, link.title, "right", "small ghost", origin));
      }
    }
    return `<article class="opds-entry">${icon("book")}<div><h3>${esc(title || "—")}</h3>${authors?.length ? `<p>${esc(authors.join(", "))}</p>` : ""}${description ? `<p>${esc(inDiscovery ? description : description.slice(0, 230))}</p>` : ""}${related.length ? `<div class="row wrap">${related.join("")}</div>` : ""}</div><div class="row wrap opds-formats">${formats.join("") || `<small>${esc(tr("Нет доступного формата", "No available format", "Қолжетімді пішім жоқ"))}</small>`}</div></article>`;
  }).join("");
}
function opdsHTML() {
  const o = S.opds;
  if (!o)
    return `<section class="page">${noData("globe", tr("Выберите каталог", "Choose a catalog", "Каталогты таңдаңыз"), "", btn("navigate", tr("Источники", "Sources", "Дереккөздер"), "folder", "primary", 'data-view="sources"'))}</section>`;
  const controls = (serverVisible()
    ? btn("navigate", tr("К источникам", "Back to sources", "Дереккөздерге оралу"), "folder", "", 'data-view="sources"')
    : btn("navigate", tr("В библиотеку", "Back to library", "Кітапханаға оралу"), "book", "", 'data-view="library"')) + btn("opds-root", tr("Начало каталога", "Catalog home", "Каталогтың басты беті"), "globe") +
    (o.history.length ? btn("opds-back", tr("Назад в каталоге", "Back in catalog", "Каталогта артқа"), "left") : "");
  const modes = { books: tr("По названию", "By title", "Атауы бойынша"), authors: tr("По автору", "By author", "Автор бойынша") };
  const form = o.searchable ? `<form id="opds-search-form" class="filters-inline">${o.modes.some((mode) => modes[mode]) ? `<select name="mode" aria-label="${esc(tr("Режим поиска OPDS", "OPDS search type", "OPDS іздеу түрі"))}">${o.modes.filter((mode) => modes[mode]).map((mode) => option(mode, modes[mode], o.mode)).join("")}</select>` : ""}<input type="search" name="q" maxlength="256" required value="${esc(o.term)}" placeholder="${esc(tr("Поиск в каталоге", "Search this catalog", "Осы каталогтан іздеу"))}" aria-label="${esc(tr("Поиск OPDS", "OPDS search", "OPDS бойынша іздеу"))}"><button type="submit" class="btn primary">${icon("search")}${esc(tr("Найти", "Search", "Іздеу"))}</button></form>` : "";
  const links = o.feed?.links || [];
  const sections = opdsSections(o.feed);
  const entries = o.feed?.entries || [];
  const pageSections = sections.slice(o.offset, o.offset + opdsPageSize);
  const entryOffset = Math.max(0, o.offset - sections.length);
  const sectionButtons = pageSections.map((link) => {
    const title = link.title || tr("Открыть раздел", "Open section", "Бөлімді ашу");
    return `<button type="button" class="panel opds-section" data-action="opds-link" data-url="${esc(link.url)}" aria-label="${esc(title)}">${icon("folder")}<span><strong>${esc(title)}</strong>${link.description ? `<small>${esc(link.description)}</small>` : ""}</span>${icon("right")}</button>`;
  }).join("");
  const books = opdsBooksHTML(o.source.id, { entries: entries.slice(entryOffset, entryOffset + opdsPageSize - pageSections.length) }, "", entryOffset);
  const previous = links.find(({ rel }) => rel.split(/\s+/).some((part) => part === "previous" || part === "prev"));
  const up = links.find(({ rel }) => rel.split(/\s+/).includes("up"));
  const next = o.offset + opdsPageSize < sections.length + entries.length;
  const pagination = `<nav class="row wrap opds-pagination" aria-label="${esc(tr("Навигация каталога", "Catalog navigation", "Каталог навигациясы"))}">${o.offset ? btn("opds-page", tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), "left", "small outline", 'data-delta="-1"') : previous ? opdsLink(previous, tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), "left") : ""}${up ? opdsLink(up, tr("На уровень выше", "Up one level", "Бір деңгей жоғары"), "folder") : ""}${next ? btn("opds-page", tr("Следующая страница", "Next page", "Келесі бет"), "right", "primary", 'data-delta="1"') : o.feed?.next ? opdsLink({ url: o.feed.next }, tr("Следующая страница", "Next page", "Келесі бет"), "right", "primary") : ""}</nav>`;
  const content = o.loading ? `<div class="center" role="status" aria-label="${esc(tr("Загружаем каталог…", "Loading catalog…", "Каталог жүктеліп жатыр…"))}" style="padding:70px"><span class="spinner"></span></div>`
    : o.error ? noData("warning", tr("Каталог недоступен", "Catalog unavailable", "Каталог қолжетімсіз"), opdsErrorMessage(o.error), btn("opds-retry", tr("Повторить", "Retry", "Қайталау"), "refresh", "primary") + btn("widgets", widgetsLabel(), "settings", "outline"))
      : `${sectionButtons ? `<div class="cards opds-sections">${sectionButtons}</div>` : ""}${books ? `<div class="panel">${books}</div>` : ""}${!sectionButtons && !books ? `<p class="muted">${esc(tr("В этом разделе нет книг или подразделов.", "This section has no books or subsections.", "Бұл бөлімде кітаптар немесе ішкі бөлімдер жоқ."))}</p>` : ""}${o.offset || next || previous || up || o.feed?.next ? pagination : ""}`;
  return `<section class="page"><div class="page-inner">${sectionTitle(o.feed?.title || o.source.name, o.source.url, controls)}${form}${content}</div></section>`;
}

async function locateAnnotation(session, annotation, signal) {
  return api(`/reader/${encodeURIComponent(session.id)}/locate`, {
    method: "POST",
    body: annotationPosition(annotation.position),
    signal,
  });
}

function cancelReaderOpening() {
  ++readerGeneration;
  controllers.get("reader-open")?.abort();
  if (S.reader?.opening) S.reader = null;
}
function closeReaderSession(session) {
  return api(`/reader/${encodeURIComponent(session.id)}`, { method: "DELETE" });
}

// Изолированный ридер не разрешает выполнение сценариев или сетевых ресурсов из книги.
async function openBook(id, annotation, record = true, startPage = 0, { linkedAnnotation = false, localCopy = false } = {}) {
  rememberLibrary(id);
  S.inspector = false;
  if (!localCopy && S.view === "library" && S.selected?.id !== id && S.books.some((b) => b.id === id))
    fire(selectBook(id, false));
  const generation = ++readerGeneration;
  const signal = abort("reader-open");
  controllers.get("annotation-location")?.abort();
  controllers.get("reader-ocr")?.abort();
  const previous = S.reader;
  if (previous?.session) {
    previous.audioPlayer?.pause();
    await stopNarration(previous);
    await saveReaderPosition();
    // Пока сохранялась позиция, другой переход мог получить право менять ридер.
    if (generation !== readerGeneration) return;
    for (const layer of previous.pdfText?.values() || []) layer.controller.abort();
    fire(closeReaderSession(previous.session));
  }
  controllers.get("chapter")?.abort();
  const opening = S.reader = {
    book: S.books.find((b) => b.id === id) ||
      (S.selected?.id === id && S.selected) || {
        id,
        metadata: { title: tr("Открываем книгу…", "Opening book…", "Кітап ашылуда…") },
      },
    opening: true,
    error: "",
    session: null,
    chapter: 0,
    page: 1,
    position: null,
    annotations: [],
    tab: S.lanReader ? "search" : "bookmark",
    toc: innerWidth > 800,
    aside: !S.lanReader && innerWidth > 1080,
    focus: false,
    mode: "text",
    zoom: 100,
    rotation: 0,
    saveState: "",
    searchQuery: "",
    searchResults: [],
    searchLoading: false,
  };
  S.view = "reader";
  if (record) recordView("reader", id);
  render();
  const bookPath = `/books/${encodeURIComponent(id)}`;
  const sessionRequest = api(bookPath + "/open" + (localCopy ? "?device=true" : ""), { method: "POST", body: {}, signal });
  // При запуске APK сначала открываем файл: это позволяет проверить сохранённый сервер до запроса карточки.
  const bookRequest = localCopy
    ? api(bookPath + "?device=true", { signal })
    : androidClient && S.android?.connected && !S.android.online
    ? sessionRequest.then(() => api(bookPath, { signal }))
    : api(bookPath, { signal });
  let attached = false;
  try {
    const [book, session] = await Promise.all([bookRequest, sessionRequest]);
    const location = annotation && generation === readerGeneration
      ? await locateAnnotation(session, annotation, signal)
      : null;
    if (generation !== readerGeneration) return;
    const confirmedPosition = annotationPosition(book.state?.position);
    const lastSaved = JSON.stringify(confirmedPosition);
    let pending;
    if (S.lanReader) {
      pending = readLocalJSON(lanPositionKey(id));
    } else {
      const stored = readLocalJSON("libreshelf.pendingPosition." + id);
      if (stored?.position) {
        if (lastSaved === JSON.stringify(stored.base) || lastSaved === JSON.stringify(stored.inflight))
          pending = stored.position;
      } else if (!confirmedPosition.content_id) pending = stored;
    }
    if (
      pending &&
      pending.content_id !==
        (session.content_id || session.position?.content_id)
    )
      pending = null;
    const unresolved = location?.status === "unresolved";
    const pos = annotationPosition((!unresolved && location?.position) || pending || session.position || {});
    const geometry = !unresolved && (pos.region || pos.ink);
    const region = geometry ? pos.region : null;
    delete pos.region;
    delete pos.ink;
    pos.content_id = session.content_id || session.position?.content_id || "";
    const fixed =
      hasCapability(session, "fixed_layout") || book.format === "pdf";
    const canRenderPages = hasCapability(session, "page_rendering");
    if (startPage > 0) {
      if (fixed && startPage <= session.pages) {
        Object.assign(pos, { chapter: startPage - 1, block: 0, offset: 0, page: startPage, fraction: startPage / session.pages, quote: "" });
      } else {
        toast(tr("Страница по ссылке недоступна", "Linked page is unavailable", "Сілтемедегі бет қолжетімсіз"), "error");
      }
    }
    Object.assign(opening, {
      book,
      session,
      opening: false,
      position: pos,
      annotationReview: unresolved && annotation?.id && !linkedAnnotation && !annotation.position?.region && !annotation.position?.ink ? annotation : null,
      confirmedPosition,
      lastSaved,
      chapter: clamp(
        pos.chapter,
        0,
        Math.max(0, (session.chapter_count || 1) - 1),
      ),
      page: clamp(pos.page || 1, 1, Math.max(1, session.pages || 1)),
      mode: session.audio ? "audio" : fixed && canRenderPages ? "pdf" : "text",
      comicMode: isComicFormat(book.format) ? S.config.reader.comic_mode || (book.format === "cbr" && mobileReader() ? "webtoon" : "ltr") : "",
      pdfTarget: annotation && !unresolved && (pos.quote || (region && canRenderPages)) ? { page: pos.page, block: pos.block, offset: pos.offset, length: runeLength(pos.quote), region, annotationID: region ? annotation.id : "", scroll: true } : null,
    });
    attached = true;
    if (unresolved && (annotation?.position?.region || annotation?.position?.ink)) unavailablePDFMark();
    else if (geometry && !canRenderPages) unavailablePDFMark("page_rendering");
    else if (unresolved && !annotation?.id)
      toast(tr("Результат поиска устарел. Повторите поиск.", "This search result is out of date. Search again.", "Іздеу нәтижесі ескірді. Қайта іздеңіз."), "error");
    else if (unresolved && linkedAnnotation)
      toast(tr("Не удалось однозначно найти место записи в этой версии книги", "Could not find a unique location for this annotation in this edition", "Кітаптың осы нұсқасындағы жазбаның нақты орнын табу мүмкін болмады"), "error");
    localStorage.setItem("libreshelf.lastBook", id);
    render();
    if (opening.mode !== "audio") {
      fire(loadReaderAnnotations());
      void loadReaderOCR(opening);
      if (supportsNarration(opening)) void loadNarrationVoices();
      if (opening.mode === "text") await loadChapter(opening.chapter, pos);
      else {
        render();
        queueSave();
      }
    }
  } catch (e) {
    if (e.name === "AbortError") return;
    const book = await bookRequest.catch(() => null);
    if (generation !== readerGeneration) return;
    if (book) opening.book = book;
    opening.opening = false;
    opening.error = e.message;
    render();
  } finally {
    if (!attached) fire(sessionRequest.then(closeReaderSession, () => {}));
  }
}
const compactReader = () => window.innerWidth <= 1080;
const mobileReader = () => touchLayout() || androidClient || (S.mobileAccess && window.innerWidth <= 600);
const readerTextAvailable = (session) => hasCapability(session, "text") &&
  (!hasCapability(session, "fixed_layout") || session.local_text || serverVisible());
const canRequestReaderOCR = (r) => !S.lanReader && !S.offline && serverVisible() &&
  r?.book.format === "pdf" && !!r.session?.content_id && hasCapability(r.session, "page_rendering");
const readerOCRActive = (r) => ["queued", "running", "paused"].includes(r?.ocr?.job?.state);
const readerOCRReady = (r) => !S.offline && serverVisible() &&
  (r.ocr?.ready ?? r.session?.ocr_ready) === true;
const readerSearchAvailable = (r) => readerTextAvailable(r.session) || readerOCRReady(r);
let androidImmersive;
let androidImmersiveRequest = Promise.resolve();
function syncAndroidImmersive(active) {
  if (!androidClient || active === androidImmersive) return;
  androidImmersive = active;
  androidImmersiveRequest = androidImmersiveRequest.then(() => fetch("/android/immersive", {
    method: "POST", headers: { "X-LibreShelf-Client": "android" }, body: String(active),
  })).catch(() => {});
}
function toggleReaderFocus() {
  const r = S.reader;
  if (!r?.session) return;
  readCurrentPosition();
  r.focus = !r.focus;
  if (!mobileReader()) {
    render();
    return;
  }
  app.querySelector(".app-shell")?.classList.toggle("reader-focus", r.focus);
  app.querySelector(".reader-heading [data-action=reader-focus]")?.setAttribute("aria-pressed", String(r.focus));
  syncReaderPanelButtons();
  syncAndroidImmersive(r.focus);
  if (r.focus) {
    removeSelectionBar();
    if (!androidClient && !document.fullscreenElement) {
      document.documentElement.requestFullscreen?.().then(() => {
        if (S.reader === r && r.focus) r.fullscreen = true;
        else document.exitFullscreen?.().catch(() => {});
      }).catch(() => {});
    }
  } else if (r.fullscreen && document.fullscreenElement) {
    r.fullscreen = false;
    document.exitFullscreen?.().catch(() => {});
  }
}
function restoreReaderControls(event, r) {
  if (S.reader !== r || !r.focus || !mobileReader() || event.target.closest("a, button, input")) return;
  const selection = event.target.ownerDocument.getSelection();
  if (!selection || selection.isCollapsed) toggleReaderFocus();
}
function focusReaderSearch() {
  if ((mobileReader() || window.innerWidth <= 600) && S.reader?.session && !S.reader.searchOpen) {
    S.reader.searchOpen = true;
    render();
  }
  document.getElementById("reader-search")?.focus();
}
function syncReaderPanelButtons() {
  if (S.view !== "reader" || !S.reader?.session) return;
  const r = S.reader;
  for (const button of app.querySelectorAll('.reader-toolbar [data-action="reader-toc"], .reader-toolbar [data-action="reader-aside"]')) {
    const panel = button.dataset.action.slice("reader-".length);
    const expanded = !r.focus && (compactReader() ? r.compactPanel === panel : r[panel]);
    button.classList.toggle("active", !!expanded);
    button.setAttribute("aria-expanded", String(!!expanded));
  }
}
function toggleReaderPanel(panel) {
  const r = S.reader;
  if (!r?.session) return;
  if (compactReader()) {
    r.compactPanel = r.compactPanel === panel ? "" : panel;
    r.focus = false;
  } else {
    r[panel] = !r[panel];
  }
  render();
  if (compactReader() && r.compactPanel) {
    document.getElementById("reader-" + panel)?.querySelector(".reader-panel-close")?.focus();
  } else {
    app.querySelector(mobileReader() ? ".reader-tools summary" : `.reader-toolbar [data-action="reader-${panel}"]`)?.focus();
  }
}
let narrationVoices = [];
let voicesRequest, voiceLookup = "idle";
let nativePreparationReader, nativePreparationTimer;
let offlineVoiceModels = [], offlineVoiceTimer, offlineVoiceRequest;
const supportsNarration = (r) => !S.lanReader && r?.mode === "text" && hasCapability(r.session, "text") && !hasCapability(r.session, "fixed_layout");
const narrationLanguage = (r) => {
  const code = r.book.metadata?.language?.trim().toLowerCase().match(/^[a-z]{2,3}(?![a-z])/)?.[0];
  return { rus: "ru", eng: "en", und: "" }[code] ?? code ?? "";
};
const narrationOnline = () => serverVisible() && !S.offline;
const chapterNarrationCache = (r) => r.narrationCache?.chapter === r.chapter ? r.narrationCache : null;
function serverVoicesFor(r) {
  const language = narrationLanguage(r);
  return narrationVoices.filter((voice) => !language || voice.language === language);
}
function voicesFor(r) {
  const local = androidClient ? chapterNarrationCache(r)?.voices || [] : [];
  if (androidClient && !narrationOnline()) return local;
  const installed = local.filter((voice) => voice.on_device);
  const server = voiceLookup === "error" && installed.length ? [] : serverVoicesFor(r);
  return [...server, ...installed.filter((voice) => !server.some((item) => item.id === voice.id))];
}
const narrationAvailable = (r) => supportsNarration(r) && r.chapterData && voicesFor(r).length > 0 &&
  (narrationOnline() || androidClient && chapterNarrationCache(r)?.available);
const canPrepareNarration = (r) => androidClient && r === S.reader && S.view === "reader" &&
  chapterNarrationCache(r)?.can_prepare && narrationOnline() && r.chapterData &&
  !r.narrationPreparationPending && r.narrationCache?.preparation?.state !== "running" &&
  voiceLookup === "ready" && serverVoicesFor(r).some((voice) => voice.id === selectedNarrationVoice(r)?.id);

function narrationStatus(r) {
  const player = r?.narration;
  const preparation = r?.narrationCache?.preparation;
  if (r?.narrationPreparationPending || preparation?.state === "running") {
    const progress = preparation?.state === "running" && preparation.total > 0
      ? ` (${n(preparation.completed)} / ${n(preparation.total)})` : "";
    return { busy: true, text: tr("Сохраняем озвучку главы…", "Saving chapter narration…", "Тараудың дыбысталуын сақтап жатырмыз…") + progress };
  }
  if (r?.narrationStarting || player?.wanted && player.loading)
    return { busy: true, text: tr("Готовим фрагмент озвучки…", "Preparing a narration clip…", "Дыбыстау үзіндісі дайындалып жатыр…") };
  if (player?.error) return { text: player.error };
  if (player?.finished) return { text: r.spokenPhrase ? tr("Конец книги", "End of the book", "Кітаптың соңы") : tr("Дальше нет текста для озвучки", "No more text to narrate", "Дыбысталатын мәтін қалмады") };
  if (player) return { text: player.wanted ? (player.onDevice ? tr("Озвучка на устройстве", "Narrating on this device", "Құрылғыда дыбыстау") : tr("Идёт озвучка", "Narration is playing", "Мәтін дыбысталып жатыр")) : tr("Озвучка на паузе", "Narration is paused", "Дыбыстау кідіртілді") };
  if (r?.narrationPreparationError || preparation?.state === "error")
    return { text: r.narrationPreparationError || localizeAPIError(preparation, tr) || tr("Не удалось сохранить озвучку главы.", "Could not save chapter narration.", "Тараудың дыбысталуын сақтау мүмкін болмады.") };
  if (androidClient && !narrationOnline()) {
    const cache = chapterNarrationCache(r);
    if (r.narrationCacheRequest) return { busy: true, text: tr("Проверяем сохранённую озвучку…", "Checking saved narration…", "Сақталған дыбыстау тексеріліп жатыр…") };
    if (r.narrationCacheError && !cache)
      return { retry: true, text: tr("Не удалось проверить сохранённую озвучку.", "Could not check saved narration.", "Сақталған дыбыстауды тексеру мүмкін болмады.") };
    if (voicesFor(r).some((voice) => voice.on_device))
      return { text: tr("Диктор готов озвучивать книгу без сети.", "The narrator is ready to read this book offline.", "Дыбыстау жүйесі кітапты желісіз оқуға дайын.") };
    if (cache?.available && voicesFor(r).length)
      return { text: tr("Сохранённые фрагменты этой главы доступны без сети.", "Saved clips for this chapter are available offline.", "Осы тараудың сақталған үзінділері желісіз қолжетімді.") };
    if (offlineVoiceModels.length)
      return { text: tr("Загрузите голос Shtorm один раз, чтобы слушать книгу без сервера.", "Download a Shtorm voice once to listen without a server.", "Кітапты серверсіз тыңдау үшін Shtorm дауысын бір рет жүктеп алыңыз.") };
    return { text: tr("Для этой главы нет сохранённой озвучки. Сохраните её при подключении к серверу.", "This chapter has no saved narration. Save it while connected to the server.", "Осы тараудың сақталған дыбысталуы жоқ. Серверге қосылғанда оны сақтаңыз.") };
  }
  if (!narrationOnline())
    return { retry: serverVisible(), text: tr("Для озвучки нужна связь с сервером Foliowake.", "Narration needs a connection to the Foliowake server.", "Дыбыстау үшін Foliowake серверіне қосылу қажет.") };
  if (voiceLookup === "loading" || voiceLookup === "idle")
    return { busy: voiceLookup === "loading", text: tr("Проверяем список голосов на сервере…", "Checking the server’s voice list…", "Сервердегі дауыстар тізімі тексеріліп жатыр…") };
  if (androidClient && selectedNarrationVoice(r)?.on_device)
    return { retry: true, text: tr("Диктор готов озвучивать книгу на устройстве.", "The narrator is ready to read this book on the device.", "Диктор кітапты құрылғыда оқуға дайын.") };
  if (voiceLookup === "error")
    return { retry: true, text: voicesFor(r).length
      ? tr("Список голосов не обновился. Доступен предыдущий список.", "Could not refresh voices. The previous list is still available.", "Дауыстар тізімі жаңартылмады. Алдыңғы тізім қолжетімді.")
      : tr("Не удалось получить список голосов.", "Could not load the voice list.", "Дауыстар тізімін алу мүмкін болмады.") };
  if (!narrationVoices.length) return { retry: true, text: tr("На сервере пока нет установленных голосов.", "The server has no installed voices yet.", "Серверде әзірге орнатылған дауыстар жоқ.") };
  if (!voicesFor(r).length)
    return { text: tr("Для языка этой книги нет установленного голоса.", "There is no installed voice for this book’s language.", "Осы кітаптың тіліне арналған дауыс орнатылмаған.") };
  if (!r.chapterData)
    return { text: r.chapterError ? tr("Откройте главу, чтобы начать озвучку.", "Open a chapter to start narration.", "Дыбыстауды бастау үшін тарауды ашыңыз.") : tr("Загружаем текст главы…", "Loading chapter text…", "Тарау мәтіні жүктеліп жатыр…") };
  if (preparation?.state === "done" && preparation.chapter === r.chapter)
    return { text: tr("Озвучка главы сохранена для прослушивания без сети.", "Chapter narration is saved for offline listening.", "Тараудың дыбысталуы желісіз тыңдау үшін сақталды.") };
  if (preparation?.state === "cancelled" && preparation.chapter === r.chapter)
    return { text: tr("Сохранение озвучки отменено.", "Saving narration was cancelled.", "Дыбыстауды сақтау тоқтатылды.") };
  return { text: tr("Озвучка готова к запуску.", "Narration is ready to start.", "Дыбыстауды бастауға болады.") };
}

const narrationInView = () => S.view === "reader" && supportsNarration(S.reader);
const activityNarrationReader = () => nativePreparationReader || (narrationInView() ? S.reader : null);
const downloadingOfflineVoice = () => offlineVoiceModels.find((model) => model.state === "downloading");
const offlineVoiceProgress = (model) => model.total ? Math.min(100, Math.round(100 * model.bytes / model.total)) : 0;
const offlineVoiceActivity = () => {
  const model = downloadingOfflineVoice();
  return model ? { busy: true, text: `${tr("Загружаем", "Downloading", "Жүктеліп жатыр")} ${model.label} · ${offlineVoiceProgress(model)}%` } : null;
};
const backgroundJobsActive = () => S.jobs.some((job) => ["running", "queued", "paused"].includes(job.state));
const activityLabel = () => tr("Фоновые задачи", "Background tasks", "Фондық тапсырмалар");
function androidImportActivity() {
  const status = androidClient ? S.android : null;
  const imports = status?.imports;
  if (!imports?.pending && !imports?.sent) return null;
  return {
    busy: !!imports.active,
    text: imports.active ? importStage(status.import_progress)
      : imports.pending ? `${tr("Книг ждут отправки", "Books waiting to upload", "Жіберуді күтіп тұрған кітаптар")} · ${n(imports.pending)}`
        : `${tr("Книг отправлено", "Books uploaded", "Жіберілген кітаптар")} · ${n(imports.sent)}`,
  };
}
function paintAndroidImports() {
  const section = document.getElementById("activity-android-imports");
  if (!section) return;
  const status = S.android, imports = status?.imports, progress = status?.import_progress;
  const active = imports?.active && progress?.total > 0;
  const value = active ? Math.max(0, Math.min(progress.bytes, progress.total)) : 0;
  const lines = androidImportStatusLines(status).map((line) => `<p class="muted">${esc(line)}</p>`).join("");
  const markup = `<h3>${esc(tr("Синхронизация книг", "Book sync", "Кітаптарды синхрондау"))}</h3>
    ${active ? `<strong>${esc(progress.title || tr("Книга", "Book", "Кітап"))}</strong>
      <progress class="android-import-progress" max="${progress.total}" value="${value}" aria-label="${esc(tr("Отправка файла", "File upload", "Файл жіберу"))}"></progress>
      <p class="muted">${Math.floor(100 * value / progress.total)}% · ${fileSize(value)} / ${fileSize(progress.total)}</p>` : ""}
    ${lines}
    ${imports?.sent ? `<p>${esc(tr("Книг отправлено", "Books uploaded", "Жіберілген кітаптар"))} · ${n(imports.sent)}</p>` : ""}
    ${imports?.pending && (imports.auth || imports.access || !status.connected)
      ? `<a class="btn outline small" href="/android/connect">${esc(tr("Настроить подключение", "Manage connection", "Қосылымды басқару"))}</a>` : ""}`;
  const visible = !!androidImportActivity();
  section.hidden = !visible;
  if (visible && section.innerHTML !== markup) section.innerHTML = markup;
}
function bellActivity() {
  const reader = activityNarrationReader();
  const narration = offlineVoiceActivity() || (reader ? narrationStatus(reader) : null);
  const imports = androidImportActivity();
  return {
    visible: serverVisible() || androidNearbyAvailable() || !!(reader || narration || imports),
    busy: backgroundJobsActive() || narration?.busy || imports?.busy || nearbyActive(),
    text: [narration?.text, imports?.text, nearbyStatus(nearbyJob())].filter(Boolean).join(" · "),
  };
}
function activityBell({ visible, busy, text } = bellActivity()) {
  if (S.lanReader) return "";
  if (!visible) return '<span class="icon-btn notification-placeholder" aria-hidden="true"></span>';
  return ib("activity-bell", activityLabel(), "bell", `notification-button ${S.view === "jobs" ? "active" : ""}`, 'aria-describedby="bell-activity"')
    .replace("</button>", `<span id="bell-activity" hidden>${esc(text)}</span><span class="dot ${busy ? "busy" : ""}" aria-hidden="true" ${busy ? "" : "hidden"}></span></button>`);
}
function paintActivityBell() {
  const activity = bellActivity();
  let button = document.querySelector(".notification-button");
  if (activity.visible !== !!button) {
    const slot = button || document.querySelector(".notification-placeholder");
    if (slot) slot.outerHTML = activityBell(activity);
    button = document.querySelector(".notification-button");
  }
  if (button) {
    const dot = button.querySelector(".dot");
    dot.hidden = !activity.busy;
    dot.classList.toggle("busy", !!activity.busy);
    document.getElementById("bell-activity").textContent = activity.text;
    button.title = activity.text ? `${activityLabel()} · ${activity.text}` : activityLabel();
  }
  paintAndroidImports();
  paintNearbyTransfer();
  const message = document.getElementById("activity-narration-status");
  const modalReader = message?.narrationReader;
  if (modalReader) {
    const modalStatus = narrationStatus(modalReader);
    message.hidden = !modalStatus.text;
    if (message.textContent !== modalStatus.text) message.textContent = modalStatus.text;
    document.getElementById("activity-narration-retry").hidden = !modalStatus.retry;
    document.getElementById("activity-narration-prepare").hidden = !canPrepareNarration(modalReader);
    document.getElementById("activity-narration-cancel").hidden = modalReader.narrationCache?.preparation?.state !== "running" || !!modalReader.narrationPreparationPending;
  }
}
function paintOfflineVoices() {
  const section = document.getElementById("activity-offline-voices");
  if (!section || !offlineVoiceModels.length) return;
  const markup = `<h3>${esc(tr("Голоса для офлайна", "Offline voices", "Офлайн дауыстар"))}</h3>
    <p class="muted">${esc(tr("Загрузите голос один раз. Если подходящий голос сервера недоступен, сохранённую книгу озвучивает телефон.", "Download a voice once. If a compatible server voice is unavailable, this device narrates the saved book.", "Дауысты бір рет жүктеп алыңыз. Серверде үйлесімді дауыс қолжетімсіз болса, сақталған кітапты құрылғы оқиды."))}</p>
    ${offlineVoiceModels.map((model) => `<div class="row wrap"><strong>${esc(model.label)}</strong>
      ${model.state === "ready" ? `<span class="muted">${esc(tr("На устройстве", "On this device", "Құрылғыда"))}</span>`
        : model.state === "downloading" ? `<progress max="100" value="${offlineVoiceProgress(model)}" aria-label="${esc(model.label)}"></progress><span>${offlineVoiceProgress(model)}%</span>`
          : `${btn("narration-download-model", `${tr("Скачать", "Download", "Жүктеп алу")} ${model.label}`, "download", "small outline", `data-voice="${esc(model.voice)}" ${downloadingOfflineVoice() ? "disabled" : ""}`)}<small class="muted">${fileSize(model.total - model.bytes)}</small>`}
      ${model.error ? `<small class="muted">${esc(localizeAPIError(model, tr))}</small>` : ""}</div>`).join("")}`;
  if (section.innerHTML !== markup) section.innerHTML = markup;
  section.hidden = false;
}
function loadOfflineVoices(voice) {
  if (!androidClient) return;
  if (offlineVoiceRequest) return voice ? offlineVoiceRequest.then(() => loadOfflineVoices(voice)) : offlineVoiceRequest;
  clearTimeout(offlineVoiceTimer);
  offlineVoiceRequest = withRequestTimeout(6500, async (signal) => {
    const options = { signal, cache: "no-store" };
    if (voice) Object.assign(options, { method: "POST", headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" }, body: JSON.stringify({ voice }) });
    const response = await fetch("/android/narration-model", options);
    if (response.status === 404) return;
    const result = await response.json();
    if (!response.ok) throw apiResponseError(response, result, tr);
    const finished = result.models.some((model) => model.state === "ready" && offlineVoiceModels.some((previous) => previous.voice === model.voice && previous.state !== "ready"));
    offlineVoiceModels = result.models;
    if (finished && supportsNarration(S.reader)) void loadNarrationCache(S.reader);
  }).catch((error) => {
    if (voice) toast(error.message, "error");
  }).finally(() => {
    offlineVoiceRequest = null;
    paintOfflineVoices();
    paintActivityBell();
    if (downloadingOfflineVoice()) offlineVoiceTimer = setTimeout(() => void loadOfflineVoices(), 1500);
  });
  return offlineVoiceRequest;
}
function showNarrationActivity() {
  const reader = activityNarrationReader();
  const voice = offlineVoiceActivity();
  const status = reader ? narrationStatus(reader) : voice || { text: "" };
  const retry = androidClient && !narrationOnline() ? tr("Проверить сохранённую озвучку", "Check saved narration", "Сақталған дыбыстауды тексеру") : tr("Проверить голоса снова", "Check voices again", "Дауыстарды қайта тексеру");
  showModal(activityLabel(), androidImportActivity() || !reader && !voice ? "" : tr("Озвучка книги", "Book narration", "Кітапты дыбыстау"),
    `<div class="stack">${androidClient ? '<section id="activity-android-imports" class="panel stack" hidden></section>' : ""}${androidNearbyAvailable() ? '<section id="activity-nearby-transfer" class="panel stack"></section>' : ""}<p id="activity-narration-status" role="status" ${status.text ? "" : "hidden"}>${esc(status.text)}</p><div class="row wrap">${btn("narration-refresh-voices", retry, "refresh", "outline", `id="activity-narration-retry" ${status.retry ? "" : "hidden"}`)}${btn("narration-prepare", tr("Сохранить озвучку главы", "Save chapter narration", "Тараудың дыбысталуын сақтау"), "download", "outline", 'id="activity-narration-prepare" hidden')}${btn("narration-cancel-prepare", tr("Отменить сохранение озвучки", "Cancel saving narration", "Дыбыстауды сақтаудан бас тарту"), "close", "ghost", 'id="activity-narration-cancel" hidden')}${serverVisible() ? btn("activity-jobs", tr("Задачи библиотеки", "Library jobs", "Кітапхана тапсырмалары"), "bell", "ghost") : ""}</div>${androidClient && (reader || voice) ? '<div id="activity-offline-voices" class="panel stack" hidden></div>' : ""}</div>`,
    null, undefined, { cancelText: tr("Готово", "Done", "Дайын") });
  document.getElementById("activity-narration-status").narrationReader = reader;
  if (reader || voice) {
    paintOfflineVoices();
    void loadOfflineVoices();
  }
  paintActivityBell();
}

function selectedNarrationVoice(r) {
  const voices = voicesFor(r);
  const id = r.narration?.voice || localStorage.getItem("libreshelf.narration.voice." + narrationLanguage(r));
  return voices.find((voice) => voice.id === id) || voices[0];
}

function narrationVoiceOptions(r, voices) {
  const selected = selectedNarrationVoice(r)?.id;
  return voices.map((voice) => {
    const label = voice.on_device && /^shtorm-(?:slow|fast)-q8:default$/.test(voice.id) && voice.label === "Диктор"
      ? tr("Диктор", "Narrator", "Баяндаушы") : voice.label || voice.id;
    return option(voice.id, [voice.model, label, voice.on_device ? tr("на устройстве", "on device", "құрылғыда") : ""].filter(Boolean).join(" · "), selected);
  }).join("");
}
function narrationEntry(r) {
  if (!r.narration && !supportsNarration(r)) return { play: "", options: "" };
  const voiceOptions = narrationVoiceOptions(r, voicesFor(r));
  const speedOptions = [0.75, 1, 1.25, 1.5, 1.75, 2].map((speed) => option(speed, `${speed}×`, r.narration?.speed || r.narrationSpeed || 1)).join("");
  const listen = tr("Слушать", "Listen", "Тыңдау");
  const label = tr("Параметры озвучки", "Narration options", "Дыбыстау параметрлері");
  const title = narrationAvailable(r) ? listen : narrationStatus(r).text;
  const optionsAvailable = r.narration || (voiceOptions && (androidClient || narrationOnline()));
  const play = `${btn("reader-listen", listen, "headphones", "outline reader-listen", `id="narration-play" aria-label="${esc(listen)}" title="${esc(title)}"`)}<output id="narration-status" role="status"></output>`;
  const options = `<details class="narration-options" ${optionsAvailable ? "" : "hidden"}><summary class="icon-btn" aria-label="${esc(label)}" title="${esc(label)}">${icon(mobileReader() ? "headphones" : "more")}${mobileReader() ? `<span>${esc(label)}</span>` : ""}</summary><div class="panel narration-options-panel">${field(tr("Модель и голос", "Model and voice", "Модель және дауыс"), `<select id="narration-voice">${voiceOptions}</select>`)}${field(tr("Скорость", "Speed", "Жылдамдық"), `<select id="narration-speed">${speedOptions}</select>`)}${btn("reader-stop-listening", tr("Остановить озвучку", "Stop narration", "Дыбыстауды тоқтату"), "stop", "ghost", 'id="narration-stop" hidden')}</div></details>`;
  return { play, options };
}

function updateNarrationCache(r, state, chapter) {
  r.narrationCache = { ...state, chapter, voices: Array.isArray(state.voices) ? state.voices : [] };
  if (state.preparation?.state === "running") {
    nativePreparationReader = r;
    clearTimeout(nativePreparationTimer);
    nativePreparationTimer = setTimeout(() => void loadNarrationCache(r), 1000);
  } else if (nativePreparationReader === r) {
    nativePreparationReader = null;
    clearTimeout(nativePreparationTimer);
  }
}
async function loadNarrationCache(r) {
  if (!androidClient || !supportsNarration(r)) return;
  const chapter = r.chapter;
  if (r.narrationCacheRequest?.chapter === chapter) return r.narrationCacheRequest.promise;
  const request = { chapter, promise: nativeNarrationStatus(r.session.id, chapter) };
  r.narrationCacheRequest = request;
  if (S.reader === r) paintActivityBell();
  const state = await request.promise;
  if (r.narrationCacheRequest !== request) return state;
  r.narrationCacheRequest = null;
  r.narrationCacheError = !state;
  if (state && chapter === r.chapter) updateNarrationCache(r, state, chapter);
  else if (!state && nativePreparationReader === r)
    nativePreparationTimer = setTimeout(() => void loadNarrationCache(r), 2000);
  if (S.reader === r && S.view === "reader") refreshNarrationEntry();
  else paintActivityBell();
  return state;
}
async function prepareNarrationChapter(cancel = false) {
  const r = document.getElementById("activity-narration-status")?.narrationReader;
  if (!r || r.narrationPreparationPending || (!cancel && !canPrepareNarration(r))) return;
  const chapter = r.chapter;
  const voice = selectedNarrationVoice(r);
  r.narrationPreparationPending = true;
  r.narrationPreparationError = "";
  r.narrationCacheRequest = null;
  paintActivityBell();
  try {
    const state = await nativeNarrationCommand(r.session.id, cancel ? "cancel_prepare" : "prepare", cancel ? { position: { chapter } } : {
      book_id: r.book.id, position: { ...annotationPosition(r.position), chapter },
      voice: voice.id, voice_info: voice,
    }, tr);
    if (chapter === r.chapter) updateNarrationCache(r, state, chapter);
    void loadNarrationCache(r);
  } catch (error) {
    r.narrationPreparationError = error.message;
  } finally {
    r.narrationPreparationPending = false;
    paintActivityBell();
  }
}

async function loadNarrationVoices() {
  if (androidClient && supportsNarration(S.reader)) void loadNarrationCache(S.reader);
  if (voicesRequest) return voicesRequest;
  if (!serverVisible()) {
    refreshNarrationEntry();
    return;
  }
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 8000);
  voiceLookup = "loading";
  voicesRequest = api("/narration/voices", { signal: controller.signal })
    .then((result) => {
      if (Array.isArray(result?.voices)) {
        narrationVoices = result.voices;
        voiceLookup = "ready";
      } else voiceLookup = "error";
    })
    .catch(() => { voiceLookup = "error"; })
    .finally(() => {
      clearTimeout(timeout);
      voicesRequest = null;
      refreshNarrationEntry();
    });
  paintActivityBell();
  return voicesRequest;
}
function refreshNarrationEntry() {
  const entry = document.getElementById("reader-listen-entry");
  const mobileOptions = document.getElementById("reader-mobile-narration");
  const optionsContainer = mobileOptions || entry;
  const r = S.reader;
  if (entry && r && !r.narration) {
    const active = document.activeElement;
    const optionsOpen = optionsContainer.querySelector(".narration-options")?.open;
    const narration = narrationEntry(r);
    if (mobileOptions) mobileOptions.innerHTML = narration.options;
    entry.innerHTML = narration.play + (mobileOptions ? "" : narration.options);
    const options = optionsContainer.querySelector(".narration-options");
    if (optionsOpen && options && !options.hidden) options.open = true;
    if (active?.id === "narration-play") document.getElementById(active.id)?.focus({ preventScroll: true });
  } else if (entry && androidClient && r?.narration) {
    const select = optionsContainer.querySelector("#narration-voice");
    if (select) {
      const voices = voicesFor(r);
      if (select.options.length !== voices.length || voices.some((voice, i) => select.options[i].value !== voice.id))
        select.innerHTML = narrationVoiceOptions(r, voices);
      select.disabled = !voices.length;
      if (!voices.some((voice) => voice.id === r.narration.voice)) select.selectedIndex = -1;
    }
  }
  paintActivityBell();
}

function paintNarration(r) {
  const player = r.narration;
  const button = document.getElementById("narration-play");
  if (!button || S.view !== "reader" || S.reader !== r) return;
  const label = player?.wanted ? tr("Пауза", "Pause", "Кідірту") : player ? tr("Продолжить озвучку", "Resume narration", "Дыбыстауды жалғастыру") : tr("Слушать", "Listen", "Тыңдау");
  if (button.getAttribute("aria-label") !== label) {
    button.setAttribute("aria-label", label);
    button.title = label;
    button.innerHTML = `${icon(player?.wanted ? "pause" : player ? "play" : "headphones")}<span>${esc(label)}</span>`;
  }
  button.classList.toggle("primary", !!player?.wanted);
  button.classList.toggle("outline", !player?.wanted);
  button.disabled = !!r.narrationStarting || !!r.narrationManual || !!player?.finished;
  const stop = document.getElementById("narration-stop");
  if (stop) stop.hidden = !player;
  const status = document.getElementById("narration-status");
  const activity = narrationStatus(r);
  const message = player?.error || (r.narrationStarting || player?.wanted && player.loading || player?.finished ? activity.text : "");
  if (status && status.textContent !== message) status.textContent = message;
  paintActivityBell();
  if (player && !player.native && navigator.mediaSession)
    navigator.mediaSession.playbackState = player.wanted && !player.audio.paused ? "playing" : "paused";
  const frame = r.textLayout?.frame;
  if (player?.finished && frame?.isConnected) clearNarrationHighlight(frame);
}

function followNarrationPhrase(r, follow = true) {
  const layout = r.textLayout;
  const phrase = r.spokenPhrase;
  if (!r.frameReady || !layout?.frame.isConnected || !phrase || phrase.position.chapter !== r.chapter || r.narration?.finished) return;
  showNarrationHighlight(layout.frame, layout.paged, r.chapterData?.blocks || [], phrase.position, phrase.text, follow);
  layout.x = layout.frame.contentWindow.scrollX;
  layout.y = layout.frame.contentWindow.scrollY;
}

function displayNarrationChapter(r, index, chapter) {
  r.chapter = index;
  r.chapterData = chapter;
  r.frameReady = false;
  r.restore = r.position;
  r.restoreAnchor = "";
  const heading = app.querySelector(".reader-heading small");
  if (heading) heading.textContent = chapter.title || r.session.toc?.find((entry) => !entry.group && entry.chapter === index)?.title || "";
  for (const item of app.querySelectorAll(".reader-toc [data-chapter]"))
    item.classList.toggle("active", Number(item.dataset.chapter) === index);
  if (S.config.reader.flow !== "pages") {
    for (const item of app.querySelectorAll('.reader-toolbar [data-action="reader-prev"]')) item.disabled = index === 0;
    for (const item of app.querySelectorAll('.reader-toolbar [data-action="reader-next"]')) item.disabled = index === r.session.chapter_count - 1;
  }
  mountChapter();
  readCurrentPosition();
  if (androidClient && !chapterNarrationCache(r)) void loadNarrationCache(r);
}

function setNarrationPosition(r, position, text, chapter = null) {
  if (S.reader !== r || S.view !== "reader") return;
  const previous = r.spokenPhrase?.position;
  r.position = position;
  if (!text || previous?.chapter === position.chapter && previous.block === position.block && previous.offset === position.offset && r.spokenPhrase.text === text) return;
  r.spokenPhrase = { position, text };
  if (position.chapter === r.chapter && r.chapterData) {
    followNarrationPhrase(r);
    readCurrentPosition();
  } else if (chapter) {
    displayNarrationChapter(r, position.chapter, chapter);
  } else if (r.narrationChapter !== position.chapter) {
    const index = r.narrationChapter = position.chapter;
    fire(api(`/reader/${encodeURIComponent(r.session.id)}/chapters/${index}`, { signal: abort("narration-chapter") })
      .then((data) => {
        if (S.reader === r && S.view === "reader" && r.narration && r.position.chapter === index)
          displayNarrationChapter(r, index, data);
      })
      .finally(() => { if (r.narrationChapter === index) r.narrationChapter = null; }));
  }
}

async function toggleNarration(r, from = null) {
  if (!r || r.narrationStarting || r.narrationManual) return;
  if (r.narration) {
    if (r.narration.wanted) {
      r.narration.pause();
      return saveReaderPosition();
    }
    return r.narration.play();
  }
  if (!narrationAvailable(r)) return showNarrationActivity();
  let useNative = false;
  if (androidClient) {
    r.narrationStarting = true;
    paintNarration(r);
    try {
      useNative = (await loadNarrationCache(r))?.available === true;
      if (useNative && S.reader === r && S.view === "reader") await saveReaderPosition();
    } finally {
      r.narrationStarting = false;
      paintNarration(r);
    }
    if (S.reader !== r || S.view !== "reader" || r.narration) return;
    if (!narrationOnline() && (!useNative || !narrationAvailable(r))) return showNarrationActivity();
  }
  readCurrentPosition();
  const voice = selectedNarrationVoice(r);
  if (!voice) return;
  if (voice.on_device && !useNative) return showNarrationActivity();
  const position = from || r.position;
  const url = `/reader/${encodeURIComponent(r.session.id)}`;
  const player = r.narration = useNative ? new NativeNarration({
    session: r.session.id, bookID: r.book.id, tr,
    title: bookTitle(r.book), author: bookAuthors(r.book),
    position: annotationPosition(position), voice: voice.id, voiceInfo: voice,
    onChange: () => paintNarration(r),
    onPosition: (position) => {
      const anchor = annotationPosition(position);
      if (!r.narrationManual) setNarrationPosition(r, anchor, r.narration?.current?.phrase.text || anchor.quote);
      r.confirmedPosition = anchor;
      r.lastSaved = JSON.stringify(anchor);
      localStorage.removeItem("libreshelf.pendingPosition." + r.book.id);
    },
  }) : new NarrationPlayer({
    session: r.session,
    chapter: { index: r.chapter, data: r.chapterData },
    position: { ...position, chapter: from?.chapter ?? r.chapter },
    voice: voice.id,
    locale: voice.language,
    audio: new Audio(),
    loadChapter: (index, signal) => api(`${url}/chapters/${index}`, { signal }),
    loadAudio: (body, signal) => api(`${url}/narration`, { method: "POST", body, signal, audio: true }),
    onChange: () => paintNarration(r),
    onPhrase: ({ index, chapter, phrase }) => {
      const { block, start, text } = phrase;
      const fraction = (index + (block + start / Math.max(1, runeLength(chapter.blocks[block].text))) / Math.max(1, chapter.blocks.length)) / Math.max(1, r.session.chapter_count);
      setNarrationPosition(r, { ...r.position, seek: false, chapter: index, block, offset: start, quote: [...text].slice(0, 80).join(""), fraction }, text, chapter);
      queueSave();
    },
  });
  player.changeSpeed(r.narrationSpeed || 1);
  if (!player.native && navigator.mediaSession) {
    if (typeof MediaMetadata === "function") navigator.mediaSession.metadata = new MediaMetadata({ title: bookTitle(r.book), artist: bookAuthors(r.book) });
    navigator.mediaSession.setActionHandler("play", () => player.play());
    navigator.mediaSession.setActionHandler("pause", () => { player.pause(); fire(saveReaderPosition()); });
  }
  player.play();
}

async function stopNarration(r) {
  if (!r?.narration) return;
  const player = r.narration;
  try {
    await player.close();
  } catch (error) {
    toast(error.message || String(error), "error");
  }
  if (r.narration !== player) return;
  r.narration = null;
  r.spokenPhrase = null;
  r.narrationChapter = null;
  controllers.get("narration-chapter")?.abort();
  const layout = r.textLayout;
  if (layout?.frame.isConnected) {
    clearNarrationHighlight(layout.frame);
    layout.x = layout.frame.contentWindow.scrollX;
    layout.y = layout.frame.contentWindow.scrollY;
  }
  if (!player.native && navigator.mediaSession) {
    navigator.mediaSession.setActionHandler("play", null);
    navigator.mediaSession.setActionHandler("pause", null);
    navigator.mediaSession.metadata = null;
    navigator.mediaSession.playbackState = "none";
  }
  paintNarration(r);
}

async function stopListening() {
  const r = S.reader;
  await stopNarration(r);
  if (S.reader !== r || !r?.session || S.view !== "reader") return;
  const options = document.querySelector(".narration-options");
  if (options) options.open = false;
  document.getElementById("narration-play")?.focus({ preventScroll: true });
  if (r.position.chapter !== r.chapter) return loadChapter(r.position.chapter, r.position);
  return saveReaderPosition();
}

function closeReaderTools(restoreFocus = false) {
  const tools = document.querySelector(".reader-tools[open]");
  if (!tools) return false;
  if (restoreFocus) tools.querySelector("summary")?.focus({ preventScroll: true });
  tools.open = false;
  return true;
}

const isComicFormat = (format) => format === "cbr" || format === "cbz";
const continuousPages = (r) => r.comicMode ? r.comicMode === "webtoon" : mobileReader();

function comicModeSelect(r, classes) {
  const label = esc(tr("Режим комикса", "Comic reading mode", "Комикс режимі"));
  return `<select id="comic-mode" class="${classes}" aria-label="${label}" title="${label}" ${r.comicModeSaving ? "disabled" : ""}>${option("ltr", tr("Слева направо", "Left to right", "Солдан оңға"), r.comicMode)}${option("rtl", tr("Справа налево", "Right to left", "Оңнан солға"), r.comicMode)}${option("webtoon", tr("Вебтун · прокрутка", "Webtoon · scrolling", "Вебтун · айналдыру"), r.comicMode)}</select>`;
}

async function changeComicMode(r, mode) {
  if (!r.comicMode || r.comicModeSaving || r.comicMode === mode) return;
  r.comicMode = mode;
  r.comicModeSaving = true;
  r.pdfPan = null;
  render();
  try {
    const saved = await updateReadingPreferences((settings) => { settings.reader.comic_mode = mode; });
    S.config.reader.comic_mode = saved.reader.comic_mode;
  } finally {
    r.comicModeSaving = false;
    const select = document.getElementById("comic-mode");
    if (S.reader === r && select) select.disabled = false;
  }
}

function audiobookHTML(r) {
  const chapters = r.session.audio.chapters;
  const options = chapters.map(({ title }, index) =>
    `<option value="${index}">${esc(title || tr("Глава", "Chapter", "Тарау") + " " + (index + 1))}</option>`).join("");
  const back = ib("navigate", tr("Вернуться в библиотеку", "Back to library", "Кітапханаға оралу"), "left", "", 'data-view="library"');
  return `<section class="page audiobook stack">
    <div class="row wrap">${back}<h1>${esc(bookTitle(r.book))}</h1></div>
    <div id="audiobook-player"></div>
    <div class="row wrap">
      <label for="audiobook-chapter">${esc(tr("Глава", "Chapter", "Тарау"))}</label>
      <select id="audiobook-chapter">${options}</select>
      <label for="audiobook-speed">${esc(tr("Скорость", "Playback speed", "Жылдамдық"))}</label>
      <select id="audiobook-speed"><option>0.75</option><option>1</option><option>1.25</option><option>1.5</option><option>2</option></select>
    </div>
    <p id="audiobook-error" role="status"></p><p id="reader-save-state" role="status">${esc(r.saveState)}</p>
  </section>`;
}

function mountAudiobook() {
  const r = S.reader, slot = document.getElementById("audiobook-player");
  if (!slot) return;
  const chapters = r.session.audio.chapters;
  const chapterSelect = document.getElementById("audiobook-chapter");
  const speedSelect = document.getElementById("audiobook-speed");
  const active = () => S.reader === r && S.view === "reader";
  const setError = (message) => {
    r.audioError = message;
    const label = active() && document.getElementById("audiobook-error");
    if (label) label.textContent = message;
  };
  const selectChapter = (index, offset = chapters[index].start_ms) => {
    const chapter = chapters[index], audio = r.audioPlayer;
    r.chapter = index;
    r.audioSeek = offset / 1000;
    const visibleChapter = active() && document.getElementById("audiobook-chapter");
    if (visibleChapter) visibleChapter.value = index;
    if (r.audioTrack !== chapter.track) {
      const playing = !audio.paused && !audio.ended;
      r.audioTrack = chapter.track;
      setError("");
      audio.src = "/api/v1/reader/" + encodeURIComponent(r.session.id) + "/audio/" + chapter.track;
      if (playing) void audio.play().catch(() => {});
    } else if (audio.readyState > 0) {
      audio.currentTime = r.audioSeek;
      r.audioSeek = null;
    }
  };
  if (!r.audioPlayer) {
    const audio = r.audioPlayer = document.createElement("audio");
    audio.controls = true;
    audio.preload = "metadata";
    audio.setAttribute("aria-label", tr("Воспроизведение аудиокниги", "Audiobook playback", "Аудиокітапты ойнату"));
    audio.addEventListener("loadedmetadata", () => {
      if (r.audioSeek !== null) {
        audio.currentTime = Number.isFinite(audio.duration) ? clamp(r.audioSeek, 0, audio.duration) : r.audioSeek;
        r.audioSeek = null;
      }
    });
    audio.addEventListener("error", () => setError(tr(
      "Не удалось воспроизвести файл. Проверьте доступ и поддержку аудиоформата.",
      "Could not play the file. Check access and audio format support.", "Файлды ойнату мүмкін болмады. Қолжетімділігін және аудио пішімінің қолдауын тексеріңіз.",
    )));
    audio.addEventListener("timeupdate", () => {
      if (!active() || !readAudiobookPosition(r)) return;
      if (Date.now() - (r.audioSavedAt || 0) > 5000) {
        r.audioSavedAt = Date.now();
        queueSave();
      }
    });
    for (const event of ["seeked", "pause"]) {
      audio.addEventListener(event, () => { if (active()) queueSave(); });
    }
    audio.addEventListener("ended", () => {
      if (!active()) return;
      const next = chapters.findIndex((chapter) => chapter.track > r.audioTrack);
      if (next < 0) return queueSave();
      selectChapter(next);
      void audio.play().catch(() => {});
    });
    selectChapter(r.chapter, Math.max(r.position.offset, chapters[r.chapter].start_ms));
  }
  slot.append(r.audioPlayer);
  chapterSelect.value = r.chapter;
  speedSelect.value = r.audioPlayer.playbackRate;
  setError(r.audioError || "");
  chapterSelect.addEventListener("change", () => selectChapter(Number(chapterSelect.value)));
  speedSelect.addEventListener("change", () => {
    const rate = Number(speedSelect.value);
    r.audioPlayer.defaultPlaybackRate = rate;
    r.audioPlayer.playbackRate = rate;
  });
}

function readAudiobookPosition(r) {
  const audio = r.audioPlayer;
  if (!audio || audio.readyState < 1 || r.audioSeek !== null) return false;
  const offset = clamp(Math.round(audio.currentTime * 1000), 0, 2147483647);
  const { tracks, chapters } = r.session.audio;
  const chapter = chapters.findLastIndex((item) => item.track === r.audioTrack && item.start_ms <= offset);
  if (chapter < 0) return false;
  const select = document.getElementById("audiobook-chapter");
  if (select && r.chapter !== chapter) select.value = chapter;
  r.chapter = chapter;
  const withinTrack = audio.duration > 0 ? clamp(audio.currentTime / audio.duration, 0, 1) : 0;
  const durations = tracks.map((track) => track.duration_ms || 0);
  const fraction = durations.every(Boolean)
    ? (durations.slice(0, r.audioTrack).reduce((sum, duration) => sum + duration, 0) + withinTrack * durations[r.audioTrack])
      / durations.reduce((sum, duration) => sum + duration, 0)
    : (r.audioTrack + withinTrack) / tracks.length;
  const changed = r.position.offset !== offset || r.position.chapter !== chapter;
  r.position = annotationPosition({
    content_id: r.session.content_id, chapter, offset, fraction,
  });
  return changed;
}

function fixedReaderPage(r, chapter = r?.chapterData) {
  const page = chapter?.fixed_page;
  return r?.book.format === "epub" && r.mode === "text" && page?.inline_layout === true &&
    [page.width, page.height].every((value) => Number.isInteger(value) && value > 0 && value <= 8192) &&
    page.width * page.height <= 24 * 1024 * 1024 ? page : null;
}

function fixedSpreadAllowed(page) {
  return page.spread !== "none" && page.placement !== "center" &&
    (page.spread === "both" || page.spread === "portrait" || window.innerWidth >= window.innerHeight);
}

function fixedReaderSpread(r) {
  const primary = fixedReaderPage(r), companion = fixedReaderPage(r, r?.spreadChapter?.data);
  return !!(primary && r?.spreadChapter && companion && fixedSpreadAllowed(primary) && fixedSpreadAllowed(companion));
}

function nextTextChapter(r, delta) {
  const other = fixedReaderSpread(r) ? r.spreadChapter.index : r.chapter;
  return (delta > 0 ? Math.max(r.chapter, other) : Math.min(r.chapter, other)) + delta;
}

function readerRTL(r) {
  return r.comicMode === "rtl" || r.mode === "text" && r.chapterData?.fixed_page?.direction === "rtl";
}

function readerFrameHTML(fixed, companion) {
  const frame = (id, title) => '<iframe id="' + id + '" class="book-frame" sandbox="allow-same-origin allow-scripts" title="' + esc(title) + '"></iframe>';
  const page = tr("Страница книги", "Book page", "Кітап беті");
  const main = frame("book-frame", fixed ? page : tr("Текст книги", "Book text", "Кітап мәтіні"));
  if (!fixed) return main;
  const other = companion ? '<div class="fixed-reader-sheet" hidden>' +
    frame("book-spread-frame", tr("Соседняя страница книги", "Facing book page", "Кітаптың көршілес беті")) + '</div>' : "";
  return '<div class="fixed-reader-viewport"><div class="fixed-reader-strip"><div class="fixed-reader-sheet">' + main + '</div>' + other + '</div></div>';
}
function readerHTML() {
  const r = S.reader;
  if (!r)
    return `<section class="page">${noData("read", tr("Найдите свою следующую историю", "Find your next story", "Келесі оқитын кітабыңызды табыңыз"), S.lanReader ? tr("Откройте книгу. Позиция чтения сохранится в этом браузере.", "Open a book. Your reading position will be saved in this browser.", "Кітапты ашыңыз. Оқу орны осы браузерде сақталады.") : tr("Откройте книгу из библиотеки. Прогресс, заметки и настройки чтения будут сохранены.", "Open a book from your library. Your position, notes, and reading preferences will be saved.", "Кітапханадан кітап ашыңыз. Оқу барысы, жазбалар мен баптаулар сақталады."), btn("navigate", tr("Выбрать книгу", "Choose a book", "Кітап таңдау"), "book", "primary", 'data-view="library"'))}</section>`;
  if (r.opening)
    return `<section class="page">${noData("read", tr("Готовим книгу к чтению", "Preparing your book", "Кітап оқуға дайындалуда"), bookTitle(r.book), '<span class="spinner"></span>' + btn("cancel-open", tr("Отменить", "Cancel", "Бас тарту"), "close"))}</section>`;
  if (r.error)
    return `<section class="page">${noData("warning", tr("Не удалось открыть книгу", "Could not open this book", "Кітапты ашу мүмкін болмады"), r.error, btn("open-book", tr("Повторить", "Retry", "Қайталау"), "refresh", "primary", `data-id="${esc(r.book.id)}"`) + textEncodingButton(r.book) + btn("navigate", tr("В библиотеку", "Back to library", "Кітапханаға оралу"), "left", "", 'data-view="library"'))}</section>`;
  if (r.mode === "audio") return audiobookHTML(r);
  const session = r.session,
    pdf = r.mode === "pdf",
    fixed = fixedReaderPage(r),
    text = readerTextAvailable(session),
    searchable = readerSearchAvailable(r);
  const ocr = canRequestReaderOCR(r) && r.ocr?.languages.length
    ? btn("reader-ocr", tr("Распознать скан", "Recognize scanned pages", "Скандағы мәтінді тану"), "file", "small ghost", 'aria-controls="reader-aside"')
    : "";
  const syntheticPage = r.book.format === "pdf" && /^page-([1-9]\d*)$/.exec(r.chapterData?.id || "");
  const chapterTitle = syntheticPage && r.chapterData.title === `Страница ${syntheticPage[1]}`
    ? `${tr("Страница", "Page", "Бет")} ${syntheticPage[1]}`
    : r.chapterData?.title || session.toc?.find((x) => !x.group && x.chapter === r.chapter)?.title || "";
  const review = r.annotationReview
    ? `<div class="reader-anchor-review info-box"><span role="status"><strong>${esc(tr("Нужно проверить место", "Location needs review", "Мәтіндегі орынды тексеру қажет"))}</strong>${r.annotationReview.title ? ` · ${esc(r.annotationReview.title)}` : ""}</span>${btn("reattach-annotation", tr("Привязать к текущему месту", "Attach here", "Осы орынға байланыстыру"), "bookmark", "small outline")}${ib("dismiss-annotation-review", tr("Закрыть подсказку о привязке", "Dismiss location reminder", "Орын туралы ескертуді жабу"), "close")}</div>`
    : "";
  const mobile = mobileReader();
  const enterFocus = ib("reader-focus", mobile ? tr("Только книга", "Book only", "Тек кітап") : shortcutsEnabled() ? tr("Режим погружения · F11", "Focus mode · F11", "Оқуға зейін қою режимі · F11") : tr("Режим погружения", "Focus mode", "Оқуға зейін қою режимі"), "fullscreen", `reader-focus-toggle ${r.focus ? "active" : ""}`, `aria-pressed="${!!r.focus}"`);
  const exitFocus = mobile ? ib("reader-focus", tr("Показать интерфейс", "Show controls", "Басқару элементтерін көрсету"), "fullscreen", "reader-exit-focus") + `<span class="reader-focus-hint" aria-hidden="true">${esc(tr("Коснитесь страницы, чтобы вернуть интерфейс", "Tap the page to show controls", "Басқару элементтерін көрсету үшін бетті түртіңіз"))}</span>` : "";
  const back = ib("navigate", tr("Вернуться в библиотеку", "Back to library", "Кітапханаға оралу"), "left", "", 'data-view="library"');
  const title = esc(bookTitle(r.book));
  const searchLabel = tr("Поиск в книге", "Search in this book", "Кітаптан іздеу");
  const warnings = session.warnings || [];
  const djvuTextWarning = pdf && r.book.format === "djvu" && !searchable ? warnings[0] : "";
  const textNotice = djvuTextWarning ? `<span class="reader-text-notice muted">${esc(djvuTextWarning)}</span>` : "";
  const searchBox = searchable || serverVisible() ? `<div class="searchbox">${icon("search")}<input id="reader-search" type="search" value="${esc(r.searchQuery)}" placeholder="${esc(searchable ? searchLabel : tr("Текстовый слой недоступен", "Text layer unavailable", "Мәтін қабаты қолжетімсіз"))}" aria-label="${esc(searchLabel)}" ${searchable ? "" : "disabled"}><kbd class="keyhint">⌘ F</kbd></div>` : "";
  const searchToggleLabel = r.searchOpen ? tr("Скрыть поиск в книге", "Hide search in book", "Кітаптан іздеуді жасыру") : tr("Открыть поиск в книге", "Open search in book", "Кітаптан іздеуді ашу");
  const searchToggleAttrs = `aria-expanded="${!!r.searchOpen}" aria-controls="reader-search"`;
  const searchToggle = searchable ? ib("reader-search-toggle", searchToggleLabel, "search", "reader-mobile-search", searchToggleAttrs) : "";
  const tocLabel = tr("Оглавление", "Contents", "Мазмұны");
  const toc = ib("reader-toc", tocLabel, "sidebar", "", 'aria-controls="reader-toc"');
  const annotationsLabel = tr("Закладки и заметки", "Bookmarks & notes", "Бетбелгілер мен жазбалар");
  const annotations = S.lanReader ? "" : ib("reader-aside", annotationsLabel, "notes", "", 'aria-controls="reader-aside"');
  const zoom = pdf || fixed ? `${ib("pdf-zoom-out", tr("Уменьшить", "Zoom out", "Кішірейту"), "minus")}<span id="pdf-zoom-value">${r.zoom}%</span>${ib("pdf-zoom-in", tr("Увеличить", "Zoom in", "Үлкейту"), "plus")}` : "";
  const mode = (classes = "") => r.comicMode ? comicModeSelect(r, classes) : hasCapability(session, "fixed_layout") && hasCapability(session, "page_rendering") ? `<div class="segmented ${classes}"><button data-action="reader-mode" data-mode="pdf" class="${pdf ? "active" : ""}" ${!hasCapability(session, "page_rendering") ? "disabled" : ""}>${icon("image")}<span>${esc(tr("Страница", "Page", "Бет"))}</span></button><button data-action="reader-mode" data-mode="text" class="${!pdf ? "active" : ""}" ${!text ? "disabled" : ""}>${icon("file")}<span>${esc(tr("Текст", "Text", "Мәтін"))}</span></button></div>` : "";
  const narration = narrationEntry(r);
  const toolsLabel = esc(tr("Инструменты чтения", "Reading tools", "Оқу құралдары"));
  const regionLabel = tr("Отметить область PDF", "Mark PDF area", "PDF аймағын белгілеу");
  const regionButton = (compact = false) => pdf && r.book.format === "pdf" && !S.lanReader
    ? (compact ? btn : ib)("pdf-region-select", regionLabel, "region", r.selectPDFRegion ? "active" : "ghost", `aria-pressed="${!!r.selectPDFRegion}"`)
    : "";
  const inkToggle = r.session.pdf_ink ? btn("pdf-ink", tr("Рисовать пером", "Draw with pen", "Қаламмен сызу"), "edit", r.drawPDFInk ? "active" : "ghost", `aria-pressed="${!!r.drawPDFInk}"`) : "";
  const mobileToolbar = mobile ? `<div class="reader-heading reader-toolbar reader-mobile-toolbar ${r.searchOpen ? "search-open" : ""} ${textNotice ? "has-text-notice" : ""}">
    ${back}<strong class="truncate" title="${title}">${title}</strong><div id="reader-listen-entry">${narration.play}</div>${enterFocus}
    <details class="reader-tools"><summary class="icon-btn" aria-label="${toolsLabel}" title="${toolsLabel}">${icon("more")}</summary>
      <div class="panel reader-tools-panel">
        ${btn("reader-toc", pdf && !session.toc?.length ? tr("Страницы", "Pages", "Беттер") : tocLabel, "sidebar", "ghost", 'aria-controls="reader-toc"')}
        ${searchable ? btn("reader-search-toggle", searchToggleLabel, "search", "ghost", searchToggleAttrs) : ""}
        ${ocr}
        ${pdf ? `<div class="reader-mobile-zoom">${zoom}</div>${btn("pdf-rotate", tr("Повернуть страницу", "Rotate page", "Бетті бұру"), "rotate", "ghost")}${regionButton(true)}${inkToggle}` : fixed ? `<div class="reader-mobile-zoom">${zoom}</div>` : btn("typography", tr("Настройки чтения", "Reading settings", "Оқу баптаулары"), "", "ghost")}
        ${mode()}${textEncodingButton(r.book)}
        ${btn("reader-bookmark", tr("Поставить закладку", "Add bookmark", "Бетбелгі қою"), "bookmark", "ghost")}
        ${S.lanReader ? "" : btn("reader-aside", annotationsLabel, "notes", "ghost", 'aria-controls="reader-aside"')}
        <div id="reader-mobile-narration">${narration.options}</div>
      </div>
    </details>
    ${textNotice || searchBox}
  </div>` : "";
  const rtl = readerRTL(r);
  const turn = (next, disabled = "") => ib(next ? "reader-next" : "reader-prev",
    next ? tr("Следующая", "Next", "Келесі") : tr("Предыдущая", "Previous", "Алдыңғы"), next === rtl ? "left" : "right", "", disabled);
  const previousDisabled = pdf ? r.page === 1 : (!!fixed || S.config.reader.flow !== "pages") && nextTextChapter(r, -1) < 0;
  const nextDisabled = pdf ? r.page + (r.spread && !continuousPages(r) ? 1 : 0) >= session.pages : (!!fixed || S.config.reader.flow !== "pages") && nextTextChapter(r, 1) >= session.chapter_count;
  const firstTurn = turn(rtl, (rtl ? nextDisabled : previousDisabled) ? "disabled" : "");
  const lastTurn = turn(!rtl, (rtl ? previousDisabled : nextDisabled) ? "disabled" : "");
  const desktopToolbar = mobile ? "" : `<div class="reader-heading">${back}${icon("book")}<strong class="truncate">${esc(bookTitle(r.book))}</strong><small class="truncate">${esc(chapterTitle)}</small><span class="spacer"></span><span class="pill">${esc(r.book.format?.toUpperCase() || "")}</span>${textEncodingButton(r.book, true)}${ib("reader-bookmark", tr("Поставить закладку", "Add bookmark", "Бетбелгі қою"), "bookmark", "reader-header-bookmark")}${enterFocus}</div><div class="reader-toolbar ${r.searchOpen ? "search-open" : ""}">${toc}${firstTurn}${lastTurn}${textNotice || searchBox}${searchToggle}${ocr}${pdf ? `${zoom}${ib("pdf-rotate", tr("Повернуть страницу", "Rotate page", "Бетті бұру"), "rotate", "reader-wide")}${regionButton()}${continuousPages(r) ? "" : ib("pdf-spread", tr("Разворот", "Two-page spread", "Қос бет"), "list", r.spread ? "active" : "", `aria-pressed="${!!r.spread}"`)}` : fixed ? zoom : btn("typography", "Aa", "", "", `aria-label="${esc(tr("Настройки чтения", "Reading settings", "Оқу баптаулары"))}"`)}${mode("reader-wide")}<div id="reader-listen-entry">${narration.play}${narration.options}</div>${ib("reader-bookmark", tr("Поставить закладку", "Add bookmark", "Бетбелгі қою"), "bookmark", "reader-toolbar-bookmark")}${annotations}${enterFocus}</div>`;
  const inkControls = pdf && r.drawPDFInk ? `<div class="info-box pdf-ink-tools">
    <span role="status">${esc(r.erasePDFInk ? tr("Коснитесь штриха пером, чтобы удалить его.", "Tap a stroke with your pen to delete it.", "Сызықты өшіру үшін оны қаламмен түртіңіз.") : tr("Пишите пером по странице.", "Write on the page with your pen.", "Бетке қаламмен жазыңыз."))}</span>
    ${btn("pdf-ink-undo", tr("Отменить штрих", "Undo stroke", "Соңғы сызықты қайтару"), "undo", "small ghost", lastPDFInk(r) && !r.inkSaving ? "" : "disabled")}
    ${btn("pdf-ink-erase", tr("Стереть штрих", "Erase stroke", "Сызықты өшіру"), "trash", r.erasePDFInk ? "small active" : "small ghost", `aria-pressed="${!!r.erasePDFInk}"`)}
    ${btn("pdf-ink", tr("Готово", "Done", "Дайын"), "close", "small ghost")}
  </div>` : "";
  return `<section class="reader-shell ${pdf ? "pdf-reader" : ""} ${mobile ? "touch-reader" : ""}">${mobileToolbar}${desktopToolbar}${review}${inkControls}${r.selectPDFRegion ? `<div class="info-box" role="status" id="pdf-region-help">${esc(tr("Выделите область на странице. Стрелки перемещают рамку, Shift со стрелками меняет размер, Enter открывает заметку.", "Drag to mark an area. Arrow keys move it, Shift + arrows resize it, and Enter opens the note.", "Беттегі аймақты белгілеңіз. Көрсеткі пернелері жақтауды жылжытады, Shift пен көрсеткілер оның өлшемін өзгертеді, Enter жазбаны ашады."))}${btn("pdf-region-select", tr("Отменить", "Cancel", "Бас тарту"), "close", "small ghost")}</div>` : ""}<div class="reader-body ${!r.focus && r.compactPanel ? "compact-panel-open" : ""}">${r.toc || r.compactPanel === "toc" ? readerToc() : ""}<div class="reading-surface">${pdf ? pdfHTML() : r.chapterLoading ? `<div class="reader-fail"><span class="spinner"></span></div>` : r.chapterError ? `<div class="reader-fail">${noData("warning", tr("Глава недоступна", "Chapter unavailable", "Тарау қолжетімсіз"), r.chapterError, btn("reload-chapter", tr("Повторить", "Retry", "Қайталау"), "refresh", "primary"))}</div>` : !text ? noData("file", tr("В этой книге нет текстового слоя", "No text layer in this book", "Бұл кітапта мәтін қабаты жоқ"), tr("Графическое представление доступно, если настроен обработчик PDF. Поиск и выделение требуют текста.", "Use page rendering when a PDF renderer is configured. Search and text selection require a text layer.", "PDF өңдегіші бапталса, бет кескіндерін көруге болады. Іздеу мен ерекшелеу үшін мәтін қабаты қажет."), hasCapability(session, "page_rendering") ? btn("reader-mode", tr("Показать страницы", "Show pages", "Беттерді көрсету"), "image", "primary", 'data-mode="pdf"') : "") : readerFrameHTML(fixed, r.spreadChapter)}</div>${r.aside || r.compactPanel === "aside" ? readerAside(djvuTextWarning ? warnings.slice(1) : warnings) : ""}</div><footer class="reader-footer">${turn(rtl)}<div class="reader-location"><span class="position">${esc(readerPositionLabel(r))}</span>${!pdf && !fixed && S.config.reader.flow === "pages" ? '<span id="reader-screen-pages"></span>' : ""}</div><input type="range" id="reader-progress" min="0" max="1000" value="${Math.round((r.position?.fraction || 0) * 1000)}" aria-label="${esc(tr("Позиция чтения", "Reading position", "Оқу орны"))}">${pdf ? `<input type="number" id="pdf-page" class="pdf-page-number" min="1" max="${session.pages}" value="${r.page}" aria-label="${esc(tr("Номер страницы", "Page number", "Бет нөмірі"))}">` : ""}<span id="reader-save-state" class="save-state">${esc(r.saveState || tr("Сохраняется автоматически", "Saves automatically", "Автоматты түрде сақталады"))}</span>${turn(!rtl)}</footer>${exitFocus}</section>`;
}
function readerToc() {
  const r = S.reader;
  const toc = r.session.toc || [];
  const title = r.mode === "pdf" && !toc.length ? tr("Страницы", "Pages", "Беттер") : tr("Оглавление", "Contents", "Мазмұны");
  const itemIndent = (entry, max) => `padding-inline-start:${10 + clamp(entry.level || 0, 0, max) * 12}px`;
  const heading = (entry) => `<div class="toc-item toc-group" style="${itemIndent(entry, 6)}">${esc(entry.title)}</div>`;
  let content;
  if (r.mode === "pdf") {
    const total = r.session.pages || 0,
      start = Math.max(1, r.page - 3),
      end = Math.min(total, start + 8);
    const outline = toc
      .filter((entry) => Number.isInteger(entry.chapter) && entry.chapter >= 0 && entry.chapter < total)
      .map((entry) => {
        if (entry.group) return heading(entry);
        const page = entry.chapter + 1;
        return `<button class="toc-item ${page === r.page ? "active" : ""}" data-action="pdf-goto" data-page="${page}" style="${itemIndent(entry, 6)}">${esc(entry.title)}</button>`;
      }).join("");
    content = `${outline ? `<nav class="pdf-outline" aria-label="${esc(title)}">${outline}</nav>` : ""}<div class="pdf-thumbs">${Array.from(
      { length: Math.max(0, end - start + 1) },
      (_, i) => i + start,
    )
      .map(
        (page) =>
          `<button class="${page === r.page ? "active" : ""}" data-action="pdf-goto" data-page="${page}"><img src="${protectedImage(`/api/v1/reader/${encodeURIComponent(r.session.id)}/pages/${page}?dpi=72`)}" alt="${esc(tr("Страница", "Page", "Бет"))} ${page}" loading="lazy"><span>${page}</span></button>`,
      )
      .join("")}</div>`;
  } else {
    content = toc.length
      ? toc
          .map(
            (t) => t.group ? heading(t) :
              `<button class="toc-item ${t.chapter === r.chapter ? "active" : ""}" data-action="reader-goto" data-chapter="${t.chapter}" data-anchor="${esc(t.anchor || "")}" style="${itemIndent(t, 4)}">${esc(t.title || `${tr("Глава", "Chapter", "Тарау")} ${t.chapter + 1}`)}</button>`,
          )
          .join("")
      : `<p class="muted" style="padding:12px;font-size:12px">${esc(tr("Оглавление не задано.", "No table of contents.", "Мазмұны көрсетілмеген."))}</p>`;
  }
  return `<aside id="reader-toc" class="reader-toc ${r.toc ? "" : "compact-only"} ${r.compactPanel === "toc" ? "compact-open" : ""}"><div class="panel-title"><span>${esc(title)}</span>${ib("reader-toc", tr("Скрыть оглавление", "Hide contents", "Мазмұнды жасыру"), "close", "reader-panel-close")}</div>${content}</aside>`;
}
function pdfRegionStyle(region) {
  return `left:${region.x * 100}%;top:${region.y * 100}%;width:${region.width * 100}%;height:${region.height * 100}%`;
}

function pdfRegionLayerHTML(r, page) {
  if (r.book.format !== "pdf" || S.lanReader) return "";
  const regions = r.annotations.filter(({ position }) => position?.page === page && position.content_id === r.session.content_id && position.region);
  const target = r.pdfTarget?.page === page ? r.pdfTarget.region : null;
  const keyboard = r.selectPDFRegion ? `tabindex="0" role="group" aria-label="${esc(tr("Область на странице", "Page area", "Беттегі аймақ"))} ${page}" aria-describedby="pdf-region-help"` : 'aria-hidden="true"';
  return `<div class="pdf-region-layer${r.selectPDFRegion ? " selecting" : ""}" ${keyboard}>${regions.map(({ position }) =>
    `<span class="pdf-region-mark" style="${pdfRegionStyle(position.region)}"></span>`).join("")}${target ?
    `<span class="pdf-region-target" style="${pdfRegionStyle(target)}"></span>` : ""}</div>`;
}

function pdfInkOnPage(r, page) {
  return r.annotations.filter(({ position }) => position?.ink && position.page === page && position.content_id === r.session.content_id);
}

function lastPDFInk(r) {
  return pdfInkOnPage(r, r.page)[0];
}

function pdfInkLine({ id, position }) {
  return `<g data-ink-id="${esc(id)}"><polyline points="${esc(position.ink)}" vector-effect="non-scaling-stroke"></polyline><polyline class="pdf-ink-hit" points="${esc(position.ink)}" vector-effect="non-scaling-stroke"></polyline></g>`;
}

function updatePDFInkUndo(r) {
  const undo = document.querySelector('[data-action="pdf-ink-undo"]');
  if (undo && S.reader === r) undo.disabled = !!r.inkSaving || !lastPDFInk(r);
}

async function removePDFInk(r, id) {
  if (!id || r.inkSaving) return;
  r.inkSaving = 1;
  updatePDFInkUndo(r);
  try {
    await api(`/annotations/${encodeURIComponent(id)}`, { method: "DELETE" });
    r.annotations = r.annotations.filter(note => note.id !== id);
    if (S.reader === r) document.querySelector(`.pdf-ink-layer [data-ink-id="${CSS.escape(id)}"]`)?.remove();
  } finally {
    r.inkSaving = 0;
    updatePDFInkUndo(r);
  }
}

function pdfSheetHTML(r, page, id = "", width = "") {
  const dpi = clamp(S.config.reader.pdf_dpi || 120, 72, 240);
  const continuous = continuousPages(r);
  const aspect = continuous && r.pdfSizes?.get(page);
  const lines = r.book.format === "pdf" && !S.lanReader ? pdfInkOnPage(r, page).map(pdfInkLine).join("") : "";
  const ink = lines || r.drawPDFInk ? `<svg class="pdf-ink-layer${r.drawPDFInk && r.erasePDFInk ? " erasing" : ""}" viewBox="0 0 10000 10000" preserveAspectRatio="none" aria-hidden="true">${lines}</svg>` : "";
  return `<div class="pdf-sheet" data-sheet-page="${page}" style="${width}transform:rotate(${r.rotation}deg)${aspect ? `;--pdf-aspect:${aspect}` : ""}"><img class="pdf-sheet-image"${id ? ` id="${id}"` : ""} src="${protectedImage(`/api/v1/reader/${encodeURIComponent(r.session.id)}/pages/${page}?dpi=${dpi}`)}" alt="${esc(tr("Страница", "Page", "Бет"))} ${page}">${readerSearchAvailable(r) ? `<div class="pdf-text-layer" data-pdf-page="${page}"></div>` : ""}${pdfRegionLayerHTML(r, page)}${ink}${continuous ? `<div hidden class="pdf-sheet-error error-box">${esc(tr("Не удалось открыть страницу", "Could not open this page", "Бетті ашу мүмкін болмады"))} ${page}</div>` : ""}</div>`;
}
function pdfWindow(r, active = r.page) {
  const first = Math.max(1, active - 1);
  const last = Math.min(r.session.pages, active + 1);
  return Array.from({ length: last - first + 1 }, (_, index) => first + index);
}
function pdfHTML() {
  const r = S.reader;
  if (continuousPages(r)) {
    return `<div class="pdf-viewport pdf-continuous${r.comicMode ? " comic-webtoon" : ""}" id="pdf-viewport"><div class="pdf-scroll-stack" style="width:${r.zoom}%">${pdfWindow(r).map((page) => pdfSheetHTML(r, page, page === r.page ? "pdf-page-image" : "")).join("")}</div></div>`;
  }
  const spread = r.spread && r.page < r.session.pages;
  const first = pdfSheetHTML(r, r.page, "pdf-page-image", spread ? "" : `width:${r.zoom}%;`);
  const pages = spread
    ? `<div class="pdf-page-pair" style="width:${r.zoom}%">${r.comicMode === "rtl" ? pdfSheetHTML(r, r.page + 1, "pdf-facing-page-image") + first : first + pdfSheetHTML(r, r.page + 1, "pdf-facing-page-image")}</div>`
    : first;
  return `<div class="pdf-viewport${r.comicMode ? " comic-paged" : ""}${r.comicMode && r.zoom > 100 ? " comic-zoomed" : ""}" id="pdf-viewport">${pages}<div id="pdf-error" hidden class="error-box">${esc(r.comicMode ? tr("Не удалось открыть изображение комикса.", "Could not open this comic page.", "Комикс суретін ашу мүмкін болмады.") : tr("Страница не отрисована. Проверьте обработчик PDF в настройках и повторите.", "Page rendering failed. Check the PDF renderer in settings and retry.", "Бет көрсетілмеді. Баптаулардағы PDF өңдегішін тексеріп, қайталап көріңіз."))}</div></div>`;
}

function rememberPDFScroll(r) {
  if (!continuousPages(r)) return;
  const viewport = document.querySelector(".pdf-continuous");
  const active = viewport?.querySelector("#pdf-page-image")?.parentElement;
  if (Number(active?.dataset.sheetPage) === r.page && !r.pdfTarget?.scroll) {
    r.pdfPan = { page: r.page, top: active.offsetTop - viewport.scrollTop, left: viewport.scrollLeft };
  }
}
function mountPDFReader() {
  const r = S.reader;
  const viewport = document.getElementById("pdf-viewport");
  if (viewport) {
    if (r.selectPDFRegion) mountPDFRegionSelection(viewport, r);
    else readerPinch(viewport, (x, y) => openPDFZoom(viewport, x, y));
    if (r.drawPDFInk) mountPDFInk(viewport, r);
    viewport.addEventListener("click", (event) => restoreReaderControls(event, r));
    if (viewport.classList.contains("pdf-continuous")) mountPDFScroll(viewport, r);
    else if (r.comicMode) mountComicSwipe(viewport, r);
  }
  mountPDFText();
  const target = viewport?.querySelector(".pdf-region-target");
  if (target && r.pdfTarget?.scroll) {
    const image = target.closest(".pdf-sheet").firstElementChild;
    const scroll = () => {
      if (!target.isConnected || !image.naturalWidth || !r.pdfTarget?.scroll) return;
      r.pdfTarget.scroll = false;
      target.scrollIntoView({ block: "center", inline: "nearest" });
    };
    if (image.complete) scroll();
    else image.addEventListener("load", scroll, { once: true });
  }
}

function mountPDFInk(viewport, r) {
  let stroke;
  const append = (event) => {
    const [x, y] = pdfPagePoint(stroke.image.getBoundingClientRect(), r.rotation, event.clientX, event.clientY);
    const point = `${Math.round(x * 10000)},${Math.round(y * 10000)}`;
    if (stroke.points.at(-1) === point) return;
    // shortcut: прореживаем длинные штрихи, пока не потребуется хранить точную траекторию.
    if (stroke.points.length === 512) stroke.points = stroke.points.filter((_, i) => i % 2 === 0);
    stroke.points.push(point);
    stroke.preview.setAttribute("points", stroke.points.join(" "));
  };
  viewport.addEventListener("pointerdown", (event) => {
    const sheet = event.target.closest(".pdf-sheet");
    const image = sheet?.querySelector(".pdf-sheet-image");
    const canvas = sheet?.querySelector(".pdf-ink-layer");
    if (stroke || event.pointerType !== "pen" || !event.isPrimary || event.button !== 0 || !image?.naturalWidth || !canvas) return;
    const bounds = image.getBoundingClientRect();
    if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) return;
    event.preventDefault();
    if (r.erasePDFInk) {
      fire(removePDFInk(r, event.target.closest("[data-ink-id]")?.dataset.inkId));
      return;
    }
    viewport.setPointerCapture(event.pointerId);
    const preview = document.createElementNS("http://www.w3.org/2000/svg", "polyline");
    preview.setAttribute("vector-effect", "non-scaling-stroke");
    canvas.append(preview);
    stroke = { pointer: event.pointerId, image, preview, points: [], page: Number(sheet.dataset.sheetPage) };
    append(event);
  });
  viewport.addEventListener("pointermove", (event) => {
    if (stroke?.pointer === event.pointerId) append(event);
  });
  const preventPenScroll = (event) => {
    if (stroke && event.cancelable) event.preventDefault();
  };
  viewport.addEventListener("touchstart", preventPenScroll, { passive: false, capture: true });
  viewport.addEventListener("touchmove", preventPenScroll, { passive: false, capture: true });
  viewport.addEventListener("lostpointercapture", (event) => {
    if (stroke?.pointer !== event.pointerId) return;
    stroke.preview.remove();
    stroke = null;
  });
  viewport.addEventListener("pointerup", (event) => {
    if (stroke?.pointer !== event.pointerId || S.reader !== r) return;
    append(event);
    const { preview, page, points } = stroke;
    stroke = null;
    if (points.length < 2) {
      preview.remove();
      return;
    }
    r.inkSaving = (r.inkSaving || 0) + 1;
    updatePDFInkUndo(r);
    fire(api(`/books/${encodeURIComponent(r.book.id)}/annotations`, {
      method: "POST",
      body: {
        kind: "note",
        title: `${tr("Рукописный штрих", "Pen stroke", "Қолжазба сызығы")} · ${tr("Страница", "Page", "Бет")} ${page}`,
        position: { content_id: r.session.content_id, page, chapter: page - 1, fraction: page / r.session.pages, ink: points.join(" ") },
      },
    }).then((note) => {
      if (!r.annotations.some(({ id }) => id === note.id)) r.annotations = [note, ...r.annotations];
      if (S.reader !== r) return;
      const canvas = document.querySelector(`.pdf-sheet[data-sheet-page="${page}"] .pdf-ink-layer`);
      if (!canvas) render();
      else if (![...canvas.children].some(line => line.dataset.inkId === note.id))
        canvas.insertAdjacentHTML("beforeend", pdfInkLine(note));
    }).finally(() => {
      preview.remove();
      r.inkSaving--;
      updatePDFInkUndo(r);
    }));
  });
}

function mountPDFRegionSelection(viewport, r) {
  let drag, keyboard;
  const comment = (page, region) => {
    r.selectPDFRegion = false;
    render();
    noteForm(false, null, { content_id: r.session.content_id, page, chapter: page - 1, fraction: page / r.session.pages, region });
  };
  viewport.addEventListener("keydown", (event) => {
    const layer = event.target.closest(".pdf-region-layer");
    const sheet = layer?.closest(".pdf-sheet");
    if (drag || !sheet?.firstElementChild.naturalWidth || !["Enter", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(event.key)) return;
    event.preventDefault();
    event.stopPropagation();
    if (keyboard?.layer !== layer) {
      keyboard?.preview.remove();
      const preview = document.createElement("span");
      preview.className = "pdf-region-mark";
      layer.append(preview);
      keyboard = { layer, preview, region: { x: .35, y: .35, width: .3, height: .3 } };
    }
    const { region, preview } = keyboard;
    if (event.key === "Enter") return comment(Number(sheet.dataset.sheetPage), region);
    const [x, y] = pdfPagePoint({ left: 0, top: 0, width: 1, height: 1 }, r.rotation,
      .5 + .05 * (Number(event.key === "ArrowRight") - Number(event.key === "ArrowLeft")),
      .5 + .05 * (Number(event.key === "ArrowDown") - Number(event.key === "ArrowUp")));
    if (event.shiftKey) {
      region.width = clamp(region.width + x - .5, .05, 1 - region.x);
      region.height = clamp(region.height + y - .5, .05, 1 - region.y);
    } else {
      region.x = clamp(region.x + x - .5, 0, 1 - region.width);
      region.y = clamp(region.y + y - .5, 0, 1 - region.height);
    }
    preview.style.cssText = pdfRegionStyle(region);
  });
  const point = (event, image) => pdfPagePoint(image.getBoundingClientRect(), r.rotation, event.clientX, event.clientY);
  const rectangle = (event) => {
    const [x, y] = point(event, drag.image);
    return { x: Math.min(x, drag.x), y: Math.min(y, drag.y), width: Math.abs(x - drag.x), height: Math.abs(y - drag.y) };
  };
  viewport.addEventListener("pointerdown", (event) => {
    const layer = event.target.closest(".pdf-region-layer");
    if (!layer || !event.isPrimary || event.button !== 0 || drag) return;
    const sheet = layer.closest(".pdf-sheet"), image = sheet.firstElementChild;
    if (!image.naturalWidth) return;
    event.preventDefault();
    const [x, y] = point(event, image);
    const preview = document.createElement("span");
    preview.className = "pdf-region-mark";
    layer.append(preview);
    layer.setPointerCapture(event.pointerId);
    drag = { pointer: event.pointerId, x, y, image, preview, page: Number(sheet.dataset.sheetPage) };
  });
  viewport.addEventListener("pointermove", (event) => {
    if (drag?.pointer === event.pointerId) drag.preview.style.cssText = pdfRegionStyle(rectangle(event));
  });
  viewport.addEventListener("pointercancel", (event) => {
    if (drag?.pointer !== event.pointerId) return;
    drag.preview.remove();
    drag = null;
  });
  viewport.addEventListener("pointerup", (event) => {
    if (drag?.pointer !== event.pointerId || S.reader !== r) return;
    const region = rectangle(event), { page, image, preview } = drag;
    preview.remove();
    drag = null;
    if (region.width * image.clientWidth < 4 || region.height * image.clientHeight < 4) return;
    comment(page, region);
  });
}

function unavailablePDFMark(reason) {
  const message = reason === "page_rendering"
    ? tr("Просмотр страниц PDF недоступен", "PDF page rendering is unavailable", "PDF беттерін қарау қолжетімсіз")
    : tr("Пометка относится к другой версии PDF", "This mark belongs to a different PDF version", "Белгі PDF файлының басқа нұсқасына тиесілі");
  toast(message, "error");
}

function mountPDFScroll(viewport, r) {
  const stack = viewport.firstElementChild;
  let active = viewport.querySelector("#pdf-page-image").parentElement;
  const pan = r.pdfPan?.page === r.page ? r.pdfPan : null;
  viewport.scrollTop = active.offsetTop - (pan?.top ?? stack.firstElementChild.offsetTop);
  viewport.scrollLeft = pan?.left || 0;
  let positionedTop = viewport.scrollTop;
  r.pdfSizes ??= new Map();
  const fit = (image) => {
    if (!image?.naturalWidth || !viewport.isConnected || S.reader !== r) return;
    const sheet = image.parentElement;
    const page = Number(sheet.dataset.sheetPage);
    const aspect = image.naturalWidth / image.naturalHeight;
    if (r.pdfSizes.get(page) === aspect && sheet.style.getPropertyValue("--pdf-aspect")) return;
    r.pdfSizes.set(page, aspect);
    const top = active.offsetTop, scroll = viewport.scrollTop;
    sheet.style.setProperty("--pdf-aspect", aspect);
    viewport.scrollTop = scroll + active.offsetTop - top;
    if (viewport.scrollTop !== scroll) positionedTop = viewport.scrollTop;
  };
  for (const image of stack.querySelectorAll("img")) fit(image);
  viewport.addEventListener("load", (event) => fit(event.target), true);
  viewport.addEventListener("scroll", () => {
    if (S.reader !== r || S.view !== "reader" || r.pdfZooming || !viewport.clientHeight) return;
    if (r.comicMode && viewport.scrollTop === positionedTop) return;
    const mark = viewport.scrollTop + viewport.clientHeight * 0.25;
    const sheets = [...stack.children];
    const next = sheets.find((sheet) => sheet.offsetTop + sheet.offsetHeight > mark) || sheets.at(-1);
    if (next === active) return;
    active.firstElementChild.removeAttribute("id");
    active = next;
    active.firstElementChild.id = "pdf-page-image";
    r.page = Number(active.dataset.sheetPage);
    const pages = pdfWindow(r);
    const top = active.offsetTop, scroll = viewport.scrollTop;
    // Держим в документе только текущую страницу и соседние, сохраняя место во время прокрутки.
    for (const sheet of sheets) {
      if (!pages.includes(Number(sheet.dataset.sheetPage))) sheet.remove();
    }
    for (const page of pages) {
      if (!sheets.some((sheet) => Number(sheet.dataset.sheetPage) === page))
        stack.insertAdjacentHTML(page < r.page ? "afterbegin" : "beforeend", pdfSheetHTML(r, page));
    }
    viewport.scrollTop = scroll + active.offsetTop - top;
    positionedTop = viewport.scrollTop;
    updatePDFInkUndo(r);
    const field = document.getElementById("pdf-page");
    if (document.activeElement !== field) field.value = r.page;
    for (const button of document.querySelectorAll(".reader-toolbar [data-action=reader-prev]"))
      button.disabled = r.page === 1;
    for (const button of document.querySelectorAll(".reader-toolbar [data-action=reader-next]"))
      button.disabled = r.page === r.session.pages;
    readCurrentPosition();
    removeSelectionBar();
    queueSave();
    mountPDFText();
  }, { passive: true });
}

function mountPDFText() {
  const r = S.reader;
  if (!r?.session || (!r.pdfText && r.mode !== "pdf")) return;
  const layers = [...document.querySelectorAll(".pdf-text-layer")];
  const visible = new Set(layers.map((layer) => Number(layer.dataset.pdfPage)));
  const ocr = readerOCRReady(r);
  r.pdfText ??= new Map();
  for (const [page, entry] of r.pdfText) {
    if (visible.has(page) && entry.ocr === ocr) continue;
    entry.controller.abort();
    r.pdfText.delete(page);
  }
  for (const layer of layers) {
    if (layer.pdfMounted) continue;
    layer.pdfMounted = true;
    const page = Number(layer.dataset.pdfPage);
    if (!r.pdfText.has(page)) {
      const controller = new AbortController();
      const path = `/reader/${encodeURIComponent(r.session.id)}/pages/${page}/text${ocr ? "?ocr=true" : ""}`;
      const promise = api(path, { signal: controller.signal }).catch(() => null);
      r.pdfText.set(page, { controller, promise, ocr });
    }
    r.pdfText.get(page).promise.then((data) => {
      if (!layer.isConnected || !data?.words?.length) return;
      const image = layer.previousElementSibling;
      const paint = () => {
        if (!layer.isConnected || !image.naturalWidth) return;
        layer.pdfPageText = data;
        paintPDFText(layer, r, data);
      };
      if (image.complete) paint();
      else image.addEventListener("load", paint, { once: true });
    });
  }
}

function paintPDFText(layer, r, data) {
  const { page, width, height, words, blocks = [] } = data;
  if (!(width > 0 && height > 0)) return;
  const target = r.pdfTarget?.page === page && !r.pdfTarget.region ? r.pdfTarget : null;
  const ranges = r.annotations.flatMap(({ kind, position: p, color }) => {
    if (kind !== "highlight" || p?.page !== page || p.content_id !== r.session.content_id || !p.quote) return [];
    const text = blocks[p.block];
    if (!text || !text.startsWith(p.quote, utf16Offset(text, p.offset))) return [];
    return [{ ...p, length: runeLength(p.quote), color: ["pink", "blue", "green"].includes(color) ? color : "yellow" }];
  });
  layer.innerHTML = words.map((word, i) => {
    const { text, x_min: left, x_max: right, y_min: top, y_max: bottom, offset, block } = word;
    if (![left, right, top, bottom].every(Number.isFinite) || right <= left || bottom <= top) return "";
    const end = offset + runeLength(text);
    const overlaps = (range) => range && range.block === block && Number.isInteger(offset) && offset < range.offset + range.length && end > range.offset;
    const marked = ranges.find(overlaps);
    const css = `${marked ? ` pdf-highlight-${marked.color}` : ""}${overlaps(target) ? " pdf-search-hit" : ""}`;
    return `<span class="pdf-word${css}" data-pdf-word="${i}" style="left:${left / width * 100}%;top:${top / height * 100}%;width:${(right - left) / width * 100}%;height:${(bottom - top) / height * 100}%;font-size:${(bottom - top) / width * 100}cqw">${esc(text)}</span>`;
  }).join(" ");
  const hit = layer.querySelector(".pdf-search-hit");
  if (hit && target?.scroll) {
    target.scroll = false;
    hit.scrollIntoView({ block: "center", inline: "nearest" });
  }
}
function readerAside(warnings) {
  const r = S.reader;
  return `<aside id="reader-aside" class="reader-aside ${r.aside ? "" : "compact-only"} ${r.compactPanel === "aside" ? "compact-open" : ""}"><div class="reader-tabs">${[
    ["bookmark", "bookmark", tr("Закладки", "Bookmarks", "Бетбелгілер")],
    ["note", "notes", tr("Заметки", "Notes", "Жазбалар")],
    ["search", "search", tr("Поиск", "Search", "Іздеу")],
  ]
    .filter(([tab]) => tab === "search" ? readerSearchAvailable(r) || serverVisible() : !S.lanReader)
    .map(
      ([v, ic, label]) =>
        `<button data-action="reader-tab" data-tab="${v}" class="${r.tab === v ? "active" : ""}" aria-pressed="${r.tab === v}">${icon(ic)}<span>${esc(label)}</span></button>`,
    )
    .join("")}${ib("reader-aside", tr("Вернуться к тексту", "Back to book text", "Мәтінге оралу"), "close", "reader-panel-close compact-only")}</div><div class="reader-aside-content">${
    r.tab === "search"
      ? readerOCRHTML(r) + readerSearchHTML()
      : r.annotations
          .filter((a) =>
            r.tab === "bookmark"
              ? a.kind === "bookmark"
              : a.kind !== "bookmark",
          )
          .map((a) => annotationHTML(a, true))
          .join("") ||
        `<div class="center muted" style="padding:35px 10px;font-size:12px;line-height:1.7">${icon(r.tab === "bookmark" ? "bookmark" : "notes")}<p style="margin-top:12px">${esc(r.tab === "bookmark" ? tr("Место, к которому хочется вернуться. Поставьте первую закладку.", "A place worth returning to. Add your first bookmark.", "Осы жерге кейін оралу үшін алғашқы бетбелгіні қойыңыз.") : tr("Выделите фрагмент или запишите мысль о прочитанном.", "Select a passage or capture a thought about your reading.", "Үзіндіні белгілеңіз немесе оқығаныңыз туралы ойыңызды жазыңыз."))}</p></div>`
  }${warnings.length ? `<div class="info-box" style="font-size:11px">${icon("info")}<span>${warnings.map(esc).join("<br>")}</span></div>` : ""}</div><div class="reader-aside-foot">${btn(r.tab === "bookmark" ? "reader-bookmark" : "new-note", r.tab === "bookmark" ? tr("Добавить закладку", "Add bookmark", "Бетбелгі қосу") : tr("Новая заметка", "New note", "Жаңа жазба"), r.tab === "bookmark" ? "bookmark" : "edit", "outline wide")}${r.tab === "note" && canExportPDFAnnotations(r) ? btn("pdf-annotation-export", tr("Экспортировать PDF с пометками", "Export annotated PDF", "Белгілері бар PDF файлын экспорттау"), "download", "outline wide") : ""}</div></aside>`;
}
function canExportPDFAnnotations(r) {
  return !androidClient && !S.lanReader && r?.session?.pdf_annotation_export && r.annotations.some(exportablePDFAnnotation);
}
function exportablePDFAnnotation(a) {
  return !a.position?.ink && (a.kind === "note" || a.kind === "highlight");
}
function exportPDFAnnotations() {
  const r = S.reader;
  if (!canExportPDFAnnotations(r)) return;
  const profile = discoveryAccount();
  const controller = new AbortController();
  const rows = r.annotations.filter(exportablePDFAnnotation);
  showModal(
    tr("Экспорт PDF с пометками", "Export annotated PDF", "Белгілері бар PDF экспорты"),
    bookTitle(r.book),
    `<p class="muted">${esc(tr("Пометки, уже встроенные в исходный PDF, сохранятся в копии.", "Annotations already embedded in the original PDF will remain in the copy.", "Бастапқы PDF файлындағы белгілер көшірмеде сақталады."))}</p><fieldset class="stack"><legend>${esc(tr("Выберите заметки и выделения для отдельной копии", "Choose notes and highlights for a separate copy", "Бөлек көшірмеге кіретін жазбалар мен белгіленген үзінділерді таңдаңыз"))}</legend>${rows.map(a => {
      const preview = (a.title || a.position?.quote || a.text || tr("Без названия", "Untitled", "Атаусыз")).slice(0, 160);
      const page = a.position?.page || (Number.isInteger(a.position?.chapter) ? a.position.chapter + 1 : "");
      return `<label class="check"><input type="checkbox" name="ids" value="${esc(a.id)}"><span>${esc(preview)}${page ? ` <small>· ${esc(tr("Страница", "Page", "Бет"))} ${page}</small>` : ""}</span></label>`;
    }).join("")}</fieldset><p role="status" id="pdf-annotation-export-status"></p>`,
    async (form) => {
      const ids = form.getAll("ids");
      if (!ids.length || ids.length > 128) throw new Error(tr("Выберите от 1 до 128 аннотаций", "Select 1 to 128 annotations", "1–128 белгі таңдаңыз"));
      const status = document.getElementById("pdf-annotation-export-status");
      status.textContent = tr("Подготавливаем копию PDF…", "Preparing the PDF copy…", "PDF көшірмесі дайындалып жатыр…");
      try {
        const response = await api(`/reader/${encodeURIComponent(r.session.id)}/annotations/pdf`, {
          method: "POST", body: { ids }, signal: controller.signal, fileType: "application/pdf",
        });
        const file = await response.blob();
        if (controller.signal.aborted || r !== S.reader || S.view !== "reader" || profile !== discoveryAccount()) return;
        const disposition = response.headers.get("content-disposition") || "";
        const encoded = disposition.match(/filename\*=utf-8''([^;]+)/i);
        const name = encoded ? decodeURIComponent(encoded[1]) : disposition.match(/filename="?([^";]+)/i)?.[1];
        saveDownload(file, name || "Foliowake.pdf");
      } finally {
        status.textContent = "";
      }
    },
    tr("Скачать PDF", "Download PDF", "PDF жүктеп алу"),
    { onCancel: () => controller.abort() },
  );
}
function readerSearchHTML() {
  const r = S.reader;
  if (!readerSearchAvailable(r)) return "";
  if (r.searchLoading)
    return '<div class="center" style="padding:35px"><span class="spinner"></span></div>';
  if (!r.searchQuery)
    return `<p class="muted" style="font-size:12px">${esc(tr("Введите запрос в строке поиска над книгой.", "Enter a query in the search box above the book.", "Сұрауды кітаптың үстіндегі іздеу жолағына енгізіңіз."))}</p>`;
  if (r.searchError)
    return `<div class="error-box">${esc(r.searchError)}</div>`;
  return (
    `<p class="muted" style="font-size:11px">${n(r.searchResults.length)} ${esc(tr("совпадений", "matches", "сәйкестік"))}</p>` +
    (r.searchResults
      .map(
        (x, i) =>
          `<button class="reader-search-result" data-action="reader-result" data-index="${i}"><strong>${esc(r.session.capabilities?.fixed_layout ? tr("Страница", "Page", "Бет") : tr("Глава", "Chapter", "Тарау"))} ${x.page || x.chapter + 1}</strong>${esc(x.text)}</button>`,
      )
      .join("") ||
      `<p class="muted">${esc(tr("Совпадений нет.", "No matches found.", "Сәйкестік табылмады."))}</p>`)
  );
}
async function loadChapter(index, position = null, anchor = "") {
  const r = S.reader;
  if (!r?.session) return;
  index = clamp(index, 0, Math.max(0, r.session.chapter_count - 1));
  if (r.narration) await stopNarration(r);
  await saveReaderPosition();
  if (S.reader !== r || S.view !== "reader") return;
  r.frameReady = false;
  r.chapter = index;
  r.chapterData = null;
  r.spreadChapter = null;
  r.chapterLoading = true;
  r.chapterError = "";
  r.restore = position || {
    chapter: index,
    block: 0,
    offset: 0,
    fraction: index / Math.max(1, r.session.chapter_count),
    quote: "",
  };
  r.restoreAnchor = anchor;
  r.position = {
    ...r.position,
    ...r.restore,
    chapter: index,
    content_id: r.session.content_id || r.session.position?.content_id || "",
  };
  render();
  try {
    const signal = abort("chapter");
    const chapter = await api(
      `/reader/${encodeURIComponent(r.session.id)}/chapters/${index}`,
      { signal },
    );
    const partner = chapter.fixed_page?.spread_partner - 1;
    let facing = null;
    if (r.book.format === "epub" && Number.isInteger(partner) && Math.abs(partner - index) === 1 &&
        partner >= 0 && partner < r.session.chapter_count) {
      try {
        const data = await api(`/reader/${encodeURIComponent(r.session.id)}/chapters/${partner}`, { signal });
        if (data.fixed_page?.spread_partner === index + 1 && fixedReaderPage(r, data))
          facing = { index: partner, data };
      } catch (e) {
        if (signal.aborted || e.name === "AbortError") return;
        // Если соседняя страница недоступна, текущую всё равно можно читать.
      }
    }
    if (S.reader !== r || r.chapter !== index || signal.aborted) return;
    r.chapterData = chapter;
    r.spreadChapter = facing;
    r.chapterLoading = false;
    render();
    if (androidClient && !chapterNarrationCache(r)) void loadNarrationCache(r);
    queueSave();
  } catch (e) {
    if (e.name === "AbortError") return;
    r.chapterLoading = false;
    r.chapterError = e.message;
    render();
  }
}
function safeFixedStyle(style = "") {
  const declaration = /^(?:position:(?:absolute|relative)|object-fit:contain|(?:left|right|top|bottom|width|height|margin|padding|font-size):(?:0|-?\d{1,5}px))$/;
  return typeof style === "string" && style.length <= 1024 && style.split(";").every((part) => declaration.test(part)) ? style : "";
}

function sanitizedChapter(html, sessionID, fixed = false) {
  const doc = new DOMParser().parseFromString(html || "", "text/html");
  doc
    .querySelectorAll(
      "script,style,iframe,object,embed,link,meta,base,form,input,button,textarea,select,video,audio,source,foreignObject,svg,math",
    )
    .forEach((el) => el.remove());
  const safeTags = new Set(
    "P DIV SPAN SECTION ARTICLE H1 H2 H3 H4 H5 H6 EM STRONG B I U S DEL INS SMALL SUB SUP BLOCKQUOTE PRE CODE HR BR IMG FIGURE FIGCAPTION TABLE THEAD TBODY TFOOT TR TH TD CAPTION COLGROUP COL A UL OL LI DL DT DD MARK RUBY RT RP".split(
      " ",
    ),
  );
  for (const el of [...doc.body.querySelectorAll("*")]) {
    if (!safeTags.has(el.tagName)) {
      el.replaceWith(...el.childNodes);
      continue;
    }
    for (const attr of [...el.attributes]) {
      if (attr.name === "style" && fixed && safeFixedStyle(attr.value)) continue;
      if (
        ![
          "id",
          "class",
          "href",
          "src",
          "alt",
          "title",
          "colspan",
          "rowspan",
          "start",
          "lang",
          "dir",
          "data-block",
          "data-block-id",
        ].includes(attr.name)
      )
        el.removeAttribute(attr.name);
    }
    if (el.hasAttribute("src")) {
      const src = el.getAttribute("src");
      if (fixed && !/^bookres:\/\/[a-f0-9]{64}$/.test(src))
        el.removeAttribute("src");
      else if (src.startsWith("bookres://"))
        el.setAttribute(
          "src",
          protectedImage(
            `/api/v1/reader/${encodeURIComponent(sessionID)}/resources/${encodeURIComponent(src.slice(10))}`,
          ),
        );
      else if (
        !src.startsWith(
          `/api/v1/reader/${encodeURIComponent(sessionID)}/resources/`,
        ) &&
        !/^data:image\/(png|jpeg|gif|webp);base64,/i.test(src)
      )
        el.removeAttribute("src");
    }
    if (el.hasAttribute("href")) {
      const href = el.getAttribute("href");
      if (
        !href.startsWith("#") &&
        !/^bookchapter:\/\/\d+(?:#.*)?$/.test(href) &&
        (fixed || !/^https?:\/\//i.test(href))
      )
        el.removeAttribute("href");
    }
  }
  return doc.body.innerHTML;
}
function readerPalette(theme) {
  if (document.documentElement.dataset.theme === "eink") return ["#fff", "#000", "#333", "light"];
  if (theme === "paper" || theme === "light") return ["#fafafa", "#272a2e", "#4f6173", "light"];
  if (theme === "sepia") return ["#f5ecd9", "#473d2e", "#756345", "light"];
  if (theme === "dark") return ["#151b24", "#e3e7ed", "#8eb3d4", "dark"];
  const styles = getComputedStyle(document.documentElement);
  return [styles.getPropertyValue("--panel").trim() || "#171e28", styles.getPropertyValue("--text").trim() || "#e7edf5",
    styles.getPropertyValue("--muted").trim() || "#9eacc0", styles.colorScheme === "light" ? "light" : "dark"];
}
function readerAlignment(value) {
  return ["left", "center", "right", "justify"].includes(value) ? value : "left";
}
function readerFontFamily(reader) {
  return String(reader.font_family || "Georgia").replace(/[^\p{L}\p{N} ,_'-]/gu, "") || "Georgia";
}
function readerTypography(reader, size = reader.font_size) {
  const font = readerFontFamily(reader);
  const stretch = clamp(reader.word_stretch ?? 0, -25, 25);
  const width = font === "Roboto Flex" ? `font-stretch:${100 + stretch}%` : `letter-spacing:${stretch / 200}em`;
  const weight = 400 + 100 * clamp(reader.font_weight ?? 0, -1, 3);
  const kerning = ["normal", "none"].includes(reader.kerning) ? reader.kerning : "auto";
  const rendering = ["optimizeLegibility", "geometricPrecision"].includes(reader.font_rendering) ? reader.font_rendering : "auto";
  return `font:${clamp(size, 12, 48)}px/${clamp(reader.line_height, 1, 2.5)} ${font},serif;
    font-weight:${weight};${width};word-spacing:${clamp(reader.word_spacing ?? 0, -20, 40) / 100}em;
    font-kerning:${kerning};text-rendering:${rendering}`;
}
function readerTextPalette(reader) {
  const [paper, ink, secondary, scheme] = readerPalette(reader.theme);
  if (!reader.high_contrast) return [paper, ink, secondary, scheme];
  const highContrastInk = scheme === "dark" ? "#fff" : "#000";
  return [paper, highContrastInk, highContrastInk, scheme];
}
function paintTypographyPreview(el, reader) {
  if (!el) return;
  const [paper, ink] = readerTextPalette(reader);
  el.style.cssText = readerTypography(reader);
  el.style.background = paper;
  el.style.color = ink;
  el.querySelector("p").style.textAlign = readerAlignment(reader.alignment);
}
function bookCSS() {
  const r = S.config.reader;
  const [paper, ink, secondary, scheme] = readerTextPalette(r);
  const eink = document.documentElement.dataset.theme === "eink";
  const pageWidth = r.full_width ? "100vw" : clamp(r.width, 320, 1600) + "px";
  const paged = r.flow === "pages";
  return `
    :root{color-scheme:${scheme};--margin:clamp(16px,4vw,48px);--gutter:max(var(--margin),calc((100vw - ${pageWidth}) / 2))}
    *{box-sizing:border-box}
    ::highlight(libreshelf-narration){background:${scheme === "dark" ? "#365678" : "#cde1f5"};color:${ink}}
    .reader-narration-highlight{position:absolute;border-radius:3px;pointer-events:none;background:${scheme === "dark" ? "#77baff50" : "#489ee548"}}
    html{background:${paper};color:${ink};scroll-behavior:auto;overflow-anchor:none;touch-action:pan-x pan-y}
    body{${readerTypography(r, S.reader?.fontSize)};
      max-width:${pageWidth};margin:0 auto;padding:40px var(--margin) 80px;overflow-wrap:break-word}
    h1,h2,h3,h4{font-weight:500;line-height:1.3;break-after:avoid}
    h1{font-size:1.7em;text-align:center;margin:0 0 1.2em}
    h2{font-size:1.35em;margin:1.7em 0 1em}
    h3{font-size:1.15em}
    p{margin:0 0 .65em;text-indent:1.4em}
    p:first-of-type{text-indent:0}
    p:not(pre p,table p,figure p,.poem p,.stanza p){text-align:${readerAlignment(r.alignment)}}
    ${isPlainText(S.reader?.book) && readerFontFamily(r) === "monospace" ? "p{white-space:pre-wrap;text-indent:0}" : ""}
    img{max-width:100%;height:auto;display:block;margin:1.5em auto;border-radius:3px;background-color:${scheme === "dark" ? "#fafafa" : "transparent"}}
    a{color:${secondary};text-decoration:underline;text-underline-offset:3px}
    blockquote{border-left:2px solid ${secondary};padding-left:1.2em;margin:1.4em 0;color:${secondary}}
    pre{font-size:.76em;white-space:pre;overflow:auto;padding:16px;background:#80808014;border-radius:6px;tab-size:4}
    code{font-family:ui-monospace,monospace;font-size:.86em}
    code,pre{font-stretch:normal;letter-spacing:normal;word-spacing:normal}
    pre code{font-size:inherit}
    table{border-collapse:collapse;max-width:100%;display:block;overflow:auto;font-size:.85em}
    td,th{border:1px solid #80808060;padding:8px 12px}
    figure{margin:1em 0}
    figcaption{text-align:center;font-size:.8em;color:${secondary}}
    hr{border:0;border-top:1px solid #80808040;margin:2em auto;width:40%}
    ::selection{background:#2f8cff66}
    mark,.ls-highlight{background:#e6b56333;color:inherit;border-bottom:1px solid #e6b56399;border-radius:2px}
    mark.ls-blue{background:#2f8cff33;border-color:#2f8cff99}
    mark.ls-green{background:#76c9a333;border-color:#76c9a399}
    mark.ls-pink{background:#db81b833;border-color:#db81b899}
    .ls-found{outline:2px solid #2f8cff77;outline-offset:6px;border-radius:2px}
    ${eink ? `::highlight(libreshelf-narration){background:#ccc;color:#000}
      .reader-narration-highlight,::selection{background:#bbb}
      mark,.ls-highlight,mark.ls-blue,mark.ls-green,mark.ls-pink{background:#ddd;color:#000;border-color:#000}
      .ls-found{outline-color:#000}` : ""}
    @media(max-width:550px){body{padding-block:16px 56px}h1{font-size:1.4em}}
    ${paged ? `html{height:100%;overflow:hidden}
      body{height:100vh;width:100vw;max-width:none;margin:0;padding:24px var(--gutter);
        column-width:calc(100vw - 2 * var(--gutter));column-gap:calc(2 * var(--gutter));column-fill:auto}
      img{max-height:72vh;object-fit:contain}` : ""}
  `;
}
function continueChapterOnWheel(event, frame, r) {
  if (S.view !== "reader" || S.reader !== r || !frame.isConnected || !r.frameReady || r.wheelTransition ||
      event.defaultPrevented || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
      Math.abs(event.deltaX) >= Math.abs(event.deltaY)) return;
  const scrolling = frame.contentDocument?.scrollingElement;
  if (!scrolling) return;
  const direction = Math.sign(event.deltaY);
  const now = performance.now();
  if (!r.chapterWheel || r.chapterWheel.direction !== direction || now - r.chapterWheel.at >= 180) {
    r.chapterWheel = { direction, distance: 0, turned: false, at: now };
  }
  const gesture = r.chapterWheel;
  gesture.at = now;
  // Инерция одного жеста не прокручивает начало только что открытой главы.
  if (gesture.turned) {
    if (event.cancelable) event.preventDefault();
    return;
  }
  const end = scrolling.scrollHeight - scrolling.clientHeight;
  const atEdge = direction > 0 ? scrolling.scrollTop >= end - 2 : scrolling.scrollTop <= 2;
  if (!atEdge) {
    gesture.distance = 0;
    return;
  }
  if (r.chapter + direction < 0 || r.chapter + direction >= r.session.chapter_count) return;
  const selection = frame.contentWindow.getSelection();
  if (selection && !selection.isCollapsed) return;
  if (event.cancelable) event.preventDefault();
  const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? scrolling.clientHeight : 1;
  gesture.distance += Math.abs(event.deltaY) * unit;
  if (gesture.distance < 40) return;
  gesture.turned = true;
  r.wheelTransition = true;
  fire(continueChapter(r, direction).finally(() => {
    r.wheelTransition = false;
    gesture.at = performance.now();
  }));
}
function continueChapter(r, direction) {
  const index = r.chapter + direction;
  return loadChapter(index, {
    chapter: index,
    block: 0,
    offset: 0,
    fraction: (index + (direction < 0 ? 1 : 0)) / r.session.chapter_count,
    quote: "",
    seek: true,
  });
}
function readerTextSwipe(doc, r, layout) {
  let start;
  doc.addEventListener("touchstart", (event) => {
    start = null;
    if (event.touches.length !== 1 || event.target.closest("pre, table")) return;
    const touch = event.touches[0], scrolling = doc.scrollingElement;
    start = {
      x: touch.clientX, y: touch.clientY,
      top: scrolling.scrollTop <= 2,
      bottom: scrolling.scrollTop >= scrolling.scrollHeight - scrolling.clientHeight - 2,
    };
  }, { passive: true });
  const verticalEdge = (x, y) => {
    const direction = Math.sign(y);
    return (direction > 0 ? start.bottom : start.top) && Math.abs(y) > Math.abs(x) * 1.25 &&
      r.chapter + direction >= 0 && r.chapter + direction < r.session.chapter_count;
  };
  doc.addEventListener("touchmove", (event) => {
    if (!start || event.touches.length !== 1 || !event.cancelable || !doc.getSelection()?.isCollapsed) return;
    const touch = event.touches[0];
    const dx = start.x - touch.clientX, dy = start.y - touch.clientY;
    if (layout.paged || verticalEdge(dx, dy)) event.preventDefault();
  }, { passive: false });
  doc.addEventListener("touchcancel", () => { start = null; }, { passive: true });
  doc.addEventListener("touchend", (event) => {
    if (!start || event.touches.length || !layout.frame.isConnected || S.reader !== r || !doc.getSelection()?.isCollapsed) return;
    const touch = event.changedTouches[0];
    const dx = start.x - touch.clientX, dy = start.y - touch.clientY;
    const movement = layout.paged && Math.abs(dx) > Math.abs(dy) ? dx : dy;
    const direction = Math.sign(movement);
    const next = layout.paged || verticalEdge(dx, dy);
    start = null;
    if (Math.abs(movement) < 44 || !next) return;
    if (event.cancelable) event.preventDefault();
    fire(layout.paged ? moveReader(direction) : continueChapter(r, direction));
  }, { passive: false });
}
function mountComicSwipe(viewport, r) {
  let start;
  viewport.addEventListener("touchstart", (event) => {
    start = event.touches.length === 1 && r.zoom <= 100 ? event.touches[0] : null;
  }, { passive: true });
  viewport.addEventListener("touchcancel", () => { start = null; }, { passive: true });
  viewport.addEventListener("touchend", (event) => {
    if (!start || event.touches.length || r.zoom > 100 || S.reader !== r) return;
    const end = event.changedTouches[0];
    const dx = start.clientX - end.clientX;
    const dy = start.clientY - end.clientY;
    start = null;
    if (Math.abs(dx) < 44 || Math.abs(dx) < Math.abs(dy) * 1.25) return;
    if (event.cancelable) event.preventDefault();
    fire(moveReader(Math.sign(dx) * (readerRTL(r) ? -1 : 1)));
  }, { passive: false });
}

function readerPinch(target, begin) {
  let gesture;
  const points = ({ touches: [a, b] }) => [
    Math.hypot(b.clientX - a.clientX, b.clientY - a.clientY),
    (a.clientX + b.clientX) / 2,
    (a.clientY + b.clientY) / 2,
  ];
  target.addEventListener("touchstart", (event) => {
    if (event.defaultPrevented || event.touches.length !== 2) return;
    const [distance, x, y] = points(event);
    const zoom = distance > 0 && begin(x, y);
    if (zoom) {
      if (event.cancelable) event.preventDefault();
      gesture = { distance, zoom };
    }
  }, { passive: false });
  target.addEventListener("touchmove", (event) => {
    if (event.defaultPrevented || !gesture || event.touches.length !== 2) return;
    if (event.cancelable) event.preventDefault();
    const [distance, x, y] = points(event);
    gesture.zoom(distance / gesture.distance, x, y);
  }, { passive: false });
  const end = (event) => {
    if (gesture && event.touches.length < 2) {
      if (event.cancelable) event.preventDefault();
      gesture = null;
    }
  };
  target.addEventListener("touchend", end, { passive: false });
  target.addEventListener("touchcancel", end, { passive: false });
}

function openPDFZoom(viewport, x, y) {
  const r = S.reader;
  const stack = viewport.querySelector(".pdf-scroll-stack");
  const page = stack
    ? document.elementFromPoint(x, y)?.closest(".pdf-sheet") || viewport.querySelector("#pdf-page-image")?.parentElement
    : viewport.querySelector(".pdf-page-pair, .pdf-sheet");
  const bounds = page?.getBoundingClientRect();
  if (!bounds?.width || !bounds.height) return;
  const original = r.zoom;
  const across = (x - bounds.left) / bounds.width;
  const down = (y - bounds.top) / bounds.height;
  return (scale, mouseX, mouseY) => {
    if (S.reader !== r || !page.isConnected) return;
    r.zoom = Math.round(clamp(original * scale, 40, 260));
    (stack || page).style.width = r.zoom + "%";
    if (r.comicMode) viewport.classList.toggle("comic-zoomed", r.zoom > 100);
    document.getElementById("pdf-zoom-value").textContent = r.zoom + "%";
    if (stack) {
      r.pdfZooming = true;
      clearTimeout(r.pdfZoomTimer);
      r.pdfZoomTimer = setTimeout(() => { r.pdfZooming = false; }, 120);
    }
    const next = page.getBoundingClientRect();
    viewport.scrollLeft += next.left + across * next.width - mouseX;
    viewport.scrollTop += next.top + down * next.height - mouseY;
  };
}

function resizeFixedPage() {
  const r = S.reader, page = fixedReaderPage(r);
  const frame = document.getElementById("book-frame");
  const viewport = frame?.closest(".fixed-reader-viewport");
  if (!page || !viewport) return;
  const other = document.getElementById("book-spread-frame");
  const facing = other && fixedReaderSpread(r) ? fixedReaderPage(r, r.spreadChapter.data) : null;
  if (other) other.parentElement.hidden = !facing;
  const blank = !facing && fixedSpreadAllowed(page) && ["left", "right"].includes(page.placement);
  const base = Math.min(viewport.clientWidth / (page.width + (facing?.width || (blank ? page.width : 0))),
    viewport.clientHeight / Math.max(page.height, facing?.height || 0));
  const scale = base * r.zoom / 100;
  const strip = frame.parentElement.parentElement;
  strip.dataset.singleSlot = blank ? page.placement : "";
  strip.style.setProperty("--fixed-blank-width", page.width * scale + "px");
  const size = (target, geometry) => {
    Object.assign(target.style, { width: geometry.width + "px", height: geometry.height + "px", transform: `scale(${scale})` });
    Object.assign(target.parentElement.style, {
      width: geometry.width * scale + "px", height: geometry.height * scale + "px",
      order: geometry.placement === "right" ? "1" : "0",
    });
  };
  size(frame, page);
  if (facing) size(other, facing);
  const label = document.getElementById("pdf-zoom-value");
  if (label) label.textContent = r.zoom + "%";
}

function zoomPDF(delta) {
  if (fixedReaderPage(S.reader)) {
    S.reader.zoom = clamp(S.reader.zoom + delta, 40, 260);
    return resizeFixedPage();
  }
  const viewport = document.getElementById("pdf-viewport");
  if (!viewport) return;
  const rect = viewport.getBoundingClientRect();
  const x = rect.left + rect.width / 2, y = rect.top + rect.height / 2;
  openPDFZoom(viewport, x, y)?.((S.reader.zoom + delta) / S.reader.zoom, x, y);
}

function mountChapter() {
  const frame = document.getElementById("book-frame"),
    r = S.reader;
  if (!frame || !r?.chapterData) return;
  const fixed = fixedReaderPage(r);
  if (fixed) resizeFixedPage();
  mountChapterFrame(frame, r, r.chapterData, r.chapter, fixed, true);
  const other = document.getElementById("book-spread-frame");
  if (other) {
    const { data, index } = r.spreadChapter;
    mountChapterFrame(other, r, data, index, fixedReaderPage(r, data), false);
  }
}

function mountChapterFrame(frame, r, chapter, chapterIndex, fixed, primary) {
  const html = sanitizedChapter(
    chapter.html ||
      chapter.blocks
        ?.map((b) => `<p id="${esc(b.id)}">${esc(b.text)}</p>`)
        .join(""),
    r.session.id, !!fixed,
  );
  frame.onload = () => {
    if (S.reader !== r || !frame.contentDocument) return;
    const doc = frame.contentDocument;
    if (doc.querySelector("meta[name=libreshelf-document]")?.content !== String(chapterIndex)) return;
    const blocks = chapter.blocks || [];
    const candidates = [
      ...doc.querySelectorAll("p,pre,h1,h2,h3,blockquote,li,td"),
    ];
    for (let i = 0; i < blocks.length; i++) {
      const block = blocks[i];
      const el =
        doc.getElementById(block.id) ||
        doc.querySelector(`[data-block-id="${CSS.escape(block.id)}"]`) ||
        candidates[i];
      if (el) el.dataset.lsBlock = String(i);
    }
    if (!doc.querySelector("[data-ls-block]"))
      candidates.forEach((el, i) => (el.dataset.lsBlock = String(i)));
    applyHighlights(doc, r, chapterIndex);
    const win = frame.contentWindow;
    const layout = { frame, paged: !fixed && S.config.reader.flow === "pages" };
    const current = () => S.reader === r && frame.isConnected && frame.contentDocument === doc;
    const restore = (position, anchor, moved = false) => {
      const width = frame.clientWidth, height = frame.clientHeight;
      if (!fixed && !scrollToReadingAnchor(frame, layout.paged, blocks, position, anchor)) {
        const fraction = clamp((position?.fraction || 0) * Math.max(1, r.session.chapter_count) - r.chapter, 0, 1);
        const root = doc.documentElement;
        if (layout.paged) {
          const last = screenPages(frame)[1] - 1;
          const page = Math.floor(fraction * last);
          win.scrollTo(page * width, 0);
        } else {
          win.scrollTo(0, fraction * Math.max(0, root.scrollHeight - height));
        }
      }
      Object.assign(layout, { width, height, x: moved ? -1 : win.scrollX, y: moved ? -1 : win.scrollY });
      r.textLayout = layout;
      r.frameReady = true;
      if (r.spokenPhrase) followNarrationPhrase(r, false);
      if (fixed || hasCapability(r.session, "fixed_layout")) {
        r.page = r.chapter + 1;
        r.position.page = r.page;
      }
      if (readCurrentPosition() && moved) queueSave();
    };
    if (!current()) return;
    if (primary) {
      const pos = r.restore || r.position;
      const id = r.restoreAnchor;
      const anchor = id ? doc.getElementById(id) || doc.getElementById(decodeURIComponent(id)) : null;
      r.restore = null;
      r.restoreAnchor = "";
      restore(pos, anchor, !!(anchor || pos?.seek));
      if (doc.fonts?.status === "loading")
        void doc.fonts.ready.then(() => {
          if (current() && r.textLayout === layout) restore(r.position);
        });
    }
    if (mobileReader()) {
      if (fixed) mountComicSwipe(doc, r);
      else readerTextSwipe(doc, r, layout);
    }
    readerPinch(doc, (x, y) => {
      if (!current() || !r.frameReady) return;
      if (fixed) {
        const original = r.zoom;
        return (scale) => {
          if (!current()) return;
          r.zoom = Math.round(clamp(original * scale, 40, 260));
          resizeFixedPage();
        };
      }
      const onPoint = readingAnchorAtPoint(frame, blocks, x, y);
      const reference = onPoint || readingAnchor(frame, layout.paged, blocks);
      const original = Number.parseFloat(win.getComputedStyle(doc.body).fontSize);
      return (scale, _, nextY) => {
        if (!current()) return;
        const size = Math.round(clamp(original * scale, 12, 48));
        if (size === r.fontSize) return;
        r.fontSize = size;
        doc.body.style.fontSize = size + "px";
        if (reference) scrollToReadingAnchor(frame, layout.paged, blocks, reference, null, onPoint ? nextY : 18);
        if (r.spokenPhrase) followNarrationPhrase(r, false);
        if (readCurrentPosition()) queueSave();
      };
    });
    win.addEventListener("resize", () => {
      if (!primary || !current() || !r.frameReady || r.textLayout !== layout) return;
      restore(r.position);
    });
    doc.addEventListener("load", (event) => {
      if (primary && event.target.localName === "img" && current() && r.textLayout === layout)
        restore(r.position);
    }, true);
    win.addEventListener(
      "scroll",
      () => {
        if (!current()) return;
        if (readCurrentPosition()) queueSave();
        removeSelectionBar();
      },
      { passive: true },
    );
    if (!fixed && S.config.reader.flow === "scroll" && !hasCapability(r.session, "fixed_layout")) {
      doc.addEventListener("wheel", (event) => continueChapterOnWheel(event, frame, r), { passive: false });
    }
    const selectionBar = () => {
      if (current()) showSelectionBar(frame, chapterIndex);
    };
    doc.addEventListener("mouseup", () => setTimeout(selectionBar, 20));
    doc.addEventListener("keyup", (e) => {
      if (e.key === "Shift") selectionBar();
    });
    if (androidClient || shortcutsEnabled()) doc.addEventListener("keydown", handleReaderKey);
    doc.addEventListener("click", (e) => {
      closeReaderTools();
      const options = document.querySelector(".narration-options[open]");
      if (options) options.open = false;
      const a = e.target.closest("a");
      if (!a) return restoreReaderControls(e, r);
      const href = a.getAttribute("href") || "";
      if (href.startsWith("bookchapter://")) {
        e.preventDefault();
        const match = href.match(/^bookchapter:\/\/(\d+)(?:#(.*))?$/);
        if (match) fire(loadChapter(Number(match[1]), null, match[2] || ""));
      } else if (href.startsWith("#")) {
        e.preventDefault();
        const target = doc.getElementById(decodeURIComponent(href.slice(1)));
        if (target) {
          if (!fixed) target.scrollIntoView({ block: "center" });
          target.classList.add("ls-found");
          setTimeout(() => target.classList.remove("ls-found"), 1800);
        }
      } else if (/^https?:\/\//i.test(href)) {
        e.preventDefault();
        window.open(href, "_blank", "noopener,noreferrer");
      }
    });
  };
  // WebKit допускает обработчики родительского окна при allow-scripts, а политика главы запрещает выполнение её скриптов.
  const fontStyle = !fixed && readerFontFamily(S.config.reader) === "Roboto Flex" ? '<link rel="stylesheet" href="/reader-font/face.css">' : "";
  frame.srcdoc = `<!doctype html><html lang="${esc(r.book.metadata?.language || "ru")}"><head><meta charset="utf-8"><meta name="libreshelf-document" content="${chapterIndex}"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'none'; img-src 'self' data: blob:; style-src ${fixed ? "" : "'self' "}'unsafe-inline'; font-src ${fixed ? "'none'" : "'self'"}; base-uri 'none'; form-action 'none'">${fontStyle}<style>${fixed ? "html{background:#fff;color:#000;overflow:hidden}" : bookCSS()}</style></head><body${fixed ? ` style="${esc(safeFixedStyle(fixed.body_style))}"` : ""}>${html}</body></html>`;
}
// Выделение сохраняет структуру разметки и может пересекать элементы и абзацы.
function applyHighlights(doc, r, chapter = r.chapter) {
  for (const annotation of r.annotations.filter(
    (a) =>
      a.kind === "highlight" &&
      a.position?.content_id &&
      a.position.content_id === r.session.content_id &&
      a.position?.chapter === chapter &&
      a.position?.quote,
  )) {
    const target = doc.querySelector(
      `[data-ls-block="${Number(annotation.position.block) || 0}"]`,
    );
    if (!target) continue;
    const targetText = target.textContent || "",
      quote = annotation.position.quote;
    let startOffset = utf16Offset(targetText, annotation.position.offset || 0);
    if (!targetText.startsWith(quote, startOffset)) {
      const exact = targetText.indexOf(quote);
      if (exact >= 0 && targetText.indexOf(quote, exact + 1) < 0) startOffset = exact;
    }
    const ownWalker = doc.createTreeWalker(target, NodeFilter.SHOW_TEXT);
    let startNode,
      remaining = startOffset;
    while ((startNode = ownWalker.nextNode())) {
      if (remaining < startNode.textContent.length) break;
      remaining -= startNode.textContent.length;
    }
    if (!startNode) continue;
    const walker = doc.createTreeWalker(doc.body, NodeFilter.SHOW_TEXT),
      nodes = [];
    let node;
    while ((node = walker.nextNode())) nodes.push(node);
    const pattern = Array.from(quote.replace(/\s/gu, ""));
    if (!pattern.length) continue;
    const segments = [];
    let matched = 0,
      valid = true;
    for (
      let index = nodes.indexOf(startNode);
      index >= 0 && index < nodes.length && matched < pattern.length;
      index++
    ) {
      const current = nodes[index],
        from = index === nodes.indexOf(startNode) ? remaining : 0;
      let unit = from,
        to = from;
      for (const character of current.textContent.slice(from)) {
        unit += character.length;
        if (!/\s/u.test(character)) {
          if (character !== pattern[matched]) {
            valid = false;
            break;
          }
          matched++;
        }
        to = unit;
        if (matched === pattern.length) break;
      }
      if (to > from) segments.push({ node: current, from, to });
      if (!valid) break;
    }
    if (!valid || matched !== pattern.length) continue;
    for (const segment of segments) {
      const range = doc.createRange();
      range.setStart(segment.node, segment.from);
      range.setEnd(segment.node, segment.to);
      const mark = doc.createElement("mark");
      mark.className =
        "ls-" +
        (["blue", "green", "pink"].includes(annotation.color)
          ? annotation.color
          : "yellow");
      mark.title = annotation.title || annotation.text || "";
      range.surroundContents(mark);
    }
  }
}
function readerPositionLabel(r) {
  if (r.mode === "pdf") return `${tr("Страница", "Page", "Бет")} ${r.page} / ${r.session.pages || "?"}`;
  if (fixedReaderPage(r)) return `${tr("Страница", "Page", "Бет")} ${r.chapter + 1} / ${r.session.chapter_count}`;
  return `${Math.round((r.position?.fraction || 0) * 100)}% · ${tr("Глава", "Chapter", "Тарау")} ${r.chapter + 1} / ${r.session.chapter_count || 1}`;
}
function readCurrentPosition() {
  const r = S.reader;
  if (!r?.session) return false;
  if (r.mode === "audio") return readAudiobookPosition(r);
  let changed = false;
  if (r.mode === "pdf") {
    r.chapter = Math.max(0, r.page - 1);
    r.position = {
      ...r.position,
      chapter: r.chapter,
      block: 0,
      offset: 0,
      page: r.page,
      fraction: r.session.pages ? r.page / r.session.pages : 0,
      content_id: r.session.content_id || r.session.position?.content_id || "",
      quote: "",
    };
  } else if (r.frameReady && r.textLayout?.frame.isConnected) {
    const layout = r.textLayout, frame = layout.frame, doc = frame.contentDocument, win = frame.contentWindow;
    const { scrollX: x, scrollY: y } = win;
    const sameSize = layout.width === frame.clientWidth && layout.height === frame.clientHeight;
    if (!r.narration?.wanted && !r.narration?.pending && sameSize && (x !== layout.x || y !== layout.y)) {
      const anchor = readingAnchor(frame, layout.paged, r.chapterData?.blocks || []);
      const progress = layout.paged
        ? x / Math.max(1, doc.documentElement.scrollWidth - layout.width)
        : y / Math.max(1, doc.documentElement.scrollHeight - layout.height);
      const fixed = hasCapability(r.session, "fixed_layout");
      r.position = {
        ...r.position,
        ...(anchor || {}),
        seek: false,
        content_id: r.session.content_id || r.session.position?.content_id || "",
        chapter: r.chapter,
        page: fixed ? r.chapter + 1 : 0,
        fraction: (r.chapter + clamp(progress, 0, 1)) / Math.max(1, r.session.chapter_count),
      };
      if (fixed) r.page = r.chapter + 1;
      Object.assign(layout, { x, y });
      changed = true;
      if (r.narration && !r.narrationManual) {
        r.narrationManual = true;
        paintNarration(r);
        fire(stopNarration(r).finally(() => {
          r.narrationManual = false;
          if (S.reader === r && S.view === "reader") {
            paintNarration(r);
            queueSave();
          }
        }));
      }
    }
    const pages = document.getElementById("reader-screen-pages");
    if (pages && layout.paged && sameSize) {
      const [page, count] = screenPages(frame);
      pages.textContent = `${tr("Стр. в главе", "Chapter page", "Тараудағы бет")} ${page} / ${count}`;
    }
  }
  const footer = document.querySelector(".reader-footer .position");
  if (footer) footer.textContent = readerPositionLabel(r);
  const slider = document.getElementById("reader-progress");
  if (slider && document.activeElement !== slider)
    slider.value = Math.round((r.position?.fraction || 0) * 1000);
  return changed;
}
function queueSave() {
  clearTimeout(readerSaveTimer);
  readerSaveTimer = setTimeout(() => fire(saveReaderPosition()), 650);
}
async function saveReaderPosition(keepalive = false) {
  const r = S.reader;
  if (!r?.session || !r.position || r.narration?.native || S.config.reader.remember_position === false)
    return;
  clearTimeout(readerSaveTimer);
  readCurrentPosition();
  const payload = annotationPosition(r.position);
  const key = JSON.stringify(payload);
  if (r.positionConflict || (!r.positionUpdate && r.lastSaved === key)) return;
  if (S.lanReader) {
    localStorage.setItem(lanPositionKey(r.book.id), key);
    r.lastSaved = key;
    r.saveState = tr("Позиция сохранена в этом браузере", "Position saved in this browser", "Оқу орны осы браузерде сақталды");
    const label = document.getElementById("reader-save-state");
    if (label) label.textContent = r.saveState;
    return;
  }
  const storageKey = "libreshelf.pendingPosition." + r.book.id;
  const draft = JSON.stringify({ position: payload, base: r.confirmedPosition, inflight: r.inflightPosition || payload });
  localStorage.setItem(storageKey, draft);
  if (r.positionUpdate) {
    if (keepalive) return;
    await r.positionUpdate;
    if (S.reader === r && !r.positionConflict && r.lastSaved !== key)
      return saveReaderPosition();
    return;
  }
  r.saveState = tr("Сохраняем…", "Saving…", "Сақталуда…");
  const el = document.getElementById("reader-save-state");
  if (el) el.textContent = r.saveState;
  r.inflightPosition = payload;
  r.positionUpdate = api(`/books/${encodeURIComponent(r.book.id)}/state`, {
      method: "PATCH",
      body: { position: payload, position_base: r.confirmedPosition },
      keepalive,
    }).then((book) => {
      r.confirmedPosition = annotationPosition(book.state.position);
      r.lastSaved = JSON.stringify(r.confirmedPosition);
      if (localStorage.getItem(storageKey) === draft) localStorage.removeItem(storageKey);
      replaceBook(book);
      r.saveState = tr("Позиция сохранена", "Position saved", "Оқу орны сақталды");
    }).catch((e) => {
      r.positionConflict = e.code === "position_conflict";
      r.saveState = r.positionConflict
        ? tr("Позиция изменена в другом окне · откройте книгу заново", "Position changed in another window · reopen the book", "Оқу орны басқа терезеде өзгерді. Кітапты қайта ашыңыз.")
        : tr("Не сохранено · повторим", "Not saved · will retry", "Сақталмады. Қайта сақтап көреміз.");
      if (!r.positionConflict && !keepalive && S.reader === r) queueSave();
    }).finally(() => {
      r.positionUpdate = null;
      r.inflightPosition = null;
      const current = document.getElementById("reader-save-state");
      if (current && S.reader === r) current.textContent = r.saveState;
    });
  await r.positionUpdate;
}
async function loadReaderAnnotations() {
  const r = S.reader;
  if (!r?.book || S.lanReader) return;
  const before = r.annotations;
  const res = await api(`/books/${encodeURIComponent(r.book.id)}/annotations`);
  if (S.reader !== r || before !== r.annotations) return;
  r.annotations = res.items || [];
  if (r.pdfTarget?.annotationID && !r.annotations.some(({ id }) => id === r.pdfTarget.annotationID)) r.pdfTarget = null;
  if (S.view === "reader") {
    readCurrentPosition();
    render();
  }
}
async function moveReader(delta) {
  const r = S.reader;
  if (!r?.session || r.mode === "audio") return;
  if (r.narration) {
    await stopNarration(r);
    if (S.reader !== r || S.view !== "reader") return;
  }
  if (r.mode === "pdf") {
    const span = r.spread && !continuousPages(r) ? 2 : 1;
    if (delta > 0 && r.page + span > r.session.pages) return;
    return gotoPage(r.page + delta * span);
  }
  if (!fixedReaderPage(r) && S.config.reader.flow === "pages") {
    const frame = document.getElementById("book-frame");
    if (frame?.contentWindow) {
      const x = frame.contentWindow.scrollX,
        max =
          frame.contentDocument.documentElement.scrollWidth - frame.clientWidth,
        next = x + delta * frame.clientWidth;
      if ((delta > 0 && x < max - 2) || (delta < 0 && x > 2)) {
        frame.contentWindow.scrollTo(clamp(next, 0, max), 0);
        readCurrentPosition();
        queueSave();
        return;
      }
    }
  }
  const chapter = nextTextChapter(r, delta);
  if (chapter >= 0 && chapter < r.session.chapter_count) await loadChapter(chapter);
}
async function gotoPage(page, target = null) {
  const r = S.reader;
  if (!r?.session) return;
  await saveReaderPosition();
  if (S.reader !== r || S.view !== "reader") return;
  r.mode = "pdf";
  r.page = clamp(page, 1, Math.max(1, r.session.pages || 1));
  r.pdfPan = null;
  r.pdfTarget = target ? { ...target, page: r.page, scroll: true } : null;
  readCurrentPosition();
  render();
  queueSave();
}
function showReaderSearch(r) {
  r.tab = "search";
  if (compactReader()) {
    r.compactPanel = "aside";
    r.focus = false;
  } else {
    r.aside = true;
  }
}

const readerOCRPreferenceKey = (r) => "libreshelf.ocrLanguage." + r.book.id;

function readerOCRHTML(r) {
  if (!canRequestReaderOCR(r) || !r.ocr?.languages.length) return "";
  const { job, languages, ready } = r.ocr;
  const saved = readLocalJSON(readerOCRPreferenceKey(r));
  const selected = r.ocrLanguage || (saved?.content_id === r.session.content_id ? saved.language : "");
  const labels = {
    ru: tr("Русский", "Russian", "Орыс тілі"), en: tr("Английский", "English", "Ағылшын тілі"),
    "ru+en": tr("Русский и английский", "Russian and English", "Орыс және ағылшын тілдері"),
  };
  const busy = r.ocrChanging ? "disabled" : "";
  const active = readerOCRActive(r);
  const status = job?.state === "queued" ? tr("Распознавание в очереди", "Recognition queued", "Мәтінді тану кезекте тұр")
    : job?.state === "paused" ? tr("Распознавание приостановлено", "Recognition paused", "Мәтінді тану кідіртілді")
    : active ? tr("Распознаём страницы…", "Recognizing pages…", "Беттердегі мәтін танылып жатыр…")
    : job?.state === "cancelled" ? tr("Распознавание отменено", "Recognition canceled", "Мәтінді тану тоқтатылды")
    : job?.phase === "pdf-ocr-no-text" ? tr("Распознано 0 слов", "No words recognized", "Ешбір сөз танылмады")
    : ready ? tr("Распознанный текст доступен в поиске", "Recognized text is searchable", "Танылған мәтінді іздеуге болады") : "";
  const progress = active && job.total > 0 ? `<progress value="${Number(job.processed)}" max="${Number(job.total)}" aria-label="${esc(tr("Распознанные страницы", "Recognized pages", "Танылған беттер"))}"></progress><small>${n(job.processed)} / ${n(job.total)}</small>` : "";
  return `<section id="reader-ocr" class="panel stack">
    ${status ? `<p role="status">${esc(status)}</p>` : ""}${progress}${job?.error ? `<div class="error-box" role="alert">${esc(job.error)}</div>` : ""}
    ${active ? btn("reader-ocr-cancel", tr("Отменить распознавание", "Cancel recognition", "Мәтінді танудан бас тарту"), "close", "small ghost", busy)
      : field(tr("Язык распознавания", "Recognition language", "Мәтінді тану тілі"), `<select id="reader-ocr-language" ${busy}>${languages.filter((value) => Object.hasOwn(labels, value)).map((value) => option(value, labels[value], selected)).join("")}</select>`) +
        btn("reader-ocr-start", job && job.state !== "completed" ? tr("Продолжить распознавание", "Resume recognition", "Мәтінді тануды жалғастыру") : tr("Распознать скан", "Recognize scanned pages", "Скандағы мәтінді тану"), "file", "small outline", busy)}
  </section>`;
}

async function loadReaderOCR(r, method = "GET", language) {
  const changing = method !== "GET";
  if (S.view !== "reader" || S.reader !== r || !canRequestReaderOCR(r) ||
      r.ocrChanging || (!changing && r.ocrRequest)) return;
  const signal = abort("reader-ocr");
  r.ocrRequest = signal;
  r.ocrChanging = changing;
  const current = () => S.view === "reader" && S.reader === r && !signal.aborted;
  const paint = () => {
    const section = document.getElementById("reader-ocr");
    if (section && current()) section.outerHTML = readerOCRHTML(r);
  };
  if (changing) paint();
  try {
    const path = `/books/${encodeURIComponent(r.book.id)}/ocr?content_id=${encodeURIComponent(r.session.content_id)}`;
    const body = method === "POST" ? { language, content_id: r.session.content_id } : undefined;
    const result = await api(path, { method, body, signal, reauthenticate: false, trackConnection: false });
    if (!current() || !Array.isArray(result?.languages)) return;
    if (method === "POST" && result.job && result.languages.includes(language)) {
      r.ocrLanguage = language;
      try {
        localStorage.setItem(readerOCRPreferenceKey(r), JSON.stringify({ content_id: r.session.content_id, language }));
      } catch {}
    }
    const previous = r.ocr;
    const wasReady = readerOCRReady(r);
    r.ocr = result;
    const refreshed = readerOCRReady(r) !== wasReady ||
      result.ready && result.job?.state === "completed" && previous?.job?.state !== "completed";
    if (refreshed) {
      for (const { controller } of r.pdfText?.values() || []) controller.abort();
      r.pdfText?.clear();
      if (r.searchQuery && readerSearchAvailable(r)) void searchReader(false);
      else render();
    } else if (Boolean(previous?.languages.length) !== Boolean(result.languages.length)) render();
    else if (JSON.stringify(previous) !== JSON.stringify(result)) paint();
  } catch (e) {
    if (changing && current()) toast(e.message, "error");
  } finally {
    if (r.ocrRequest === signal) {
      r.ocrRequest = null;
      r.ocrChanging = false;
      if (changing) paint();
    }
  }
}

async function searchReader(reveal = true) {
  const r = S.reader;
  if (!r?.session || !readerSearchAvailable(r)) return;
  if (reveal) showReaderSearch(r);
  const query = r.searchQuery;
  const signal = abort("reader-search");
  const current = () => S.reader === r && S.view === "reader" && r.searchQuery === query && !signal.aborted;
  r.searchLoading = !!query;
  r.searchResults = [];
  r.searchError = "";
  render();
  if (!query) return;
  try {
    const result = await api(
      `/reader/${encodeURIComponent(r.session.id)}/search?q=${encodeURIComponent(query)}&limit=100${readerOCRReady(r) ? "&ocr=true" : ""}`,
      { signal },
    );
    if (!current()) return;
    r.searchResults = result.items || [];
    r.searchLoading = false;
    render();
  } catch (e) {
    if (e.name === "AbortError" || !current()) return;
    r.searchError = e.message;
    r.searchLoading = false;
    render();
  }
}
function removeSelectionBar() {
  document.querySelector(".selection-bar")?.remove();
}
function selectedPDFPassage(r) {
  const selection = window.getSelection();
  if (!selection || selection.isCollapsed || !selection.rangeCount) return null;
  const range = selection.getRangeAt(0);
  const start = range.startContainer.parentElement?.closest(".pdf-word");
  const end = range.endContainer.parentElement?.closest(".pdf-word");
  const layer = start?.parentElement;
  if (!layer || end?.parentElement !== layer) return null;
  const data = layer.pdfPageText;
  if (!data) return null;
  const first = data.words[Number(start.dataset.pdfWord)], last = data.words[Number(end.dataset.pdfWord)];
  const rect = range.getBoundingClientRect();
  const copied = selection.toString().trim();
  const copyOnly = { quote: copied.slice(0, 10000), rect };
  if (first?.block !== last?.block || !Number.isInteger(first?.offset) || !Number.isInteger(last?.offset) ||
      range.startContainer.nodeType !== Node.TEXT_NODE || range.endContainer.nodeType !== Node.TEXT_NODE || !data.blocks?.[first.block]) {
    return copyOnly;
  }
  const block = data.blocks[first.block];
  const offset = first.offset + runeLength(first.text.slice(0, range.startOffset));
  const through = last.offset + runeLength(last.text.slice(0, range.endOffset));
  const rangeText = block.slice(utf16Offset(block, offset), utf16Offset(block, through));
  if (rangeText.replace(/\s/gu, "") !== copied.replace(/\s/gu, "")) return copyOnly;
  const quote = block.slice(utf16Offset(block, offset), utf16Offset(block, Math.min(through, offset + 10000)));
  if (!quote.trim()) return null;
  const position = { ...r.position, page: data.page, chapter: data.chapter, block: first.block, offset, quote, fraction: data.page / r.session.pages };
  return { quote, rect, position };
}
function selectedPassage(frame = document.getElementById("book-frame"), chapter = S.reader?.chapter) {
  const r = S.reader;
  if (r?.mode === "pdf") return selectedPDFPassage(r);
  if (!r || !frame?.contentDocument) return null;
  const sel = frame.contentWindow.getSelection();
  if (!sel || sel.isCollapsed || !sel.toString().trim()) return null;
  const range = sel.getRangeAt(0);
  const block = (
    range.startContainer.nodeType === Node.TEXT_NODE
      ? range.startContainer.parentElement
      : range.startContainer
  )?.closest("[data-ls-block]");
  const prefix = frame.contentDocument.createRange();
  prefix.selectNodeContents(block || frame.contentDocument.body);
  prefix.setEnd(range.startContainer, range.startOffset);
  return {
    quote: sel.toString().slice(0, 10000),
    position: {
      ...r.position,
      chapter,
      ...(chapter !== r.chapter ? { page: chapter + 1, fraction: chapter / r.session.chapter_count } : {}),
      block: Number(block?.dataset.lsBlock) || 0,
      offset: runeLength(prefix.toString()),
      quote: sel.toString().slice(0, 10000),
    },
    rect: range.getBoundingClientRect(),
  };
}
function pronunciationSelection(r, selected) {
  const word = selected?.quote.trim().normalize("NFC").toLowerCase().replaceAll("\u0301", "") || "";
  if (!supportsNarration(r) || !/^sha256:[0-9a-f]{64}$/.test(r.session.content_id)) return "";
  const language = narrationLanguage(r);
  return (!language || language === "ru") && /^[а-яё]{1,64}$/.test(word) && /[аеёиоуыэюя]/.test(word) ? word : "";
}

function pronunciationForm(r, selected) {
  const word = pronunciationSelection(r, selected);
  if (!word) return;
  removeSelectionBar();
  const id = r.session.content_id;
  const variants = [...word].flatMap((letter, index) => {
    const prefix = word.slice(0, index), tail = word.slice(index + 1);
    if (!"аеёиоуыэюя".includes(letter)) return [];
    return letter === "е" ? [prefix + letter + "\u0301" + tail, prefix + "ё" + tail] : [prefix + letter + "\u0301" + tail];
  });
  const rules = S.config.reader.pronunciations || [];
  const scope = (key, name, title) => {
    const current = rules.find((entry) => (entry.content_id || "") === key && entry.word === word)?.spoken || "";
    const values = [...new Set(current ? [...variants, current] : variants)];
    return field(title, `<select name="${name}" aria-label="${esc(title)}">${option("", tr("Без поправки", "No correction", "Түзетусіз"), current)}${values.map((value) => option(value, value, current)).join("")}</select>`);
  };
  const voice = selectedNarrationVoice(r);
  const localVoice = androidClient && chapterNarrationCache(r)?.voices.some((candidate) => candidate.id === voice?.id && candidate.on_device);
  const preview = narrationAvailable(r) && voice?.language === "ru" && (!androidClient || localVoice) &&
    selected.position.chapter === r.chapter;
  showModal(tr("Ударение", "Word stress", "Екпін"), word, `
    <div class="stack">
      ${scope(id, "book", tr("В этой книге", "In this book", "Осы кітапта"))}
      ${scope("", "general", tr("Во всех книгах", "In all books", "Барлық кітапта"))}
      ${androidClient && !localVoice ? `<p class="muted">${esc(tr("Чтобы услышать поправку на Android, сохраните книгу и выберите установленный голос Shtorm.", "To hear the correction on Android, save the book and choose an installed Shtorm voice.", "Android жүйесінде түзетілген айтылымды тыңдау үшін кітапты сақтап, орнатылған Shtorm дауысын таңдаңыз."))}</p>` : ""}
      ${preview ? `<label class="check"><input type="checkbox" name="listen"><span>${esc(tr("После сохранения начать озвучку с выделения", "After saving, narrate from the selection", "Сақтағаннан кейін бөлектелген мәтіннен дыбыстауды бастау"))}</span></label>` : ""}
    </div>`,
    async (data) => {
      const saved = await updateReadingPreferences((settings) => {
        const remaining = (settings.reader.pronunciations || []).filter((entry) =>
          entry.word !== word || entry.content_id && entry.content_id !== id);
        const book = data.get("book"), general = data.get("general");
        if (general) remaining.push({ word, spoken: general });
        if (book) remaining.push({ content_id: id, word, spoken: book });
        settings.reader.pronunciations = remaining;
      });
      S.config = saved;
      S.settingsDraft = null;
      if (S.reader === r && S.view === "reader") {
        await stopNarration(r);
        if (preview && data.has("listen")) await toggleNarration(r, selected.position);
      }
      toast(tr("Словарь ударений сохранён", "Word stress dictionary saved", "Екпін сөздігі сақталды"));
    });
}

function showSelectionBar(frame = document.getElementById("book-frame"), chapter = S.reader?.chapter) {
  removeSelectionBar();
  if (S.lanReader && !navigator.clipboard) return;
  const selected = selectedPassage(frame, chapter);
  if (!selected?.quote) return;
  S.reader.selection = selected;
  const box = frame?.getBoundingClientRect() || { left: 0, top: 0 };
  const scale = frame?.offsetWidth ? box.width / frame.offsetWidth : 1;
  const el = document.createElement("div");
  el.className = "selection-bar";
  el.setAttribute("role", "toolbar");
  el.setAttribute(
    "aria-label",
    tr("Действия с выделенным текстом", "Selected text actions", "Белгіленген мәтін әрекеттері"),
  );
  el.innerHTML = `${selected.position && !S.lanReader ? [
    ["yellow", "#e6b563", "жёлтым", "Сары"],
    ["green", "#76c9a3", "зелёным", "Жасыл"],
    ["blue", "#2f8cff", "синим", "Көк"],
    ["pink", "#db81b8", "розовым", "Қызғылт"],
  ]
    .map(
      ([color, hex, ru, kk]) =>
        `<button type="button" class="swatch" style="background:${hex}" data-action="highlight" data-color="${color}" aria-label="${esc(tr("Выделить " + ru, "Highlight: " + color, kk + " түспен белгілеу"))}"></button>`,
    )
    .join("") + btn("selection-note", tr("Заметка", "Note", "Жазба"), "edit", "ghost small") : ""}${pronunciationSelection(S.reader, selected) ? btn("selection-pronunciation", tr("Ударение", "Word stress", "Екпін"), "headphones", "ghost small") : ""}${btn("selection-copy", tr("Копировать", "Copy", "Көшіру"), "copy", "ghost small")}`;
  document.body.append(el);
  const x = clamp(
      box.left + selected.rect.left * scale,
      12,
      Math.max(12, window.innerWidth - el.offsetWidth - 12),
    ),
    y = clamp(
      box.top + selected.rect.top * scale - el.offsetHeight - 9,
      60,
      window.innerHeight - el.offsetHeight - 12,
    );
  el.style.left = x + "px";
  el.style.top = y + "px";
}
async function createAnnotation(kind, extra = {}, book = null) {
  const r = book ? null : S.reader;
  if (!book && !r?.session) return;
  if (r) readCurrentPosition();
  const target = book || r.book;
  const position = annotationPosition(
    extra.position || r?.selection?.position || r?.position || target.state?.position,
  );
  const title =
    extra.title ||
    r?.chapterData?.title ||
    (r ? `${tr("Страница", "Page", "Бет")} ${r.page}` : "");
  const result = await api(
    `/books/${encodeURIComponent(target.id)}/annotations`,
    {
      method: "POST",
      body: {
        kind,
        title,
        text: extra.text || "",
        tags: extra.tags || [],
        color: extra.color || "blue",
        position,
      },
    },
  );
  const refresh = () => {
    if (r && S.reader === r) return loadReaderAnnotations();
    if (S.view === "library" && S.selected?.id === target.id) return selectBook(target.id, S.inspector);
    if (S.view === "notes") return loadAnnotations();
  };
  if (r) {
    r.selection = null;
    removeSelectionBar();
  }
  await refresh();
  toast(
    kind === "bookmark"
      ? tr("Закладка добавлена", "Bookmark added", "Бетбелгі қосылды")
      : tr("Заметка сохранена", "Annotation saved", "Жазба сақталды"),
    "success",
    async () => {
      await api(`/annotations/${encodeURIComponent(result.id)}`, {
        method: "DELETE",
      });
      await refresh();
    },
  );
  return result;
}
function noteTags(data) {
  return String(data.get("tags") || "").split(",").map((tag) => tag.trim()).filter(Boolean);
}
function noteForm(selection = false, book = null, exactPosition = null) {
  const r = book ? null : S.reader;
  if (!book && !r) return;
  if (r) readCurrentPosition();
  const target = book || r.book;
  const position = annotationPosition(
    exactPosition || (selection && r?.selection ? r.selection.position : r?.position || target.state?.position),
  );
  const draftKey = "libreshelf.noteDraft." + target.id;
  let draft;
  try {
    draft = JSON.parse(localStorage.getItem(draftKey) || "{}");
  } catch {
    draft = {};
  }
  showModal(
    tr("Сохранить мысль", "Capture a thought", "Ойыңызды жазып қойыңыз"),
    bookTitle(target),
    `<div class="stack">${position.quote ? `<blockquote class="description" style="padding-left:14px;border-left:2px solid var(--accent)">${esc(position.quote)}</blockquote>` : ""}${field(tr("Заголовок", "Title", "Тақырып"), input("title", draft.title || "", "text", 'placeholder="' + esc(tr("О чём эта заметка?", "What is this thought about?", "Бұл жазба не туралы?")) + '"'))}${field(tr("Заметка", "Note", "Жазба"), `<textarea id="note-text" name="text" rows="6" required placeholder="${esc(tr("Ваши мысли…", "Your thoughts…", "Ойларыңыз…"))}">${esc(draft.text || "")}</textarea>`)}${field(tr("Теги", "Tags", "Тегтер"), input("tags", draft.tags || "", "text", `placeholder="${esc(tr("Через запятую", "Separated by commas", "Үтірмен бөліңіз"))}"`))}</div>`,
    async (data) => {
      await createAnnotation("note", {
        title: String(data.get("title") || ""),
        text: String(data.get("text") || ""),
        tags: noteTags(data),
        position,
      }, book);
      localStorage.removeItem(draftKey);
    },
  );
  layer.querySelector("#modal-form").addEventListener("input", () => {
    const f = new FormData(document.getElementById("modal-form"));
    localStorage.setItem(
      draftKey,
      JSON.stringify({ title: f.get("title"), text: f.get("text"), tags: f.get("tags") }),
    );
  });
}
const readerChoices = {
  "library.view": {
    grid: ["Обложки", "Covers", "Мұқабалар"], list: ["Список", "List", "Тізім"],
  },
  "reader.text_encoding": { auto: ["Автоматически", "Automatic", "Автоматты"] },
  "reader.theme": {
    system: ["Как в интерфейсе", "Match the app", "Интерфейстегідей"],
    dark: ["Тёмная", "Dark", "Қараңғы"],
    paper: ["Светлая", "Light", "Ашық"],
    sepia: ["Сепия", "Sepia", "Сепия"],
  },
  "reader.alignment": {
    left: ["По левому краю", "Left", "Сол жақ шетімен"],
    center: ["По центру", "Center", "Ортаға"],
    right: ["По правому краю", "Right", "Оң жақ шетімен"],
    justify: ["По ширине", "Justify", "Ені бойынша"],
  },
  "reader.flow": {
    scroll: ["Непрерывная прокрутка", "Continuous scrolling", "Үздіксіз айналдыру"],
    pages: ["Постранично", "Paginated", "Беттеп оқу"],
  },
  "reader.font_rendering": {
    auto: ["Системная", "System default", "Жүйе бойынша"],
    optimizeLegibility: ["Приоритет читаемости", "Favor legibility", "Оқылымдылық басым"],
    geometricPrecision: ["Точная геометрия", "Favor geometric precision", "Геометрия дәлдігі басым"],
  },
  "reader.kerning": {
    auto: ["Автоматически", "Auto", "Автоматты"],
    normal: ["Включён", "On", "Қосулы"],
    none: ["Выключен", "Off", "Өшірулі"],
  },
};
const readerWeights = [[-1, "−1"], [-.5, "−½"], [0, "0"], [.5, "+½"], [1, "+1"], [1.5, "+1½"], [3, "+3"]];
const readerScales = {
  word_spacing: { min: -20, max: 40, options: [[-4, "Малый", "Small", "Аз"], [0, "Средний", "Medium", "Орташа"], [8, "Большой", "Large", "Көп"]] },
  word_stretch: { min: -25, max: 25, options: [[0, "Нет", "None", "Жоқ"], [5, "Немного", "Some", "Аздап"], [10, "Больше", "More", "Көбірек"]] },
};
function typographyForm() {
  const draft = { ...S.config.reader, font_size: S.reader?.fontSize || S.config.reader.font_size };
  const picker = (name, title, options) => `<select name="${name}" aria-label="${esc(title)}">${options}</select>`;
  const select = (name, title, hint) => field(title, picker(name, title, Object.entries(readerChoices["reader." + name])
    .map(([value, label]) => option(value, tr(...label), draft[name] || "auto")).join("")), hint);
  const scale = (name, label, customLabel, hint) => {
    const value = draft[name] ?? 0;
    const { options, min, max } = readerScales[name];
    const selected = options.some(([preset]) => preset === value) ? value : "custom";
    const presets = picker(name + "_preset", label, options.map(([preset, ...labels]) => option(preset, tr(...labels), selected)).join("")
      + option("custom", tr("Свой вариант", "Custom", "Өз мәніңіз"), selected));
    const number = input(name, value, "number", `min="${min}" max="${max}" step="any" required`);
    return `<div class="type-scale">${field(label, presets, hint)}<div data-type-custom="${name}" ${selected === "custom" ? "" : "hidden"}>${field(customLabel, number)}</div></div>`;
  };
  const read = (data, form) => {
    const percent = (name) => Number(data.get(name + "_preset") === "custom" ? data.get(name) : data.get(name + "_preset"));
    return {
      font_family: data.get("font_family"),
      font_size: Number(data.get("font_size")),
      line_height: Number(data.get("line_height")),
      word_spacing: percent("word_spacing"),
      word_stretch: percent("word_stretch"),
      font_weight: Number(data.get("font_weight")),
      font_rendering: data.get("font_rendering"),
      kerning: data.get("kerning"),
      high_contrast: data.has("high_contrast"),
      width: Number(form.elements.width.value) || draft.width,
      full_width: data.has("full_width"),
      alignment: data.get("alignment"),
      theme: data.get("theme"),
      flow: data.get("flow"),
      remember_position: data.has("remember_position"),
    };
  };
  const fonts = [...new Set([draft.font_family || "Georgia", "Georgia", "Roboto Flex", "Times New Roman", "Palatino", "Arial", "Verdana", "monospace"])];
  const fontLabel = tr("Шрифт", "Font", "Қаріп");
  const weightLabel = tr("Насыщенность шрифта", "Font weight", "Қаріптің қалыңдығы");
  showModal(
    tr("Удобное чтение", "Make yourself comfortable", "Ыңғайлы оқу"),
    null,
    `<div class="form-grid">
      ${field(fontLabel, picker("font_family", fontLabel, fonts.map((font) => option(font, font, draft.font_family)).join("")))}
      ${field(tr("Размер, px", "Size, px", "Өлшемі, пиксель"), input("font_size", draft.font_size, "number", 'min="12" max="48" step="1" required'))}
      ${field(tr("Межстрочный интервал", "Line height", "Жол аралығы"), input("line_height", draft.line_height, "number", 'min="1" max="2.5" step="any" required'))}
      ${select("flow", tr("Режим чтения", "Reading mode", "Оқу режимі"))}
      ${scale("word_spacing", tr("Интервал между словами", "Word spacing", "Сөз аралығы"), tr("Свой интервал, % от кегля", "Custom spacing, % of font size", "Өз сөз аралығыңыз, қаріп өлшемінің %"))}
      ${scale("word_stretch", tr("Растяжка слов", "Word stretch", "Сөз енін өзгерту"), tr("Своя растяжка, %", "Custom stretch, %", "Өз ен өзгерісіңіз, %"), tr("Roboto Flex меняет ширину букв. Системные шрифты меняют расстояние между буквами.", "Roboto Flex changes glyph widths. System fonts use letter spacing.", "Roboto Flex әріптердің енін өзгертеді. Жүйелік қаріптер әріптердің арасындағы қашықтықты өзгертеді."))}
      ${field(weightLabel, picker("font_weight", weightLabel, readerWeights.map(([value, label]) => option(value, label, draft.font_weight ?? 0)).join("")))}
      ${select("font_rendering", tr("Хинтинг и отрисовка", "Hinting and rendering", "Хинтинг және бейнелеу"), tr("Приоритет отрисовки. Хинтинг выбирает платформенный движок.", "Sets rendering preference. The platform controls hinting.", "Қаріпті бейнелеу басымдығы. Хинтингті жүйе таңдайды."))}
      ${select("kerning", tr("Кернинг", "Kerning", "Кернинг"))}
      <label class="check"><input type="checkbox" name="high_contrast" ${draft.high_contrast ? "checked" : ""}><span>${esc(tr("Высокий контраст текста", "High text contrast", "Мәтіннің жоғары контрасты"))}</span></label>
      ${select("alignment", tr("Выравнивание текста", "Text alignment", "Мәтінді туралау"))}
      ${field(tr("Ширина текста, px", "Text width, px", "Мәтін ені, пиксель"), input("width", draft.width, "number", 'min="320" max="1600" step="1" required'))}
      <label class="check"><input type="checkbox" name="full_width" ${draft.full_width ? "checked" : ""}><span>${esc(tr("На всю ширину", "Use full width", "Толық енге"))}</span></label>
      ${select("theme", tr("Тема страницы", "Page theme", "Бет тақырыбы"))}
      <label class="check"><input type="checkbox" name="remember_position" ${draft.remember_position ? "checked" : ""}><span>${esc(tr("Запоминать позицию", "Remember reading position", "Оқу орнын есте сақтау"))}</span></label>
    </div><div class="preview-book" id="type-preview"><h3>${esc(tr("Тихий вечер", "A quiet evening", "Тынық кеш"))}</h3><p>${esc(tr("Хорошая книга не торопит. Найдите удобный ритм, оставьте за окном шум и просто читайте.", "A good book never rushes you. Find your own rhythm, leave the noise behind, and read.", "Жақсы кітап асықтырмайды. Өзіңізге ыңғайлы қарқын таңдап, айналадағы шуды ұмытып, кітап оқыңыз."))}</p></div>`,
    async (data, form) => {
      const saved = await updateReadingPreferences((settings) => Object.assign(settings.reader, read(data, form)));
      readCurrentPosition();
      S.config = saved;
      if (S.reader) delete S.reader.fontSize;
      S.settingsDraft = null;
      render();
      toast(tr("Настройки чтения сохранены", "Reading preferences saved", "Оқу баптаулары сақталды"));
    },
  );
  const form = layer.querySelector("form");
  const preview = () => {
    for (const name of Object.keys(readerScales)) {
      const custom = form.elements[name + "_preset"].value === "custom";
      form.elements[name].disabled = !custom;
      form.querySelector(`[data-type-custom="${name}"]`).hidden = !custom;
    }
    form.elements.width.disabled = form.elements.full_width.checked;
    paintTypographyPreview(document.getElementById("type-preview"), read(new FormData(form), form));
  };
  form.addEventListener("input", preview);
  form.addEventListener("change", preview);
  preview();
}

async function filterForm(returnFocus) {
  if (androidClient && S.filter.device) {
    const view = S.view;
    await refreshFacets();
    if (S.view !== view || !S.filter.device) return;
  }
  const group = (key, title, items) =>
    `<div><h3>${esc(title)}</h3><div style="max-height:220px;overflow:auto">${items.map((f) => `<label class="check"><input type="checkbox" name="${key}" value="${esc(f.value)}" ${(S.filter[key] || []).includes(f.value) ? "checked" : ""}><span>${esc(facetLabel(key, f))}</span><small>${n(f.count)}</small></label>`).join("") || `<small>${esc(tr("Нет значений", "No values yet", "Мәндер жоқ"))}</small>`}</div></div>`;
  const hiddenCopies = androidClient || S.lanReader ? "" : `<label class="check"><input type="checkbox" name="hidden_copies" ${S.filter.hidden_copies ? "checked" : ""}><span>${esc(tr("Скрытые копии", "Hidden copies", "Жасырын көшірмелер"))}</span></label>`;
  const sourceOptions = S.sources.map((source) =>
    option(source.id, source.name, S.filter.folder_id ? "" : S.filter.source_id) + sourceFolders(source).map((folder) =>
      `<option value="${esc(JSON.stringify([source.id, folder.id]))}" data-parent="${esc(source.id)}" data-folder="${esc(folder.id)}" ${S.filter.source_id === source.id && S.filter.folder_id === folder.id ? "selected" : ""}>${esc(`${source.name} / ${folder.label}`)}</option>`
    ).join("")).join("");
  showModal(
    tr("Найдите именно свою книгу", "Find exactly your book", "Іздеген кітабыңызды табыңыз"),
    tr(
      "Значения внутри группы объединяются «ИЛИ», разные группы — «И».",
      "Values within a group use OR; different groups use AND.",
      "Бір топтағы мәндер «НЕМЕСЕ», ал бөлек топтар «ЖӘНЕ» арқылы біріктіріледі.",
    ),
    `${btn("advanced-filter", tr("Сложный фильтр", "Advanced filter", "Кеңейтілген сүзгі"), "layers", "outline catalog-advanced-entry")}<div class="form-grid">${group("language", tr("Языки", "Languages", "Тілдер"), S.facets.languages)}${group("format", tr("Форматы", "Formats", "Пішімдер"), S.facets.formats)}<div class="full">${group("genre", tr("Жанры", "Genres", "Жанрлар"), S.facets.genres)}</div>${field(tr("Статус чтения", "Reading status", "Оқу күйі"), `<select name="status">${option("", tr("Любой", "Any", "Кез келген"), S.filter.status)}${["unread", "reading", "planned", "finished"].map((v) => option(v, stateLabel(v), S.filter.status)).join("")}</select>`)}${field(tr("Доступность", "Availability", "Қолжетімділігі"), `<select name="availability">${option("", tr("Все состояния", "All states", "Барлық күй"), S.filter.availability)}${option("present", tr("Файл доступен", "Available", "Файл қолжетімді"), S.filter.availability)}${option("missing", tr("Файл отсутствует", "Missing", "Файл жоқ"), S.filter.availability)}${option("unknown", tr("Не проверено", "Unverified", "Тексерілмеген"), S.filter.availability)}${option("offline", tr("Источник отключён", "Source offline", "Дереккөз ажыратылған"), S.filter.availability)}</select>`)}${field(tr("Источник", "Source", "Дереккөз"), `<select name="source_id" aria-label="${esc(tr("Источник", "Source", "Дереккөз"))}">${option("", tr("Все источники", "All sources", "Барлық дереккөз"), S.filter.source_id)}${sourceOptions}</select>`)}${field(tr("Коллекция", "Collection", "Жинақ"), `<select name="collection_id">${option("", tr("Все книги", "All books", "Барлық кітаптар"), S.filter.collection_id)}${S.collections.map((c) => option(c.id, c.name, S.filter.collection_id)).join("")}</select>`)}<label class="check"><input type="checkbox" name="favorite" ${S.filter.favorite ? "checked" : ""}><span>${esc(tr("Только избранное", "Only favorites", "Тек таңдаулылар"))}</span></label><label class="check"><input type="checkbox" name="include_deleted" ${S.filter.include_deleted ? "checked" : ""}><span>${esc(tr("Показать исключённые INPX", "Show INPX excluded books", "INPX тізімінен алынып тасталған кітаптарды көрсету"))}</span></label>${hiddenCopies}</div>`,
    (data, form) => {
      for (const k of ["language", "format", "genre"])
        S.filter[k] = data.getAll(k).map(String);
      for (const k of ["status", "availability", "source_id", "collection_id"])
        S.filter[k] = String(data.get(k) || "");
      const selected = form.elements.source_id.selectedOptions[0];
      S.filter.folder_id = selected?.dataset.folder || "";
      if (selected?.dataset.parent) S.filter.source_id = selected.dataset.parent;
      S.filter.favorite = data.has("favorite") ? true : "";
      S.filter.include_deleted = data.has("include_deleted");
      S.filter.hidden_copies = data.has("hidden_copies");
      S.librarySection = S.filter.device ? "device" : "all";
      closeCatalogFilterDialog();
      fire(applyCatalogFilter());
    },
    tr("Применить фильтры", "Apply filters", "Сүзгілерді қолдану"),
    {
      wide: true,
      className: "catalog-filter-modal",
      returnFocus,
      hint: tr(
        "Условия можно сохранить в умную подборку",
        "Save these filters as a smart collection",
        "Шарттарды ақылды жинақ ретінде сақтауға болады",
      ),
    },
  );
  const sourceSelect = document.getElementById("modal-form").elements.source_id;
  const hint = sourceSelect.form.querySelector(".modal-hint");
  const updateHint = () => { hint.hidden = !!sourceSelect.selectedOptions[0]?.dataset.folder; };
  sourceSelect.addEventListener("change", updateHint);
  updateHint();
}

function advancedFilterForm(returnFocus) {
  const current = S.filter.rules ? JSON.parse(S.filter.rules) : null;
  let readRules;
  showModal(tr("Сложный фильтр", "Advanced filter", "Кеңейтілген сүзгі"), tr("Группируйте условия, задавайте диапазоны и исключения.", "Group conditions, set ranges, and exclude matches.", "Шарттарды топтастырыңыз, аралықтар мен алып тастау шарттарын белгілеңіз."), `<div class="stack"><div id="advanced-rules"></div><div class="row wrap catalog-rule-preview"><button id="preview-rules" class="btn outline" type="button">${esc(tr("Предпросмотр выдачи", "Preview results", "Нәтижелерді алдын ала көру"))}</button><span id="rules-result" role="status"></span></div></div>`, () => {
    const rules = readRules();
    closeCatalogFilterDialog();
    fire(applyAdvancedCatalogFilter(rules));
  }, tr("Применить условие", "Apply rules", "Шартты қолдану"), { wide: true, className: "catalog-filter-modal", returnFocus, onCancel: () => controllers.get("rules-preview")?.abort() });
  const editor = document.getElementById("advanced-rules");
  readRules = mountRuleEditor(editor, current, tr, { genre: genreChoices() }, genreLabel);
  bindRulePreview("preview-rules", "rules-result", editor, () => queryString({ ...S.filter, rules: readRules(), limit: 1, offset: 0 }));
}

function closeCatalogFilterDialog() {
  controllers.get("rules-preview")?.abort();
  controllers.get("apply-rules")?.abort();
  closeModal(false);
  if (S.sidebar) setSidebar(false);
}

async function applyAdvancedCatalogFilter(rules) {
  const view = S.view, scope = catalogScope(queryString(S.filter));
  const signal = abort("apply-rules");
  const current = () => !signal.aborted && S.view === view && scope === catalogScope(queryString(S.filter));
  try {
    await api("/books?" + queryString({ ...S.filter, rules, limit: 1, offset: 0 }), { signal, activity: "catalog" });
  } catch (error) {
    if (current()) throw error;
    return;
  }
  if (!current()) return;
  S.filter.rules = rules;
  return applyCatalogFilter();
}

function bindRulePreview(buttonID, resultID, editor, readQuery, local = false) {
  const button = document.getElementById(buttonID);
  const result = document.getElementById(resultID);
  const requestKey = buttonID === "preview-rules" ? "rules-preview" : buttonID;
  for (const event of ["input", "change", "click"]) editor.addEventListener(event, (e) => {
    if (button.contains(e.target)) return;
    controllers.get(requestKey)?.abort();
    result.textContent = "";
  });
  button.addEventListener("click", async () => {
    const signal = abort(requestKey);
    result.textContent = tr("Подсчитываем…", "Counting…", "Санап жатырмыз…");
    try {
      const query = new URLSearchParams(readQuery());
      query.set("limit", "1");
      query.set("offset", "0");
      if (local) query.set("device", "true");
      const page = await api("/books?" + query, { signal, activity: "catalog" });
      if (signal.aborted) return;
      if (local) {
        result.textContent = page.total ? `${tr("Совпадений на устройстве", "Matches on device", "Құрылғыдағы сәйкестіктер")} · ${n(page.total)}`
          : tr("На устройстве нет подходящих книг", "No matching books on this device", "Құрылғыда сәйкес кітаптар жоқ");
        if (page.items?.length) result.textContent += ` · ${bookTitle(page.items[0])}`;
      } else result.textContent = `${tr("Книг в выдаче", "Matching books", "Табылған кітаптар")}: ${n(page.total)}`;
    } catch (error) {
      if (!signal.aborted) result.textContent = error.message;
    }
  });
}

async function textEncodingForm(id) {
  const book = S.reader?.book.id === id ? S.reader.book : S.selected?.id === id ? S.selected : await api(`/books/${encodeURIComponent(id)}`);
  if (!isPlainText(book)) return;
  const choices = [["", tr("Настройка профиля", "Profile default", "Профиль баптауы")], ["auto", tr("Определить автоматически", "Detect automatically", "Автоматты түрде анықтау")], ["utf-8", "UTF-8"], ["windows-1251", "Windows-1251"], ["utf-16le", "UTF-16 LE"], ["utf-16be", "UTF-16 BE"]];
  const path = `/books/${encodeURIComponent(id)}/text-encoding`;
  showModal(tr("Кодировка TXT", "TXT encoding", "TXT кодтауы"), bookTitle(book), `<div class="stack">${field(tr("Кодировка", "Encoding", "Кодтау"), `<select id="txt-encoding" name="encoding">${choices.map(([value, label]) => option(value, label, book.text_encoding || "")).join("")}</select>`)}<button type="button" class="btn outline" id="txt-preview">${esc(tr("Предпросмотр текста", "Preview text", "Мәтінді алдын ала қарау"))}</button><span id="txt-preview-status" role="status"></span><pre id="txt-sample" class="text-encoding-sample" hidden></pre></div>`, async (data) => {
    const reopen = S.view === "reader" && S.reader?.book.id === id;
    if (reopen && S.reader.session) await saveReaderPosition();
    replaceBook(await api(path, { method: "PUT", body: { encoding: String(data.get("encoding")) } }));
    if (reopen) await openBook(id, null, false);
    else render();
  }, tr("Сохранить кодировку", "Save encoding", "Кодтауды сақтау"), { onCancel: () => controllers.get("txt-preview")?.abort() });
  const select = document.getElementById("txt-encoding");
  const sample = document.getElementById("txt-sample");
  const status = document.getElementById("txt-preview-status");
  select.addEventListener("change", () => {
    controllers.get("txt-preview")?.abort();
    status.textContent = "";
    sample.hidden = true;
  });
  document.getElementById("txt-preview").addEventListener("click", async () => {
    const signal = abort("txt-preview");
    status.textContent = tr("Декодируем текст…", "Decoding text…", "Мәтін декодталып жатыр…");
    sample.hidden = true;
    try {
      const result = await api(`${path}/preview`, { method: "POST", body: { encoding: select.value }, signal });
      if (signal.aborted) return;
      sample.textContent = result.sample;
      sample.hidden = false;
      status.textContent = result.resolved_encoding + (result.limited ? ` · ${tr("начало файла", "start of file", "файлдың басы")}` : "");
    } catch (error) {
      if (!signal.aborted) status.textContent = error.message;
    }
  });
}
// Происхождение хранится вместе с записью; пользователю доступны проверяемые ссылки.
function metadataOrigin(book) {
  const labels = {
    catalog: tr("Из каталога", "From catalog", "Каталогтан"),
    inpx: tr("Из индекса INPX", "From the INPX index", "INPX индексінен"),
    embedded: tr("Из файла книги", "From book file", "Кітап файлынан"),
    manual: tr("Ваши исправления", "Your corrections", "Сіздің түзетулеріңіз"),
    template: tr("Обложка по шаблону", "Template cover", "Үлгі бойынша мұқаба"),
  };
  return [
    [book.metadata_source, tr("Сведения", "Metadata", "Мәліметтер")],
    [book.cover_source || (!book.metadata?.cover_id ? "template" : ""), tr("Обложка", "Cover", "Мұқаба")],
  ]
    .filter(([origin]) => origin)
    .map(([source, label]) => {
      const origin = String(source),
        url = /^https?:\/\//i.test(origin) ? safeURL(origin) : "";
      return `<div class="meta-line metadata-origin"><span>${esc(label)}</span>${url ? `<a href="${esc(url)}" target="_blank" rel="noopener noreferrer" title="${esc(origin)}">${esc(new URL(url).hostname)}</a>` : `<span>${esc(labels[origin] || origin)}</span>`}</div>`;
    })
    .join("");
}
let metadataSearch = null;
async function findMetadata(id) {
  const book =
    S.books.find((b) => b.id === id) ||
    S.metadataBooks.find((b) => b.id === id) ||
    (S.selected?.id === id && S.selected) ||
    (await api("/books/" + encodeURIComponent(id)));
  if (!S.config.network.allow_remote_metadata) {
    showModal(
      tr("Поиск сведений в сети", "Find metadata online", "Желіден мәлімет іздеу"),
      bookTitle(book),
      `<div class="info-box">${icon("globe")}<span>${esc(tr("Разрешите внешние метаданные в настройках сети. После включения можно будет сравнить найденное издание с вашей книгой и выбрать поля для замены.", "Enable external metadata in network settings. You will be able to compare the proposed edition and choose which fields to replace.", "Желі баптауларында сыртқы метадеректерге рұқсат беріңіз. Содан кейін табылған басылымды өз кітабыңызбен салыстырып, ауыстырылатын өрістерді таңдауға болады."))}</span></div><div style="margin-top:20px">${btn("metadata-network", tr("Открыть настройки сети", "Open network settings", "Желі баптауларын ашу"), "settings", "primary")}</div>`,
      null,
    );
    return;
  }
  metadataSearch = {
    book, items: [], warnings: [], loading: true, error: "",
    criteria: { title: bookTitle(book), author: book.metadata?.authors?.[0] || "", isbn: book.metadata?.isbn || "" },
  };
  showMetadataCandidates();
  return requestMetadataCandidates(metadataSearch);
}
function updateMetadataCandidates(data) {
  const results = document.getElementById("metadata-candidates");
  if (metadataSearch === data && results) results.innerHTML = metadataCandidatesHTML(data);
}
async function requestMetadataCandidates(data, criteria) {
  const signal = abort("metadata-candidates");
  Object.assign(data, { loading: true, error: "", items: [], warnings: [] });
  updateMetadataCandidates(data);
  try {
    const query = criteria ? "?" + new URLSearchParams(criteria) : "";
    const result = await api(
      `/books/${encodeURIComponent(data.book.id)}/metadata/candidates` + query,
      { signal },
    );
    if (!signal.aborted) {
      data.items = result.items || [];
      data.warnings = result.warnings || [];
    }
  } catch (e) {
    if (!signal.aborted) data.error = e.message;
  } finally {
    if (!signal.aborted) {
      data.loading = false;
      updateMetadataCandidates(data);
    }
  }
}
function candidateKind(candidate) {
  const labels = {
    work: tr("Аннотация произведения", "Work description", "Шығарма сипаттамасы"),
    collection: tr("Обложка сборника", "Collection cover", "Жинақ мұқабасы"),
    related_edition: tr("Издание с совпавшим ISBN", "Edition with matching ISBN", "ISBN сәйкес келетін басылым"),
  };
  return labels[candidate.kind] || "";
}
function candidateReasons(candidate) {
  return `<div class="candidate-reasons"><span class="pill ${candidate.exact_isbn ? "blue" : ""}">${esc(candidateKind(candidate) || (candidate.exact_isbn ? tr("Точный ISBN", "Exact ISBN", "Дәл сәйкес ISBN") : tr("Нужно сравнить издание", "Compare the edition", "Басылымды салыстыру қажет")))}</span><span class="muted">${esc(tr("Баллы сопоставления: ", "Match score: ", "Сәйкестік ұпайы: "))}${Math.round(clamp(candidate.confidence, 0, 1) * 100)}/100</span>${(candidate.reasons || []).map((reason) => `<small>${esc(reason)}</small>`).join("")}</div>`;
}
function metadataCandidatesHTML(data) {
  const book = data.book;
  const warnings = data.warnings.map((warning) => `<p class="muted" role="status">${esc(warning)}</p>`).join("");
  return warnings + (data.loading
    ? `<div class="center" style="padding:50px"><span class="spinner"></span><p>${esc(tr("Ищем издания и сверяем сведения…", "Finding editions and matching metadata…", "Басылымдар ізделіп, мәліметтер салыстырылып жатыр…"))}</p></div>`
    : data.error
      ? noData(
          "warning",
          tr("Не удалось получить сведения", "Could not retrieve metadata", "Мәлімет алу мүмкін болмады"),
          data.error,
        )
      : data.items.length
        ? `<div class="candidate-list">${data.items.map((candidate, i) => {
          const source = safeURL(candidate.source_url);
          const action = candidate.kind === "related_edition"
            ? source ? `<a class="btn small outline" href="${esc(source)}" target="_blank" rel="noopener noreferrer">${esc(tr("Открыть источник", "Open source", "Дереккөзді ашу"))}</a>` : ""
            : btn("metadata-candidate", tr("Сравнить и выбрать", "Compare and select", "Салыстыру және таңдау"), "right", "small outline", `data-index="${i}"`);
          return `<article class="candidate-card"><div class="candidate-cover">${candidate.cover_url && candidate.kind !== "related_edition" ? `<img src="${protectedImage(`/api/v1/books/${encodeURIComponent(book.id)}/metadata/candidates/${encodeURIComponent(candidate.id)}/cover`)}" alt="${esc(candidateKind(candidate) || tr("Обложка предлагаемого издания", "Proposed edition cover", "Ұсынылған басылымның мұқабасы"))}" loading="lazy">` : icon("book")}</div><div class="grow"><h3>${esc(candidate.metadata?.title || tr("Название не указано", "Untitled", "Атауы көрсетілмеген"))}</h3><p class="muted">${esc((candidate.metadata?.authors || []).join(", "))}</p><small>${esc([candidate.provider, candidate.metadata?.language, candidate.metadata?.year, candidate.metadata?.isbn].filter(Boolean).join(" · "))}</small>${candidateReasons(candidate)}${action}</div></article>`;
        }).join("")}</div>`
        : noData(
            "search",
            tr("Подходящих изданий не найдено", "No matching editions found", "Сәйкес басылым табылмады"),
            tr(
              "Попробуйте другое написание названия, уточните автора или укажите ISBN.",
              "Try an alternate title spelling, specify the author, or enter an ISBN.", "Атаудың басқа жазылуын қолданып көріңіз, авторды нақтылаңыз немесе ISBN енгізіңіз.",
            ),
            btn(
              "edit-book-metadata",
              tr("Изменить сведения", "Edit metadata", "Мәліметтерді өзгерту"),
              "edit",
              "outline",
              `data-id="${esc(book.id)}"`,
            ),
          ));
}
function showMetadataCandidates() {
  const data = metadataSearch;
  if (!data) return;
  const fields = [
    ["title", tr("Название для поиска", "Search title", "Ізделетін атау"), 240],
    ["author", tr("Автор для поиска", "Search author", "Ізделетін автор"), 180],
    ["isbn", tr("ISBN для поиска", "Search ISBN", "Ізделетін ISBN"), 40],
  ];
  showModal(
    tr("Найти обложку и описание", "Find cover & description", "Мұқаба мен сипаттаманы табу"),
    bookTitle(data.book),
    `<div class="form-grid">${fields.map(([key, label, limit]) =>
      field(label, input(key, data.criteria[key], "text", `maxlength="${limit}"`))
    ).join("")}</div><div id="metadata-candidates" style="margin-top:18px" aria-live="polite">${metadataCandidatesHTML(data)}</div>`,
    async (form) => {
      const criteria = Object.fromEntries(fields.map(([key]) => [key, String(form.get(key) || "").trim()]));
      if (!Object.values(criteria).some(Boolean)) throw new Error(tr("Введите данные для поиска", "Enter search details", "Іздеу деректерін енгізіңіз"));
      data.criteria = criteria;
      await requestMetadataCandidates(data, criteria);
    },
    tr("Искать", "Search", "Іздеу"),
    {
      wide: true,
      keepOpen: true,
      onCancel: () => controllers.get("metadata-candidates")?.abort(),
    },
  );
}
function previewCandidate(index) {
  const data = metadataSearch,
    candidate = data?.items[index];
  if (!candidate || candidate.kind === "related_edition") return;
  const book = data.book,
    sourceURL = safeURL(candidate.source_url);
  const display = (value) =>
    Array.isArray(value) ? value.join(", ") : String(value || "");
  const fields = [
    ["cover", tr("Обложка", "Cover", "Мұқаба")],
    ["description", tr("Описание", "Description", "Сипаттама")],
    ["title", tr("Название", "Title", "Атауы")],
    ["authors", tr("Авторы", "Authors", "Авторлар")],
    ["language", tr("Язык", "Language", "Тіл")],
    ["isbn", "ISBN"],
    ["publisher", tr("Издательство", "Publisher", "Баспасы")],
    ["year", tr("Год", "Year", "Жыл")],
  ].filter(([key]) => candidate.kind === "work" ? key === "description"
    : candidate.kind === "collection" ? key === "cover" : true);
  showModal(
    tr("Какие сведения сохранить?", "Choose metadata to keep", "Қандай мәліметтерді сақтау керек?"),
    tr(
      "Проверьте издание и выберите поля. Исходный файл книги остаётся прежним.",
      "Review the edition and select fields. The original book file is preserved.", "Басылымды тексеріп, өрістерді таңдаңыз. Кітаптың бастапқы файлы сақталады.",
    ),
    `<div class="row between wrap" style="margin-bottom:16px">${btn("metadata-results", tr("К результатам", "Back to results", "Нәтижелерге оралу"), "left", "ghost small")}${sourceURL ? `<a class="btn ghost small" href="${esc(sourceURL)}" target="_blank" rel="noopener noreferrer">${icon("external")}${esc(candidate.provider || new URL(sourceURL).hostname)}</a>` : esc(candidate.provider || "")}</div>${candidateReasons(candidate)}<div class="metadata-comparison"><div class="comparison-heading"><span>${esc(tr("Поле", "Field", "Өріс"))}</span><span>${esc(tr("В вашей библиотеке", "Your library", "Кітапханаңызда"))}</span><span>${esc(tr("Предложенное издание", "Proposed edition", "Ұсынылған басылым"))}</span></div>${fields
      .map(([key, label]) => {
        const proposed =
            key === "cover"
              ? candidate.cover_url
              : display(candidate.metadata?.[key]),
          current =
            key === "cover"
              ? book.metadata?.cover_id
              : display(book.metadata?.[key]),
          enabled = !!proposed;
        return `<div class="comparison-row ${key === "cover" ? "comparison-cover" : ""}"><label class="check"><input type="checkbox" name="fields" value="${key}" ${enabled && candidate.kind !== "collection" && ["cover", "description"].includes(key) ? "checked" : ""} ${!enabled ? "disabled" : ""}><span>${esc(label)}</span></label><div class="comparison-value">${key === "cover" ? `<img src="${cover(book)}" alt="${esc(tr("Текущая обложка", "Current cover", "Қазіргі мұқаба"))}">` : esc(current || tr("Не заполнено", "Not set", "Толтырылмаған"))}</div><div class="comparison-value">${key === "cover" ? (enabled ? `<img src="${protectedImage(`/api/v1/books/${encodeURIComponent(book.id)}/metadata/candidates/${encodeURIComponent(candidate.id)}/cover`)}" alt="${esc(tr("Новая обложка", "New cover", "Жаңа мұқаба"))}">` : `<span class="muted">${esc(tr("Нет обложки", "No cover", "Мұқаба жоқ"))}</span>`) : esc(proposed || tr("Нет сведений", "Unavailable", "Мәлімет жоқ"))}</div></div>`;
      })
      .join("")}</div>`,
    async (form) => {
      const selected = form.getAll("fields");
      if (!selected.length)
        throw new Error(
          tr("Выберите хотя бы одно поле.", "Select at least one field.", "Кемінде бір өрісті таңдаңыз."),
        );
      const result = await api(
        `/books/${encodeURIComponent(book.id)}/metadata/apply`,
        {
          method: "POST",
          body: { candidate_id: candidate.id, fields: selected },
        },
      );
      replaceBook(result);
      data.book = result;
      S.metadataBooks = S.metadataBooks.map((b) =>
        b.id === result.id ? result : b,
      );
      for (const key of [...imageCache.keys()])
        if (key.includes("/books/" + encodeURIComponent(book.id) + "/cover")) {
          const old = imageCache.get(key);
          if (old.url) URL.revokeObjectURL(old.url);
          imageCache.delete(key);
        }
      if (S.view === "metadata") await loadMetadataBooks();
      else render();
      if (S.view === "library") fire(loadBooks({ background: true }));
      toast(tr("Выбранные сведения сохранены", "Selected metadata saved", "Таңдалған мәліметтер сақталды"));
      fire(refreshOverview());
    },
    tr("Сохранить выбранное", "Save selected fields", "Таңдалғанын сақтау"),
    { wide: true },
  );
}
async function editAnnotation(id) {
  const item =
    S.annotations.find((a) => a.id === id) ||
    S.selectedAnnotations.find((a) => a.id === id) ||
    S.reader?.annotations.find((a) => a.id === id);
  if (!item) return;
  showModal(
    tr("Изменить запись", "Edit annotation", "Жазбаны өңдеу"),
    item.book_title || (S.reader && bookTitle(S.reader.book)) || "",
    `<div class="stack">${item.position?.quote ? `<blockquote class="description">${esc(item.position.quote)}</blockquote>` : ""}${field(tr("Заголовок", "Title", "Тақырып"), input("title", item.title || ""))}${field(tr("Заметка", "Note", "Жазба"), `<textarea name="text" rows="6" ${item.kind === "note" && !item.position?.ink ? "required" : ""}>${esc(item.text || "")}</textarea>`)}${field(tr("Теги", "Tags", "Тегтер"), input("tags", (item.tags || []).join(", "))) }${
      item.kind === "highlight"
        ? field(
            tr("Цвет выделения", "Highlight color", "Белгілеу түсі"),
            `<select name="color">${[
              ["yellow", "Золотой", "Gold", "Алтын түсті"],
              ["blue", "Синий", "Blue", "Көк"],
              ["green", "Зелёный", "Green", "Жасыл"],
              ["pink", "Розовый", "Pink", "Қызғылт"],
            ]
              .map(([v, ru, en, kk]) => option(v, tr(ru, en, kk), item.color))
              .join("")}</select>`,
          )
        : ""
    }</div>`,
    async (form) => {
      const payload = {
        title: String(form.get("title") || ""),
        text: String(form.get("text") || ""),
        tags: noteTags(form),
      };
      if (form.has("color")) payload.color = form.get("color");
      const result = await api("/annotations/" + encodeURIComponent(id), {
        method: "PATCH",
        body: payload,
      });
      S.annotations = S.annotations.map((a) => (a.id === id ? result : a));
      S.selectedAnnotations = S.selectedAnnotations.map((a) =>
        a.id === id ? result : a,
      );
      if (S.reader)
        S.reader.annotations = S.reader.annotations.map((a) =>
          a.id === id ? result : a,
        );
      if (androidClient && S.view === "notes") fire(loadAnnotations());
      else render();
      toast(tr("Запись обновлена", "Annotation updated", "Жазба жаңартылды"));
    },
  );
}

async function editMetadata(id, sourcePreviewButton = null) {
  const b = id
    ? (!sourcePreviewButton && (S.books.find((x) => x.id === id) || S.metadataBooks.find((x) => x.id === id))) ||
      (await api("/books/" + encodeURIComponent(id)))
    : S.selected;
  // Правка настроек и закрытие формы удаляют кнопку прежнего предпросмотра.
  if (!b || (sourcePreviewButton && !sourcePreviewButton.isConnected)) return;
  const m = b.metadata || {};
  const isComic = isComicFormat(b.format);
  const seriesFields = isComic
    ? field(tr("Том", "Volume", "Том"), input("series_volume", m.series_volume ?? "", "number", 'min="0" max="2147483647" step="1"')) +
      field(tr("Выпуск", "Issue", "Шығарылым"), input("series_number", comicIssueNumber(m)))
    : field(tr("Номер в серии", "Series number", "Сериядағы нөмірі"), input("series_index", m.series_index || 0, "number", 'step="any"'));
  showModal(
    tr("Сведения о книге", "Book details", "Кітап туралы мәліметтер"),
    tr(
      "Ручные исправления сохраняются при обновлении индекса. Исходный файл не меняется.",
      "Manual corrections survive reindexing. The original file is not modified.", "Қолмен енгізілген түзетулер индекс жаңартылғанда сақталады. Түпнұсқа файл өзгермейді.",
    ),
    `<div class="metadata-form-banner">${S.mobileAccess ? "" : btn("metadata-candidates", tr("Найти обложку и описание", "Find cover & description", "Мұқаба мен сипаттаманы табу"), "search", "outline", `data-id="${esc(b.id)}"`)}${metadataOrigin(b)}</div><div class="form-grid"><div class="full">${field(tr("Название", "Title", "Атауы"), input("title", m.title || "", "text", "required"))}</div><div class="full">${field(tr("Авторы (каждый с новой строки)", "Authors (one per line)", "Авторлар (әрқайсысы жаңа жолдан)"), `<textarea name="authors" rows="2">${esc((m.authors || []).join("\n"))}</textarea>`)}</div>${field(tr("Язык", "Language", "Тіл"), input("language", m.language || "", "text", 'placeholder="ru"'))}${field(tr("Жанры (коды через запятую)", "Genres (comma-separated codes)", "Жанрлар (кодтарды үтірмен бөліңіз)"), input("genres", (m.genres || []).join(", ")))}${field(tr("Серия", "Series", "Серия"), input("series", m.series || ""))}${seriesFields}${field(tr("Издательство", "Publisher", "Баспа"), input("publisher", m.publisher || ""))}${field(tr("Год", "Year", "Жыл"), input("year", m.year || "", "text", 'maxlength="80" placeholder="2026"'))}${field("ISBN", input("isbn", m.isbn || ""))}<div class="full">${field(tr("Описание", "Description", "Сипаттамасы"), `<textarea name="description" rows="6">${esc(m.description || "")}</textarea>`)}</div></div>`,
    async (data) => {
      const payload = Object.fromEntries(data);
      payload.authors = String(data.get("authors") || "")
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean);
      payload.genres = String(data.get("genres") || "")
        .split(/[\s,]+/)
        .filter(Boolean);
      payload.year = String(data.get("year") || "").trim();
      if (isComic) {
        const volume = data.get("series_volume");
        payload.series_volume = volume === "" ? "" : String(Number(volume));
      } else {
        payload.series_index = Number(data.get("series_index")) || 0;
      }
      const result = await api(`/books/${encodeURIComponent(b.id)}/metadata`, {
        method: "PATCH",
        body: payload,
      });
      replaceBook(result);
      if (S.view === "metadata") await loadMetadataBooks();
      else if (S.view === "series-order") {
        if (result.series_group && result.series_group !== b.series_group) await openSeriesOrder(seriesScope(result));
        else await loadSeriesOrder(0);
      }
      else render();
      if (S.view === "library") fire(loadBooks({ background: true }));
      toast(tr("Сведения обновлены", "Book details updated", "Мәліметтер жаңартылды"));
      fire(refreshOverview());
    },
    tr("Сохранить", "Save", "Сақтау"),
    { wide: true },
  );
}

async function showMetadataHistory(id) {
  const history = await api(`/books/${encodeURIComponent(id)}/metadata/history?limit=24`);
  const book = S.books.find((item) => item.id === id) || (S.selected?.id === id ? S.selected : undefined);
  const labels = {
    title: tr("Название", "Title", "Атауы"), authors: tr("Авторы", "Authors", "Авторлар"), language: tr("Язык", "Language", "Тіл"),
    genres: tr("Жанры", "Genres", "Жанрлар"), series: tr("Серия", "Series", "Серия"), series_index: tr("Номер в серии", "Series number", "Сериядағы нөмірі"),
    series_volume: tr("Том", "Volume", "Том"), series_number: isComicFormat(book?.format) ? tr("Выпуск", "Issue", "Шығарылым") : tr("Номер в серии", "Series number", "Сериядағы нөмірі"),
    description: tr("Описание", "Description", "Сипаттамасы"), publisher: tr("Издательство", "Publisher", "Баспа"), year: tr("Год", "Year", "Жыл"),
    isbn: "ISBN", cover_id: tr("Обложка", "Cover", "Мұқаба"),
  };
  const value = (raw) => esc(Array.isArray(raw) ? raw.join(", ") : raw ?? "—");
  const rows = history.items.map((revision) => {
    const fields = (revision.fields || []).map((field) => `<div class="stack"><strong>${esc(labels[field.name] || field.name)}</strong><div class="form-grid"><div><small>${esc(tr("Было", "Previous", "Бұрынғысы"))}</small><p>${value(field.before)}</p></div><div><small>${esc(tr("Стало", "New", "Жаңасы"))}</small><p>${value(field.after)}</p></div></div></div>`).join("");
    const cover = revision.cover_changed ? `<p>${esc(tr("Обложка", "Cover", "Мұқаба"))} · ${value(revision.cover_source_before)} → ${value(revision.cover_source_after)}</p>` : "";
    const status = revision.undone_at
      ? `<span class="pill">${esc(tr("Отменено", "Undone", "Болдырылмады"))}</span>`
      : btn("undo-metadata", tr("Отменить изменение", "Undo change", "Өзгерісті болдырмау"), "undo", "small outline", `data-id="${esc(id)}" data-revision="${esc(revision.id)}"`);
    return `<article class="panel"><div class="row between"><time datetime="${esc(new Date(revision.created_at).toISOString())}">${esc(date(revision.created_at))}</time>${status}</div>${fields}${cover}<p class="muted">${value(revision.source_before)} → ${value(revision.source_after)}</p></article>`;
  }).join("");
  showModal(tr("История метаданных", "Metadata history", "Метадеректер тарихы"), book ? bookTitle(book) : "", `<div class="stack">${rows || `<p>${esc(tr("Ручных правок ещё нет.", "There are no manual changes yet.", "Қолмен енгізілген түзетулер әлі жоқ."))}</p>`}</div>`, null, undefined, { wide: true });
}
function showMenu(items, anchor) {
  closeMenu();
  menus.innerHTML = items
    .filter((item) => !S.lanReader || !item.separator && actionAvailable(item.action))
    .map((item) => {
      if (item.separator) return '<div class="divider"></div>';
      const body = `${icon(item.icon || "book")}<span>${esc(item.label)}</span>`;
      if (item.href) return `<a role="menuitem" href="${esc(item.href)}">${body}</a>`;
      return `<button role="menuitem" type="button" data-action="${item.action}" ${item.attrs || ""} ${item.danger ? 'class="danger"' : ""}>${body}</button>`;
    })
    .join("");
  if (anchor?.dataset?.action === "catalog-actions") {
    catalogMenuAnchor = anchor;
    anchor.setAttribute("aria-expanded", "true");
    menus.classList.add("catalog-actions-menu");
  }
  menus.hidden = false;
  menus.setAttribute("role", "menu");
  const rect = anchor?.getBoundingClientRect?.() || {
    left: anchor?.clientX || 0,
    bottom: anchor?.clientY || 0,
  };
  menus.style.left =
    clamp(rect.left, 8, Math.max(8, innerWidth - menus.offsetWidth - 8)) + "px";
  menus.style.top =
    clamp(
      rect.bottom + 5,
      8,
      Math.max(8, innerHeight - menus.offsetHeight - 8),
    ) + "px";
  menus.querySelector('[role="menuitem"]')?.focus({ preventScroll: true });
}
function catalogActions(anchor) {
  if (catalogMenuAnchor === anchor) return closeMenu(true);
  const items = [
    { action: "catalog-view", icon: "grid", label: tr("Обложки", "Covers", "Мұқабалар"), attrs: 'data-view="grid"' },
    { action: "catalog-view", icon: "list", label: tr("Список", "List", "Тізім"), attrs: 'data-view="list"' },
    { action: "saved-views", icon: "layers", label: tr("Представления", "Saved views", "Сақталған көріністер") },
  ];
  if (!S.lanReader) items.push({ action: "widgets", icon: "settings", label: widgetsLabel() });
  if (S.config.library.view === "list")
    items.push({ action: "table-columns", icon: "list", label: tr("Столбцы таблицы", "Table columns", "Кесте бағандары") });
  items.push(
    { separator: true },
    ...(serverVisible() ? [{ action: "advanced-filter", icon: "filter", label: tr("Сложный фильтр", "Advanced filter", "Кеңейтілген сүзгі") }] : []),
    ...(viewAvailable("text-search") ? [{ action: "navigate", icon: "file", label: viewLabel("text-search"), attrs: 'data-view="text-search"' }] : []),
    { action: "reset-filters", icon: "close", label: tr("Сбросить фильтры", "Reset filters", "Сүзгілерді тазалау") },
  );
  if (S.filter.rules && !S.filter.folder_id)
    items.push({ action: "save-search", icon: "collections", label: tr("Сохранить условие как полку", "Save rule as a shelf", "Шартты сөре ретінде сақтау") });
  if (onReadingList())
    items.push({ action: "clear-reading-list", icon: "close", label: tr("Очистить список «Читаю»", "Clear reading list", "«Оқып жүрмін» тізімін тазарту") });
  if (S.selectedIDs.size) items.push(
    { action: "bulk-collection", icon: "collections", label: tr("На полку", "Add to shelf", "Сөреге қосу") },
    { action: "bulk-favorite", icon: "star", label: tr("В избранное", "Favorite", "Таңдаулыларға қосу") },
    { action: "clear-selection", icon: "close", label: tr("Снять выделение", "Clear selection", "Таңдауды алып тастау") },
  );
  if (!S.mobileAccess)
    items.push({ action: "import-files", icon: "plus", label: tr("Импортировать файлы", "Import files", "Файлдарды импорттау") });
  if (S.audiobookFolder)
    items.push({ action: "import-audiobook-folder", icon: "folder", label: audiobookFolderLabel() });
  if (androidClient) items.push(
    { action: "library-section", icon: "download", label: tr("На устройстве", "On this device", "Осы құрылғыда"), attrs: 'data-section="device"' },
    ...androidImportActions(),
    { href: "/android/import-storage", icon: "folder", label: tr("Найти во внутренней памяти", "Find in internal storage", "Ішкі жадтан табу") },
  );
  if (androidClient) {
    items.push({ action: "android-share-app", icon: "share", label: tr("Поделиться приложением", "Share Foliowake", "Foliowake қолданбасын бөлісу") });
    if (S.android?.online && S.android.device_invites)
      items.push({ action: "device-invite", icon: "plus", label: tr("Пригласить устройство", "Invite a device", "Құрылғыны шақыру") });
  }
  if (androidAPKAvailable)
    items.push({ action: "download-apk", icon: "download", label: tr("Скачать APK", "Download APK", "APK жүктеп алу") });
  if (serverVisible()) items.push({ action: "refresh-library", icon: "refresh", label: tr("Обновить каталог", "Refresh library", "Каталогты жаңарту") });
  showMenu(items, anchor);
}
function bookMenu(id, anchor) {
  const b = visibleBookState(S.books.find((x) => x.id === id) || S.selected);
  if (!b) return;
  const attr = `data-id="${esc(b.id)}"`;
  const stateAttrs = bookStateChange(b.id)?.writing ? attr + " disabled" : attr;
  if (touchLayout()) window.getSelection()?.removeAllRanges();
  showMenu(
    [
      { action: "inspect-book", icon: "info", label: tr("Сведения о книге", "Book information", "Кітап туралы мәліметтер"), attrs: attr },
      {
        action: "open-book",
        icon: "read",
        label: progress(b)
          ? tr("Продолжить чтение", "Continue reading", "Оқуды жалғастыру")
          : tr("Читать", "Read", "Оқу"),
        attrs: attr,
      },
      {
        action: "favorite",
        icon: "star",
        label: b.state?.favorite
          ? tr("Убрать из избранного", "Remove from favorites", "Таңдаулыдан алып тастау")
          : tr("Добавить в избранное", "Add to favorites", "Таңдаулыға қосу"),
        attrs: stateAttrs,
      },
      {
        action: "add-to-collection",
        icon: "collections",
        label: tr("Добавить на полку", "Add to shelf", "Сөреге қосу"),
        attrs: attr,
      },
      { action: "book-note", icon: "notes", label: tr("Добавить заметку", "Add note", "Жазба қосу"), attrs: attr },
      ...(androidClient && (b.downloaded || b.device_book || S.android?.online) ? [{ action: "android-share-book", icon: "share", label: tr("Поделиться книгой", "Share book", "Кітаппен бөлісу"), attrs: attr }] : []),
      ...(androidClient && (b.downloaded || b.device_book) && ["fb2", "epub", "mobi", "azw3", "cbr", "cbz"].includes(b.format)
        ? [{ action: "android-share-book-zip", icon: "share", label: tr("Поделиться в ZIP", "Share as ZIP", "ZIP түрінде бөлісу"), attrs: attr }] : []),
      ...(androidNearbyAvailable() && (b.downloaded || b.device_book)
        ? [{ action: "android-nearby", icon: "share", label: tr("Передать в Foliowake рядом", "Send to nearby Foliowake", "Жақын маңдағы Foliowake қолданбасына жіберу"), attrs: attr }] : []),
      { separator: true },
      ...["unread", "reading", "planned", "finished"].map((status) => ({
        action: "set-book-status",
        icon: status === "finished" ? "check" : status === "unread" && b.state?.status === "reading" ? "close" : "book",
        label: status === "unread" && b.state?.status === "reading" ? tr("Убрать из «Читаю»", "Remove from Reading", "«Оқып жатырмын» тізімінен алып тастау") : stateLabel(status),
        attrs: stateAttrs + ` data-status="${status}"`,
      })),
      { separator: true },
      {
        action: "edit-book-metadata",
        icon: "edit",
        label: tr("Изменить сведения", "Edit details", "Мәліметтерді өзгерту"),
        attrs: attr,
      },
      {
        action: "enrich-book",
        icon: "refresh",
        label: tr(
          "Извлечь обложку и описание",
          "Extract cover and description", "Мұқаба мен сипаттаманы файлдан алу",
        ),
        attrs: attr,
      },
      {
        action: "download-book",
        icon: "download",
        label: tr("Экспортировать файл", "Export original file", "Файлды экспорттау"),
        attrs: attr,
      },
      {
        action: "book-location",
        icon: "folder",
        label: tr("Расположение файла", "File location", "Файлдың орналасқан жері"),
        attrs: attr,
      },
      ...(!androidClient && !S.lanReader && S.filter.hidden_copies ? [{ action: "copy-visibility", icon: "refresh", label: tr("Вернуть в библиотеку", "Restore to library", "Кітапханаға қайтару"), attrs: attr + ' data-hidden="false"' }] : []),
    ].filter((item) => !S.mobileAccess || !["edit-book-metadata", "enrich-book", "book-location"].includes(item.action)),
    anchor,
  );
}
async function withSourceINPXControls(form, action) {
  const controls = form?.querySelectorAll(':is([data-action="source-inpx"], [data-action="source-inpx-setting"], [data-action="enrich-inpx-folder"], [data-action="cancel-inpx-enrichment"], [type="submit"]):enabled') || [];
  for (const button of controls) button.disabled = true;
  try {
    return await action();
  } finally {
    for (const button of controls) button.disabled = false;
  }
}

const inpxJobActive = (job) => job && ["queued", "running", "paused"].includes(job.state);

function inpxFolderCountsHTML(counts) {
  if (!counts) return "";
  const available = counts.available ? tr("Папка доступна", "Folder available", "Қалта қолжетімді") : tr("Папка недоступна", "Folder unavailable", "Қалта қолжетімсіз");
  const indexed = tr("В каталоге", "In catalog", "Каталогта");
  const needsMetadata = tr("К извлечению", "Ready for extraction", "Шығарып алуға дайын");
  return `<span>${esc(available)}</span> · <span>${esc(indexed)} · ${n(counts.indexed)}</span>${
    counts.available ? ` · <span>${esc(needsMetadata)} · ${n(counts.needs_metadata)}</span>` : ""
  }`;
}

function canExtractINPXFolder(source, folder, scanning) {
  return source?.enabled && source.recursive && !scanning && (folder.catalog
    ? folder.catalog.available && folder.catalog.needs_metadata > 0
    : folder.items.some((item) => item.state !== "offline"));
}

function inpxMetadataTaskHTML(job, source, folder, disabled) {
  const card = job ? jobHTML(job, false) : "";
  if (!folder) return card;
  const attrs = `data-id="${esc(source)}" data-folder="${esc(folder)}"`;
  return card + (inpxJobActive(job)
    ? btn("cancel-inpx-enrichment", tr("Отменить извлечение", "Cancel extraction", "Шығарып алудан бас тарту"), "close", "small outline", `${attrs} data-job="${esc(job.id)}"`)
    : btn("enrich-inpx-folder", tr("Извлечь встроенные сведения", "Extract embedded metadata", "Кірістірілген мәліметтерді шығарып алу"), "refresh", "small outline", `${attrs}${disabled ? " disabled" : ""}`));
}

async function refreshINPXFolderCounts(card) {
  const { source: id, folder } = card.dataset;
  const form = card.closest("form");
  const path = `/sources/${encodeURIComponent(id)}/inpx?counts=${encodeURIComponent(folder || "all")}`;
  let status;
  try {
    status = await api(path);
  } catch {
    return;
  }
  if (!card.isConnected || !form?.isConnected) return;
  const source = S.sources.find((item) => item.id === id);
  for (const item of status.folders || []) {
    if (!item.catalog || (folder && item.id !== folder)) continue;
    const group = form.querySelector(`[data-inpx-folder="${CSS.escape(item.id)}"]`);
    if (!group) continue;
    group.querySelector("[data-inpx-counts]").innerHTML = inpxFolderCountsHTML(item.catalog);
    const task = group.querySelector("[data-inpx-task]");
    task.dataset.extractDisabled = String(!canExtractINPXFolder(source, item, status.scan_job));
    const button = task.querySelector('[data-action="enrich-inpx-folder"]');
    if (button) button.disabled = task.dataset.extractDisabled === "true";
  }
}

function refreshINPXJobCards(previous) {
  for (const card of layer.querySelectorAll("[data-inpx-job]")) {
    const job = S.jobs.find((item) => item.id === card.dataset.inpxJob);
    const before = previous.find((item) => item.id === card.dataset.inpxJob);
    const wasActive = card.dataset.inpxActive === "true";
    const active = Boolean(inpxJobActive(job));
    if (job && (wasActive !== active || JSON.stringify(job) !== JSON.stringify(before))) {
      card.dataset.inpxActive = String(active);
      if (wasActive && !active && card.dataset.folder) card.dataset.extractDisabled = "true";
      const focused = card.contains(document.activeElement);
      card.innerHTML = inpxMetadataTaskHTML(job, card.dataset.source, card.dataset.folder, card.dataset.extractDisabled === "true");
      if (focused) card.querySelector("button")?.focus({ preventScroll: true });
      if (wasActive && !active) void refreshINPXFolderCounts(card);
    }
  }
}

async function showSourceINPX(id, previousForm, keepDraft = true) {
  const source = S.sources.find((source) => source.id === id);
  if (!source?.inpx_access) return;
  const path = `/sources/${encodeURIComponent(id)}/inpx`;
  const { items, maintain_inpx, folders, scan_job } = await api(path + "?counts=all");
  if (previousForm && !previousForm.isConnected) return;
  if (source.enabled && source.recursive && folders?.every(({ label }) => typeof label === "string")) {
    source.folders = folders.map(({ id, label }) => ({ id, label }));
    if (S.filter.source_id === id && S.filter.folder_id && !source.folders.some((folder) => folder.id === S.filter.folder_id))
      catalogDirty = true;
  }
  const previousField = previousForm?.elements.inpx_folders;
  const canEditFolders = Array.isArray(folders);
  const draft = canEditFolders && keepDraft && previousField && previousField.value !== previousField.defaultValue ? previousField.value : undefined;
  const autoUpdate = maintain_inpx ? tr("Выключить автообновление", "Turn off automatic updates", "Автоматты жаңартуды өшіру") : tr("Включить автообновление", "Turn on automatic updates", "Автоматты жаңартуды қосу");
  const labels = {
    pending: tr("Ожидает обновления", "Waiting for an update", "Жаңартуды күтуде"),
    ready: tr("Готов", "Ready", "Дайын"),
    offline: tr("Папка недоступна", "Folder unavailable", "Қалта қолжетімсіз"),
    disabled: tr("Автообновление выключено", "Automatic updates off", "Автоматты жаңарту өшірулі"),
    error: tr("Ошибка обновления. Проверьте журнал сервера.", "Update failed. Check the server log.", "Жаңарту сәтсіз аяқталды. Сервер журналын тексеріңіз."),
  };
  const indexRows = (entries, folder) => entries.map((item) => {
    const label = item.kind === "books" ? tr("Скачать индекс книг", "Download book index", "Кітаптар индексін жүктеп алу") : tr("Скачать индекс комиксов", "Download comics index", "Комикстер индексін жүктеп алу");
    const folderAttrs = folder ? ` data-folder="${esc(folder.id)}" aria-label="${esc(label + " · " + folder.path)}"` : "";
    return `<div class="row between wrap"><div>
      <strong>${esc(item.kind)}.inpx</strong><p>${esc(labels[item.state] || labels.pending)}</p>
      ${item.published_at ? `<small class="muted">${esc(tr("Последняя публикация", "Last published", "Соңғы жарияланған уақыты"))} · ${esc(new Date(item.published_at * 1000).toLocaleString(uiLanguage()))}</small>` : ""}</div>
      ${item.published_at ? btn("download-inpx", label, "download", "outline", `data-kind="${esc(item.kind)}" data-id="${esc(id)}"${folderAttrs}`) : ""}</div>`;
  }).join("");
  const grouped = (folders || []).map((folder) => {
    const disabled = !canExtractINPXFolder(source, folder, scan_job);
    const job = folder.metadata_job;
    return `<div class="stack" role="group" aria-label="${esc(folder.path)}" data-inpx-folder="${esc(folder.id)}"><strong>${esc(folder.path)}</strong>
      <small class="muted" data-inpx-counts aria-live="polite">${inpxFolderCountsHTML(folder.catalog)}</small>
      <div data-inpx-task data-source="${esc(id)}" data-folder="${esc(folder.id)}" data-extract-disabled="${disabled}"
        ${job ? `data-inpx-job="${esc(job.id)}" data-inpx-active="${Boolean(inpxJobActive(job))}"` : ""}>${inpxMetadataTaskHTML(job, id, folder.id, disabled)}</div>
      ${indexRows(folder.items, folder)}</div>`;
  }).join("");
  const editor = canEditFolders ? `<details ${folders.length || draft !== undefined ? "open" : ""}><summary>${esc(tr("Отдельные индексы для папок", "Separate indexes for folders", "Қалталарға арналған бөлек индекстер"))}</summary>
    ${field(tr("Папки для отдельных индексов", "Folders for separate indexes", "Бөлек индекстерге арналған қалталар"),
      `<textarea name="inpx_folders" rows="3" spellcheck="false">${esc(folders.map((folder) => folder.path).join("\n"))}</textarea>`,
      tr("Укажите по одному пути относительно источника на строку. Сохраните точное написание названий папок.", "Enter one path relative to the source per line. Use the exact folder names.", "Әр жолға дереккөзге қатысты бір жолды енгізіңіз. Қалта атауларының жазылуын дәл сақтаңыз."))}
    </details>` : "";
  showModal(tr("Индексы INPX", "INPX indexes", "INPX индекстері"), source.name,
    `<div class="stack">
      ${scan_job ? `<div data-inpx-job="${esc(scan_job.id)}" data-inpx-active="true" data-source="${esc(id)}">${jobHTML(scan_job, false)}</div>` : ""}
      <div class="stack" role="group" aria-label="${esc(tr("Весь источник", "Entire source", "Бүкіл дереккөз"))}">
        ${grouped ? `<strong>${esc(tr("Весь источник", "Entire source", "Бүкіл дереккөз"))}</strong>` : ""}
        ${indexRows(items)}
        ${btn("source-inpx-setting", autoUpdate, "", "outline", `data-id="${esc(id)}" data-maintain="${!maintain_inpx}"`)}
      </div>
      ${grouped}${editor}
      ${btn("source-inpx", tr("Обновить статус", "Refresh status", "Күйді жаңарту"), "refresh", "outline", `data-id="${esc(id)}"`)}
    </div>`,
    canEditFolders ? (data, form) => withSourceINPXControls(form, async () => {
      const inpx_folders = data.get("inpx_folders").split(/\r?\n/).filter(Boolean);
      await api(path, { method: "PUT", body: { maintain_inpx, inpx_folders } });
      await showSourceINPX(id, form, false);
    }) : null, tr("Сохранить папки", "Save folders", "Қалталарды сақтау"), { cancelText: tr("Закрыть", "Close", "Жабу") });
  if (draft !== undefined) document.getElementById("modal-form").elements.inpx_folders.value = draft;
}
function sourceMenu(id, anchor) {
  const s = S.sources.find((x) => x.id === id);
  if (!s) return;
  showMenu(
    [
      {
        action: "edit-source",
        label: tr("Изменить источник", "Edit source", "Дереккөзді өзгерту"),
        icon: "edit",
        attrs: `data-id="${esc(id)}"`,
      },
      ...(s.inpx_access ? [{ action: "source-inpx", label: tr("Индексы INPX", "INPX indexes", "INPX индекстері"), icon: "download", attrs: `data-id="${esc(id)}"` }] : []),
      {
        action: "toggle-source",
        label: s.enabled
          ? tr("Отключить источник", "Disable source", "Дереккөзді өшіру")
          : tr("Включить источник", "Enable source", "Дереккөзді қосу"),
        icon: s.enabled ? "pause" : "play",
        attrs: `data-id="${esc(id)}"`,
      },
      { separator: true },
      {
        action: "remove-source",
        label: tr("Убрать из приложения", "Remove from application", "Қолданбадан алып тастау"),
        icon: "trash",
        danger: true,
        attrs: `data-id="${esc(id)}"`,
      },
    ],
    anchor,
  );
}
function collectionMenu(id, anchor) {
  showMenu(
    [
      ...(viewAvailable("text-search") ? [{ action: "search-collection", label: tr("Искать в текстах и заметках полки", "Search shelf text and notes", "Сөредегі мәтіндер мен жазбалардан іздеу"), icon: "search", attrs: `data-id="${esc(id)}"` }] : []),
      ...(studyNotesAvailable() && !S.collections.find((c) => c.id === id)?.query ? [{ action: "study-notes", label: tr("Учебные конспекты", "Study notes", "Оқу конспектілері"), icon: "notes", attrs: `data-id="${esc(id)}"` }] : []),
      {
        action: "edit-collection",
        label: tr("Изменить коллекцию", "Edit collection", "Жинақты өзгерту"),
        icon: "edit",
        attrs: `data-id="${esc(id)}"`,
      },
      {
        action: "delete-collection",
        label: tr("Удалить полку", "Delete shelf", "Сөрені жою"),
        icon: "trash",
        danger: true,
        attrs: `data-id="${esc(id)}"`,
      },
    ],
    anchor,
  );
}
function confirmAction(
  title,
  text,
  callback,
  label = tr("Продолжить", "Continue", "Жалғастыру"),
) {
  showModal(
    title,
    "",
    `<p class="description">${esc(text)}</p>`,
    async () => callback(),
    label,
  );
}
function saveDownload(file, name) {
  const url = URL.createObjectURL(file);
  clickDownload(url, name);
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}
function clickDownload(href, name) {
  const a = document.createElement("a");
  a.href = href;
  a.download = name;
  a.rel = "noopener";
  document.body.append(a);
  a.click();
  a.remove();
}
async function download(path, fetchFirst = false) {
  if (!authToken && !fetchFirst) {
    clickDownload("/api/v1" + path, "");
    return;
  }
  const response = await rawAPI("/api/v1" + path);
  const disposition = response.headers.get("content-disposition") || "";
  const match = disposition.match(/filename="?([^";]+)/i);
  const name = match?.[1] || "libreshelf-export." + (path.includes("markdown") ? "md" : path.includes("json") ? "json" : "bin");
  saveDownload(await response.blob(), name);
}
function commandPalette() {
  const actions = [
    ...[
      "library",
      "home",
      "reader",
      "notes",
      "text-search",
      "authors",
      "series",
      "collections",
      "stats",
      "sources",
      "jobs",
      "settings",
      "health",
      "metadata",
    ].filter(viewAvailable).map((view) => ({
      label: viewLabel(view),
      icon: {
        library: "book",
        home: "library",
        reader: "read",
        notes: "notes",
        "text-search": "search",
        authors: "user",
        series: "layers",
        collections: "collections",
        stats: "stats",
        sources: "folder",
        jobs: "refresh",
        settings: "settings",
        health: "info",
        metadata: "image",
      }[view],
      action: "navigate",
      attrs: `data-view="${view}"`,
    })),
    ...(!S.mobileAccess ? [{
      label: tr("Подключить коллекцию", "Connect collection", "Жинақты қосу"),
      icon: "plus",
      action: "add-source",
    },
    {
      label: tr("Импортировать файлы", "Import files", "Файлдарды импорттау"),
      icon: "download",
      action: "import-files",
    }] : []),
    {
      label: tr("Создать полку", "Create a shelf", "Сөре жасау"),
      icon: "collections",
      action: "new-collection",
    },
    ...(!S.filter.folder_id ? [{
      label: tr("Сохранить поиск в коллекцию", "Save search as collection", "Іздеуді жинақ ретінде сақтау"),
      icon: "filter",
      action: "save-search",
    }] : []),
    {
      label: tr("Горячие клавиши", "Keyboard shortcuts", "Пернетақта тіркесімдері"),
      icon: "key",
      action: "shortcuts",
    },
  ];
  showModal(
    tr("Куда отправимся?", "Where would you like to go?", "Қай бөлімге өтеміз?"),
    "",
    `<div class="searchbox" style="max-width:none;margin:0 0 12px">${icon("search")}<input id="command-search" type="search" placeholder="${esc(tr("Найти действие…", "Find an action…", "Әрекетті табу…"))}" aria-label="${esc(tr("Поиск действий", "Search commands", "Әрекеттерді іздеу"))}"><kbd class="keyhint">Esc</kbd></div><div class="command-list" id="command-list">${actions.map((a, i) => `<button class="command-item" type="button" data-command-index="${i}" data-action="${a.action}" ${a.attrs || ""}>${icon(a.icon)}<span>${esc(a.label)}</span></button>`).join("")}</div>`,
    null,
  );
  const inputEl = document.getElementById("command-search");
  inputEl.addEventListener("input", () => {
    const q = inputEl.value.toLowerCase();
    layer
      .querySelectorAll("[data-command-index]")
      .forEach(
        (el) =>
          (el.hidden = !actions[Number(el.dataset.commandIndex)].label
            .toLowerCase()
            .includes(q)),
      );
  });
  requestAnimationFrame(() => inputEl.focus());
}
function shortcutModal() {
  showModal(
    tr("Все действия под рукой", "Everything within reach", "Барлық әрекет қолжетімді"),
    tr(
      "На macOS используйте ⌘ вместо Ctrl.",
      "Use ⌘ instead of Ctrl on macOS.", "macOS жүйесінде Ctrl орнына ⌘ пайдаланыңыз.",
    ),
    `<div class="shortcuts">${[
      [tr("Командная палитра", "Command palette", "Пәрмендер тақтасы"), "Ctrl + K"],
      [tr("Поиск в текущем разделе", "Search this section", "Ағымдағы бөлімнен іздеу"), "Ctrl + F"],
      [tr("Глобальный поиск", "Search library", "Кітапханадан іздеу"), "Ctrl + Shift + F"],
      [tr("Переключить рабочую область", "Next workspace region", "Жұмыс аймағын ауыстыру"), "F6"],
      [tr("Открыть выбранную книгу", "Read selected book", "Таңдалған кітапты ашу"), "Enter"],
      [tr("Следующая / предыдущая глава", "Next / previous chapter", "Келесі / алдыңғы тарау"), "→ / ←"],
      [tr("Поставить закладку", "Add bookmark", "Бетбелгі қою"), "Ctrl + B"],
      [tr("Режим погружения", "Reading focus", "Оқуға ден қою режимі"), "F11"],
      [tr("Закрыть меню или диалог", "Close menu or dialog", "Мәзірді немесе диалогты жабу"), "Esc"],
      [
        tr("Множественный выбор книг", "Select multiple books", "Бірнеше кітап таңдау"),
        "Shift + click",
      ],
    ]
      .map(
        ([label, key]) =>
          `<span>${esc(label)}</span><kbd class="keyhint">${esc(key)}</kbd>`,
      )
      .join("")}</div>`,
    null,
  );
}
const audiobookFolderLabel = () => tr("Импортировать папку MP3", "Import MP3 folder", "MP3 қалтасын импорттау");
const audiobookFolderButton = () => S.audiobookFolder ? btn("import-audiobook-folder", audiobookFolderLabel(), "folder") : "";

function showAudiobookFolder() {
  if (!S.audiobookFolder) return;
  const scoped = S.audiobookFolder === "source";
  const sources = S.sources.filter((source) => source.enabled && source.kind === "files");
  const key = "audiobook-folder", endpoint = "/imports/audiobook-folder";
  const pathLabel = scoped ? tr("Подпапка MP3", "MP3 subfolder", "MP3 ішкі қалтасы") : tr("Путь к папке MP3", "MP3 folder path", "MP3 қалтасының жолы");
  const pathHint = scoped ? tr("Путь относительно источника. Пустое поле выбирает его корневую папку.", "Path relative to the source. Leave empty for its root folder.", "Дереккөзге қатысты жол. Өріс бос қалса, оның түбірлік қалтасы таңдалады.")
    : tr("Абсолютный путь на компьютере, где запущен Foliowake.", "Absolute path on the computer running Foliowake.", "Foliowake іске қосылған компьютердегі абсолютті жол.");
  if (scoped && !sources.length) {
    showModal(audiobookFolderLabel(), "", `<p>${esc(tr("Подключите файловый источник с аудиокнигами.", "Connect a file source containing audiobooks.", "Аудиокітаптары бар файлдық дереккөзді қосыңыз."))}</p>`, null);
    return;
  }
  let reviewed;
  showModal(audiobookFolderLabel(), "", `<div class="stack">
    ${scoped ? field(tr("Источник", "Source", "Дереккөз"), `<select name="source_id">${sources.map((source) => option(source.id, source.name)).join("")}</select>`) : ""}
    ${field(pathLabel, input("path", "", "text", scoped ? "" : "required"), pathHint)}
    ${field(tr("Плейлист", "Playlist", "Ойнату тізімі"), input("playlist", "", "text", 'placeholder="chapters.cue"'),
      tr("Необязательно. Укажите относительный путь к M3U, M3U8 или CUE внутри папки MP3.", "Optional. Enter a path to an M3U, M3U8 or CUE file inside the MP3 folder.", "Міндетті емес. MP3 қалтасындағы M3U, M3U8 немесе CUE файлына қатысты жолды көрсетіңіз."))}
    <p role="status" data-audiobook-status></p>
    <div data-audiobook-order></div>
    ${btn("confirm-audiobook-folder", tr("Импортировать аудиокнигу", "Import audiobook", "Аудиокітапты импорттау"), "download", "primary", "disabled")}
    </div>`, async (data, form) => {
      const payload = Object.fromEntries(data);
      resetPreview();
      status.textContent = tr("Проверяем дорожки…", "Checking the tracks…", "Дыбыс жолдары тексеріліп жатыр…");
      const signal = abort(key);
      try {
        const { preview } = await api(endpoint, { method: "POST", body: payload, signal });
        if (!form.isConnected || signal.aborted) return;
        reviewed = { ...payload, confirmation: preview.confirmation };
        const order = {
          filename: tr("По названиям файлов", "By filename", "Файл атаулары бойынша"),
          tags: tr("По номерам дисков и дорожек", "By disc and track numbers", "Диск пен дыбыс жолдарының нөмірлері бойынша"),
          playlist: tr("По плейлисту", "From playlist", "Ойнату тізімі бойынша"),
          cue: tr("По разметке CUE", "From CUE sheet", "CUE белгіленімі бойынша"),
        };
        output.innerHTML = `<h3>${esc(preview.title)}</h3>
          <p>${esc(order[preview.order] || "")}</p>
          <ol aria-label="${esc(tr("Порядок дорожек", "Track order", "Дыбыс жолдарының реті"))}">${preview.tracks.map(({ path }) => `<li>${esc(path)}</li>`).join("")}</ol>
          ${preview.chapters?.length ? `<ol aria-label="${esc(tr("Главы", "Chapters", "Тараулар"))}">${preview.chapters.map((chapter) => {
            const millis = chapter.start_ms % 1000;
            const seconds = audiobookDuration(chapter.start_ms - millis) || "0:00";
            const time = seconds + (millis ? "." + String(millis).padStart(3, "0") : "");
            return `<li>${esc(chapter.title)} · ${esc(tr("Дорожка", "Track", "Дыбыс жолы"))} ${n(chapter.track + 1)} · ${time}</li>`;
          }).join("")}</ol>` : ""}`;
        confirm.disabled = false;
      } catch (error) {
        if (!signal.aborted) throw error;
      } finally {
        if (!signal.aborted) status.textContent = "";
      }
    }, tr("Показать порядок", "Preview order", "Ретін көрсету"), { keepOpen: true, onCancel: () => controllers.get(key)?.abort() });

  const form = layer.querySelector("form");
  const status = form.querySelector("[data-audiobook-status]");
  const output = form.querySelector("[data-audiobook-order]");
  const confirm = form.querySelector('[data-action="confirm-audiobook-folder"]');
  const fields = [...form.querySelectorAll("input, select, [type=submit]")];
  function resetPreview() {
    reviewed = null;
    confirm.disabled = true;
    output.replaceChildren();
  }
  form.addEventListener("input", () => {
    controllers.get(key)?.abort();
    resetPreview();
    status.textContent = "";
  });
  confirm.addEventListener("click", async () => {
    if (!reviewed) return;
    const signal = abort(key), startingView = S.view;
    confirm.disabled = true;
    for (const field of fields) field.disabled = true;
    status.textContent = tr("Копируем аудиокнигу…", "Importing the audiobook…", "Аудиокітап көшіріліп жатыр…");
    try {
      const { book } = await api(endpoint, { method: "POST", body: reviewed, signal });
      if (!form.isConnected || signal.aborted) return;
      closeModal(false);
      receiveImportedBook(book, startingView);
      fire(refreshOverview());
      if (S.view === "library") fire(loadBooks({ reset: true }));
    } catch (error) {
      if (!signal.aborted) {
        resetPreview();
        status.textContent = error.message;
      }
    } finally {
      for (const field of fields) field.disabled = false;
    }
  });
}

function filePicker() {
  const picker = document.createElement("input");
  picker.type = "file";
  picker.multiple = true;
  picker.accept = ".fb2,.epub,.mobi,.azw,.prc,.azw3,.kf8,.pdf,.djvu,.djv,.cbr,.cbz,.txt,.text,.mp3,.m4b,.zip,.inpx";
  picker.style.display = "none";
  document.body.append(picker);
  picker.addEventListener(
    "change",
    () => {
      fire(importFiles([...picker.files]));
      picker.remove();
    },
    { once: true },
  );
  picker.click();
}
async function importFiles(files) {
  if (!files.length) return;
  const importView = S.view;
  const data = new FormData();
  for (const file of files) data.append("files", file, file.name);
  const standalone = files.every((file) => /\.(fb2|epub|mobi|azw|prc|azw3|kf8|pdf|cbr|cbz|txt|text|mp3|m4b)$/i.test(file.name));
  const copying = toast(tr("Копируем файлы в библиотеку…", "Importing your files…", "Файлдар кітапханаға импортталып жатыр…"));
  let result;
  try {
    result = await api(standalone ? "/imports/books" : "/imports", {
      method: "POST",
      body: data,
      signal: abort("upload"),
    });
  } finally {
    copying.remove();
  }
  if (standalone) {
    for (const problem of result.problems || []) toast(problem, "error");
    const item = result.items?.[0];
    if (item) {
      receiveImportedBook(item, importView);
      if (S.view === importView && !item.duplicate) {
        toast(tr("Книги добавлены", "Books added", "Кітаптар қосылды"), "success", () => showSourceBooks(item.source_id),
          tr("Показать импорт", "Show imported files", "Импортталған файлдарды көрсету")).dataset.importView = importView;
      }
    }
    fire(refreshOverview());
    fire(loadJobs());
    if (S.view === "library") await loadBooks({ reset: true });
    return result;
  }
  if (result.pending_scans?.length) {
    for (const pending of result.pending_scans) S.pendingScans.set(pending.source_id, pending.error);
    await navigate("sources");
    toast(tr("Файлы сохранены. Повторите сканирование отмеченных источников.", "Files are safely copied. Retry scanning the marked sources.", "Файлдар сақталды. Белгіленген дереккөздерді қайта индекстеңіз."), "error");
    return result;
  }
  if (S.view === importView)
    toast(
      tr(
        "Файлы приняты. Индексация выполняется в фоне.",
        "Files received. Indexing continues in the background.",
        "Файлдар қабылданды. Индекстеу фондық режимде жалғасады.",
      ),
      "success",
      () => showImportedSources(result.sources || [result.source].filter(Boolean)),
      tr("Показать импорт", "Show imported files", "Импортталған файлдарды көрсету"),
    ).dataset.importView = importView;
  await refreshOverview();
  await loadJobs();
  if (S.view === "library") await loadBooks({ reset: true });
  return result;
}

let importPreview = null;

function importPreviewActions(book, item) {
  const pending = item.metadata_job && !S.jobs.some((job) => job.id === item.metadata_job && ["completed", "failed", "cancelled"].includes(job.state));
  const notice = item.duplicate ? tr("Книга уже есть в библиотеке.", "This book is already in your library.", "Бұл кітап кітапханаңызда бар.")
    : pending ? tr("Ищем недостающие сведения…", "Looking for missing details…", "Жетіспейтін мәліметтер ізделіп жатыр…")
      : tr("Книга добавлена в библиотеку.", "Book added to the library.", "Кітап кітапханаға қосылды.");
  const id = `data-id="${esc(book.id)}"`;
  const status = `<p role="status">${esc(notice)}</p>${item.warning ? `<p class="muted">${esc(item.warning)}</p>` : ""}`;
  if (S.mobileAccess) return status;
  return `${status}<div class="row wrap">${!book.metadata?.description?.trim() ? btn("edit-book-metadata", tr("Дополнить вручную", "Edit manually", "Қолмен өңдеу"), "edit", "small outline", id) : ""}${!book.cover_source ? btn("import-cover", tr("Загрузить обложку", "Upload cover", "Мұқабаны жүктеу"), "image", "small outline", id) : ""}</div>`;
}

function receiveImportedBook(item, startingView) {
  if (S.view !== startingView) return;
  if (S.view !== "library") return showImportPreview(item);
  importPreview = item;
  controllers.get("select")?.abort();
  controllers.get("inspect-notes")?.abort();
  androidInspection = androidClient && item.device_book ? { id: item.id, account: androidSearchAccount(), book: item } : null;
  S.selected = item;
  S.selectedAnnotations = [];
  S.inspector = true;
  trackMobileInspector();
  render();
}

function showImportPreview(item) {
  importPreview = item;
  const destination = item.device_book
    ? tr("Сохранено на устройстве. Книга синхронизируется при подключении к домашнему серверу.", "Saved on this device. The book will sync when the home server is reachable.", "Осы құрылғыда сақталды. Үй сервері қолжетімді болғанда кітап синхрондалады.") : null;
  showModal(tr("Предпросмотр книги", "Book preview", "Кітапты алдын ала қарау"), destination,
    `<div class="inspect-hero" data-import-preview="${esc(item.id)}"><img class="inspect-cover" src="${cover(item)}" alt=""><div class="grow"><h3>${esc(bookTitle(item))}</h3><p>${esc(bookAuthors(item))}</p>${importPreviewActions(item, item)}${item.metadata?.description ? `<p>${esc(item.metadata.description)}</p>` : ""}</div></div>`,
    async () => openBook(item.id), tr("Читать", "Read", "Оқу"));
}

async function refreshImportedBook() {
  const item = importPreview;
  if (!item?.metadata_job || !S.jobs.some((job) => job.id === item.metadata_job && ["completed", "failed", "cancelled"].includes(job.state))) return;
  const updated = await api(`/books/${encodeURIComponent(item.id)}`);
  if (importPreview !== item) return;
  importPreview = { ...item, ...updated, metadata_job: "" };
  replaceBook(updated);
  if (S.view === "library" && S.selected?.id === item.id) updateInspector();
  const preview = layer.querySelector("[data-import-preview]");
  if (preview?.dataset.importPreview === item.id) showImportPreview(importPreview);
}

function pickImportCover(id) {
  const picker = document.createElement("input");
  picker.type = "file";
  picker.accept = "image/png,image/jpeg,image/gif";
  picker.addEventListener("change", () => {
    const file = picker.files[0];
    if (file) fire((async () => {
      const updated = await api(`/books/${encodeURIComponent(id)}/metadata/cover`, { method: "PUT", body: file });
      replaceBook(updated);
      if (importPreview?.id === id && layer.querySelector("[data-import-preview]"))
        showImportPreview({ ...importPreview, ...updated });
      else render();
      toast(tr("Обложка обновлена", "Cover updated", "Мұқаба жаңартылды"));
    })());
  }, { once: true });
  picker.click();
}
function showImportedSources(sources) {
  if (sources.length === 1) return showSourceBooks(sources[0].id);
  if (!sources.length) return navigate("sources");
  showModal(tr("Импортированные источники", "Imported sources", "Импортталған дереккөздер"), null, `<div class="stack">${sources.map((source) =>
    btn("show-source-books", source.name, "folder", "outline", `data-id="${esc(source.id)}"`)
  ).join("")}</div>`, null);
}
function showSourceBooks(id) {
  return openCatalogScope({ source_id: id, language: [], availability: "" });
}
function applyCatalogFilter() {
  if (S.view === "library") return loadBooks({ reset: true, interactive: true });
  controllers.get("books")?.abort();
  S.loading = false;
  S.filter.offset = 0;
  S.selectedIDs.clear();
  catalogDirty = true;
  libraryScroll = 0;
  return navigate("library");
}

// Команды интерфейса маршрутизируются централизованно и используют тот же HTTP-контракт.
async function action(name, el, event) {
  if (!actionAvailable(name)) return;
  const id = el?.dataset?.id;
  if (el?.getAttribute("aria-disabled") === "true" && el.closest("[data-discovery-lane], .collection-card")) return;
  switch (name) {
    case "android-import-status":
      S.settingsGroup = "server";
      return navigate("settings");
    case "navigate":
      if (mobileNavigation() && el.dataset.view === "library" && S.view === "library" && S.inspector)
        return closeInspector();
      return navigate(el.dataset.view);
    case "modal-close":
      return closeModal();
    case "command":
      return commandPalette();
    case "shortcuts":
      return shortcutModal();
    case "report-crash":
      return showCrashReport();
    case "toggle-sidebar":
      if (!S.sidebar) {
        if (androidClient && (selectFacetScope() || S.filter.device)) fire(refreshFacets());
        document.querySelector(".sidebar").outerHTML = sidebar();
      }
      setSidebar(!S.sidebar);
      if (S.sidebar) {
        fire(refreshAllBooksCount());
        if (S.facets.total == null) fire(refreshOverview());
      }
      return;
    case "retry-facets":
      return refreshFacets();
    case "quick-theme":
      return toggleQuickTheme();
    case "close-inspector":
      return closeInspector();
    case "retry":
      await bootstrap();
      return;
    case "refresh-library":
      clearFailedImages();
      return loadBooks({ interactive: true });
    case "catalog-actions":
      return catalogActions(el);
    case "clear-reading-list":
      return clearReadingList();
    case "catalog-scale":
      return setCatalogScaleOpen(el.getAttribute("aria-expanded") !== "true", true);
    case "download-apk":
      if (androidAPKAvailable) location.assign("/downloads/libreshelf.apk");
      return;
    case "table-columns":
      return columnsForm();
    case "saved-views":
      return viewsForm();
    case "apply-view": {
      const view = S.config.library.views?.[el.dataset.name];
      if (!view) return;
      S.config.library.view = view.layout;
      S.config.library.table_columns = view.columns;
      S.config.appearance.density = view.density;
      S.filter.sort = view.sort;
      closeModal();
      return loadBooks();
    }
    case "delete-view": {
      const fresh = await api("/settings");
      delete (fresh.library.views || {})[el.dataset.name];
      const saved = await api("/settings", { method: "PUT", body: fresh });
      S.config.library.views = saved.library.views;
      S.settingsDraft = null;
      return viewsForm();
    }
    case "widgets":
      return widgetsForm();
    case "refresh-home":
      return loadHome(el.dataset.section, el.dataset.scope);
    case "refresh-overview":
      return refreshOverview();
    case "refresh-jobs":
      return loadJobs();
    case "text-search-retry":
      return loadTextSearch();
    case "text-search-page":
      S.textSearch.offset += Number(el.dataset.delta) * textSearchPageSize;
      return loadTextSearch();
    case "text-search-open": {
      const hit = S.textSearch.items[Number(el.dataset.index)];
      if (hit) return openBook(hit.book_id, hit);
      return;
    }
    case "text-index":
      await api("/text-index", { method: "POST", body: { source_id: S.textSearch.source, collection_id: S.textSearch.collection } });
      return loadJobs();
    case "directory-retry":
      return loadDirectory(S.view);
    case "directory-toggle-language":
      S[S.view].allLanguages = !S[S.view].allLanguages;
      S[S.view].offset = 0;
      return loadDirectory(S.view);
    case "directory-page":
      S[S.view].offset += Number(el.dataset.delta) * directoryPageSize;
      return loadDirectory(S.view);
    case "directory-author-series":
      S.series.author = S.authors.items[Number(el.dataset.index)]?.name || "";
      S.series.offset = 0;
      return navigate("series");
    case "directory-all-series":
      S.series.author = "";
      S.series.offset = 0;
      return loadDirectory("series");
    case "directory-open": {
      const view = S.view;
      const item = S[view].items[Number(el.dataset.index)];
      if (view === "series" && item) return openSeriesOrder({ name: item.name, author: item.author || "", language: item.language || "",
        group: item.series_group, volume: item.volume, publisher: item.publisher, device: androidClient && !S.android?.online });
      if (item) return openDirectoryBooks(view, item);
      return;
    }
    case "open-series-order":
      return openSeriesOrder({ name: el.dataset.series, author: el.dataset.author || "", language: el.dataset.language || "",
        group: el.dataset.seriesGroup, volume: el.dataset.volume, publisher: el.dataset.publisher,
        allAuthors: el.dataset.allAuthors === "true", device: androidClient && el.dataset.discoveryDevice === "true" });
    case "series-order-authors": {
      const { scope } = S.seriesOrder;
      return openSeriesOrder({ ...scope, allAuthors: !scope.allAuthors });
    }
    case "series-order-page":
      return loadSeriesOrder(Math.max(0, S.seriesOrder.offset + Number(el.dataset.delta) * seriesOrderPageSize));
    case "series-order-library": {
      const { scope } = S.seriesOrder;
      return openCatalogScope({ language: [], series: scope.name, series_group: scope.group,
        series_author: scope.allAuthors || isComicSeriesGroup(scope.group) ? undefined : scope.author,
        series_language: scope.language, sort: "series", ...(scope.device ? { device: true } : {}) });
    }
    case "series-next": {
      const { next } = await api(`/books/${encodeURIComponent(id || S.selected.id)}/series/next`);
      if (next) return openBook(next.id);
      return toast(tr("В каталоге нет следующей книги этой серии", "There is no next book in this series in the catalog", "Бұл серияның келесі кітабы каталогта жоқ"));
    }
    case "catalog-view":
      S.config.library.view = el.dataset.view;
      localStorage.setItem("libreshelf.view", el.dataset.view);
      return render();
    case "previous-page":
      S.filter.offset = Math.max(0, S.filter.offset - S.filter.limit);
      libraryScroll = 0;
      return loadBooks({ interactive: true });
    case "next-page":
      if (S.filter.offset + S.filter.limit < visibleCatalogPage().total) {
        S.filter.offset += S.filter.limit;
        libraryScroll = 0;
        return loadBooks({ interactive: true });
      }
      return;
    case "search-group-page": {
      const search = androidLibrarySearch;
      const group = search?.groups.find(({ id }) => id === el.dataset.searchTarget);
      if (group && (group.id === "device" || serverVisible())) {
        fire(fetchAndroidSearchGroup(search, group, Math.max(0, group.offset + Number(el.dataset.delta) * group.limit)));
        render({ keepScroll: true });
      }
      return;
    }
    case "library-section":
      S.librarySection = el.dataset.section;
      delete S.filter.device;
      delete S.filter.status;
      delete S.filter.favorite;
      delete S.filter.source_id;
      delete S.filter.folder_id;
      delete S.filter.collection_id;
      delete S.filter.availability;
      S.filter.sort = "added";
      if (["reading", "planned", "finished"].includes(S.librarySection))
        S.filter.status = S.librarySection;
      if (S.librarySection === "favorites") S.filter.favorite = true;
      if (androidClient && S.librarySection === "device") {
        S.filter.device = true;
        S.filter.language = [];
      }
      if (S.sidebar) setSidebar(false, true);
      return applyCatalogFilter();
    case "filter-source": {
      const folder = el.dataset.folder || "";
      const selected = S.filter.source_id === id && (S.filter.folder_id || "") === folder;
      S.filter.source_id = selected ? "" : id;
      S.filter.folder_id = selected ? "" : folder;
      S.librarySection = "all";
      if (S.sidebar) setSidebar(false, true);
      return applyCatalogFilter();
    }
    case "show-source-books":
      closeModal();
      return showSourceBooks(id);
    case "remove-filter": {
      const k = el.dataset.key;
      if (["language", "format", "genre"].includes(k))
        S.filter[k] = (S.filter[k] || []).filter((v) => v !== el.dataset.value);
      else delete S.filter[k];
      if (k === "source_id") delete S.filter.folder_id;
      if (k === "series") {
        delete S.filter.series_group;
        delete S.filter.series_author;
        delete S.filter.series_language;
      }
      return loadBooks({ reset: true });
    }
    case "reset-filters":
    case "clear-search": {
      const q = name === "clear-search" ? "" : S.filter.q;
      S.filter = {
        q,
        ...libraryPreferences(S.config.library),
        format: [],
        genre: [],
        sort: "added",
        limit: pageSize(),
        offset: 0,
      };
      S.librarySection = "all";
      return loadBooks({ reset: true });
    }
    case "all-languages":
      S.filter.language = [];
      return loadBooks({ reset: true });
    case "filters":
      if (S.sidebar) setSidebar(false);
      return filterForm(el.id === "catalog-filters" ? el : document.activeElement);
    case "advanced-filter":
      return advancedFilterForm(el.id === "catalog-advanced-filter" ? el : undefined);
    case "search-series": {
      if (S.selected?.metadata?.series) {
        const scope = seriesScope(S.selected);
        return openDirectoryBooks("series", { ...scope, series_group: scope.group });
      }
      return;
    }
    case "open-book": {
      let localCopy = el.dataset.deviceCopy === "true";
      const inspection = androidInspection;
      if (inspection && inspection.id === id && el.closest(".inspect-actions")) {
        if (inspection.pending) await inspection.pending;
        if (inspection !== androidInspection || !S.inspector) return;
        localCopy = !!inspectorDeviceBook();
      }
      if (localCopy) return openBook(id, undefined, true, 0, { localCopy });
      if (el.closest(".cover-hover") && (event?.pointerType === "touch" || touchLayout()))
        return selectBook(id || S.selected?.id);
      return openBook(id || S.selected?.id);
    }
    case "inspect-book": {
      const local = el.classList.contains("recommendation-book") && el.dataset.deviceCopy === "true"
        ? androidRecommendations?.device?.items.find(({ book }) => book.id === id)?.book : null;
      return selectBook(id || S.selected?.id, true, local);
    }
    case "reading-recommendations-retry":
      return loadAndroidRecommendationGroup(el.dataset.scope);
    case "cancel-open":
      return navigate("library");
    case "favorite": {
      const b = visibleBookState(S.books.find((b) => b.id === id) || S.selected);
      if (b) return changeBookState(b.id, { favorite: !b.state?.favorite });
      return;
    }
    case "rate":
      if (S.selected) {
        const rating = Number(el.dataset.rating);
        return changeBookState(S.selected.id, {
          rating: visibleBookState(S.selected).state?.rating === rating ? 0 : rating,
        });
      }
      return;
    case "set-book-status": {
      const book = visibleBookState(S.books.find((b) => b.id === id) || S.selected);
      if (el.dataset.status === "unread" && book?.state?.status === "reading")
        return changeReadingList([id], "unread");
      return changeBookState(id, { status: el.dataset.status });
    }
    case "book-menu":
      return bookMenu(id || S.selected?.id, el);
    case "source-menu":
      return sourceMenu(id, el);
    case "collection-menu":
      return collectionMenu(id, el);
    case "study-notes":
      return showStudyNotes(id);
    case "study-note-edit":
      return showStudyNoteEditor(id, el.dataset.note, el);
    case "study-note-source": {
      const form = el.closest("form"), editor = form?.studyNote;
      if (!editor || editor.profile !== studyNotesAccount()) return;
      const note = editor.note;
      if (form.elements.title.value !== note.title || form.elements.body.value !== note.body || form.elements.citation?.value.trim()) {
        return toast(tr("Сохраните изменения, прежде чем открыть источник", "Save changes before opening the source", "Дереккөзді ашпас бұрын өзгерістерді сақтаңыз"), "error");
      }
      closeModal();
      return openAnnotationLink(id);
    }
    case "study-note-markdown": {
      if (el.closest("form")?.studyNote?.profile !== studyNotesAccount()) return;
      if (androidClient) {
        const query = new URLSearchParams({ format: "study-markdown", collection_id: id, note_id: el.dataset.note });
        return api("/android/notes-export?" + query, { method: "POST", reauthenticate: false });
      }
      const query = new URLSearchParams();
      const base = annotationBrowserBase();
      if (base) query.set("annotation_base", base);
      return download(studyNotesPath(id, el.dataset.note) + "/markdown?" + query);
    }
    case "book-location": {
      const b =
        S.books.find((b) => b.id === id) ||
        S.selected ||
        (await api("/books/" + encodeURIComponent(id)));
      showModal(
        tr("Расположение книги", "Book location", "Кітаптың орналасқан жері"),
        bookTitle(b),
        `<div class="stack">${Object.entries(b.location || {})
          .filter(([, v]) => v)
          .map(([k, v]) =>
            field(k, `<textarea readonly rows="2">${esc(v)}</textarea>`),
          )
          .join("")}</div>`,
        null,
      );
      return;
    }
    case "save-audiobook-offline":
      if (S.selected?.id === id && S.android?.audiobook_downloads) showAudiobookDownload(S.selected);
      return;
    case "download-book":
      download(`/books/${encodeURIComponent(id || S.selected.id)}/download`);
      return;
    case "edit-metadata":
      return editMetadata(S.selected?.id);
    case "text-encoding":
      return textEncodingForm(id);
    case "metadata-history":
      return showMetadataHistory(id);
    case "undo-metadata": {
      const book = await api(`/books/${encodeURIComponent(id)}/metadata/history/${encodeURIComponent(el.dataset.revision)}/undo`, { method: "POST", body: {} });
      replaceBook(book);
      render();
      if (S.view === "library") fire(loadBooks({ background: true }));
      await showMetadataHistory(id);
      fire(refreshOverview());
      return;
    }
    case "edit-book-metadata":
      return editMetadata(id, el.hasAttribute("data-source-preview") ? el : null);
    case "book-excerpt":
      return showBookExcerpt(id);
    case "book-copies":
      return showBookCopies(id);
    case "copy-visibility": {
      const hidden = el.dataset.hidden === "true";
      await api(`/books/${encodeURIComponent(id)}/copies/visibility`, { method: "PUT", body: { hidden } });
      toast(hidden ? tr("Копия скрыта", "Copy hidden", "Көшірме жасырылды") : tr("Книга возвращена в библиотеку", "Book restored to the library", "Кітап кітапханаға қайтарылды"));
      await loadBooks({ reset: true, background: true });
      fire(refreshFacets());
      if (el.dataset.origin && el.isConnected) await showBookCopies(el.dataset.origin);
      return;
    }
    case "inspect-copy":
      closeModal();
      return selectBook(id);
    case "metadata-page":
      return loadMetadataBooks(S.metadataPage.offset + Number(el.dataset.delta || 0) * metadataPageSize);
    case "metadata-candidates":
      return findMetadata(id || S.selected?.id);
    case "metadata-candidate":
      return previewCandidate(Number(el.dataset.index));
    case "metadata-network":
      closeModal();
      S.settingsGroup = "network";
      return navigate("settings");
    case "metadata-results":
      return showMetadataCandidates();
    case "edit-annotation":
      return editAnnotation(id);
    case "edit-review-card":
      return editReviewCard(id);
    case "review-queue":
      return showReviewQueue();
    case "review-reveal":
      if (reviewQueue?.profile !== reviewAccount()) return;
      reviewQueue.revealed = true;
      return paintReviewQueue(reviewQueue, true);
    case "review-grade":
      return gradeReviewCard(el.dataset.remembered === "true");
    case "review-source": {
      const id = reviewQueue?.profile === reviewAccount() && reviewQueue.cards[0]?.id;
      if (!id) return;
      closeModal();
      return openAnnotationLink(id);
    }
    case "export-review-cards": {
      if (reviewQueue?.profile !== reviewAccount()) return;
      const query = new URLSearchParams(reviewQueue.filters);
      query.set("format", "tsv");
      const base = annotationBrowserBase();
      if (base) query.set("annotation_base", base);
      if (androidClient) {
        query.set("notes_scope", el.dataset.scope);
        return api("/android/notes-export?" + query, { method: "POST", reauthenticate: false });
      }
      return download("/annotations/export?" + query);
    }
    case "filter-note-tag":
      S.notesQuery = "";
      S.notesKind = "";
      S.notesTag = el.dataset.tag;
      return navigate("notes");
    case "enrich-book":
      await api(`/books/${encodeURIComponent(id || S.selected.id)}/enrich`, {
        method: "POST",
        body: {},
      });
      toast(
        tr(
          "Извлечение метаданных добавлено в очередь",
          "Metadata extraction queued", "Метадеректерді шығарып алу кезекке қосылды",
        ),
      );
      return loadJobs();
    case "enrich-all":
      await api("/maintenance/enrich", {
        method: "POST",
        body: { limit: 100 },
      });
      toast(tr("Извлечение запущено", "Extraction started", "Шығарып алу басталды"));
      return loadJobs();
    case "add-source":
      return sourceForm();
    case "import-audiobook-folder":
      return showAudiobookFolder();
    case "import-files":
      return filePicker();
    case "import-cover":
      return pickImportCover(id);
    case "backup-save":
      return download("/backup");
    case "backup-restore":
      return restoreBackupForm();
    case "edit-source":
      return sourceForm(S.sources.find((s) => s.id === id));
    case "source-comic-aliases":
      return sourceComicAliasesForm(S.sources.find((source) => source.id === id));
    case "scan-source-comic-aliases": {
      const source = S.sources.find((source) => source.id === id);
      const form = el.closest("form");
      if (!source?.comic_alias_access || !form) return;
      const draft = parseComicAliasLines(new FormData(form).get("comic_series_aliases"));
      if (comicAliasLines(draft) !== comicAliasLines(source.comic_series_aliases || []))
        throw new Error(tr("Сохраните варианты серий перед обновлением.", "Save the series aliases before scanning.", "Жаңартпас бұрын серия атауларының нұсқаларын сақтаңыз."));
      el.disabled = true;
      try {
        await startScan(id, "comic-aliases/scan");
        if (form.isConnected) closeModal(false);
      } finally {
        el.disabled = false;
      }
      return;
    }
    case "source-inpx":
      return withSourceINPXControls(el.form, () => showSourceINPX(id, el.form));
    case "source-inpx-setting": {
      const source = S.sources.find((source) => source.id === id);
      if (!source?.inpx_access) return;
      return withSourceINPXControls(el.form, async () => {
        const saved = await api(`/sources/${encodeURIComponent(id)}/inpx`, {
          method: "PUT", body: { maintain_inpx: el.dataset.maintain === "true" },
        });
        source.maintain_inpx = saved.maintain_inpx;
        return showSourceINPX(id, el.form);
      });
    }
    case "enrich-inpx-folder":
    case "cancel-inpx-enrichment": {
      if (!S.sources.find((source) => source.id === id)?.inpx_access) return;
      const path = `/sources/${encodeURIComponent(id)}/inpx/folders/${encodeURIComponent(el.dataset.folder)}/enrich`;
      const form = el.form;
      return withSourceINPXControls(form, async () => {
        if (name === "cancel-inpx-enrichment") await api(`${path}?job_id=${encodeURIComponent(el.dataset.job)}`, { method: "DELETE" });
        else await api(path, { method: "POST", body: {} });
        await showSourceINPX(id, form);
      });
    }
    case "download-inpx": {
      const kind = el.dataset.kind;
      if (kind !== "books" && kind !== "comics") return;
      const path = id ? `/sources/${encodeURIComponent(id)}/inpx` : "/profile/inpx";
      const folder = id && el.dataset.folder ? `?folder=${encodeURIComponent(el.dataset.folder)}` : "";
      return download(`${path}/${kind}${folder}`, !id);
    }
    case "scan-source":
      return startScan(id);
    case "scan-all":
      await api("/maintenance/scan", { method: "POST", body: {} });
      toast(tr("Обновление источников запущено", "Source scanning started", "Дереккөздерді индекстеу басталды"));
      return loadJobs();
    case "toggle-source": {
      const s = S.sources.find((s) => s.id === id);
      await api("/sources/" + encodeURIComponent(id), {
        method: "PUT",
        body: { ...s, enabled: !s.enabled },
      });
      return refreshOverview();
    }
    case "remove-source":
      return confirmAction(
        tr("Убрать источник?", "Remove this source?", "Дереккөз алып тасталсын ба?"),
        tr(
          "Источник исчезнет из настроек. Оригиналы книг, прогресс и заметки не удаляются.",
          "The source will be removed from settings. Original books, reading progress, and notes are preserved.", "Дереккөз баптаулардан алынады. Кітаптардың түпнұсқалары, оқу барысы және жазбалар сақталады.",
        ),
        async () => {
          await api("/sources/" + encodeURIComponent(id), { method: "DELETE" });
          await refreshOverview();
          toast(tr("Источник отключён", "Source removed", "Дереккөз ажыратылды"));
        },
        tr("Убрать источник", "Remove source", "Дереккөзді алып тастау"),
      );
    case "pause-job":
    case "resume-job":
    case "cancel-job":
      await api(`/jobs/${encodeURIComponent(id)}/${name.split("-")[0]}`, {
        method: "POST",
        body: {},
      });
      return loadJobs();
    case "demo":
      await api("/demo", { method: "POST", body: {} });
      toast(
        tr(
          "Демонстрационная библиотека создаётся",
          "Creating the demo library", "Үлгі кітапхана жасалып жатыр",
        ),
      );
      await refreshOverview();
      await loadJobs();
      return loadBooks({ reset: true });
    case "new-collection":
      return collectionForm();
    case "toggle-home-shelf": {
      const config = await api("/settings");
      const pinned = new Set(config.library.pinned_shelves || []);
      if (pinned.has(id)) pinned.delete(id);
      else pinned.add(id);
      config.library.pinned_shelves = [...pinned];
      S.config = await api("/settings", { method: "PUT", body: config });
      S.settingsDraft = null;
      render();
      return;
    }
    case "edit-collection":
      return collectionForm(S.collections.find((c) => c.id === id));
    case "save-search":
      if (S.filter.folder_id) return;
      return collectionForm({ query: queryString(S.filter, false) });
    case "open-collection":
      return openSavedCollection(S.collections.find((c) => c.id === id));
    case "search-collection":
      return selectTextSearchScope("", id);
    case "delete-collection":
      return confirmAction(
        tr("Удалить полку?", "Delete this shelf?", "Сөре жойылсын ба?"),
        tr(
          "Книги останутся в библиотеке. Конспекты этой полки будут удалены вместе с ней.",
          "Your books stay in the library. Study notes on this shelf are removed with it.", "Кітаптар кітапханада қалады. Осы сөренің конспектілері сөремен бірге жойылады.",
        ),
        () => {
          closeModal(false);
          fire(removeCollection(id));
        },
        tr("Удалить полку", "Delete shelf", "Сөрені жою"),
      );
    case "add-to-collection":
      return addToCollection([id || S.selected?.id].filter(Boolean));
    case "bulk-collection":
      return addToCollection([...S.selectedIDs]);
    case "clear-selection":
      S.selectedIDs.clear();
      return render();
    case "bulk-favorite": {
      const ids = [...S.selectedIDs];
      return confirmAction(
        tr("Добавить выбранные книги в избранное?", "Add selected books to favorites?", "Таңдалған кітаптар таңдаулыларға қосылсын ба?"),
        `${tr("Будет изменён признак избранного у выбранных книг", "The favorite flag will be updated on selected books", "Таңдалған кітаптардың таңдаулылар белгісі өзгереді")} (${n(ids.length)}).`,
        async () => {
          const failures = [];
          for (const bookID of ids) {
            try {
              if (await writeBookState(bookID, { favorite: true })) S.selectedIDs.delete(bookID);
            } catch (e) {
              failures.push(e.message);
            }
          }
          render();
          refreshBookState();
          toast(
            `${tr("Добавлено в избранное: ", "Added to favorites: ", "Таңдаулыларға қосылды: ")}${ids.length - failures.length}/${ids.length}${failures.length ? " · " + failures[0] : ""}`,
            failures.length ? "error" : "success",
          );
        },
        tr("Добавить в избранное", "Add to favorites", "Таңдаулыларға қосу"),
      );
    }
    case "reload-device-notes":
      return loadAndroidNotes("device");
    case "reload-server-notes":
      return loadAndroidNotes("server");
    case "delete-annotation":
      return confirmAction(
        tr("Удалить запись?", "Delete this annotation?", "Осы жазбаны жою керек пе?"),
        tr(
          "Текст книги не изменится. Заметка, цитата или закладка будет удалена.",
          "The book text stays unchanged. This note, highlight, or bookmark will be removed.",
          "Кітап мәтіні сақталады. Жазба, белгіленген үзінді немесе бетбелгі жойылады.",
        ),
        async () => {
          await api("/annotations/" + encodeURIComponent(id), {
            method: "DELETE",
          });
          if (S.view === "reader") await loadReaderAnnotations();
          else if (S.view === "library") await selectBook(S.selected.id);
          else {
            await loadAnnotations();
            if (S.reader?.annotations.some((note) => note.id === id && (note.position?.region || note.position?.ink))) await loadReaderAnnotations();
          }
        },
        tr("Удалить", "Delete", "Жою"),
      );
    case "copy-annotation-link":
      return copyAnnotationLink(id);
    case "copy-annotation-quote":
      return copyAnnotationQuote(id);
    case "open-annotation-link":
      return annotationLinkForm();
    case "goto-annotation": {
      const annotation =
        S.annotations.find((a) => a.id === id) ||
        S.selectedAnnotations.find((a) => a.id === id) ||
        S.textSearch.notes.find((a) => a.id === id) ||
        S.reader?.annotations.find((a) => a.id === id);
      if (!annotation) return;
      const r = S.reader, view = S.view;
      if (!r?.session || r.book.id !== annotation.book_id)
        return openBook(annotation.book_id, annotation);
      const location = await locateAnnotation(r.session, annotation, abort("annotation-location"));
      if (S.reader !== r || S.view !== view) return;
      if (location.status === "unresolved" && (annotation.position?.region || annotation.position?.ink)) return unavailablePDFMark();
      const region = location.position.region;
      const geometry = region || location.position.ink;
      if (geometry && !hasCapability(r.session, "page_rendering")) return unavailablePDFMark("page_rendering");
      r.annotationReview = location.status === "unresolved" ? annotation : null;
      if (view !== "reader") await navigate("reader");
      if (S.reader !== r || S.view !== "reader") return;
      if (r.annotationReview) {
        if (view === "reader") render();
        return;
      }
      if (compactReader()) r.compactPanel = "";
      if (r.mode === "pdf" || geometry) return gotoPage(location.position.page || 1, location.position.quote || region ? {
        ...location.position, length: runeLength(location.position.quote || ""), annotationID: region ? annotation.id : "",
      } : null);
      return loadChapter(location.position.chapter, location.position);
    }
    case "dismiss-annotation-review":
      S.reader.annotationReview = null;
      return render();
    case "reattach-annotation": {
      const r = S.reader;
      const annotation = r?.annotationReview;
      if (!annotation?.id) return;
      readCurrentPosition();
      const position = annotationPosition(selectedPassage()?.position || r.position);
      return confirmAction(
        tr("Привязать заметку к текущему месту?", "Attach the annotation to this location?", "Жазбаны осы орынға байланыстыру керек пе?"),
        tr("Новая привязка заменит прежние координаты и связанную цитату.", "This updates the annotation's location and linked quotation.", "Жазбаның орны мен оған байланыстырылған дәйексөз жаңартылады."),
        async () => {
          await api(`/annotations/${encodeURIComponent(annotation.id)}/position`, { method: "PATCH", body: position });
          if (S.reader === r && r.annotationReview?.id === annotation.id) {
            r.annotationReview = null;
            await loadReaderAnnotations();
          }
          toast(tr("Место заметки обновлено", "Annotation location updated", "Жазбаның орны жаңартылды"));
        },
        tr("Привязать", "Attach", "Байланыстыру"),
      );
    }
    case "export-notes-md":
    case "export-notes-json": {
      const query = annotationFilters();
      query.set("format", name === "export-notes-md" ? "markdown" : "json");
      const base = annotationBrowserBase();
      if (name === "export-notes-md" && base) query.set("annotation_base", base);
      if (androidClient) return api("/android/notes-export?" + query, { method: "POST" });
      return download("/annotations/export?" + query);
    }
    case "settings-group": {
      if (
        S.settingsGroup === "advanced" &&
        document.getElementById("settings-json")
      ) {
        try {
          S.settingsDraft = JSON.parse(
            document.getElementById("settings-json").value,
          );
        } catch (e) {
          toast(
            tr(
              "Исправьте JSON перед сменой раздела.",
              "Fix the JSON before changing sections.", "Бөлімді ауыстырмас бұрын JSON пішімін түзетіңіз.",
            ),
            "error",
          );
          if (el.id === "settings-group-picker") el.value = S.settingsGroup;
          return;
        }
      }
      S.settingsGroup = el.dataset.group || el.value;
      S.settingsSearch = "";
      if (S.settingsGroup === "server" && canManageLocalServer()) return mobileServerCall("Status");
      if (S.settingsGroup === "account" && profileSettingsAvailable()) return loadProfileSettings();
      return render();
    }
    case "profile-sign-in":
      try {
        await requireToken();
        location.replace(location.origin + location.pathname);
      } catch {
        return;
      }
      return;
    case "profile-invite":
      return inviteNewReader();
    case "device-invite":
      el.disabled = true;
      try { return await showDeviceInvite(); } finally { el.disabled = false; }
    case "owner-secure-qr":
      return showOwnerQR();
    case "device-list":
      return showDeviceList();
    case "device-revoke":
      if (!/^[0-9a-f]{32}$/.test(id)) return;
      return showModal(tr("Отозвать доступ устройства?", "Revoke device access?", "Құрылғының кіру рұқсаты қайтарып алынсын ба?"), el.dataset.name,
        `<p>${esc(tr("Устройство потеряет доступ к домашнему серверу. Сохранённые данные профиля останутся в библиотеке.", "The device will lose access to the home server. Its profile data will stay in the library.", "Құрылғы үй серверіне кіре алмайды. Сақталған профиль деректері кітапханада қалады."))}</p>`,
        async () => { await profileRequest(`devices/${id}/revoke`, {}, tr); await showDeviceList(); }, tr("Отозвать доступ", "Revoke access", "Кіру рұқсатын қайтарып алу"));
    case "profile-show-register":
      return showProfileSignIn("register");
    case "profile-show-login":
      return showProfileSignIn("login");
    case "profile-show-token": {
      const pending = browserSignIn;
      closeModal(false);
      authPending = browserSignIn = null;
      return requireLegacyToken().then(pending.resolve, pending.reject);
    }
    case "profile-totp":
      if (S.profile?.id && S.profile.id !== "owner" && !S.profile.device) configureProfileTOTP(tr, S.profile, showModal, loadProfileSettings);
      return;
    case "profile-logout":
      await profileRequest("logout", {}, tr);
      location.replace(location.origin + location.pathname);
      return;
    case "mobile-server-start": {
      const address = document.getElementById("mobile-server-address").value;
      const port = document.getElementById("mobile-server-port").valueAsNumber;
      mobileServerState.address = address;
      mobileServerState.port = Number.isFinite(port) ? port : 7410;
      return mobileServerCall("Start", address, mobileServerState.port);
    }
    case "mobile-server-stop":
      return mobileServerCall("Stop");
    case "android-conflicts":
      return showAndroidConflicts();
    case "android-update-details":
      return showAndroidUpdate();
    case "release-check":
      return showReleaseCheck();
    case "shtorm-install":
      return showShtormInstall();
    case "refresh-browser-interface":
      return refreshBrowserInterface();
    case "lan-admin-logout":
      if (canManageLAN()) return updateLANSession("DELETE");
      return;
    case "lan-reader-policy":
      return showLANReaderPolicy();
    case "opds-publication":
      return showOPDSPublication();
    case "opds-publication-revoke":
      if (!S.opdsPublication && !canManageLAN()) return;
      return showOPDSPublication(await api("/opds-publication", { method: "DELETE", reauthenticate: false }));
    case "android-check-update": {
      const result = await checkAndroidUpdate(true);
      if (result?.build) return showAndroidUpdate();
      if (result?.error) return toast(tr("Не удалось проверить обновления. Попробуйте ещё раз.", "Could not check for updates. Try again.", "Жаңартуларды тексеру мүмкін болмады. Қайта көріңіз."), "error");
      return toast(tr("Новых обновлений нет", "No updates available", "Жаңа жаңартулар жоқ"));
    }
    case "android-keep-change": {
      const response = await fetch("/android/conflicts/" + encodeURIComponent(id), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ keep: el.dataset.keep }) }).catch(() => null);
      if (!response?.ok) {
        const failure = await response?.json().catch(() => null);
        const message = tr("Не удалось сохранить выбранную версию", "Could not save the chosen version", "Таңдалған нұсқаны сақтау мүмкін болмады");
        switch (failure?.code) {
          case "invalid_request":
            throw new Error(tr("Выберите версию устройства или сервера", "Choose the device or server version", "Құрылғыдағы немесе сервердегі нұсқаны таңдаңыз"));
          case "not_found":
            throw new Error(tr("Конфликт уже разрешён", "The conflict has already been resolved", "Қайшылық шешіліп қойған"));
          case "storage":
            throw new Error(tr(failure.error || message, message, message));
          default:
            throw new Error(failure?.error || message);
        }
      }
      closeModal();
      await refreshAndroidStatus();
      if (S.android?.conflicts) await showAndroidConflicts();
      return;
    }
    case "mobile-server-refresh":
      return mobileServerCall("Status");
    case "mobile-server-copy":
      return copyMobileServerValue(el.dataset.target);
    case "android-share-app":
      return showAndroidShare("app");
    case "android-share-apk-only":
      return showAndroidShare("apk");
    case "android-share-book":
      return shareAndroidBook(id);
    case "android-share-book-zip":
      return shareAndroidBook(id, true);
    case "android-nearby":
      return showNearbyTransfer(id);
    case "android-nearby-control":
      return controlNearbyTransfer(el);
    case "set-theme":
      setDraft("appearance.theme", el.dataset.theme);
      return renderSettingsPreview();
    case "settings-save":
      try {
        return await saveSettings();
      } catch (e) {
        S.settingsError = e.message;
        let box = document.getElementById("settings-error");
        if (!box) {
          box = document.createElement("div");
          box.id = "settings-error";
          box.className = "error-box";
          document.querySelector(".settings-footer")?.before(box);
        }
        box.textContent = e.message;
        box.scrollIntoView?.({ block: "nearest" });
        return;
      }
    case "settings-discard":
      S.settingsDraft = structuredClone(S.config);
      S.settingsDirty = false;
      S.settingsError = "";
      applyAppearance();
      return render();
    case "add-genre":
      showModal(
        tr("Новое соответствие жанра", "New genre mapping", "Жанрдың жаңа сәйкестігі"),
        "",
        `<div class="stack">${field(tr("Исходный код", "Original code", "Бастапқы код"), input("code", "", "text", 'required placeholder="sf_fantasy"'))}${field(tr("Название", "Display label", "Атауы"), input("label", "", "text", "required"))}</div>`,
        async (data) => {
          const k = String(data.get("code")).trim();
          if (["__proto__", "constructor", "prototype"].includes(k))
            throw new Error(tr("Недопустимый код.", "Invalid code.", "Жарамсыз код."));
          S.settingsDraft.library.genre_mapping[k] = String(
            data.get("label"),
          ).trim();
          S.settingsDirty = true;
          render();
        },
      );
      return;
    case "health-filter":
      if (el.dataset.value === "offline") return navigate("sources");
      S.filter = {
        q: "",
        language: [],
        genre: [],
        format: [],
        sort: "added",
        limit: pageSize(),
        offset: 0,
        include_deleted: true,
      };
      if (el.dataset.value === "deleted") S.filter.index_deleted = true;
      else
        S.filter.availability =
          el.dataset.value === "unverified" ? "unknown" : el.dataset.value;
      S.view = "library";
      S.librarySection = "all";
      recordView("library");
      return loadBooks({ reset: true });
    case "browse-opds":
      if (S.view === "reader") {
        await navigate("opds", false);
        if (S.view !== "opds") return;
      }
      return browseOPDS(id, { term: S.view === "library" ? S.filter.q : "" });
    case "opds-root":
      return browseOPDS(S.opds.source.id);
    case "opds-page":
      if (S.view !== "opds" || !S.opds?.feed) return;
      S.opds.offset = Math.max(0, S.opds.offset + opdsPageSize * Number(el.dataset.delta));
      return render();
    case "opds-back":
      return browseOPDS(S.opds.source.id, S.opds.history.at(-1), S.opds.history.slice(0, -1));
    case "opds-retry":
      return browseOPDS(S.opds.source.id, S.opds.request, S.opds.history);
    case "opds-search-retry":
      return searchLibraryOPDS(true);
    case "opds-shelf-root":
      return followShelfOPDS(el);
    case "opds-shelf-retry":
      return followShelfOPDS(el, true);
    case "opds-show-search": {
      const id = el.dataset.opdsSource;
      const firstPage = groupedOPDS() ? libraryOPDS?.results.find((result) => result.source.id === id)?.firstPage : undefined;
      return browseOPDS(id, { query: libraryOPDSQuery(), mode: el.dataset.mode }, [], firstPage);
    }
    case "opds-link": {
      if (el.dataset.opdsShelfPage !== undefined) return followShelfOPDS(el);
      if (el.dataset.opdsSource) {
        const query = libraryOPDSQuery();
        const mode = el.dataset.mode;
        return browseOPDS(el.dataset.opdsSource, { url: el.dataset.url, term: query, mode }, [{ query, mode }]);
      }
      return followOPDS({ url: el.dataset.url });
    }
    case "discovery-book": {
      const lane = discoveryLanes.get(el.closest("[data-discovery-lane]")?.dataset.discoveryLane);
      const deviceBook = el.dataset.discoveryDevice === "true" && lane?.device?.items
        .flatMap((item) => item.books?.length ? item.books : [item.book]).find((book) => book.id === id);
      return selectBook(id, true, deviceBook);
    }
    case "discovery-retry": {
      const lane = discoveryLanes.get(el.dataset.lane);
      if (lane) return Promise.all([lane, lane.device].filter((feed) => feed?.available && feed.error)
        .map((feed) => loadDiscoveryFeed(lane, feed)));
      return;
    }
    case "discovery-opds-catalog": {
      const lane = discoveryLanes.get("opds");
      if (lane?.available && lane.catalogURL) return browseOPDS(lane.source.id, { url: lane.catalogURL });
      return;
    }
    case "discovery-sources-retry":
      return refreshOverview();
    case "discovery-scroll": {
      const lane = discoveryLanes.get(el.dataset.lane);
      const track = el.closest(".discovery-lane")?.querySelector(".discovery-track");
      if (!lane || !track) return;
      const delta = Number(el.dataset.delta);
      if (delta > 0 && track.scrollLeft + track.clientWidth >= track.scrollWidth - 2)
        return loadDiscoveryLane(lane);
      track.scrollBy(delta * Math.max(120, track.clientWidth * .7), 0);
      return;
    }
    case "discovery-opds-details": {
      const lane = discoveryLanes.get("opds");
      const index = Number(el.dataset.index), entry = lane?.items[index];
      if (!entry || !lane.available) return;
      const body = opdsBooksHTML(lane.source.id, { entries: [entry] }, `data-opds-discovery="${esc(lane.seed)}"`, index);
      return showModal(tr("Книга в OPDS", "Book in OPDS", "OPDS каталогындағы кітап"), lane.source.name, body, null, "", { wide: true, cancelText: tr("Закрыть", "Close", "Жабу") });
    }
    case "opds-acquire": {
      const search = el.dataset.opdsSource ? libraryOPDS : null;
      const discovery = el.dataset.opdsDiscovery ? discoveryLanes.get("opds") : null;
      if (el.dataset.opdsDiscovery && (!discovery?.available || el.dataset.opdsDiscovery !== discovery.seed)) return;
      if (el.dataset.opdsShelfPage !== undefined && !shelfOPDSResult(search, el)) return;
      const catalog = discovery || (el.dataset.opdsSource ? search?.results.find(({ source }) => source.id === el.dataset.opdsSource) : S.opds);
      const startingView = S.view;
      const entry = (discovery?.items || catalog?.feed?.entries)?.[Number(el.dataset.index)];
      const link = entry?.links?.[Number(el.dataset.link)];
      if (!entry || !link?.url && !entry.location?.url) return;
      const selected = link ? { ...entry, location: { url: link.url }, format: link.format, size: link.size || 0 } : entry;
      const key = opdsDownloadKey(catalog.source.id, selected.location.url);
      if (opdsDownloads.has(key)) return;
      opdsDownloads.add(key);
      el.disabled = true;
      const pending = toast(tr("Получаем книгу и проверяем копии…", "Downloading and checking copies…", "Кітап жүктеліп, көшірмелері тексеріліп жатыр…"));
      try {
        const book = await api(`/sources/${encodeURIComponent(catalog.source.id)}/acquire`, { method: "POST", body: selected });
        const sameCatalog = discovery ? discoveryLanes.get("opds") === discovery : search ? libraryOPDS === search : S.opds === catalog;
        if (S.view === startingView && sameCatalog) {
          showImportPreview(book);
          if (discovery) fire(loadBooks({ background: true }));
        }
        fire(refreshOverview());
        fire(loadJobs());
      } finally {
        opdsDownloads.delete(key);
        pending.remove();
        if (el.isConnected) el.disabled = false;
        else if (search && libraryOPDS === search) updateLibraryOPDSContent();
        else if (S.view === "opds") render();
      }
      return;
    }
    case "reader-toc":
      return toggleReaderPanel("toc");
    case "reader-listen":
      return toggleNarration(S.reader);
    case "activity-bell":
      return androidNearbyAvailable() || activityNarrationReader() || downloadingOfflineVoice() || androidImportActivity()
        ? showNarrationActivity() : navigate("jobs");
    case "activity-jobs":
      closeModal(false);
      return navigate("jobs");
    case "narration-refresh-voices":
      return loadNarrationVoices();
    case "narration-prepare":
      return prepareNarrationChapter();
    case "narration-download-model":
      return loadOfflineVoices(el.dataset.voice);
    case "narration-cancel-prepare":
      return prepareNarrationChapter(true);
    case "reader-stop-listening":
      return stopListening();
    case "reader-aside":
      return toggleReaderPanel("aside");
    case "reader-ocr":
      showReaderSearch(S.reader);
      render();
      return document.getElementById("reader-ocr-language")?.focus();
    case "reader-ocr-start": {
      const language = document.getElementById("reader-ocr-language")?.value;
      if (!language) return;
      return loadReaderOCR(S.reader, "POST", language);
    }
    case "reader-ocr-cancel":
      return loadReaderOCR(S.reader, "DELETE");
    case "reader-search-toggle":
      if (!S.reader.searchOpen) return focusReaderSearch();
      S.reader.searchOpen = false;
      if (compactReader() && S.reader.compactPanel === "aside" && S.reader.tab === "search")
        S.reader.compactPanel = "";
      return render();
    case "reader-tab":
      S.reader.tab = el.dataset.tab;
      readCurrentPosition();
      return render();
    case "reader-prev":
      return moveReader(-1);
    case "reader-next":
      return moveReader(1);
    case "reader-goto":
      if (compactReader()) S.reader.compactPanel = "";
      return loadChapter(
        Number(el.dataset.chapter),
        null,
        el.dataset.anchor || "",
      );
    case "reload-chapter":
      return loadChapter(S.reader.chapter, S.reader.position);
    case "reader-mode":
      if (S.reader.mode === el.dataset.mode) return;
      await saveReaderPosition();
      S.reader.mode = el.dataset.mode;
      S.reader.selectPDFRegion = false;
      return S.reader.mode === "text"
        ? loadChapter(S.reader.chapter, S.reader.position)
        : gotoPage(S.reader.page);
    case "reader-focus":
      return toggleReaderFocus();
    case "pdf-annotation-export":
      return exportPDFAnnotations();
    case "reader-bookmark":
      S.reader.selection = null;
      return createAnnotation("bookmark");
    case "new-note":
      return noteForm(false);
    case "book-note":
      return noteForm(false, S.books.find((book) => book.id === id) || await api(`/books/${encodeURIComponent(id)}`));
    case "selection-pronunciation":
      return pronunciationForm(S.reader, S.reader?.selection);
    case "selection-note":
      removeSelectionBar();
      return noteForm(true);
    case "selection-copy":
      await navigator.clipboard.writeText(S.reader.selection?.quote || "");
      removeSelectionBar();
      return toast(tr("Цитата скопирована", "Quote copied", "Дәйексөз көшірілді"));
    case "highlight":
      return createAnnotation("highlight", {
        position: S.reader.selection?.position,
        color: el.dataset.color,
      });
    case "reader-result": {
      const result = S.reader.searchResults[Number(el.dataset.index)];
      if (!result) return;
      if (compactReader()) S.reader.compactPanel = "";
      S.reader.searchOpen = false;
      S.reader.restore = { ...S.reader.position, ...result };
      if (S.reader.mode === "pdf" || readerOCRReady(S.reader))
        return gotoPage(result.page || result.chapter + 1, { ...result, length: runeLength(S.reader.searchQuery.trim()) });
      return loadChapter(result.chapter, { ...S.reader.position, ...result });
    }
    case "pdf-goto":
      if (compactReader()) S.reader.compactPanel = "";
      return gotoPage(Number(el.dataset.page));
    case "pdf-zoom-in":
      return zoomPDF(20);
    case "pdf-zoom-out":
      return zoomPDF(-20);
    case "pdf-ink":
      S.reader.drawPDFInk = !S.reader.drawPDFInk;
      S.reader.erasePDFInk = false;
      S.reader.selectPDFRegion = false;
      removeSelectionBar();
      return render();
    case "pdf-ink-erase":
      S.reader.erasePDFInk = !S.reader.erasePDFInk;
      return render();
    case "pdf-ink-undo":
      return removePDFInk(S.reader, lastPDFInk(S.reader)?.id);
    case "pdf-region-select":
      S.reader.drawPDFInk = false;
      S.reader.selectPDFRegion = !S.reader.selectPDFRegion;
      removeSelectionBar();
      render();
      if (S.reader.selectPDFRegion && event?.detail === 0)
        document.querySelector("#pdf-page-image ~ .pdf-region-layer")?.focus({ preventScroll: true });
      return;
    case "pdf-rotate":
      S.reader.rotation = (S.reader.rotation + 90) % 360;
      return render();
    case "pdf-spread":
      S.reader.spread = !S.reader.spread;
      return render();
    case "typography":
      return typographyForm();
    case "fullscreen":
      if (document.fullscreenElement) return document.exitFullscreen();
      return document.documentElement.requestFullscreen?.();
  }
}
function renderSettingsPreview() {
  render();
  applyAppearance(S.settingsDraft);
}

function settingsInput(target) {
  const path = target.dataset.setting;
  if (!path) return;
  try {
    let value = target.type === "checkbox" ? target.checked : target.value;
    if (target.dataset.json) value = JSON.parse(value);
    else if (
      ["number", "integer", "int", "float"].includes(target.dataset.type)
    )
      value = Number(value);
    setDraft(path, value);
    if (path.startsWith("reader.") || path.startsWith("appearance."))
      paintTypographyPreview(document.getElementById("settings-type-preview"), S.settingsDraft.reader);
    target.setCustomValidity("");
  } catch (e) {
    target.setCustomValidity(tr("Введите корректный JSON", "Enter valid JSON", "Жарамды JSON енгізіңіз"));
    S.settingsDirty = true;
    S.settingsError = tr(
      "В одном из полей указан некорректный JSON.",
      "One of the fields contains invalid JSON.", "Өрістердің бірінде жарамсыз JSON берілген.",
    );
  }
}
function handleReaderKey(e) {
  if (e.type !== "keydown" || S.view !== "reader" || !S.reader?.session) return;
  if (e.target.closest?.("input,textarea,select,[contenteditable=true]"))
    return;
  if (androidClient && (e.key === "PageUp" || e.key === "PageDown")) {
    const r = S.reader;
    if (r.mode !== "text" || !r.frameReady || r.compactPanel || layer.firstChild || !menus.hidden ||
        e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    const frame = document.getElementById("book-frame");
    const scrolling = frame?.contentDocument?.scrollingElement;
    if (!scrolling || !frame.contentWindow.getSelection()?.isCollapsed) return;
    const direction = e.key === "PageDown" ? 1 : -1;
    e.preventDefault();
    if (fixedReaderPage(r) || S.config.reader.flow === "pages") {
      fire(moveReader(direction));
      return;
    }
    const next = clamp(scrolling.scrollTop + direction * scrolling.clientHeight * .9, 0, scrolling.scrollHeight - scrolling.clientHeight);
    if (Math.abs(scrolling.scrollTop - next) > 1) {
      scrolling.scrollTop = next;
    } else if (r.chapter + direction >= 0 && r.chapter + direction < r.session.chapter_count) {
      fire(continueChapter(r, direction));
    }
    return;
  }
  if (!shortcutsEnabled()) return;
  if (e.key === "Escape") {
    const options = document.querySelector(".narration-options[open]");
    if (options) {
      e.preventDefault();
      options.open = false;
      options.querySelector("summary").focus();
      return;
    }
  }
  if (e.key === "Escape" && S.reader.narration && !S.reader.focus && !S.reader.compactPanel) {
    e.preventDefault();
    fire(stopListening());
    return;
  }
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.key.toLowerCase() === "f") {
    e.preventDefault();
    focusReaderSearch();
    return;
  }
  if (!S.lanReader && mod && e.key.toLowerCase() === "b") {
    e.preventDefault();
    fire(createAnnotation("bookmark", { position: S.reader.position }));
    return;
  }
  if (e.key === "F11") {
    e.preventDefault();
    toggleReaderFocus();
    return;
  }
  if (e.key === "Escape") {
    removeSelectionBar();
    if (S.reader.focus) {
      toggleReaderFocus();
    } else if (compactReader() && S.reader.compactPanel) {
      toggleReaderPanel(S.reader.compactPanel);
    }
    return;
  }
  const selection = document
    .getElementById("book-frame")
    ?.contentWindow?.getSelection();
  if (selection && !selection.isCollapsed) return;
  if (e.key === "ArrowRight") {
    e.preventDefault();
    fire(moveReader(readerRTL(S.reader) ? -1 : 1));
  } else if (e.key === "ArrowLeft") {
    e.preventDefault();
    fire(moveReader(readerRTL(S.reader) ? 1 : -1));
  }
}
document.addEventListener("change", (event) => {
  const r = S.reader;
  if (!r?.session) return;
  if (event.target.id === "comic-mode") {
    fire(changeComicMode(r, event.target.value));
  } else if (event.target.id === "narration-voice") {
    const voice = voicesFor(r).find((item) => item.id === event.target.value);
    if (!voice) return;
    localStorage.setItem("libreshelf.narration.voice." + narrationLanguage(r), voice.id);
    r.narration?.changeVoice(voice.id, voice);
  } else if (event.target.id === "narration-speed") {
    r.narrationSpeed = Number(event.target.value);
    r.narration?.changeSpeed(r.narrationSpeed);
  }
});

document.addEventListener("click", (e) => {
  if (!e.target.closest(".cover-scale") && document.querySelector(".cover-scale.scale-open"))
    setCatalogScaleOpen(false);
  if (S.sidebar && !e.target.closest("#catalog-drawer,#catalog-sidebar-toggle"))
    setSidebar(false, false);
  const command = e.target.closest("[data-action]");
  if (S.view === "reader") {
    if (!e.target.closest(".narration-options")) {
      const options = document.querySelector(".narration-options[open]");
      if (options) options.open = false;
    }
    const inTools = e.target.closest(".reader-tools");
    if (!inTools || command && !command.closest(".reader-mobile-zoom")) closeReaderTools(!!inTools);
  }
  if (command) {
    e.preventDefault();
    e.stopPropagation();
    const name = command.dataset.action;
    if (command.hasAttribute("data-command-index")) closeModal();
    if (menus.contains(command)) closeMenu(true);
    fire(action(name, command, e));
    return;
  }
  if (!menus.hidden) {
    if (!menus.contains(e.target)) closeMenu();
    else if (e.target.closest("a[href]")) setTimeout(() => closeMenu(true), 0);
  }
  if (e.target.classList.contains("modal-backdrop")) return;
  const card = e.target.closest("[data-book]");
  if (card) {
    const id = card.dataset.book;
    if (e.shiftKey || e.ctrlKey || e.metaKey) {
      if (S.selectedIDs.has(id)) S.selectedIDs.delete(id);
      else S.selectedIDs.add(id);
      render();
    } else fire(selectBook(id));
  } else if (!e.target.closest(".selection-bar")) removeSelectionBar();
});
document.addEventListener("dblclick", (e) => {
  if (e.target.closest("[data-action]") || touchLayout() || e.sourceCapabilities?.firesTouchEvents) return;
  const card = e.target.closest("[data-book]");
  if (card) fire(openBook(card.dataset.book));
});
document.addEventListener("mouseup", (e) => {
  if (e.target.closest(".pdf-text-layer")) setTimeout(showSelectionBar, 20);
});
document.addEventListener("contextmenu", (e) => {
  const card = e.target.closest("[data-book]");
  if (card) {
    e.preventDefault();
    bookMenu(card.dataset.book, e);
  }
});
document.addEventListener("input", (e) => {
  const t = e.target;
  if (e.isComposing) return;
  if (t.id === "catalog-search") {
    S.filter.q = t.value;
    if (androidLibrarySearch && androidLibrarySearch.key !== androidSearchKey()) stopAndroidSearch();
    if (libraryOPDS && libraryOPDS.query !== libraryOPDSQuery()) {
      stopLibraryOPDS();
      updateLibraryOPDSContent();
    }
    clearTimeout(queryTimer);
    queryTimer = setTimeout(() => fire(loadBooks({ reset: true, interactive: true })), 220);
  } else if (t.id === "notes-search") {
    S.notesQuery = t.value;
    clearTimeout(queryTimer);
    queryTimer = setTimeout(() => fire(loadAnnotations()), 250);
  } else if (t.id === "notes-tag") {
    S.notesTag = t.value;
    clearTimeout(queryTimer);
    queryTimer = setTimeout(() => fire(loadAnnotations()), 250);
  } else if (t.id === "reader-search") {
    S.reader.searchQuery = t.value;
    clearTimeout(queryTimer);
    queryTimer = setTimeout(() => fire(searchReader()), 350);
  } else if (t.id === "text-search-query") {
    S.textSearch.draft = t.value;
  } else if (t.id === "directory-query") {
    S[S.view].draft = t.value;
  } else if (t.id === "settings-search") {
    S.settingsSearch = t.value;
    renderSettingsPreview();
  } else if (t.id === "cover-size") {
    const value = clamp(t.value, 125, 230);
    document
      .querySelector(".catalog-main :is(.book-grid, .book-list)")
      ?.style.setProperty("--cover-width", value + "px");
    localStorage.setItem("libreshelf.coverSize", value);
  } else if (t.id === "settings-json") {
    S.settingsDirty = true;
  } else if (t.id === "settings-languages") {
    setDraft("library.languages", t.value.split(/[,\s]+/).filter(Boolean));
  } else if (t.dataset.genreKey !== undefined) {
    const key = t.dataset.genreKey;
    if (!["__proto__", "constructor", "prototype"].includes(key)) {
      S.settingsDraft.library.genre_mapping[key] = t.value;
      S.settingsDirty = true;
    }
  } else if (t.dataset.setting) settingsInput(t);
});
document.addEventListener("compositionend", (e) => {
  if (["catalog-search", "notes-search", "notes-tag", "reader-search"].includes(e.target.id))
    e.target.dispatchEvent(new Event("input", { bubbles: true }));
});
document.addEventListener("change", (e) => {
  const t = e.target;
  if (t.id === "discovery-opds-source") {
    preferredDiscoverySource = t.value;
    mountLibraryDiscovery();
  } else if (t.dataset.filter) {
    const k = t.dataset.filter,
      current = new Set(S.filter[k] || []);
    t.checked ? current.add(t.value) : current.delete(t.value);
    S.filter[k] = [...current];
    fire(applyCatalogFilter());
  } else if (t.id === "catalog-sort") {
    S.filter.sort = t.value;
    fire(loadBooks({ reset: true, interactive: true }));
  } else if (t.id === "settings-group-picker") {
    fire(action("settings-group", t, e));
  } else if (t.id === "notes-kind") {
    S.notesKind = t.value;
    fire(loadAnnotations());
  } else if (t.id === "text-search-source") {
    fire(selectTextSearchScope(t.value, ""));
  } else if (t.id === "text-search-collection") {
    fire(selectTextSearchScope("", t.value));
  } else if (t.id === "source-kind") updateSourceFields();
  else if (t.dataset.preferredLanguage !== undefined) {
    const values = new Set(S.settingsDraft.library.languages || []);
    t.checked
      ? values.add(t.dataset.preferredLanguage)
      : values.delete(t.dataset.preferredLanguage);
    setDraft("library.languages", [...values]);
    const extra = document.getElementById("settings-languages");
    if (extra) extra.value = [...values].join(", ");
  } else if (t.id === "reader-progress") {
    const r = S.reader,
      frac = clamp(t.value / 1000, 0, 1);
    if (r.mode === "pdf")
      fire(gotoPage(Math.max(1, Math.ceil(frac * r.session.pages))));
    else {
      const chapter = Math.min(
        Math.max(0, r.session.chapter_count - 1),
        Math.floor(frac * r.session.chapter_count),
      );
      fire(
        loadChapter(chapter, {
          ...r.position,
          chapter,
          block: 0,
          offset: 0,
          fraction: frac,
          seek: true,
        }),
      );
    }
  } else if (t.id === "pdf-page") fire(gotoPage(Number(t.value)));
  else if (t.dataset.setting) settingsInput(t);
});
document.addEventListener("submit", (e) => {
  if (e.target.id === "lan-admin-login") {
    e.preventDefault();
    if (onLANSettings() && lanSessionState === "login") fire(updateLANSession("POST", e.target));
    return;
  }
  if (e.target.id === "directory-form") {
    e.preventDefault();
    S[S.view].query = String(new FormData(e.target).get("q") || "").trim();
    S[S.view].offset = 0;
    fire(loadDirectory(S.view));
    return;
  }
  if (e.target.id === "text-search-form") {
    e.preventDefault();
    S.textSearch.query = String(new FormData(e.target).get("q") || "").trim();
    S.textSearch.offset = 0;
    fire(loadTextSearch());
    return;
  }
  if (e.target.id === "opds-search-form") {
    e.preventDefault();
    const data = new FormData(e.target);
    const query = String(data.get("q") || "").trim();
    if (query) fire(followOPDS({ query, mode: data.get("mode") || "" }));
  }
});
document.addEventListener(
  "scroll",
  (e) => {
    if (e.target.id === "catalog-scroll") libraryScroll = e.target.scrollTop;
    if (!e.target.classList?.contains("discovery-track")) return;
    const track = e.target;
    const lane = discoveryLanes.get(track.closest("[data-discovery-lane]").dataset.discoveryLane);
    if (!lane) return;
    lane.left = track.scrollLeft;
    syncDiscoveryArrows(track, lane);
    if (!lane.error && track.scrollWidth - track.clientWidth - track.scrollLeft < track.clientWidth / 3)
      fire(loadDiscoveryLane(lane));
  },
  true,
);
document.addEventListener(
  "error",
  (e) => {
    if (e.target.parentElement?.classList.contains("discovery-artwork")) {
      e.target.hidden = true;
      return;
    }
    if (e.target.classList?.contains("pdf-sheet-image")) {
      const localError = e.target.parentElement.querySelector(".pdf-sheet-error");
      if (localError) {
        e.target.classList.add("pdf-image-failed");
        localError.hidden = false;
        return;
      }
      e.target.hidden = true;
      const err = document.getElementById("pdf-error");
      if (err) err.hidden = false;
    }
  },
  true,
);
document.addEventListener("fullscreenchange", () => {
  if (!document.fullscreenElement && S.reader?.fullscreen) {
    S.reader.fullscreen = false;
    if (S.reader.focus) toggleReaderFocus();
  }
});
document.addEventListener("keydown", (e) => {
  if (layer.firstChild) {
    const dialog = layer.querySelector("[role=dialog]");
    if (e.key === "Escape") {
      e.preventDefault();
      closeModal();
      return;
    }
    if (e.key === "Tab") {
      const focusable = [
        ...dialog.querySelectorAll(
          'button,input,textarea,select,a[href],[tabindex="0"]',
        ),
      ].filter((el) => !el.disabled && !el.hidden && el.offsetParent !== null);
      const first = focusable[0],
        last = focusable.at(-1);
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last?.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first?.focus();
      }
    }
    if (
      ["ArrowDown", "ArrowUp"].includes(e.key) &&
      layer.querySelector(".command-list")
    ) {
      e.preventDefault();
      const items = [...layer.querySelectorAll(".command-item")].filter(
          (x) => !x.hidden,
        ),
        at = items.indexOf(document.activeElement),
        next = e.key === "ArrowDown" ? at + 1 : at - 1;
      items[(next + items.length) % items.length]?.focus();
    }
    return;
  }
  if (!menus.hidden) {
    const items = [...menus.querySelectorAll('[role="menuitem"]')],
      at = items.indexOf(document.activeElement);
    if (e.key === "Escape") {
      e.preventDefault();
      closeMenu(true);
      return;
    }
    if (["ArrowDown", "ArrowUp"].includes(e.key)) {
      e.preventDefault();
      items[
        (at + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length
      ]?.focus();
      return;
    }
  }
  if (S.sidebar && e.key === "Escape") {
    e.preventDefault();
    setSidebar(false);
    return;
  }
  if (e.key === "Escape" && S.view === "reader" && S.reader?.selectPDFRegion) {
    e.preventDefault();
    S.reader.selectPDFRegion = false;
    return render();
  }
  if (e.key === "Escape" && S.view === "reader" && closeReaderTools(true)) {
    e.preventDefault();
    return;
  }
  if (e.key === "Escape" && document.querySelector(".cover-scale.scale-open")) {
    e.preventDefault();
    setCatalogScaleOpen(false, true);
    return;
  }
  const hotkeys = shortcutsEnabled();
  const mod = hotkeys && (e.ctrlKey || e.metaKey);
  if (!S.lanReader && mod && e.key.toLowerCase() === "k") {
    e.preventDefault();
    commandPalette();
    return;
  }
  if (mod && e.key.toLowerCase() === "f") {
    e.preventDefault();
    if (e.shiftKey) {
      fire(
        navigate("library").then(() =>
          document.getElementById("catalog-search")?.focus(),
        ),
      );
    } else if (S.view === "reader") focusReaderSearch();
    else
      document
        .getElementById(
          S.view === "notes"
              ? "notes-search"
              : S.view === "settings"
                ? "settings-search"
                : "catalog-search",
        )
        ?.focus();
    return;
  }
  if (hotkeys && e.key === "F6") {
    e.preventDefault();
    const regions = [
      ...document.querySelectorAll(
        ".sidebar,.catalog-main,.inspector,.reader-toc,.reading-surface,.reader-aside,.settings-nav,.page",
      ),
    ].filter((el) => el.offsetParent !== null && !el.closest("[inert]"));
    const at = regions.findIndex((el) => el.contains(document.activeElement));
    const region = regions[(at + 1) % regions.length];
    const target = region?.querySelector('button,input,iframe,[tabindex="0"]');
    target?.focus();
    return;
  }
  if (e.target.closest("input,textarea,select,[contenteditable=true]")) return;
  if (e.key === "Escape") {
    if (S.inspector) {
      S.inspector = false;
      render();
    }
    removeSelectionBar();
  }
  if (S.view === "reader") {
    if (S.reader?.mode !== "audio") handleReaderKey(e);
    return;
  }
  const card = e.target.closest("[data-book]");
  if (card && e.target === card) {
    if (e.key === "Enter") {
      e.preventDefault();
      fire(openBook(card.dataset.book));
    }
    if (["ArrowRight", "ArrowLeft", "ArrowDown", "ArrowUp"].includes(e.key)) {
      e.preventDefault();
      const cards = [...document.querySelectorAll("[data-book]")],
        at = cards.indexOf(card);
      const grid = document.querySelector(".book-grid");
      const columns = grid
        ? getComputedStyle(grid).gridTemplateColumns.split(" ").length
        : 1;
      const delta =
        e.key === "ArrowRight"
          ? 1
          : e.key === "ArrowLeft"
            ? -1
            : e.key === "ArrowDown"
              ? columns
              : -columns;
      cards[clamp(at + delta, 0, cards.length - 1)]?.focus();
    }
    return;
  }
});
let dragDepth = 0;
document.addEventListener("dragenter", (e) => {
  if (!e.dataTransfer?.types.includes("Files")) return;
  e.preventDefault();
  if (S.lanReader) return;
  dragDepth++;
  if (!document.getElementById("drop-overlay")) {
    const el = document.createElement("div");
    el.id = "drop-overlay";
    el.className = "drop-overlay";
    el.innerHTML = `<div>${icon("download")}<h2>${esc(tr("Добавить книги в библиотеку", "Add books to your library", "Кітапханаға кітаптар қосу"))}</h2><p>${esc(tr("EPUB, FB2, MOBI, AZW3, PDF, CBR, CBZ, TXT, MP3, M4B, ZIP и INPX", "EPUB, FB2, MOBI, AZW3, PDF, CBR, CBZ, TXT, MP3, M4B, ZIP and INPX", "EPUB, FB2, MOBI, AZW3, PDF, CBR, CBZ, TXT, MP3, M4B, ZIP және INPX"))}</p><small>${esc(tr("Оригиналы останутся на месте", "Your original files stay where they are", "Түпнұсқалар өз орнында қалады"))}</small></div>`;
    document.body.append(el);
  }
});
document.addEventListener("dragover", (e) => {
  if (e.dataTransfer?.types.includes("Files")) e.preventDefault();
});
document.addEventListener("dragleave", () => {
  dragDepth = Math.max(0, dragDepth - 1);
  if (!dragDepth) document.getElementById("drop-overlay")?.remove();
});
document.addEventListener("drop", (e) => {
  if (!e.dataTransfer?.files.length) return;
  e.preventDefault();
  if (S.lanReader) return;
  dragDepth = 0;
  document.getElementById("drop-overlay")?.remove();
  fire(importFiles([...e.dataTransfer.files]));
});
window.addEventListener("pagehide", () => {
  fire(saveReaderPosition(true));
});
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "hidden") fire(saveReaderPosition(true));
  else if (androidClient) fire(refreshAndroidStatus(true));
  else {
    fire(loadJobs());
    void checkBrowserServerVersion();
  }
});
window.addEventListener("focus", () => {
  if (hasReaderFocus()) fire(loadJobs());
  void checkBrowserServerVersion();
});
window.addEventListener("online", () => {
  void checkBrowserServerVersion(true);
  clearFailedImages();
  if (S.view !== "home" || S.sidebar) fire(refreshOverview());
  if (S.view === "home") fire(loadHome());
  if (S.view === "library") fire(loadBooks({ background: true }));
  if (S.reader) fire(saveReaderPosition());
});
window.addEventListener("offline", mountLibraryDiscovery);
window.addEventListener("resize", () => {
  resizeFixedPage();
  const r = S.reader;
  if (fixedReaderPage(r)) {
    for (const button of document.querySelectorAll(".reader-toolbar [data-action=reader-prev]"))
      button.disabled = nextTextChapter(r, -1) < 0;
    for (const button of document.querySelectorAll(".reader-toolbar [data-action=reader-next]"))
      button.disabled = nextTextChapter(r, 1) >= r.session.chapter_count;
  }
  removeSelectionBar();
  syncReaderPanelButtons();
});
const navigableViews = new Set([
  "home", "library", "reader", "notes", "text-search", "authors", "series", "series-order", "collections", "stats", "sources", "opds", "jobs", "settings", "health", "metadata",
]);
function restoreView(state) {
  if (location.hash.startsWith("#annotation=")) {
    const id = takeAnnotationLink();
    if (id) fire(started.then(() => openAnnotationLink(id)));
    return;
  }
  lastLocation = location.hash;
  const order = seriesOrderFromHash(location.hash);
  const view = order ? "series-order" : state?.view || location.hash.slice(1) || "library";
  if (mobileNavigation()) {
    if (S.view === "library" && view === "library") {
      if (navBackDismissesOverlay() && S.inspector) trackMobileInspector();
      else if (S.inspector) closeInspector(true);
      return;
    }
    if (navigableViews.has(view) && navBackDismissesOverlay()) {
      recordView(S.view, S.view === "reader" ? S.reader?.book.id : undefined);
      return;
    }
  }
  if (order) prepareSeriesOrder(order);
  if (view === "reader" && state?.bookID && state.bookID !== S.reader?.book.id)
    fire(openBook(state.bookID, undefined, false));
  else if (navigableViews.has(view)) fire(navigate(view, false));
}
function navBackDismissesOverlay() {
  if (layer.firstChild) closeModal();
  else if (!menus.hidden) closeMenu(true);
  else if (S.sidebar) setSidebar(false);
  else if (S.view === "reader" && S.reader?.focus) toggleReaderFocus();
  else if (S.view === "reader" && S.reader?.compactPanel) toggleReaderPanel(S.reader.compactPanel);
  else return false;
  return true;
}
window.addEventListener("popstate", (event) => restoreView(event.state));
window.addEventListener("hashchange", () => {
  if (location.hash !== lastLocation) restoreView(history.state);
});
let androidStatusRequest = 0, androidStatusApplied = 0;
function settleAndroidBookStates(next, request) {
  if (!bookStateChanges.size || !Array.isArray(next.pending_book_states)) return;
  const unsynced = new Set(next.pending_book_states);
  const scope = bookStateScope();
  let changed = false;
  for (const [id, change] of bookStateChanges) {
    if (change.scope !== scope || (!change.writing && request >= change.checkFrom && !unsynced.has(id))) {
      bookStateChanges.delete(id);
      changed = true;
    }
  }
  if (changed) {
    bookStateVersion++;
    refreshBookState();
  }
}
async function refreshAndroidStatus(checkNow = false) {
  if (!androidClient) return;
  const request = ++androidStatusRequest;
  const next = await withRequestTimeout(3000, async (signal) => {
    const result = await fetch("/android/status", { cache: "no-store", signal });
    return result.ok ? await result.json() : null;
  }).catch(() => null);
  if (!next || request < androidStatusApplied) return;
  const previous = S.android;
  androidStatusApplied = request;
  S.android = next;
  if (!hasAndroidUpdateSource(next)) {
    androidUpdate = null;
    nextAndroidUpdate = 0;
    androidUpdateFailures = 0;
    if (!currentAndroidInstall() && layer.querySelector(".android-update-modal")) closeModal(false);
  } else {
    const localSourceAppeared = previous && (!previous.online && next.online || !previous.update_source && next.update_source);
    void checkAndroidUpdate(localSourceAppeared || checkNow && !next.github_updates);
  }
  updateConnection();
  paintActivityBell();
  openNearbyBook();
  showAndroidUpdate(true);
  if (!previous) return;
  const shelfChanged = previous.shelf_revision !== next.shelf_revision;
  if (S.view === "collections" && previous.online === next.online && !shelfChanged &&
    (previous.pending !== next.pending || previous.conflicts !== next.conflicts)) void refreshCollections();
  const pairingChanged = previous.connected !== next.connected || previous.auth_mode !== next.auth_mode;
  if (pairingChanged && (layer.querySelector("form")?.studyNote || layer.querySelector("#study-note-results"))) closeModal();
  if (pairingChanged) {
    S.profile = null;
    if (layer.querySelector("#review-queue, .review-card-editor")) closeModal();
    void resetAndroidInspector();
    importPreview = null;
    collectionsVersion++;
    displayedShelfRevision = 0;
    controllers.get("overview-collections")?.abort();
    S.collections = [];
    S.home.collections = [];
    delete S.filter.collection_id;
    stopAndroidSearch();
    controllers.get("books")?.abort();
    S.books = [];
    S.total = 0;
    S.selectedIDs.clear();
    catalogPageKey = "";
    S.sources = [];
    S.sourcesReady = false;
    if (S.view === "sources") updateSourceSection("source-cards", sourceCardsHTML());
    clearLibraryDiscovery();
    if (S.view === "library" && previous.online === next.online) render();
  } else if (previous.online !== next.online) {
    for (const lane of discoveryLanes.values()) interruptDiscoveryLane(lane);
  }
  settleAndroidBookStates(next, request);
  const uploadedBook = next.online && (previous.imports?.sent || 0) < (next.imports?.sent || 0);
  if (uploadedBook) {
    controllers.get("overview-facets")?.abort();
    facetRequest = null;
  }
  if (pairingChanged || previous.online !== next.online || previous.opds_available !== next.opds_available || previous.downloaded !== next.downloaded || uploadedBook) {
    selectFacetScope();
    clearFailedImages();
    if (previous.online !== next.online) {
      controllers.get("books")?.abort();
      if (S.view === "reader") {
        if (supportsNarration(S.reader)) void loadNarrationVoices();
        if (next.online) void loadReaderOCR(S.reader);
        else controllers.get("reader-ocr")?.abort();
      }
      if (!next.online) {
        if (!pairingChanged) void resetAndroidInspector(true);
        S.selectedIDs.clear();
        S.filter.source_id = "";
        S.filter.rules = null;
        if (S.settingsGroup === "account") S.settingsGroup = "server";
        if (!viewAvailable(S.view)) fire(navigate("library"));
      } else if (!pairingChanged) void refreshRetainedInspectorNotes();
      if (S.view !== "reader" && viewAvailable(S.view)) render();
      else if (S.reader?.session && hasCapability(S.reader.session, "fixed_layout") && !S.reader.session.local_text) {
        if (!next.online) {
          controllers.get("reader-search")?.abort();
          readCurrentPosition();
          if (S.reader.mode === "text") S.reader.mode = "pdf";
          if (S.reader.tab === "search") {
            S.reader.compactPanel = "";
            S.reader.tab = "bookmark";
          }
        }
        render();
      }
    }
    if (!opdsAvailable()) {
      controllers.get("overview-sources")?.abort();
      offlineDiscoverySources = null;
    }
    if (S.view === "library" && (pairingChanged || previous.opds_available !== next.opds_available)) mountLibraryDiscovery();
    if (S.view === "library") fire(loadBooks({ background: true }));
    else catalogDirty = true;
    if (S.view === "series-order" && previous.online !== next.online) fire(loadSeriesOrder(0));
    if (S.view === "home") fire(loadHome());
    if (S.view === "notes" && (pairingChanged || previous.online !== next.online)) fire(loadAndroidNotes(pairingChanged ? undefined : "server"));
    if (S.view !== "reader" && (S.view !== "home" || S.sidebar)) fire(refreshOverview());
  }
  if (!pairingChanged && previous.online === next.online && shelfChanged) {
    if (S.view === "home") fire(loadHome());
    else if (S.view !== "reader") void refreshCollections();
    if (S.view === "library" && S.filter.collection_id) fire(loadBooks({ background: true }));
  }
  const settings = document.getElementById("android-server-settings");
  if (settings && JSON.stringify(previous) !== JSON.stringify(next)) {
    const active = document.activeElement?.getAttribute("href");
    settings.outerHTML = mobileServerHTML();
    if (active === "/android/connect") document.querySelector('#android-server-settings a[href="/android/connect"]')?.focus({ preventScroll: true });
  }
}
let schemaRequest;
function loadSettingsSchema() {
  schemaRequest ||= api("/settings/schema").then((schema) => {
    S.schema = schema;
  }).finally(() => { schemaRequest = null; });
  return schemaRequest;
}
async function bootstrap() {
  let language = startupLanguage();
  clearFailedImages();
  clearTimeout(pollTimer);
  S.loading = true;
  S.error = "";
  try {
    if (androidClient) {
      S.mobileAccess = true;
      await refreshAndroidStatus();
    }
    const invite = new URLSearchParams(location.hash.slice(1)).get("invite");
    if (!androidClient && location.protocol === "https:" && /^[A-Za-z0-9_-]{43}$/.test(invite || "")) {
      initialProfileInvite = invite;
      history.replaceState(history.state, "", location.pathname + location.search);
    }
    let settings;
    // Сначала определяем режим по анонимному HTTP, чтобы не отправлять токен гостевому серверу.
    if (!androidClient && location.protocol === "http:" && !["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)) {
      settings = await api("/settings", { anonymous: true }).catch((error) => {
        if (error.status !== 401) throw error;
        S.lanReader = false;
      });
    }
    if (!androidClient && !S.lanReader && /Android/i.test(navigator.userAgent)) {
      const packageInfo = await withRequestTimeout(2500, (signal) => fetch("/downloads/libreshelf.apk", { method: "HEAD", signal })).catch(() => null);
      androidAPKAvailable = packageInfo?.ok && packageInfo.headers.get("content-type") === "application/vnd.android.package-archive";
    }
    if (location.hash.startsWith("#access=")) {
      const token = location.hash.slice(8);
      history.replaceState(history.state, "", location.pathname + location.search);
      if (!S.lanReader && /^[A-Za-z0-9_-]{43}$/.test(token)) {
        settings = null;
        authToken = token;
        sessionStorage.setItem("libreshelf.token", token);
      }
    }
    S.config = settings || await api("/settings");
    rememberStartupLanguage(S.config.appearance.language);
    language = uiLanguage();
    if (S.lanReader) {
      const prefs = readLocalJSON(lanPreferencesKey);
      if (prefs) {
        if (prefs.theme) S.config.appearance.theme = prefs.theme;
        Object.assign(S.config.reader, prefs.reader);
      }
    }
    if (!S.schema.groups?.length) void loadSettingsSchema().then(() => {
      updateOverviewView();
      updateInspector();
    }, () => {});
    const view = localStorage.getItem("libreshelf.view");
    if (["grid", "list"].includes(view)) S.config.library.view = view;
    Object.assign(S.filter, libraryPreferences(S.config.library));
    S.filter.limit = pageSize();
    S.loading = false;
    if (!browserServerVersion) void checkBrowserServerVersion();
    const linkedAnnotation = takeAnnotationLink();
    const launchURL = new URL(location.href);
    const details = androidClient && launchURL.searchParams.get("details");
    const nearby = androidClient && launchURL.searchParams.get("nearby");
    if (nearby) {
      launchURL.searchParams.delete("nearby");
      history.replaceState(history.state, "", launchURL);
    }
    const linkedBook = launchURL.searchParams.get("book");
    const linkedPage = launchURL.searchParams.get("page");
    let startPage = 0;
    if (linkedBook !== null || linkedPage !== null) {
      launchURL.searchParams.delete("book");
      launchURL.searchParams.delete("page");
      if (/^[a-f0-9]{32}$/i.test(linkedBook || "") && (linkedPage === null || (/^[1-9]\d*$/.test(linkedPage) && Number.isSafeInteger(Number(linkedPage))))) {
        startPage = Number(linkedPage) || 0;
        launchURL.hash = "reader";
        history.replaceState({ view: "reader", bookID: linkedBook.toLowerCase() }, "", launchURL);
      } else {
        history.replaceState(history.state, "", launchURL);
        toast(tr("Некорректная ссылка на книгу", "Invalid book link", "Кітап сілтемесі жарамсыз"), "error");
      }
    }
    const linkedSeries = seriesOrderFromHash(location.hash);
    if (linkedSeries) prepareSeriesOrder(linkedSeries);
    let hash = linkedSeries ? "series-order" : location.hash.slice(1);
    if (details) {
      launchURL.searchParams.delete("details");
      launchURL.hash = "library";
      history.replaceState({ view: "library" }, "", launchURL);
      hash = "library";
    }
    const hasRemote = !S.lanReader && (!androidClient || S.android?.online);
    if (S.lanReader && hash && !viewAvailable(hash)) {
      hash = "library";
      history.replaceState({ view: "library" }, "", "#library");
    }
    if (!hash && (hasRemote || androidClient) && S.config.library.start_screen === "home") hash = "home";
    if (!hash && hasRemote && S.config.library.start_screen === "continue") {
      const books = await api("/reading/continue?" + queryString({ ...libraryPreferences(S.config.library), limit: 1 }));
      if (books.items?.length) {
        hash = "reader";
        history.replaceState({ view: "reader", bookID: books.items[0].id }, "", "#reader");
      }
    }
    if (navigableViews.has(hash) && hash !== "reader" && viewAvailable(hash)) S.view = hash;
    const historyBook = hash === "reader" ? history.state?.bookID : undefined;
    if (mobileNavigation() && navigableViews.has(hash) && hash !== "library" && !history.state?.mobileSection) {
      history.replaceState({ view: "library" }, "", "#library");
      recordView(hash, historyBook);
    }
    if (!historyBook) history.replaceState({ view: S.view }, "", location.href);
    lastLocation = location.hash;
    S.settingsDraft = S.view === "settings" ? structuredClone(S.config) : null;
    applyAppearance();
    render();
    const initial = historyBook
      ? openBook(historyBook, undefined, false, startPage)
      : S.view === "library" ? loadBooks() : enterView(S.view);
    if (!["home", "sources", "collections", "stats", "health"].includes(S.view))
      fire(refreshOverview());
    if (S.view !== "jobs") fire(loadJobs());
    void notifyAboutCrash();
    const annotation = linkedAnnotation ? openAnnotationLink(linkedAnnotation) : null;
    await Promise.all([initial, annotation]);
    if (!S.error) void notifyDesktopInstall();
    if (details && /^[a-f0-9]{32}$/i.test(details)) await selectBook(details.toLowerCase());
    if (nearby === "receive") showNearbyTransfer();
    if (nearby === "send") showModal(nearbyTitle(), null, `<p>${esc(tr("Приглашение получено. Выберите скачанную книгу и откройте «Передать в Foliowake рядом». Приглашение уже будет в поле подключения.", "Invitation received. Select a downloaded book and open Send to nearby Foliowake. The invitation will be filled in for you.", "Шақыру алынды. Жүктеп алынған кітапты таңдап, «Жақын маңдағы Foliowake қолданбасына жіберу» тармағын ашыңыз. Шақыру өрісі алдын ала толтырылады."))}</p>`, null, undefined, { cancelText: tr("Готово", "Done", "Дайын") });
  } catch (e) {
    S.loading = false;
    S.error = e.message;
    const text = startupText[language];
    applyDocumentLanguage(language);
    document.title = text.title;
    const details = e.message ? `<details><summary>${esc(text.details)}</summary><p>${esc(e.message)}</p></details>` : "";
    app.innerHTML = `<main class="boot" id="workspace" tabindex="-1">${noData("warning", text.failure, text.advice, btn("retry", text.retry, "refresh", "primary") + details)}</main>`;
  } finally {
    pollTimer = setTimeout(pollJobs, 2000);
  }
}
async function pollAndroidStatus() {
  try {
    if (document.visibilityState !== "hidden") await refreshAndroidStatus();
  } catch (e) {
    if (e.name !== "AbortError") console.warn("Android status unavailable", e.message);
  } finally {
    setTimeout(pollAndroidStatus, nearbyActive() || document.getElementById("nearby-transfer") ? 700 : 2500);
  }
}
async function pollJobs() {
  try {
    if (document.visibilityState !== "hidden") {
      if (androidClient && !S.android?.online) return;
      if (readerOCRActive(S.reader)) void loadReaderOCR(S.reader);
      await loadJobs();
      await refreshVisibleCovers();
      refreshEvictedCovers();
    }
  } catch (e) {
    if (e.name !== "AbortError")
      console.warn("Background status unavailable", e.message);
  } finally {
    pollTimer = setTimeout(pollJobs, 2500);
  }
}
const started = bootstrap();
fire(started);
if (androidClient) setTimeout(pollAndroidStatus, 2000);
window.mygo?.on?.("launcher-open-book", (id) => {
  if (typeof id === "string" && /^[a-f0-9]{32}$/.test(id))
    fire(started.then(() => openBook(id)));
});
