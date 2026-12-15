export const startupText = {
  en: {
    title: "Foliowake — Personal library",
    opening: "Opening your library…",
    loading: "Loading",
    skip: "Skip to content",
    notifications: "Notifications",
    failure: "Could not connect to Foliowake",
    advice: "Check the connection to your library and try again.",
    retry: "Retry",
    details: "Details",
  },
  ru: {
    title: "Foliowake — личная библиотека",
    opening: "Открываем вашу библиотеку…",
    loading: "Загрузка",
    skip: "Перейти к содержимому",
    notifications: "Уведомления",
    failure: "Не удалось подключиться к Foliowake",
    advice: "Проверьте подключение к библиотеке и повторите попытку.",
    retry: "Повторить",
    details: "Подробности",
  },
  kk: {
    title: "Foliowake — жеке кітапхана",
    opening: "Кітапханаңыз ашылып жатыр…",
    loading: "Жүктелуде",
    skip: "Мазмұнға өту",
    notifications: "Хабарландырулар",
    failure: "Foliowake жүйесіне қосылу мүмкін болмады",
    advice: "Кітапханаға қосылымды тексеріп, қайта көріңіз.",
    retry: "Қайталау",
    details: "Толығырақ",
  },
};

const preferenceKey = "libreshelf.startupLanguage";

export const supportsInterfaceLanguage = (language) => Object.prototype.hasOwnProperty.call(startupText, language);

export function interfaceLanguage(preference, preferred = globalThis.navigator?.languages) {
  if (supportsInterfaceLanguage(preference)) return preference;
  const languages = preferred?.length ? preferred : [globalThis.navigator?.language || ""];
  return languages.map((tag) => tag.toLowerCase().split(/[-_]/)[0]).find(supportsInterfaceLanguage) || "ru";
}

export function startupLanguage() {
  let saved;
  try { saved = localStorage.getItem(preferenceKey); } catch {}
  if (supportsInterfaceLanguage(saved)) return saved;
  return interfaceLanguage(window.foliowakeStartupLanguage);
}

export function rememberStartupLanguage(language) {
  try {
    if (supportsInterfaceLanguage(language)) localStorage.setItem(preferenceKey, language);
    else localStorage.removeItem(preferenceKey);
  } catch {}
}

export function applyDocumentLanguage(language) {
  const text = startupText[language];
  document.documentElement.lang = language;
  document.querySelector(".skip-link").textContent = text.skip;
  document.getElementById("toasts").setAttribute("aria-label", text.notifications);
}

const loading = typeof document !== "undefined" && document.querySelector("[data-startup-loading]");
if (loading) {
  const language = startupLanguage();
  const text = startupText[language];
  applyDocumentLanguage(language);
  document.title = text.title;
  loading.querySelector("p").textContent = text.opening;
  loading.querySelector(".spinner").setAttribute("aria-label", text.loading);
}
