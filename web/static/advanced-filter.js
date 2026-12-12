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

// Редактор сохраняет дерево независимо от перерисовки его элементов управления.
export function mountRuleEditor(target, initial, tr, values = {}, genreLabel = (value) => value) {
  const esc = escapeHTML;
  const operations = {
    and: tr("Все условия (И)", "All conditions (AND)"), or: tr("Любое условие (ИЛИ)", "Any condition (OR)"),
    not: tr("Исключить (НЕ)", "Exclude (NOT)"), eq: tr("Равно", "Equals"),
    match: tr("Содержит слова", "Matches words"), range: tr("Диапазон", "Range"),
  };
  const labels = {
    title: tr("Название", "Title"), author: tr("Автор", "Author"), series: tr("Серия", "Series"),
    language: tr("Язык", "Language"), genre: values.genre?.length ? tr("Жанр", "Genre") : tr("Код жанра", "Genre code"), format: tr("Формат", "Format"),
    status: tr("Статус", "Status"), source_id: values.source_id?.length ? tr("Источник", "Source") : tr("ID источника", "Source ID"), availability: tr("Доступность", "Availability"),
    favorite: tr("Избранное", "Favorite"), has_cover: tr("Есть обложка", "Has cover"), has_description: tr("Есть описание", "Has description"),
    description: tr("Описание", "Description"), index_deleted: tr("Пометка INPX DEL", "INPX deletion flag"),
    year: tr("Год", "Year"), rating: tr("Оценка", "Rating"), added_at: tr("Дата добавления", "Date added"),
  };
  let root = normalizeDraft(initial || { op: "and", children: [condition()] });
  const option = (key, label, current) => `<option value="${esc(key)}" ${String(current) === key ? "selected" : ""}>${esc(label)}</option>`;
  const button = (action, label) => `<button type="button" class="btn small outline" data-rule-action="${action}">${esc(label)}</button>`;
  const control = (node, key, label) => {
    if (booleanFields.includes(node.field)) return `<select data-rule-key="${key}" aria-label="${esc(label)}">${option("true", tr("Да", "Yes"), node[key])}${option("false", tr("Нет", "No"), node[key])}</select>`;
    const options = values[node.field];
    const genreMode = node.field === "genre" && options?.length ?
      button("genre-mode", node.manualGenre ? tr("Выбрать жанр", "Choose a genre") : tr("Указать код жанра", "Enter a genre code")) : "";
    if (key === "value" && options?.length && !node.manualGenre) {
      const current = String(node.value ?? "");
      return `<select data-rule-key="${key}" aria-label="${esc(label)}">${option("", tr("Выберите значение", "Choose a value"), current)}${options.map(([value, name]) => option(value, name, current)).join("")}${current && !options.some(([value]) => value === current) ? option(current, node.field === "genre" ? genreLabel(current) : current, current) : ""}</select>${genreMode}`;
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
    const removal = path ? button("remove", tr("Убрать", "Remove")) : "";
    const op = `<select data-rule-key="op" aria-label="${esc(tr("Условие", "Condition"))}">${Object.entries(operations).map(([value, label]) => option(value, label, node.op)).join("")}</select>`;
    if (isGroup(node.op)) {
      const children = node.children.map((child, i) => nodeHTML(child, path ? `${path}.${i}` : String(i))).join("");
      const add = node.op === "not" ? "" : button("condition", tr("Добавить условие", "Add condition")) + button("group", tr("Добавить группу", "Add group"));
      return `<fieldset class="catalog-rule stack" data-rule-path="${path}"><div class="row wrap rule-group-heading">${op}${removal}</div>${children}${add ? `<div class="row wrap rule-group-actions">${add}</div>` : ""}</fieldset>`;
    }
    const fields = `<select data-rule-key="field" aria-label="${esc(tr("Поле", "Field"))}">${choices(node.op).map((key) => option(key, labels[key], node.field)).join("")}</select>`;
    const values = node.op === "range" ? control(node, "min", tr("От", "From")) + control(node, "max", tr("До", "Through")) : control(node, "value", tr("Значение", "Value"));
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
