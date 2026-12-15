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
