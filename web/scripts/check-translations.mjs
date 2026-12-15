import { parse } from "acorn";
import { execFileSync } from "node:child_process";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

const languages = ["RU", "EN", "KK"];
const repo = new URL("../../", import.meta.url);

function visit(node, fn) {
  if (!node?.type) return;
  fn(node);
  for (const child of Object.values(node)) {
    if (Array.isArray(child)) {
      for (const item of child) visit(item, fn);
    } else visit(child, fn);
  }
}

function translation(argument) {
  if (!argument || (argument.type === "Literal" && argument.value === null) ||
      (argument.type === "Identifier" && argument.name === "undefined") ||
      (argument.type === "UnaryExpression" && argument.operator === "void")) return null;
  const text = argument.type === "Literal" && typeof argument.value === "string" ? argument.value
    : argument.type === "TemplateLiteral" && argument.expressions.length === 0 ? argument.quasis[0].value.cooked
    : undefined;
  if (text !== undefined) return text.trim() ? text : null;
  return argument;
}

export function findTranslations(path, source) {
  const missing = [];
  const unknown = [];
  visit(parse(source, { ecmaVersion: "latest", sourceType: "module", locations: true }), (node) => {
    if (node.type !== "CallExpression" || node.callee.type !== "Identifier" || node.callee.name !== "tr") return;
    const location = `${path}:${node.loc.start.line}:${node.loc.start.column + 1}`;
    if (node.arguments.some((argument) => argument.type === "SpreadElement")) {
      unknown.push({ location, reason: "spread arguments" });
      return;
    }
    const slots = languages.map((_, i) => translation(node.arguments[i]));
    const absent = languages.filter((_, i) => slots[i] === null);
    const dynamic = languages.filter((_, i) => slots[i] && typeof slots[i] === "object");
    if (absent.length) {
      const signature = JSON.stringify([path, slots], (key, value) => {
        if (["start", "end", "loc", "raw"].includes(key)) return undefined;
        return typeof value === "bigint" ? value.toString() : value;
      });
      missing.push({ signature, location, absent });
    }
    if (dynamic.length) unknown.push({ location, reason: `dynamic ${dynamic.join(", ")}` });
  });
  return { missing, unknown };
}

export function newMissingTranslations(base, head) {
  const counts = new Map();
  for (const { signature } of base) counts.set(signature, (counts.get(signature) || 0) + 1);
  return head.filter(({ signature }) => {
    const count = counts.get(signature) || 0;
    if (count) counts.set(signature, count - 1);
    return count === 0;
  });
}

function git(...args) {
  return execFileSync("git", args, { cwd: repo, encoding: "utf8", maxBuffer: 8 * 1024 * 1024 });
}

function translationsAt(ref) {
  const commit = git("rev-parse", "--verify", "--end-of-options", `${ref}^{commit}`).trim();
  const paths = git("ls-tree", "--full-tree", "-r", "--name-only", "-z", commit, "--", "web/static")
    .split("\0").filter((path) => path.endsWith(".js"));
  const files = paths.map((path) => findTranslations(path, git("show", `${commit}:${path}`)));
  return { missing: files.flatMap((file) => file.missing), unknown: files.flatMap((file) => file.unknown) };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [baseRef, headRef] = process.argv.slice(2);
  if (!baseRef || !headRef) throw new Error("Usage: npm run check:translations -- <base-ref> <head-ref>");
  const base = translationsAt(baseRef);
  const head = translationsAt(headRef);
  const regressions = newMissingTranslations(base.missing, head.missing);
  console.log(`Direct tr() calls in web/static/*.js: ${base.missing.length} incomplete at base, ${head.missing.length} at head.`);
  console.log(`Static translations could not be determined at ${head.unknown.length} calls; aliases and translation tables are outside this check.`);
  for (const { location, reason } of head.unknown) console.log(`${location}: ${reason}`);
  for (const { location, absent } of regressions) console.error(`${location}: missing ${absent.join(", ")} translation`);
  if (regressions.length) process.exitCode = 1;
}
