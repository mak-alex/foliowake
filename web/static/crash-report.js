const reasons = {
  crash: "Необработанное исключение Android",
  native_crash: "Сбой нативного кода Android",
  anr: "Android остановил зависший процесс",
  low_memory: "Android освободил память и остановил процесс",
  renderer_gone: "Процесс Android WebView завершился",
  go_fatal: "Аварийное завершение настольного приложения",
};
const stages = {
  narration_start: "Подготовка озвучки",
  narration_play: "Воспроизведение озвучки",
  narration_pause: "Пауза озвучки",
  narration_stop: "Остановка озвучки",
  narration_failed: "Ошибка озвучки",
};
const versionPattern = /^\d{1,4}\.\d{1,4}\.\d{1,4}(?:-[a-z0-9.-]{1,16})?$/i;
const framePattern = /^(?:main\.|libreshelf[/-]|github\.com\/egoist\/mygo[./])[a-z0-9_./()*\[\]-]{1,145}$/i;
const owns = (record, key) => Object.prototype.hasOwnProperty.call(record, key);

export function crashReport(history, now = Date.now()) {
  const platform = history?.platform;
  const os = { darwin: "macOS", linux: "Linux", windows: "Windows" };
  const event = (Array.isArray(history?.events) ? history.events : []).slice(0, 8).find((item) =>
    owns(reasons, item?.reason) && Number.isSafeInteger(item.timestamp_ms) &&
    item.timestamp_ms > 0 && item.timestamp_ms <= now + 60_000);
  const current = versionPattern.test(history?.version) ? history.version : "";
  const version = versionPattern.test(event?.version) ? event.version : current;
  const environment = platform === "android"
    ? /^Android \d{1,2}(?:\.\d{1,2}){0,2} \(API \d{1,3}\)$/.test(history.os_version) ? history.os_version : "Android"
    : [owns(os, history?.os) ? os[history.os] : "Настольное приложение",
      /^(amd64|arm64|386)$/.test(history?.arch) ? history.arch : ""].filter(Boolean).join(" · ");
  const reason = event ? reasons[event.reason] : "";
  const lines = event ? [
    "Время UTC: " + new Date(event.timestamp_ms).toISOString(),
    ...(event.version !== version && version ? ["Установленная версия на момент отчёта: " + version] : []),
    ...(owns(stages, event.activity) ? ["Последнее действие: " + stages[event.activity]] : []),
    ...(typeof event.foreground === "boolean" ? ["Видимый процесс: " + (event.foreground ? "да" : "нет")] : []),
    ...(Number.isSafeInteger(event.rss_kib) && event.rss_kib > 0 && event.rss_kib <= 1_000_000_000
      ? ["Память по последнему замеру: " + Math.round(event.rss_kib / 1024) + " МиБ"] : []),
    ...(["crashed", "killed"].includes(event.detail) ? ["WebView: " + event.detail] : []),
  ] : [];
  const frames = Array.isArray(event?.frames) ? event.frames.slice(0, 16).filter((frame) =>
    typeof frame === "string" && framePattern.test(frame)).slice(0, 6) : [];
  if (frames.length) lines.push("Кадры стека Foliowake:", ...frames);

  const issue = new URL("https://github.com/mak-alex/foliowake/issues/new");
  issue.search = new URLSearchParams({
    template: "bug.yml",
    title: reason || "Сбой Foliowake",
    version,
    environment,
    result: reason,
    attachments: lines.join("\n"),
  });
  const preview = [version ? "Foliowake " + version : "", environment, reason, ...lines].filter(Boolean).join("\n");
  return { issue: issue.href, preview, hasEvent: !!event, recent: !!event && now - event.timestamp_ms <= 24 * 60 * 60 * 1000 };
}
