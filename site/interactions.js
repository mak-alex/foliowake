const languages = document.querySelectorAll("[data-language]");
const languagePages = Array.from(languages, (link) => link.href);
const currentPage = new URL(window.location.href);
if (currentPage.searchParams.get("lang") === "auto") {
  const available = new Map(Array.from(languages, (link) => [link.hreflang, link.href]));
  const preferred = (navigator.languages || [navigator.language])
    .map((language) => language.split("-")[0].toLowerCase())
    .find((language) => available.has(language)) || "en";
  const target = new URL(available.get(preferred));
  currentPage.searchParams.delete("lang");
  target.search = currentPage.search;
  target.hash = currentPage.hash;
  if (target.pathname === currentPage.pathname) history.replaceState(history.state, "", target);
  else window.location.replace(target);
}
function preserveSection() {
  languages.forEach((link, index) => {
    link.href = languagePages[index] + window.location.hash;
  });
}
window.addEventListener("hashchange", preserveSection);
preserveSection();

const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
for (const button of document.querySelectorAll(".demo-toggle")) {
  const image = document.getElementById(button.getAttribute("aria-controls"));
  const label = button.querySelector("span");
  const play = label.textContent;
  let playing = false;
  function showDemo(next) {
    playing = next;
    image.src = playing ? button.dataset.clip : button.dataset.poster;
    label.textContent = playing ? button.dataset.stop : play;
    button.classList.toggle("playing", playing);
  }
  button.hidden = reducedMotion.matches;
  reducedMotion.addEventListener("change", () => {
    if (reducedMotion.matches) showDemo(false);
    button.hidden = reducedMotion.matches;
  });
  button.addEventListener("click", () => showDemo(!playing));
}
