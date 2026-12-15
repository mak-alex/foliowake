import { escapeHTML } from "./core.js";

const equalityFields = ["title", "author", "series", "language", "genre", "format", "status", "source_id", "availability", "favorite", "has_cover", "has_description", "index_deleted", "year", "rating", "added_at"];
const textFields = ["title", "author", "series", "description"];
const numericFields = ["year", "rating", "added_at"];
const booleanFields = ["favorite", "has_cover", "has_description", "index_deleted"];
const isGroup = (op) => ["and", "or", "not"].includes(op);
const condition = () => ({ op: "eq", field: "language", value: "" });

function choices(op) {
  if (op === "match") return textFields;
  if (op === "range") return numericFields;
  return equalityFields;
}

function normalizeDraft(node) {
  if (isGroup(node.op)) {
    const children = node.children?.length ? node.children : [condition()];
    return { op: node.op, children: (node.op === "not" ? children.slice(0, 1) : children).map(normalizeDraft) };
  }
  const allowed = choices(node.op);
  const field = allowed.includes(node.field) ? node.field : allowed[0];
  return { op: node.op, field, value: node.value ?? (booleanFields.includes(field) ? "true" : ""), min: node.min, max: node.max };
}

function numericValue(field, value, endOfDay = false) {
  if (value === "" || value == null) return undefined;
  if (field !== "added_at" || typeof value === "number") return Number(value);
  const midnight = Date.parse(`${value}T00:00:00Z`);
  return midnight + (endOfDay ? 86400000 - 1 : 0);
}

function encodedRule(node) {
  if (isGroup(node.op)) return { op: node.op, children: node.children.map(encodedRule) };
  const { op, field } = node;
  if (op === "range") return { op, field, min: numericValue(field, node.min), max: numericValue(field, node.max, true) };
  let value = node.value;
  if (booleanFields.includes(field)) value = String(value) === "true";
  else if (numericFields.includes(field)) value = numericValue(field, value);
  return { op, field, value };
}

export function ruleFieldLabels(tr, values = {}) {
  return {
    title: tr("Название", "Title", "Атауы"), author: tr("Автор", "Author", "Автор"), series: tr("Серия", "Series", "Серия"),
    language: tr("Язык", "Language", "Тіл"), genre: values.genre?.length ? tr("Жанр", "Genre", "Жанр") : tr("Код жанра", "Genre code", "Жанр коды"), format: tr("Формат", "Format", "Пішім"),
    status: tr("Статус", "Status", "Күйі"), source_id: values.source_id?.length ? tr("Источник", "Source", "Дереккөз") : tr("ID источника", "Source ID", "Дереккөздің ID нөмірі"), availability: tr("Доступность", "Availability", "Қолжетімділігі"),
    favorite: tr("Избранное", "Favorite", "Таңдаулылар"), has_cover: tr("Есть обложка", "Has cover", "Мұқабасы бар"), has_description: tr("Есть описание", "Has description", "Сипаттамасы бар"),
    description: tr("Описание", "Description", "Сипаттама"), index_deleted: tr("Пометка INPX DEL", "INPX deletion flag", "INPX DEL белгісі"),
    year: tr("Год", "Year", "Жыл"), rating: tr("Оценка", "Rating", "Баға"), added_at: tr("Дата добавления", "Date added", "Қосылған күні"),
  };
}

const opdsShelfValues = {
  title: (entry) => entry.metadata?.title,
  author: (entry) => entry.metadata?.authors,
  language: (entry) => entry.metadata?.language,
  genre: (entry) => entry.metadata?.genres,
  description: (entry) => entry.metadata?.description,
  year: (entry) => /^\d{1,4}$/.test(entry.metadata?.year) && Number(entry.metadata.year) || undefined,
  format: (_, link) => link.format,
  source_id: (_, __, sourceID) => sourceID,
  availability: (entry) => entry.availability,
  has_cover: (entry) => entry.links?.some(({ rel }) => /(?:^|\s)https?:\/\/opds-spec\.org\/image(?:\/thumbnail)?(?:$|\s)/.test(rel || "")) || false,
  has_description: (entry) => !!entry.metadata?.description?.trim(),
};
const opdsLegacyFields = ["author", "series", "language", "genre", "format", "status", "source_id", "availability", "favorite", "index_deleted",
  "series_author", "series_language", "series_group", "collection_id", "hidden_copies"];
// unicode61 снимает диакритику с латинских букв.
const words = (value) => value.normalize("NFC")
  .replace(/\p{Script=Latin}/gu, (letter) => letter.normalize("NFD").replace(/\p{M}/gu, ""))
  .toLowerCase().match(/[\p{L}\p{Nd}]+/gu) || [];
const matchWords = (tokens, terms) => terms.length > 0 && terms.every((term) => tokens.some((token) => token.startsWith(term)));

const latinLayout = [..."qwertyuiop[]asdfghjkl;'zxcvbnm,.\x60"];
const cyrillicLayout = [..."йцукенгшщзхъфывапролджэячсмитьбюё"];
const spellingAlphabets = [/^[a-z]+$/u, /^[абвгдеёжзийклмнопрстуфхцчшщъыьэюяәіңғүұқөһ]+$/u];
const shelfWords = (value) => words(value).map((word) => word.replaceAll("ё", "е"));

function shelfLayoutWords(query) {
  const characters = [...query.toLowerCase()];
  if (characters.length < 3 || characters.length > 256) return [];
  const reverse = characters.some((letter) => cyrillicLayout.includes(letter));
  const [from, to] = reverse ? [cyrillicLayout, latinLayout] : [latinLayout, cyrillicLayout];
  let letters = 0, alternate = "";
  for (const character of characters) {
    const index = from.indexOf(character);
    if (/\p{L}/u.test(character)) {
      if (index === -1) return [];
      letters++;
    }
    alternate += to[index] ?? character;
  }
  return letters >= 3 ? shelfWords(alternate).slice(0, 20) : [];
}

function oneShelfEdit(first, second) {
  if (Math.abs(first.length - second.length) > 1) return false;
  const [a, b] = first.length <= second.length ? [[...first], [...second]] : [[...second], [...first]];
  const different = a.findIndex((letter, index) => letter !== b[index]);
  const index = different === -1 ? a.length : different;
  if (a.length !== b.length) return a.slice(index).join("") === b.slice(index + 1).join("");
  if (different === -1) return false;
  return a.slice(index + 1).join("") === b.slice(index + 1).join("") ||
    a[index] === b[index + 1] && a[index + 1] === b[index] && a.slice(index + 2).join("") === b.slice(index + 2).join("");
}

function savedShelfText(query) {
  const terms = shelfWords(query).slice(0, 20);
  const layout = shelfLayoutWords(query);
  const edits = terms.map((word, index) => ({ word, index, alphabet: spellingAlphabets.find((pattern) => pattern.test(word)) }))
    .filter(({ word, alphabet }) => alphabet && word.length >= 4 && word.length <= 16)
    .sort((a, b) => b.word.length - a.word.length).slice(0, 3);
  return ({ metadata }, _link, _sourceID, missing) => {
    const names = [metadata?.title, ...(metadata?.authors || []), metadata?.series].join(" ");
    const known = shelfWords([names, metadata?.description, metadata?.isbn].join(" "));
    if (!known.length) {
      missing.add("q");
      return null;
    }
    if (matchWords(known, terms)) return true;
    const tokens = shelfWords(names);
    if (matchWords(tokens, layout)) return true;
    const unmatched = terms.map((term, index) => ({ term, index }))
      .filter(({ term }) => !tokens.some((token) => token.startsWith(term)));
    if (unmatched.length !== 1) return false;
    const edit = edits.find(({ index }) => index === unmatched[0].index);
    return !!edit && tokens.some((token) => edit.alphabet.test(token) && oneShelfEdit(edit.word, token));
  };
}

export function opdsShelfRules(saved, filter) {
  const unsupported = new Set();
  let nodes = 0;
  function compile(node, depth) {
    if (++nodes > 32 || depth > 6 || !node || typeof node !== "object") {
      unsupported.add("rules");
      return () => null;
    }
    const { op, field, value, min, max } = node;
    if (isGroup(op) && Array.isArray(node.children) && node.children.length &&
        (op !== "not" || node.children.length === 1)) {
      if (node.children.length > 32) return compile(null, depth);
      const children = node.children.map((child) => compile(child, depth + 1));
      return (...args) => {
        const values = children.map((child) => child(...args));
        // Отсутствующее значение остаётся неизвестным и под НЕ.
        if (op === "not") return values[0] === null ? null : !values[0];
        const decisive = op === "or";
        return values.includes(decisive) ? decisive : values.includes(null) ? null : !decisive;
      };
    }
    const read = Object.hasOwn(opdsShelfValues, field) && opdsShelfValues[field];
    if (!read || !["eq", "match", "range"].includes(op)) {
      unsupported.add(field || "rules");
      return () => null;
    }
    const terms = op === "match" && typeof value === "string" ? words(value).slice(0, 20) : [];
    return (entry, link, sourceID, missing) => {
      const actual = read(entry, link, sourceID);
      const values = Array.isArray(actual) ? actual : [actual];
      const known = values.filter((v) => v != null && v !== "");
      if (!known.length) {
        missing.add(field);
        return null;
      }
      return known.some((v) => {
        if (op === "eq") return v === value || Array.isArray(value) && value.includes(v);
        if (op === "range") return typeof v === "number" && (min != null || max != null) &&
          (min == null || v >= min) && (max == null || v <= max);
        return typeof v === "string" && matchWords(words(v), terms);
      });
    };
  }

  const tests = [];
  const encoder = new TextEncoder();
  for (const conditions of [saved, filter]) {
    const { rules, q } = conditions;
    if (rules) {
      let parsed;
      try {
        if (encoder.encode(rules).length <= 4096) parsed = JSON.parse(rules);
      } catch {}
      nodes = 0;
      tests.push(compile(parsed, 1));
    }
    if (q?.trim() && conditions === saved) {
      tests.push(savedShelfText(q));
    } else if (q?.trim()) {
      const terms = words(q).slice(0, 20);
      tests.push(({ metadata }) => matchWords(words([metadata?.title, ...(metadata?.authors || []), metadata?.description, metadata?.isbn].join(" ")), terms));
    }
    for (const field of opdsLegacyFields) {
      // ID открытой полки не является условием членства в другой полке.
      if (field === "collection_id" && conditions === filter) continue;
      const value = conditions[field];
      if (value == null || value === "" && field !== "series_author" || Array.isArray(value) && !value.length ||
          field === "hidden_copies" && String(value) !== "true") continue;
      tests.push(compile({ op: "eq", field, value: field === "favorite" || field === "index_deleted" ? String(value) === "true" : value }, 1));
    }
  }
  return { unsupported, matches: (entry, link, sourceID, missing) =>
    tests.map((test) => test(entry, link, sourceID, missing)).every((value) => value === true) };
}

// Редактор сохраняет дерево независимо от перерисовки его элементов управления.
export function mountRuleEditor(target, initial, tr, values = {}, genreLabel = (value) => value) {
  const esc = escapeHTML;
  const operations = {
    and: tr("Все условия (И)", "All conditions (AND)", "Барлық шарт (ЖӘНЕ)"), or: tr("Любое условие (ИЛИ)", "Any condition (OR)", "Кез келген шарт (НЕМЕСЕ)"),
    not: tr("Исключить (НЕ)", "Exclude (NOT)", "Алып тастау (ЕМЕС)"), eq: tr("Равно", "Equals", "Тең"),
    match: tr("Содержит слова", "Matches words", "Сөздер кездеседі"), range: tr("Диапазон", "Range", "Аралық"),
  };
  const labels = ruleFieldLabels(tr, values);
  let root = normalizeDraft(initial || { op: "and", children: [condition()] });
  const option = (key, label, current) => `<option value="${esc(key)}" ${String(current) === key ? "selected" : ""}>${esc(label)}</option>`;
  const button = (action, label) => `<button type="button" class="btn small outline" data-rule-action="${action}">${esc(label)}</button>`;
  const control = (node, key, label) => {
    if (booleanFields.includes(node.field)) return `<select data-rule-key="${key}" aria-label="${esc(label)}">${option("true", tr("Да", "Yes", "Иә"), node[key])}${option("false", tr("Нет", "No", "Жоқ"), node[key])}</select>`;
    const options = values[node.field];
    const genreMode = node.field === "genre" && options?.length ?
      button("genre-mode", node.manualGenre ? tr("Выбрать жанр", "Choose a genre", "Жанрды таңдау") : tr("Указать код жанра", "Enter a genre code", "Жанр кодын енгізу")) : "";
    if (key === "value" && options?.length && !node.manualGenre) {
      const current = String(node.value ?? "");
      return `<select data-rule-key="${key}" aria-label="${esc(label)}">${option("", tr("Выберите значение", "Choose a value", "Мәнді таңдаңыз"), current)}${options.map(([value, name]) => option(value, name, current)).join("")}${current && !options.some(([value]) => value === current) ? option(current, node.field === "genre" ? genreLabel(current) : current, current) : ""}</select>${genreMode}`;
    }
    const type = node.field === "added_at" ? "date" : numericFields.includes(node.field) ? "number" : "text";
    let value = node[key] ?? "";
    if (type === "date" && typeof value === "number") {
      const date = new Date(value);
      value = Number.isFinite(date.valueOf()) ? date.toISOString().slice(0, 10) : "";
    }
    return `<input type="${type}" data-rule-key="${key}" aria-label="${esc(label)}" value="${esc(value)}">${genreMode}`;
  };
  function nodeHTML(node, path) {
    const removal = path ? button("remove", tr("Убрать", "Remove", "Алып тастау")) : "";
    const op = `<select data-rule-key="op" aria-label="${esc(tr("Условие", "Condition", "Шарт"))}">${Object.entries(operations).map(([value, label]) => option(value, label, node.op)).join("")}</select>`;
    if (isGroup(node.op)) {
      const children = node.children.map((child, i) => nodeHTML(child, path ? `${path}.${i}` : String(i))).join("");
      const add = node.op === "not" ? "" : button("condition", tr("Добавить условие", "Add condition", "Шарт қосу")) + button("group", tr("Добавить группу", "Add group", "Топ қосу"));
      return `<fieldset class="catalog-rule stack" data-rule-path="${path}"><div class="row wrap rule-group-heading">${op}${removal}</div>${children}${add ? `<div class="row wrap rule-group-actions">${add}</div>` : ""}</fieldset>`;
    }
    const fields = `<select data-rule-key="field" aria-label="${esc(tr("Поле", "Field", "Өріс"))}">${choices(node.op).map((key) => option(key, labels[key], node.field)).join("")}</select>`;
    const values = node.op === "range" ? control(node, "min", tr("От", "From", "Төменгі шек")) + control(node, "max", tr("До", "Through", "Жоғарғы шек")) : control(node, "value", tr("Значение", "Value", "Мән"));
    return `<div class="catalog-rule row wrap rule-condition" data-rule-path="${path}">${op}${fields}${values}${removal}</div>`;
  }
  function draw() { target.innerHTML = nodeHTML(root, ""); }
  function position(element) {
    const path = element.closest("[data-rule-path]").dataset.rulePath;
    const indexes = path ? path.split(".").map(Number) : [];
    const i = indexes.pop();
    const parent = indexes.reduce((node, index) => node.children[index], root);
    return { node: i === undefined ? root : parent.children[i], parent, i, path };
  }
  const focus = (path, key) => target.querySelector(`[data-rule-path="${path}"] [data-rule-key="${key}"]`)?.focus();
  target.addEventListener("input", (event) => {
    const key = event.target.dataset.ruleKey;
    if (key && key !== "op" && key !== "field") position(event.target).node[key] = event.target.value;
  });
  target.addEventListener("change", (event) => {
    const key = event.target.dataset.ruleKey;
    if (key !== "op" && key !== "field") return;
    const { node, parent, i, path } = position(event.target);
    const next = key === "op" ? normalizeDraft({ ...node, op: event.target.value }) : normalizeDraft({ op: node.op, field: event.target.value });
    if (i === undefined) root = next;
    else parent.children[i] = next;
    draw();
    focus(path, key);
  });
  target.addEventListener("click", (event) => {
    const action = event.target.closest("[data-rule-action]")?.dataset.ruleAction;
    if (!action) return;
    const { node, parent, i, path } = position(event.target);
    if (action === "genre-mode") {
      node.manualGenre = !node.manualGenre;
      draw();
      focus(path, "value");
      return;
    }
    if (action === "remove") {
      parent.children.splice(i, 1);
      if (!parent.children.length) parent.children.push(condition());
    } else {
      node.children.push(action === "group" ? { op: "and", children: [condition()] } : condition());
    }
    draw();
    const parentPath = path.split(".").slice(0, -1).join(".");
    focus(action === "remove" ? parentPath : [path, node.children.length - 1].filter(String).join("."), "op");
  });
  draw();
  return () => JSON.stringify(encodedRule(root));
}
