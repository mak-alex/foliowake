const reasons = {
  crash: ["Необработанное исключение Android", "Unhandled Android exception", "Өңделмеген Android ерекшелігі"],
  native_crash: ["Сбой нативного кода Android", "Android native code crash", "Android нативті кодының ақауы"],
  anr: ["Android остановил зависший процесс", "Android stopped an unresponsive process", "Android жауап бермеген процесті тоқтатты"],
  low_memory: ["Android освободил память и остановил процесс", "Android stopped the process to free memory", "Android жадты босату үшін процесті тоқтатты"],
  renderer_gone: ["Процесс Android WebView завершился", "The Android WebView process exited", "Android WebView процесі аяқталды"],
  go_fatal: ["Аварийное завершение настольного приложения", "The desktop app crashed", "Компьютер қолданбасы ақаумен жабылды"],
};
const stages = {
  narration_start: ["Подготовка озвучки", "Preparing narration", "Дыбыстау дайындалып жатыр"],
  narration_play: ["Воспроизведение озвучки", "Playing narration", "Дыбыстау ойнатылып жатыр"],
  narration_pause: ["Пауза озвучки", "Narration paused", "Дыбыстау кідіртілді"],
  narration_stop: ["Остановка озвучки", "Narration stopped", "Дыбыстау тоқтатылды"],
  narration_failed: ["Ошибка озвучки", "Narration failed", "Дыбыстау қатесі"],
};
const versionPattern = /^\d{1,4}\.\d{1,4}\.\d{1,4}(?:-[a-z0-9.-]{1,16})?$/i;
const framePattern = /^(?:main\.|libreshelf[/-]|github\.com\/egoist\/mygo[./])[a-z0-9_./()*\[\]-]{1,145}$/i;
const owns = (record, key) => Object.prototype.hasOwnProperty.call(record, key);

const russian = (ru) => ru;

export function crashReport(history, now = Date.now(), translate = russian) {
  const platform = history?.platform;
  const os = { darwin: "macOS", linux: "Linux", windows: "Windows" };
  const event = (Array.isArray(history?.events) ? history.events : []).slice(0, 8).find((item) =>
    owns(reasons, item?.reason) && Number.isSafeInteger(item.timestamp_ms) &&
    item.timestamp_ms > 0 && item.timestamp_ms <= now + 60_000);
  const current = versionPattern.test(history?.version) ? history.version : "";
  const version = versionPattern.test(event?.version) ? event.version : current;
  const environment = (tr) => platform === "android"
    ? /^Android \d{1,2}(?:\.\d{1,2}){0,2} \(API \d{1,3}\)$/.test(history.os_version) ? history.os_version : "Android"
    : [owns(os, history?.os) ? os[history.os] : tr("Настольное приложение", "Desktop app", "Компьютер қолданбасы"),
      /^(amd64|arm64|386)$/.test(history?.arch) ? history.arch : ""].filter(Boolean).join(" · ");
  const frames = Array.isArray(event?.frames) ? event.frames.slice(0, 16).filter((frame) =>
    typeof frame === "string" && framePattern.test(frame)).slice(0, 6) : [];
  const reason = (tr) => event ? tr(...reasons[event.reason]) : "";
  const diagnostics = (tr) => event ? [
    tr("Время UTC: ", "UTC time: ", "UTC уақыты: ") + new Date(event.timestamp_ms).toISOString(),
    ...(event.version !== version && version ? [tr("Установленная версия на момент отчёта: ", "Installed version at report time: ", "Есеп кезіндегі орнатылған нұсқа: ") + version] : []),
    ...(owns(stages, event.activity) ? [tr("Последнее действие: ", "Last activity: ", "Соңғы әрекет: ") + tr(...stages[event.activity])] : []),
    ...(typeof event.foreground === "boolean" ? [tr("Видимый процесс: ", "Visible process: ", "Көрінетін процесс: ") +
      (event.foreground ? tr("да", "yes", "иә") : tr("нет", "no", "жоқ"))] : []),
    ...(Number.isSafeInteger(event.rss_kib) && event.rss_kib > 0 && event.rss_kib <= 1_000_000_000
      ? [tr("Память по последнему замеру: ", "Memory at last sample: ", "Соңғы өлшемдегі жад: ") +
        Math.round(event.rss_kib / 1024) + tr(" МиБ", " MiB", " МиБ")] : []),
    ...(["crashed", "killed"].includes(event.detail) ? ["WebView: " + event.detail] : []),
    ...(frames.length ? [tr("Кадры стека Foliowake:", "Foliowake stack frames:", "Foliowake стек кадрлары:"), ...frames] : []),
  ] : [];

  const issue = new URL("https://github.com/mak-alex/foliowake/issues/new");
  issue.search = new URLSearchParams({
    template: "bug.yml",
    title: reason(russian) || "Сбой Foliowake",
    version,
    environment: environment(russian),
    result: reason(russian),
    attachments: diagnostics(russian).join("\n"),
  });
  const preview = [version ? "Foliowake " + version : "", environment(translate), reason(translate), ...diagnostics(translate)].filter(Boolean).join("\n");
  return { issue: issue.href, preview, hasEvent: !!event, recent: !!event && now - event.timestamp_ms <= 24 * 60 * 60 * 1000 };
}
