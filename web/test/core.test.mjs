import { test } from "node:test";
import assert from "node:assert/strict";
import { opdsShelfRules } from "../static/advanced-filter.js";
import {
  escapeHTML,
  queryString,
  parseQuery,
  annotationPosition,
  progress,
  getPath,
  setPath,
  runeLength,
  utf16Offset,
} from "../static/core.js";
import { pdfPagePoint } from "../static/reading-layout.js";

test("область PDF привязана к странице при любом повороте читалки", () => {
  const bounds = { left: 30, top: 50, width: 400, height: 200 };
  const coordinates = [[0, [.25, .125]], [90, [.125, .75]], [180, [.75, .875]], [270, [.875, .25]]];
  for (const [rotation, expected] of coordinates)
    assert.deepEqual(pdfPagePoint(bounds, rotation, 130, 75), expected);
  assert.deepEqual(pdfPagePoint(bounds, 90, 500, 0), [0, 0]);
});

test("пользовательский текст не превращается в разметку", () => {
  assert.equal(
    escapeHTML('<img src=x onerror="alert(1)">'),
    "&lt;img src=x onerror=&quot;alert(1)&quot;&gt;",
  );
});
test("комбинированные фасеты сохраняют все значения и не превращают false в пустое условие", () => {
  const query = queryString({
    q: "Лем & море",
    language: ["ru", "en"],
    format: ["fb2"],
    include_deleted: false,
    limit: 60,
    offset: 120,
  });
  const parsed = new URLSearchParams(query);
  assert.deepEqual(parsed.getAll("language"), ["ru", "en"]);
  assert.equal(parsed.get("q"), "Лем & море");
  assert.equal(parsed.get("include_deleted"), "false");
  assert.equal(parseQuery(query).offset, "120");
  assert.equal(new URLSearchParams(queryString({ series: "Серия", series_author: "" })).has("series_author"), true);
  assert.equal(
    new URLSearchParams(
      queryString({ language: ["ru"], limit: 60, offset: 120 }, false),
    ).has("offset"),
    false,
  );
});
test("устойчивая позиция не использует процент вместо главы и диапазона", () => {
  const pos = annotationPosition({
    content_id: "hash",
    chapter: 4,
    block: 12,
    offset: 6,
    page: 0,
    fraction: 1.2,
    quote: "Русская цитата",
  });
  assert.equal(pos.fraction, 1);
  assert.equal(pos.chapter, 4);
  assert.equal(pos.block, 12);
  assert.equal(pos.offset, 6);
  assert.equal(pos.content_id, "hash");
  assert.equal(progress({ state: { position: pos } }), 100);
});
test("параметр изменяется по пути без потери соседних полей", () => {
  const c = { reader: { font_size: 22, width: 780 } };
  setPath(c, "reader.font_size", 25);
  assert.equal(getPath(c, "reader.font_size"), 25);
  assert.equal(c.reader.width, 780);
  assert.throws(() => setPath(c, "__proto__.modified", true));
});

test("позиции GUI и TUI используют одинаковые Unicode-смещения", () => {
  const text = "А😀中𝄞я";
  assert.equal(runeLength(text), 5);
  assert.equal(utf16Offset(text, 3), 4);
  assert.equal(text.slice(utf16Offset(text, 3)), "𝄞я");
});

test("умная полка проверяет каждый формат OPDS и сохраняет смысл ИЛИ и НЕ", () => {
  const eq = (field, value) => ({ op: "eq", field, value });
  const book = { metadata: { title: "Лесные истории", authors: ["Иван Сергеев"], year: "1992" } };
  const rules = { op: "and", children: [
    eq("format", "epub"),
    { op: "range", field: "year", min: 1990, max: 2000 },
    { op: "or", children: [{ op: "match", field: "author", value: "серг Ива" }, eq("favorite", true)] },
  ] };
  const evaluator = opdsShelfRules({ rules: JSON.stringify(rules), format: ["epub", "pdf"] }, {});
  assert.deepEqual([...evaluator.unsupported], ["favorite"]);
  assert.equal(evaluator.matches(book, { format: "epub" }, "source", new Set()), true);
  assert.equal(evaluator.matches(book, { format: "pdf" }, "source", new Set()), false);
  assert.equal(evaluator.matches({ metadata: { year: "1992" } }, { format: "epub" }, "source", new Set()), false);

  const excluded = opdsShelfRules({ rules: JSON.stringify({ op: "not", children: [eq("language", "ru")] }) }, {});
  const missing = new Set();
  assert.equal(excluded.matches(book, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...missing], ["language"]);
  assert.equal(excluded.matches({ metadata: { language: "en" } }, { format: "epub" }, "source", new Set()), true);
  const nested = opdsShelfRules({ collection_id: "other-shelf" }, { collection_id: "open-shelf" });
  assert.deepEqual([...nested.unsupported], ["collection_id"]);
  assert.equal(nested.matches(book, { format: "epub" }, "source", new Set()), false);

  const savedFilter = opdsShelfRules({ q: "лесные", format: ["epub"] }, { q: "серг", format: ["pdf"] });
  assert.equal(savedFilter.matches(book, { format: "pdf" }, "source", new Set()), false);
  const savedQuery = opdsShelfRules({ q: "лесные" }, { q: "серг" });
  assert.equal(savedQuery.matches(book, { format: "epub" }, "source", new Set()), true);
  assert.equal(savedQuery.matches({ metadata: { title: "Лесные истории" } }, { format: "epub" }, "source", new Set()), false);
});

test("поиск на умной полке OPDS снимает диакритику только с латинских букв", () => {
  const matches = (query, title) => opdsShelfRules({ rules: JSON.stringify({ op: "match", field: "title", value: query }) }, {})
    .matches({ metadata: { title } }, { format: "epub" }, "source", new Set());
  assert.equal(matches("miserables sot", "Les Mise\u0301rables Sột"), true);
  assert.equal(matches("елка", "Ёлка"), false);
  assert.equal(matches("αλφα", "άλφα"), false);
  assert.equal(matches("istanbul", "İstanbul"), true);
});

test("сохранённый запрос OPDS обрабатывает ограниченную опечатку и раскладку", () => {
  const matches = (query, title) => opdsShelfRules({ q: query }, {}).matches({ metadata: { title } }, { format: "epub" }, "source", new Set());
  for (const query of ["cmoet", "comt", "comat", "comett", "сщьуе"]) assert.equal(matches(query, "Comet"), true, query);
  assert.equal(matches("rjvtnf", "Комета"), true);
  assert.equal(matches("Қазақтсан", "Қазақстан"), true);
  assert.equal(matches("И проснетс", "И проснётся"), true);
  assert.equal(matches("miserables", "Les Misérables"), true);
  assert.equal(matches("octem", "Comet"), false);
  assert.equal(matches("cm", "Comet"), false);
  const scoped = opdsShelfRules({ q: "cmoet", format: ["epub"] }, {});
  assert.equal(scoped.matches({ metadata: { title: "Comet" } }, { format: "pdf" }, "source", new Set()), false);
  const missing = new Set();
  assert.equal(scoped.matches({}, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...missing], ["q"]);
});

test("OPDS проверяет известную доступность и отмечает отсутствующую", () => {
  const rule = { op: "not", children: [{ op: "eq", field: "availability", value: "present" }] };
  const scoped = opdsShelfRules({ rules: JSON.stringify(rule) }, {});
  const missing = new Set();
  assert.equal(scoped.matches({ availability: "remote" }, { format: "epub" }, "source", missing), true);
  assert.equal(scoped.matches({ availability: "present" }, { format: "epub" }, "source", missing), false);
  assert.equal(scoped.matches({}, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...scoped.unsupported], []);
  assert.deepEqual([...missing], ["availability"]);
});

test("typed API errors are localized without dropping raw diagnostics", async () => {
  const { apiResponseError, localizeAPIError } = await import("../static/core.js");
  const en = (ru, english) => english;
  const kk = (ru, english, kazakh) => kazakh;
  const ru = (russian) => russian;
  const response = { status: 503, statusText: "Service Unavailable" };
  const value = { code: "server_unavailable", error: "Связь с сервером потеряна" };
  const localized = apiResponseError(response, value, kk);
  assert.equal(localized.message, "Сервермен байланыс үзілді");
  assert.equal(localized.detail, value.error);
  assert.equal(localized.code, value.code);
  assert.equal(localized.status, response.status);
  assert.equal(apiResponseError(response, value, en).message, "Connection to the server was lost");
  assert.equal(apiResponseError(response, value, ru).message, value.error);
  const raw = "connection refused: 10.0.0.1:1234";
  assert.equal(apiResponseError(response, { ...value, error: raw }, en).message, `Server unavailable · ${raw}`);
  assert.equal(apiResponseError(response, { code: "future_code", error: raw }, kk).message, raw);
  assert.equal(apiResponseError(response, "proxy error", en).message, "503: proxy error");
  const opds = { code: "invalid_request", error: "каталог вернул HTTP 503" };
  assert.equal(apiResponseError(response, opds, kk).message, "Каталог HTTP 503 жауабын қайтарды");
  assert.equal(apiResponseError(response, opds, en).message, "The catalog returned HTTP 503");
  assert.equal(apiResponseError(response, opds, ru).message, opds.error);
  assert.equal(apiResponseError(response, opds, en).detail, opds.error);
  assert.equal(localizeAPIError({ error: "Соединение для передачи книги прервалось." }, kk), "Кітапты тасымалдау байланысы үзілді.");
  const nearby = { code: "nearby_transfer", error: "контрольная сумма полученной книги не совпала" };
  assert.equal(localizeAPIError(nearby, en), "The received book checksum did not match");
  assert.equal(localizeAPIError(nearby, ru), nearby.error);
  assert.equal(localizeAPIError(nearby, kk), "Алынған кітаптың бақылау сомасы сәйкес келмеді");
  const share = { code: "share_unavailable", error: "Не удалось открыть меню Android. Скопируйте приглашение вручную" };
  assert.equal(localizeAPIError(share, en), "Could not open the Android share menu. Copy the invitation manually");
  assert.equal(localizeAPIError(share, kk), "Android бөлісу мәзірін ашу мүмкін болмады. Шақыруды қолмен көшіріңіз");
  const pdf = { code: "pdf_timeout", error: "Deadline: Истекло время обработки PDF" };
  assert.equal(apiResponseError({ status: 422 }, pdf, en).message, "PDF processing timed out. Try again");
  assert.equal(apiResponseError({ status: 422 }, pdf, kk).message, "PDF өңдеу уақыты аяқталды. Қайта көріңіз");
  assert.equal(apiResponseError({ status: 422 }, pdf, ru).message, pdf.error);
  assert.equal(apiResponseError({ status: 422 }, pdf, kk).detail, pdf.error);
  const pdfBusy = { code: "pdf_busy", error: raw };
  assert.equal(localizeAPIError(pdfBusy, en), `PDF queue is busy · ${raw}`);
  assert.equal(localizeAPIError({ code: "pdf_text", error: "PDF: Текстовый слой требует Android 15" }, kk), "Мәтін қабаты Android 15 немесе одан жаңа нұсқаны қажет етеді");
  const permission = { code: "update_unavailable", error: "Permission: Разрешите установку для LibreShelf, затем снова выберите обновление" };
  assert.equal(localizeAPIError(permission, en), "Allow Foliowake to install apps, then choose the update again");
  assert.equal(localizeAPIError(permission, kk), "Foliowake қолданбасына орнатуға рұқсат беріп, жаңартуды қайта таңдаңыз");
  assert.equal(localizeAPIError(permission, ru), permission.error);
  assert.equal(apiResponseError({ status: 503 }, permission, kk).detail, permission.error);
  assert.equal(localizeAPIError({ code: "update_unavailable", error: raw }, en), `Update unavailable · ${raw}`);
  const modelHTTP = { code: "model_install_failed", error: "Не удалось установить модель. Источник модели вернул HTTP 503" };
  assert.equal(localizeAPIError(modelHTTP, en), "Could not install the model. The model source returned HTTP 503");
  assert.equal(localizeAPIError(modelHTTP, kk), "Модельді орнату мүмкін болмады. Модель көзі HTTP 503 жауабын қайтарды");
  assert.equal(localizeAPIError(modelHTTP, ru), modelHTTP.error);
  const modelUnknown = { ...modelHTTP, error: "Не удалось установить модель. native detail" };
  assert.equal(localizeAPIError(modelUnknown, kk), "Модельді орнату мүмкін болмады. native detail");
  const pcm = { code: "narration_failed", error: "ошибка локального синтеза Phonon (native code 5)" };
  assert.equal(localizeAPIError(pcm, en), "Local Phonon synthesis failed (native code 5)");
  const audioTimeout = { code: "audio_download_failed", error: "Не удалось сохранить аудиокнигу за отведённое время" };
  assert.equal(localizeAPIError(audioTimeout, kk), "Аудиокітапты сақтау уақыты аяқталды. Қайта көріңіз");
  const prep = { code: "narration_failed", error: "в кеше недостаточно места для всей главы" };
  assert.equal(localizeAPIError(prep, en), "There is not enough cache space for the whole chapter");
  assert.equal(localizeAPIError({ error: "Произвольная диагностика" }, kk), "Произвольная диагностика");
});

test("native server diagnostics retain their details after translation", async () => {
  const { localizeAPIError } = await import("../static/core.js");
  const ru = (russian) => russian;
  const en = (ru, english) => english;
  const kk = (ru, en, kazakh) => kazakh;
  const rows = [
    ["выберите доступный адрес локальной сети", "Choose an available local network address", "Қолжетімді жергілікті желі мекенжайын таңдаңыз"],
    ["порт должен быть в диапазоне 0–65535", "The port must be between 0 and 65535", "Порт 0–65535 аралығында болуы керек"],
    ["некорректное приглашение", "Invalid invitation", "Шақыру жарамсыз"],
    ["сначала запустите сервер в настройках", "Start the server in Settings first", "Алдымен баптауларда серверді іске қосыңыз"],
    ["сначала запустите мобильный сервер в настройках", "Start the mobile server in Settings first", "Алдымен баптауларда мобильді серверді іске қосыңыз"],
    ["защищённый адрес недоступен", "The secure address is unavailable", "Қорғалған мекенжай қолжетімсіз"],
    ["защищённый адрес в локальной сети недоступен", "The secure address is unavailable on the local network", "Қорғалған мекенжай жергілікті желіде қолжетімсіз"],
    ["выберите книгу для ссылки", "Choose a book for the link", "Сілтеме үшін кітапты таңдаңыз"],
    ["не удалось запустить мобильный сервер: bind: address already in use", "Could not start the mobile server: bind: address already in use", "Мобильді серверді іске қосу мүмкін болмады: bind: address already in use"],
    ["ключ мобильного доступа: permission denied", "Mobile access key: permission denied", "Мобильді кіру кілті: permission denied"],
    ["Защищённый вход недоступен: certificate <error>", "Secure sign-in is unavailable: certificate <error>", "Қорғалған кіру қолжетімсіз: certificate <error>"],
    ["мобильный сервер остановлен: connection closed", "The mobile server stopped: connection closed", "Мобильді сервер тоқтады: connection closed"],
    ["Не удалось отозвать сохранённый токен: permission denied", "Could not revoke the saved token: permission denied", "Сақталған токенді кері қайтару мүмкін болмады: permission denied"],
    ["constructor: future diagnostic", "Home server error · constructor: future diagnostic", "Үй серверінің қатесі · constructor: future diagnostic"],
  ];
  for (const [error, english, kazakh] of rows) {
    const value = { code: "mobile_server", error };
    assert.equal(localizeAPIError(value, ru), error);
    assert.equal(localizeAPIError(value, en), english);
    assert.equal(localizeAPIError(value, kk), kazakh);
  }
});


test("shared settings diagnostics choose interface language and retain raw error code", async () => {
  const { apiResponseError } = await import("../static/core.js");
  const value = { code: "invalid_request", error: "размер шрифта: 12–48", error_en: "Font size: 12–48", error_kk: "Қаріп өлшемі: 12–48" };
  for (const [i, expected] of [value.error, value.error_en, value.error_kk].entries()) {
    const error = apiResponseError({ status: 400 }, value, (...labels) => labels[i]);
    assert.equal(error.message, expected);
    assert.equal(error.detail, value.error);
    assert.equal(error.code, value.code);
    assert.equal(error.status, 400);
  }
  const fallback = apiResponseError({ status: 400 }, { ...value, error_kk: null }, ru => ru);
  assert.equal(fallback.detail, value.error);
});

test("server account and setup diagnostics localize while preserving status and raw detail", async () => {
  const { apiResponseError } = await import("../static/core.js");
  const rows = [
    ["device_connect_unavailable", "подключение без пароля доступно в приложении по защищённому адресу домашнего сервера", "Passwordless connection is available in the app via the secure home server address", "Құпиясөзсіз қосылу қолданбада үй серверінің қорғалған мекенжайы арқылы қолжетімді"],
    ["audiobook_folder_owner", "импорт папки MP3 доступен владельцу в защищённом подключении", "The owner can import an MP3 folder over a secure connection", "Иесі MP3 папкасын қорғалған қосылым арқылы импорттай алады"],
    ["inpx_unavailable", "Личный индекс пока недоступен", "The personal index is not available yet", "Жеке индекс әзірге қолжетімсіз"],
    ["narration_install_owner", "установка голосов доступна владельцу в защищённом подключении", "The owner can install voices over a secure connection", "Иесі дауыстарды қорғалған қосылым арқылы орната алады"],
    ["folder_enrich_unavailable", "не удалось изменить задачу для этой подпапки", "Could not change the job for this subfolder", "Осы ішкі папканың тапсырмасын өзгерту мүмкін болмады"],
    ["inpx_unavailable", "Индекс пока недоступен", "The index is not available yet", "Индекс әзірге қолжетімсіз"],
    ["release_check_desktop", "фоновая проверка доступна в локальном настольном приложении", "Background update checks are available in the local desktop app", "Фондық жаңарту тексерісі жергілікті жұмыс үстелі қолданбасында қолжетімді"],
    ["release_check_running", "проверка обновлений уже выполняется", "An update check is already running", "Жаңартуларды тексеру жүріп жатыр"],
    ["device_profile", "двухфакторная защита доступна для учётных записей", "Two-factor authentication is available for accounts", "Есептік жазбалар үшін екі факторлы аутентификация қолжетімді"],
    ["ocr_requires_secure", "распознавание PDF доступно в защищённом подключении", "PDF text recognition is available over a secure connection", "PDF мәтінін тану қорғалған қосылымда қолжетімді"],
    ["release_check_owner", "проверка обновлений доступна владельцу в защищённом подключении", "The owner can check for updates over a secure connection", "Иесі жаңартуларды қорғалған қосылым арқылы тексере алады"],
    ["lan_reader_policy_owner", "гостевыми источниками управляет владелец в защищённом подключении", "The owner manages guest sources over a secure connection", "Иесі қонақтарға арналған дереккөздерді қорғалған қосылым арқылы басқарады"],
    ["opds_publication_owner", "каталогом OPDS управляет владелец в защищённом подключении", "The owner manages the OPDS catalog over a secure connection", "Иесі OPDS каталогын қорғалған қосылым арқылы басқарады"],
    ["too_many_attempts", "слишком много попыток входа, подождите минуту", "Too many sign-in attempts. Wait a minute", "Кіру әрекеті тым көп. Бір минут күтіңіз"],
    ["auth_unavailable", "служба входа временно недоступна", "Sign-in is temporarily unavailable", "Кіру қызметі уақытша қолжетімсіз"],
    ["device_revoked", "доступ устройства отозван владельцем библиотеки", "The library owner revoked this device’s access", "Кітапхана иесі бұл құрылғының кіру рұқсатын қайтарып алды"],
    ["invalid_device_token", "неверный или уже используемый ключ устройства", "The device key is invalid or already in use", "Құрылғы кілті жарамсыз немесе бұрыннан қолданыста"],
    ["invalid_invite", "приглашение неверно, истекло или уже использовано", "The invitation is invalid, expired, or already used", "Шақыру жарамсыз, мерзімі өткен немесе бұрын қолданылған"],
    ["folder_enrich_busy", "дождитесь окончания текущего обхода или извлечения сведений", "Wait for the current scan or metadata extraction to finish", "Ағымдағы тексеру немесе метадеректерді алу аяқталғанша күтіңіз"],
    ["source_scan_active", "дождитесь окончания текущего обновления источника", "Wait for the current source update to finish", "Дереккөздің ағымдағы жаңартуы аяқталғанша күтіңіз"],
    ["narration_install_busy", "установка серверного голоса уже выполняется", "A server voice is already being installed", "Сервер дауысы орнатылып жатыр"],
    ["narration_install_unavailable", "установщик серверных голосов недоступен", "The server voice installer is unavailable", "Сервер дауыстарын орнату құралы қолжетімсіз"],
    ["upgrade_required", "для учётной записи откройте защищённый адрес HTTPS", "Open the secure HTTPS address for your account", "Есептік жазба үшін қорғалған HTTPS мекенжайын ашыңыз"],
    ["upgrade_required", "для подключения и управления устройствами откройте защищённый адрес HTTPS", "Open the secure HTTPS address to connect and manage devices", "Құрылғыларды қосу және басқару үшін қорғалған HTTPS мекенжайын ашыңыз"],
    ["invalid_registration", "для новой учётной записи укажите никнейм из 2–32 букв, цифр или знаков ._-, кроме имени владельца", "For a new account, choose a nickname of 2–32 letters, digits or ._- characters, other than the owner’s name", "Жаңа есептік жазбаға иесінің атынан бөлек 2–32 әріптен, саннан немесе ._- таңбаларынан тұратын лақап ат таңдаңыз"],
    ["invalid_registration", "укажите корректный адрес электронной почты", "Enter a valid email address", "Жарамды электрондық пошта мекенжайын енгізіңіз"],
    ["invalid_registration", "введите непустой пароль объёмом до 512 байт без управляющих символов", "Enter a non-empty password of up to 512 bytes without control characters", "Басқару таңбалары жоқ, көлемі 512 байттан аспайтын бос емес құпиясөз енгізіңіз"],
    ["invalid_credentials", "проверьте никнейм, почту, пароль и код", "Check your nickname, email, password and code", "Лақап атыңызды, электрондық поштаңызды, құпиясөзіңізді және кодты тексеріңіз"],
    ["totp_required", "введите код из приложения-аутентификатора", "Enter the code from your authenticator app", "Аутентификатор қолданбасындағы кодты енгізіңіз"],
    ["invalid_registration", "никнейм или почта уже используются", "The nickname or email is already in use", "Лақап ат немесе электрондық пошта бұрыннан қолданыста"],
    ["invalid_request", "подтвердите установку серверного голоса и загрузку файлов", "Confirm the server voice installation and file download", "Сервер дауысын орнатуды және файлдарды жүктеуді растаңыз"],
    ["invalid_request", "выберите Shtorm Slow Q8 или Fast Q8", "Choose Shtorm Slow Q8 or Fast Q8", "Shtorm Slow Q8 немесе Fast Q8 таңдаңыз"],
  ];
  for (const [code, error, en, kk] of rows) {
    const response = { status: 403, statusText: "Forbidden" };
    for (const [index, expected] of [error, en, kk].entries()) {
      const localized = apiResponseError(response, { code, error }, (...languages) => languages[index]);
      assert.equal(localized.message, expected);
      assert.equal(localized.detail, error);
      assert.equal(localized.status, 403);
      assert.equal(localized.code, code);
    }
  }
  const raw = "connection refused";
  const labels = [
    ["audiobook_folder_owner", "Owner access required to import an audiobook", "Аудиокітапты импорттау үшін иесінің рұқсаты қажет"],
    ["auth_unavailable", "Sign-in unavailable", "Кіру қолжетімсіз"],
    ["device_connect_unavailable", "Device connection unavailable", "Құрылғыны қосу қолжетімсіз"],
    ["device_profile", "Account required", "Есептік жазба қажет"],
    ["device_revoked", "Device access revoked", "Құрылғыға кіру рұқсаты қайтарылған"],
    ["folder_enrich_busy", "Folder scan or metadata extraction is in progress", "Папканы тексеру немесе метадеректерді алу жүріп жатыр"],
    ["folder_enrich_unavailable", "Folder metadata extraction unavailable", "Папка метадеректерін алу қолжетімсіз"],
    ["inpx_unavailable", "Library index unavailable", "Кітапхана индексі қолжетімсіз"],
    ["invalid_device_token", "Invalid device key", "Құрылғы кілті жарамсыз"],
    ["invalid_invite", "Invalid invitation", "Шақыру жарамсыз"],
    ["invalid_registration", "Invalid account details", "Есептік жазба деректері жарамсыз"],
    ["invalid_credentials", "Invalid credentials", "Кіру деректері жарамсыз"],
    ["lan_reader_policy_owner", "Owner access required to manage guest sources", "Қонақтарға арналған дереккөздерді басқару үшін иесінің рұқсаты қажет"],
    ["narration_install_busy", "Voice installation in progress", "Дауыс орнатылып жатыр"],
    ["narration_install_owner", "Owner access required to install server voices", "Сервер дауыстарын орнату үшін иесінің рұқсаты қажет"],
    ["narration_install_unavailable", "Voice installation unavailable", "Дауыс орнату қолжетімсіз"],
    ["ocr_requires_secure", "Secure connection required for OCR", "Мәтінді тану үшін қорғалған қосылым қажет"],
    ["opds_publication_owner", "Owner access required to manage OPDS", "OPDS басқару үшін иесінің рұқсаты қажет"],
    ["release_check_desktop", "Local desktop application required", "Жергілікті жұмыс үстелі қолданбасы қажет"],
    ["release_check_owner", "Owner access required to check updates", "Жаңартуларды тексеру үшін иесінің рұқсаты қажет"],
    ["release_check_running", "Update check in progress", "Жаңартулар тексеріліп жатыр"],
    ["release_check_unavailable", "Update check unavailable", "Жаңартуларды тексеру қолжетімсіз"],
    ["source_scan_active", "Source scan in progress", "Дереккөз тексеріліп жатыр"],
    ["too_many_attempts", "Too many sign-in attempts", "Кіру әрекеті тым көп"],
    ["totp_required", "Authenticator code required", "Аутентификатор коды қажет"],
    ["upgrade_required", "Secure HTTPS connection required", "Қорғалған HTTPS қосылымы қажет"],
  ];
  for (const [code, en, kk] of labels) {
    const response = { status: 503 };
    assert.equal(apiResponseError(response, { code, error: raw }, (_, english) => english).message, `${en} · ${raw}`);
    assert.equal(apiResponseError(response, { code, error: raw }, (_, __, kazakh) => kazakh).message, `${kk} · ${raw}`);
  }
});


test("profile requests use the shared locale for specific account and device errors", async (t) => {
  const { profileRequest } = await import("../static/profile.js");
  for (const [code, error, path, expected] of [
    ["invalid_registration", "укажите корректный адрес электронной почты", "register", "Жарамды электрондық пошта мекенжайын енгізіңіз"],
    ["device_revoked", "доступ устройства отозван владельцем библиотеки", "devices", "Кітапхана иесі бұл құрылғының кіру рұқсатын қайтарып алды"],
  ]) {
    const fetch = t.mock.method(globalThis, "fetch", async () => new Response(JSON.stringify({ code, error }), { status: 403 }));
    try {
      await assert.rejects(profileRequest(path, undefined, (_, __, kk) => kk), failure => {
        assert.equal(failure.message, expected);
        assert.equal(failure.detail, error);
        assert.equal(failure.code, code);
        assert.equal(failure.status, 403);
        return true;
      });
    } finally {
      fetch.mock.restore();
    }
  }
});
