// Геометрия иконок едина для навигации, кнопок и доступных подписей.
const paths = {
  home: '<path d="m3 10 9-7 9 7v11h-6v-7H9v7H3Z"/>',
  book: '<path d="M12 5c-3-2-6-2-9-1v15c3-1 6-1 9 1 3-2 6-2 9-1V4c-3-1-6-1-9 1Z"/><path d="M12 5v15"/>',
  library: '<path d="M3 4h4v16H3zM10 4h4v16h-4zM17 4l4 1-2 15-4-1z"/>',
  read: '<path d="M12 5c-3-2-6-2-9-1v15c3-1 6-1 9 1 3-2 6-2 9-1V4c-3-1-6-1-9 1Z"/><path d="M12 5v15M6 8h3M15 8h3M6 12h3M15 12h3"/>',
  search: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 5 5"/>',
  notes: '<path d="M20 12v8H4V4h9M9 15l1-4L19 2l3 3-9 9-4 1Z"/>',
  collections: '<path d="M3 6h7l2 2h9v12H3zM3 6V3h7l2 2h8"/>',
  stats: '<path d="M4 13h3v8H4zM10 8h3v13h-3zM16 3h3v18h-3z"/>',
  settings:
    '<path d="m10 2-1 3-3 1-3-1-1 4 3 2v3l-2 2 2 4 3-1 3 1 1 2 4-1 1-3 2-2 3-1-1-4-3-1-1-3-2-2-4-1Z"/><circle cx="12" cy="12" r="3"/>',
  region: '<path d="M3 5h18v14H3z" stroke-dasharray="3 2"/>',
  grid: '<path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z"/>',
  list: '<path d="M9 5h12M9 12h12M9 19h12M3 5h1M3 12h1M3 19h1"/>',
  filter: '<path d="M3 4h18l-7 8v7l-4 2v-9Z"/>',
  chevron: '<path d="m7 10 5 5 5-5"/>',
  left: '<path d="m15 5-7 7 7 7"/>',
  right: '<path d="m9 5 7 7-7 7"/>',
  close: '<path d="m6 6 12 12M18 6 6 18"/>',
  plus: '<path d="M12 4v16M4 12h16"/>',
  minus: '<path d="M4 12h16"/>',
  heart:
    '<path d="M20 5c-3-3-6-1-8 1-2-2-5-4-8-1-5 5 2 11 8 15 6-4 13-10 8-15Z"/>',
  star: '<path d="m12 2 3 6 7 1-5 5 1 7-6-3-6 3 1-7-5-5 7-1Z"/>',
  more: '<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
  folder: '<path d="M3 5h7l2 3h9v12H3Z"/>',
  globe:
    '<circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/>',
  download: '<path d="M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5"/>',
  refresh:
    '<path d="M20 8a8 8 0 0 0-14-3L3 8m0-5v5h5M4 16a8 8 0 0 0 14 3l3-3m0 5v-5h-5"/>',
  check: '<path d="m5 12 4 4L19 6"/>',
  warning: '<path d="m12 3 10 18H2Zm0 6v5m0 3v1"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10v1"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v6l4 2"/>',
  quote: '<path d="M4 5h6v7H6v6H3V9l1-4ZM15 5h6v7h-4v6h-3V9l1-4Z"/>',
  moon: '<path d="M20 15A9 9 0 0 1 9 3a9 9 0 1 0 11 12Z"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M19 5l-1 1M6 18l-1 1"/>',
  key: '<path d="M3 5h18v14H3zM6 9h1m3 0h1m3 0h1m3 0h1M6 13h1m3 0h8"/>',
  trash: '<path d="M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7"/>',
  bookmark: '<path d="M6 3h12v18l-6-4-6 4Z"/>',
  edit: '<path d="m15 4 5 5M3 21l2-7L17 2l5 5L10 19l-7 2Z"/>',
  file: '<path d="M5 2h9l5 5v15H5ZM14 2v6h5M8 12h8m-8 4h8"/>',
  sidebar:
    '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18"/>',
  fullscreen: '<path d="M3 9V3h6m6 0h6v6M3 15v6h6m6 0h6v-6"/>',
  copy: '<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>',
  share: '<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="m8.7 10.4 6.6-3.8M8.7 13.6l6.6 3.8"/>',
  pause: '<path d="M7 4h3v16H7zM14 4h3v16h-3z"/>',
  headphones: '<path d="M3 15v-3a9 9 0 0 1 18 0v3M3 13h4v7H5a2 2 0 0 1-2-2zM21 13h-4v7h2a2 2 0 0 0 2-2z"/>',
  play: '<path d="m7 3 14 9-14 9Z"/>',
  stop: '<rect x="5" y="5" width="14" height="14" rx="2"/>',
  code: '<path d="m8 6-6 6 6 6m8-12 6 6-6 6m-3-15-2 18"/>',
  bell: '<path d="M5 17h14l-2-4V8a5 5 0 0 0-10 0v5Zm5 3h4"/>',
  tag: '<path d="m3 3 9 0 10 10-9 9L3 12Z"/><circle cx="7" cy="7" r="1"/>',
  user: '<circle cx="12" cy="7" r="4"/><path d="M4 21v-3a8 8 0 0 1 16 0v3Z"/>',
  layers: '<path d="m12 2 10 5-10 5L2 7Zm-10 10 10 5 10-5M2 17l10 5 10-5"/>',
  database:
    '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 4 16 4 16 0V5M4 12c0 4 16 4 16 0"/>',
  palette:
    '<path d="M12 3c-5 0-9 4-9 9s4 9 9 9c3 0 2-4 4-4h2c5 0 5-14-6-14Z"/><circle cx="7" cy="10" r="1"/><circle cx="11" cy="6" r="1"/><circle cx="16" cy="8" r="1"/>',
  image:
    '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8" cy="8" r="2"/><path d="m3 18 6-6 4 4 3-4 5 6"/>',
  undo: '<path d="M3 10h10a7 7 0 0 1 0 14M3 10l5-5m-5 5 5 5"/>',
  external: '<path d="M14 3h7v7m0-7L10 14M10 3H3v18h18v-7"/>',
  menu: '<path d="M3 6h18M3 12h18M3 18h18"/>',
  rotate: '<path d="M4 9a8 8 0 1 1 0 6M4 3v6h6"/>',
  typography:
    '<path d="m2 20 6-16 6 16M4 15h8m4-4c6-3 6 5 0 5v4h6M16 16c6-3 6 4 0 4"/>',
  exit: '<path d="M9 3H3v18h6m5-15 6 6-6 6m-7-6h13"/>',
  calendar:
    '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 2v6m10-6v6M3 11h18"/>',
  chevrons: '<path d="m5 9 7-6 7 6m-14 6 7 6 7-6"/>',
};
export function icon(name, cls = "") {
  return `<svg class="icon ${cls}" viewBox="0 0 24 24" aria-hidden="true">${paths[name] || paths.book}</svg>`;
}
