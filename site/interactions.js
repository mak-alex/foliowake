const languages = document.querySelectorAll("[data-language]");
const languagePages = Array.from(languages, (link) => link.href);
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
