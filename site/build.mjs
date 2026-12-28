import { copyFile, mkdir, readFile, writeFile } from "node:fs/promises";
import { latestRelease, packages, repository } from "./releases.mjs";

const output = new URL("../dist/site/", import.meta.url);
const root = new URL("../", import.meta.url);
const siteURL = "https://mak-alex.github.io/foliowake/";
const folioInkURL = "https://mak-alex.github.io/folioink/";
const folioInkRepository = "https://github.com/mak-alex/folioink";
const languages = { en: ["English", "", "en_US"], ru: ["Русский", "ru/", "ru_RU"], kk: ["Қазақша", "kk/", "kk_KZ"] };
const previews = {
  desktop: ["desktop-library.webp", "desktop-catalog.gif", 1440, 911],
  web: ["reader-web.webp", "web-reader.gif", 1240, 820],
  android: ["android-reader.webp", "android-reader.gif", 500, 1112],
};
const media = [...Object.values(previews).flatMap(([poster, clip]) => [poster, clip]), "notes.webp", "folioink-catalog.png", "folioink-footnote.png"];
const studyPreviews = {
  notebooks: "study-note.webp",
  pdf: "pdf-region.webp",
  review: "review-card.webp",
};
const wikiPages = {
  en: { guide: "EN-Home", installation: "EN-Installation", desktop: "EN-Library", web: "EN-Home-Server", android: "EN-Android", notes: "EN-Collections", study: "EN-Study-workflows" },
  ru: { guide: "Home", installation: "Установка-и-первый-запуск", desktop: "Библиотека-и-поиск", web: "Домашний-сервер", android: "Чтение-на-Android", notes: "Коллекции-и-заметки", study: "Работа-и-учёба" },
  kk: { guide: "KK-Home", installation: "KK-Installation", desktop: "KK-Library", web: "KK-Home-Server", android: "KK-Android", notes: "KK-Collections", study: "KK-Study-workflows" },
};
const roadmap = repository + "/issues/13";
const arrows = {
  download: '<path d="M12 3v12m-5-5 5 5 5-5M5 20h14"/>',
  right: '<path d="M4 12h15m-6-6 6 6-6 6"/>',
  external: '<path d="M7 17 17 7M7 7h10v10"/>',
  play: '<path d="m9 5 11 7-11 7z"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c-5 5-5 13 0 18 5-5 5-13 0-18Z"/>',
  reading: '<path d="M3 5c4-1 7 0 9 2 2-2 5-3 9-2v14c-4-1-7 0-9 2-2-2-5-3-9-2zM12 7v14"/>',
  offline: '<rect x="7" y="2" width="10" height="20" rx="2"/><path d="M11 18h2m-4-7 2 2 4-4"/>',
  server: '<rect x="3" y="4" width="18" height="6" rx="2"/><rect x="3" y="14" width="18" height="6" rx="2"/><path d="M7 7h.01M7 17h.01m5-10h5m-5 10h5"/>',
};
const icon = (name) => `<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${arrows[name]}</svg>`;
const esc = (value) => value.replace(/[&<>"']/g, (mark) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[mark]);

function render(t, locale, release, showStudy) {
  const [language, folder, ogLanguage] = languages[locale];
  const upstream = folder ? "../" : "./";
  const asset = (name) => upstream + "assets/" + name;
  const preview = (name) => asset(locale + "/" + name);
  const canonical = siteURL + folder;
  const wiki = repository + "/wiki/";
  const guide = wiki + encodeURIComponent(wikiPages[locale].guide);
  const installation = wiki + encodeURIComponent(wikiPages[locale].installation);
  const navigation = Object.entries(languages).map(([code, [label, path]]) =>
    `<a data-language href="${upstream + path || "./"}" lang="${code}" hreflang="${code}"${code === locale ? ' aria-current="page"' : ""}>${label}</a>`).join("");
  const demoCards = Object.entries(previews).map(([type, [poster, clip, width, height]]) => {
    const demo = t.experiences[type];
    return `<article class="demo-card">
          <div class="demo-card-copy"><p class="eyebrow">${esc(demo.label)}</p>
            <h3>${esc(demo.title)}</h3><p>${esc(demo.description)}</p>
            <a class="text-link" href="${wiki + encodeURIComponent(wikiPages[locale][type])}">${esc(demo.guide)}${icon("right")}</a>
          </div>
          <div class="demo-visual demo-visual-${type}">
            <img id="demo-${type}" src="${preview(poster)}" width="${width}" height="${height}" alt="${esc(demo.alt)}" loading="lazy" decoding="async">
          </div>
          <button class="demo-toggle" type="button" hidden aria-controls="demo-${type}" data-poster="${preview(poster)}" data-clip="${preview(clip)}" data-stop="${esc(demo.stop)}">${icon("play")}<span>${esc(demo.play)}</span></button>
        </article>`;
  }).join("");
  const featureCards = ["reading", "offline", "server"].map((type) =>
    `<article class="feature-card"><span class="feature-icon">${icon(type)}</span><h3>${esc(t.features[type].title)}</h3><p>${esc(t.features[type].description)}</p></article>`).join("");
  const studySection = showStudy ? `
    <section class="section container" id="study">
      <div class="section-heading">
        <h2>${esc(t.study.title)}</h2>
        <a class="text-link" href="${wiki + encodeURIComponent(wikiPages[locale].study)}">${esc(t.study.guide)}${icon("right")}</a>
      </div>
      <div class="demo-grid">${Object.entries(studyPreviews).map(([type, name]) => {
        const item = t.study[type];
        return `<article class="demo-card">
          <div class="demo-card-copy"><h3>${esc(item.title)}</h3><p>${esc(item.description)}</p></div>
          <div class="demo-visual"><img src="${preview(name)}" width="1240" height="940" alt="${esc(item.alt)}" loading="lazy" decoding="async"></div>
        </article>`;
      }).join("")}</div>
    </section>` : "";
  const downloads = Object.entries(packages).map(([platform, targets]) => {
    const items = targets.flatMap(([arch, key, title]) => {
      const url = release.downloads.get(key);
      const label = [t.downloads[platform], arch, t.downloads[title]].join(" · ");
      return url ? [`<li><a href="${esc(url)}" aria-label="${esc(label)}"><span><span class="architecture">${arch}</span><span class="package-kind">${esc(t.downloads[title])}</span></span>${icon("download")}</a></li>`] : [];
    });
    return items.length ? `<article class="download-card"><h3>${esc(t.downloads[platform])}</h3><ul>${items.join("")}</ul></article>` : "";
  }).join("");
  const checksum = release.downloads.get("SHA256SUMS");
  return `<!doctype html>
<html lang="${locale}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>${esc(t.meta.title)}</title>
  <meta name="description" content="${esc(t.meta.description)}">
  <meta name="theme-color" content="#f7f2ea">
  <link rel="canonical" href="${canonical}">
  ${Object.entries(languages).map(([code, [, path]]) => `<link rel="alternate" hreflang="${code}" href="${siteURL + path}">`).join("\n  ")}
  <link rel="alternate" hreflang="x-default" href="${siteURL}">
  <meta property="og:type" content="website">
  <meta property="og:site_name" content="Foliowake">
  <meta property="og:locale" content="${ogLanguage}">
  <meta property="og:url" content="${canonical}">
  <meta property="og:title" content="${esc(t.meta.title)}">
  <meta property="og:description" content="${esc(t.meta.description)}">
  <meta property="og:image" content="${siteURL}assets/${locale}/desktop-library.webp">
  <meta property="og:image:width" content="1440">
  <meta property="og:image:height" content="911">
  <meta property="og:image:alt" content="${esc(t.hero.previewAlt)}">
  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:image:alt" content="${esc(t.hero.previewAlt)}">
  <link rel="icon" href="${asset("favicon.svg")}" type="image/svg+xml">
  <link rel="apple-touch-icon" href="${asset("touch-icon.png")}">
  <link rel="stylesheet" href="${asset("styles.css")}">
  <script defer src="${asset("interactions.js")}"></script>
</head>
<body>
  <a class="skip" href="#main">${esc(t.nav.skip)}</a>
  <header class="masthead">
    <div class="container masthead-inner">
      <a class="brand" href="${upstream + folder}"><img src="${asset("touch-icon.png")}" alt="" width="32" height="32">Foliowake</a>
      <nav class="page-nav">
        <a href="#features">${esc(t.nav.features)}</a>
        <a href="#downloads">${esc(t.nav.downloads)}</a>
        <a href="${guide}">${esc(t.nav.guide)}</a>
      </nav>
      <nav class="languages" aria-label="${esc(t.nav.language)}" title="${language}">${icon("globe")}${navigation}</nav>
    </div>
  </header>
  <main id="main" tabindex="-1">
    <section class="hero">
      <div class="container hero-inner">
        <div class="hero-copy">
          <p class="eyebrow">${esc(t.hero.eyebrow)}</p>
          <h1>${esc(t.hero.title)} <em>${esc(t.hero.accent)}</em></h1>
          <p class="hero-description">${esc(t.hero.description)}</p>
          <div class="hero-actions">
            <a class="button primary" href="#downloads">${icon("download")}${esc(t.hero.download)}</a>
            <a class="text-link" href="#showcase">${esc(t.hero.showcase)}${icon("right")}</a>
          </div>
          <a class="text-link hero-picco" href="#picco">${icon("reading")}${esc(t.hero.picco)}${icon("right")}</a>
        </div>
        <div class="hero-media">
          <img class="hero-desktop" src="${preview("desktop-library.webp")}" width="1440" height="911" alt="${esc(t.hero.previewAlt)}" fetchpriority="high">
          <img class="hero-phone" src="${preview("android-reader.webp")}" width="500" height="1112" alt="">
        </div>
      </div>
    </section>
    <section class="section container" id="showcase">
      <div class="section-heading"><h2>${esc(t.experiences.title)}</h2><p>${esc(t.experiences.description)}</p></div>
      <div class="demo-grid">${demoCards}</div>
    </section>
    <section class="feature-section" id="features">
      <div class="section container">
        <div class="section-heading"><h2>${esc(t.features.title)}</h2><p>${esc(t.features.description)}</p></div>
        <div class="feature-grid">
          ${featureCards}
          <article class="picco" id="picco">
            <div>
              <p class="eyebrow">FolioWake + FolioInk</p>
              <h3>${esc(t.picco.title)}</h3>
              <p class="picco-description">${esc(t.picco.description)}</p>
              <p class="picco-availability">${esc(t.picco.availability)}</p>
              <div class="picco-actions">
                <a class="button primary" href="${folioInkURL + folder}" hreflang="${locale}">${esc(t.picco.site)}${icon("right")}</a>
                <a class="text-link" href="${folioInkRepository}/wiki/${locale.toUpperCase()}-FolioWake" hreflang="${locale}">${esc(t.picco.guide)}</a>
                <a class="text-link" href="${folioInkRepository}/releases/tag/v0.3.0">folioink-setup.bin${icon("external")}</a>
              </div>
            </div>
            <div class="picco-pair">
              <img src="${preview("folioink-catalog.png")}" alt="${esc(t.picco.catalogAlt)}" width="480" height="800" loading="lazy">
              <img src="${preview("folioink-footnote.png")}" alt="${esc(t.picco.footnoteAlt)}" width="480" height="800" loading="lazy">
            </div>
          </article>
        </div>
      </div>
    </section>
    <section class="section container" id="quote">
      <div class="section-heading"><h2>${esc(t.quote.title)}</h2></div>
      <div class="quote-guide">
        <div>
          <ol>${t.quote.steps.map((step) => `<li>${esc(step)}</li>`).join("")}</ol>
          <a class="text-link" href="${wiki + encodeURIComponent(wikiPages[locale].notes)}">${esc(t.quote.guide)}${icon("right")}</a>
        </div>
        <figure>
          <img src="${preview("notes.webp")}" alt="${esc(t.quote.alt)}" width="1240" height="940" loading="lazy">
          <figcaption>${esc(t.quote.caption)}</figcaption>
        </figure>
      </div>
    </section>${studySection}
    <section class="section container" id="downloads">
      <div class="downloads">
        <div class="section-heading">
          <h2>${esc(t.downloads.title)}</h2>
          <p>${esc(t.downloads.description)}</p>
          <a class="version" href="${esc(release.page)}">${esc(t.downloads.latest)}${release.version ? " · " + esc(release.version) : ""}${icon("external")}</a>
        </div>
        ${downloads ? `<div class="download-grid">${downloads}</div>` : `<p class="release-fallback">${esc(t.downloads.releaseUnavailable)}</p>`}
        <div class="release-links">
          <a href="${repository}/releases">${esc(t.downloads.all)} ${icon("external")}</a>
          <a href="${folioInkRepository}/releases/latest">${esc(t.picco.download)} ${icon("external")}</a>
          <a href="${installation}">${esc(t.downloads.guide)} ${icon("external")}</a>
          ${checksum ? `<a href="${esc(checksum)}">${esc(t.downloads.checksums)} ${icon("download")}</a>` : ""}
        </div>
      </div>
    </section>
  </main>
  <footer class="container footer">
    <div><a class="brand" href="${upstream + folder}"><img src="${asset("touch-icon.png")}" alt="" width="32" height="32">Foliowake</a><p>${esc(t.footer.tagline)}</p></div>
    <nav>
      <a href="${guide}">${esc(t.footer.guide)}</a>
      <a href="${folioInkURL + folder}" hreflang="${locale}">${esc(t.hero.picco)} ${icon("external")}</a>
      <a href="${roadmap}">${esc(t.footer.roadmap)}</a>
      <a href="${repository}" aria-label="${esc(t.nav.repository)}">${esc(t.footer.source)} ${icon("external")}</a>
      <a href="${esc(release.page)}">${esc(t.footer.release)}</a>
      <a href="${repository}/blob/main/LICENSE">${esc(t.footer.license)}</a>
      <a href="${repository}/blob/main/docs/THIRD_PARTY.md">${esc(t.footer.thirdParty)}</a>
    </nav>
  </footer>
</body>
</html>
`;
}

const release = await latestRelease();
const [major, minor, patch] = release.version.slice(1).split(".").map(Number);
const showStudy = major > 0 || minor > 3 || (minor === 3 && patch >= 6);
await mkdir(new URL("assets/", output), { recursive: true });
const files = [
  ...["favicon.svg", "touch-icon.png"].map((name) => ["web/static/" + name, name]),
  ...["roboto-flex-latin.woff2", "roboto-flex-latin-ext.woff2", "roboto-flex-cyrillic.woff2", "roboto-flex-cyrillic-ext.woff2", "OFL.txt"]
    .map((name) => ["web/static/reader-font/" + name, name]),
  ...["styles.css", "interactions.js"].map((name) => ["site/" + name, name]),
];
await Promise.all(files.map(([source, destination]) => copyFile(new URL(source, root), new URL("assets/" + destination, output))));
await Promise.all(Object.entries(languages).map(async ([locale, [, folder]]) => {
  const previewDir = new URL("assets/" + locale + "/", output);
  await mkdir(previewDir, { recursive: true });
  const images = showStudy ? media.concat(Object.values(studyPreviews)) : media;
  await Promise.all(images.map((name) => copyFile(new URL("docs/media/" + locale + "/" + name, root), new URL(name, previewDir))));
  const strings = JSON.parse(await readFile(new URL("locales/" + locale + ".json", import.meta.url), "utf8"));
  const directory = new URL(folder, output);
  await mkdir(directory, { recursive: true });
  await writeFile(new URL("index.html", directory), render(strings, locale, release, showStudy));
}));
console.log("dist/site · EN / RU / KK · " + (release.version || "GitHub Releases"));
