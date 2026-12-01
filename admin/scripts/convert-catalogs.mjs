#!/usr/bin/env node
// Moves desk translations out of the TypeScript catalogs into src/locales/<tag>.json.
//
// Before the language architecture, a catalog held its Ukrainian text as values and its other
// languages beside it:
//   export const trashMessages = defineMessages({"Delete": "Видалити"} as const, {pl: {"Delete": "Usuń"}});
//   const messages = {"Delete": "Видалити"};                   // a plain catalog used with useMessages
//   const removed: PluralCatalog = {en: {one: "…", other: "…"}, uk: {…}, pl: {…}};
// After it, the code keeps only the English source and the translations live per language:
//   export const trashMessages = defineMessages("features/content/trash-messages", ["Delete"]);
//   const removed: PluralCatalog = definePlural("features/content/trash-messages", {one: "…", other: "…"});
//   src/locales/uk.json: {"features/content/trash-messages": {"Delete": "Видалити", "…": {"one": "…", …}}}
//
// The conversion is idempotent: converted catalogs are left alone, and a rerun after merging a
// branch that still adds strings the old way converts only those catalogs and merges their
// translations into the existing locale files. With --check it changes nothing and fails when a
// catalog still needs converting or a locale file names a message no catalog defines.
//
//   node scripts/convert-catalogs.mjs           convert, then report
//   node scripts/convert-catalogs.mjs --check   verify only (exit code 1 on findings)

import {readdirSync, readFileSync, statSync, writeFileSync, existsSync} from "node:fs";
import {dirname, join, relative, resolve} from "node:path";
import {fileURLToPath, pathToFileURL} from "node:url";

const admin = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const pluralCategories = new Set(["zero", "one", "two", "few", "many", "other"]);

// ---------------------------------------------------------------------------------------------
// A small reader for the literal subset catalogs use: string and template literals, object
// literals, comments and identifiers. Anything else inside a catalog is reported, not guessed.

class ParseError extends Error {}

function skipTrivia(text, index, comments) {
  for (;;) {
    while (index < text.length && /\s/.test(text[index])) index++;
    if (text.startsWith("//", index)) {
      const end = text.indexOf("\n", index);
      const stop = end < 0 ? text.length : end;
      comments?.push(text.slice(index, stop).trimEnd());
      index = stop;
    } else if (text.startsWith("/*", index)) {
      const end = text.indexOf("*/", index + 2);
      if (end < 0) throw new ParseError("unterminated comment");
      comments?.push(text.slice(index, end + 2));
      index = end + 2;
    } else return index;
  }
}

function readQuoted(text, index) {
  const quote = text[index];
  let value = "";
  let i = index + 1;
  while (i < text.length && text[i] !== quote) {
    if (text[i] === "\n") throw new ParseError("line break in a string literal");
    if (text[i] === "\\") {
      const next = text[i + 1];
      const simple = {n: "\n", r: "\r", t: "\t", b: "\b", f: "\f", v: "\v", 0: "\0", "\\": "\\", "'": "'", '"': '"', "`": "`", "\n": ""};
      if (next === "u") {
        if (text[i + 2] === "{") {
          const end = text.indexOf("}", i + 3);
          value += String.fromCodePoint(parseInt(text.slice(i + 3, end), 16));
          i = end + 1;
        } else {
          value += String.fromCharCode(parseInt(text.slice(i + 2, i + 6), 16));
          i += 6;
        }
        continue;
      }
      if (next === "x") { value += String.fromCharCode(parseInt(text.slice(i + 2, i + 4), 16)); i += 4; continue; }
      if (!(next in simple)) throw new ParseError(`unsupported escape \\${next}`);
      value += simple[next];
      i += 2;
      continue;
    }
    value += text[i++];
  }
  if (text[i] !== quote) throw new ParseError("unterminated string literal");
  return {value, end: i + 1};
}

// Skips a template literal; returns its text when it has no substitutions.
function readTemplate(text, index) {
  let value = "";
  let computed = false;
  let i = index + 1;
  while (i < text.length && text[i] !== "`") {
    if (text[i] === "\\") { value += readQuoted("'" + text.slice(i, i + 2) + "'", 0).value; i += 2; continue; }
    if (text.startsWith("${", i)) { computed = true; i = skipBalanced(text, i + 1); continue; }
    value += text[i++];
  }
  if (text[i] !== "`") throw new ParseError("unterminated template literal");
  return {value: computed ? undefined : value, end: i + 1};
}

// From an opening bracket, returns the index after its partner.
function skipBalanced(text, index) {
  const pairs = {"{": "}", "[": "]", "(": ")"};
  const stack = [pairs[text[index]]];
  let i = index + 1;
  while (stack.length) {
    if (i >= text.length) throw new ParseError("unbalanced brackets");
    i = skipTrivia(text, i);
    const c = text[i];
    if (c === '"' || c === "'") { i = readQuoted(text, i).end; continue; }
    if (c === "`") { i = readTemplate(text, i).end; continue; }
    if (c in pairs) stack.push(pairs[c]);
    else if (c === stack.at(-1)) stack.pop();
    i++;
  }
  return i;
}

// Skips an expression up to a comma or closing bracket at its own depth.
function skipExpression(text, index) {
  let i = index;
  for (;;) {
    i = skipTrivia(text, i);
    const c = text[i];
    if (c === undefined || c === "," || c === "}" || c === "]" || c === ")") return i;
    if (c === '"' || c === "'") i = readQuoted(text, i).end;
    else if (c === "`") i = readTemplate(text, i).end;
    else if (c === "{" || c === "[" || c === "(") i = skipBalanced(text, i);
    else i++;
  }
}

function readString(text, index) {
  if (text[index] === '"' || text[index] === "'") return readQuoted(text, index);
  if (text[index] === "`") {
    const template = readTemplate(text, index);
    if (template.value !== undefined) return template;
  }
  return undefined;
}

// A value: a string (also "a" + "b"), a nested object, or a computed expression.
function parseValue(text, index) {
  let i = skipTrivia(text, index);
  if (text[i] === "{") return parseObject(text, i);
  let string = readString(text, i);
  if (string) {
    let value = string.value;
    let end = string.end;
    for (;;) {
      const next = skipTrivia(text, end);
      if (text[next] !== "+") break;
      const part = readString(text, skipTrivia(text, next + 1));
      if (!part) { string = undefined; break; }
      value += part.value;
      end = part.end;
    }
    if (string) return {kind: "string", value, start: i, end};
  }
  return {kind: "computed", start: i, end: skipExpression(text, i)};
}

function parseObject(text, index) {
  if (text[index] !== "{") throw new ParseError("expected an object literal");
  const entries = [];
  let i = index + 1;
  for (;;) {
    const comments = [];
    i = skipTrivia(text, i, comments);
    if (text[i] === "}") return {kind: "object", entries, trailingComments: comments, start: index, end: i + 1};
    const entry = {comments, start: i};
    if (text.startsWith("...", i)) {
      const end = skipExpression(text, i + 3);
      const name = text.slice(i + 3, end).trim();
      // Spreading another catalog includes it.
      if (/^[\w$]+$/.test(name)) entry.spread = name;
      else entry.computed = true;
      i = end;
    } else {
      const key = readString(text, i);
      if (key) { entry.key = key.value; i = key.end; }
      else if (text[i] === "[") {
        const end = skipBalanced(text, i);
        const name = text.slice(i + 1, end - 1).trim();
        // A key named by a constant ([colorIssue]) keeps the constant in the converted list.
        if (/^[\w$]+$/.test(name)) entry.keyName = name;
        else entry.computed = true;
        i = end;
      }
      else {
        const name = /^[\w$]+/.exec(text.slice(i));
        if (!name) throw new ParseError(`unexpected ${JSON.stringify(text[i])} in an object literal`);
        entry.key = name[0];
        i += name[0].length;
      }
      i = skipTrivia(text, i);
      if (text[i] !== ":") throw new ParseError("shorthand or method entries are not catalog entries");
      entry.value = parseValue(text, i + 1);
      if (entry.value.kind === "computed") entry.computed = true;
      i = entry.value.end;
    }
    entry.end = i;
    entries.push(entry);
    i = skipTrivia(text, i, comments.length ? undefined : []);
    if (text[i] === ",") i++;
    else if (text[i] !== "}") throw new ParseError(`expected "," or "}" but found ${JSON.stringify(text.slice(i, i + 20))}`);
  }
}

// ---------------------------------------------------------------------------------------------
// Locating catalogs.

function walk(dir) {
  return readdirSync(dir).sort().flatMap(name => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return name === "locales" ? [] : walk(path);
    return /\.tsx?$/.test(name) && !/\.d\.ts$/.test(name) ? [path] : [];
  });
}

const machinery = new Set(["desk-language-packs.ts"]);

function lineIndent(text, index) {
  const start = text.lastIndexOf("\n", index - 1) + 1;
  return /^[ \t]*/.exec(text.slice(start))[0];
}

function isPluralForms(value) {
  return value?.kind === "object" && value.entries.length > 0 && value.entries.some(entry => entry.key === "other") &&
    value.entries.every(entry => !entry.computed && pluralCategories.has(entry.key) && entry.value.kind === "string");
}

function isPluralLiteral(object) {
  return object.entries.some(entry => entry.key === "en") &&
    object.entries.every(entry => !entry.computed && /^[a-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/.test(entry.key) && isPluralForms(entry.value));
}

const formsObject = forms => Object.fromEntries(forms.entries.map(entry => [entry.key, entry.value.value]));

// The names passed as catalogs anywhere in the desk.
function catalogNames(sources) {
  const names = new Set();
  const patterns = [/useMessages\(\s*([\w$]+)\s*\)/g, /translateMessage\(\s*[^,()]+,\s*([\w$]+)\s*,/g,
    /deskMessage\(\s*([\w$]+)\s*,/g, /catalogTranslation\(\s*[^,()]+,\s*([\w$]+)\s*,/g];
  for (const text of sources.values()) for (const pattern of patterns) for (const match of text.matchAll(pattern)) names.add(match[1]);
  return names;
}

function namespaceOf(file) {
  return relative(join(admin, "src"), file).replaceAll("\\", "/").replace(/\.tsx?$/, "");
}

// Every catalog-shaped construct in one file, old or converted.
function findCatalogs(file, text, names) {
  const found = [];
  const add = item => { if (!found.some(other => other.start === item.start)) found.push(item); };
  for (const match of text.matchAll(/\bdefineMessages\(/g)) {
    const open = match.index + match[0].length;
    const first = skipTrivia(text, open);
    const variable = /(?:const|let)\s+([\w$]+)\s*(?::[^=]+)?=\s*$/.exec(text.slice(Math.max(0, match.index - 200), match.index))?.[1];
    if (text[first] === '"' || text[first] === "'") {
      add({kind: "converted", namespace: readQuoted(text, first).value, variable, start: match.index});
    } else if (text[first] === "{") {
      add({kind: "define", variable, start: match.index, open, first});
    }
  }
  for (const match of text.matchAll(/\bdefinePlural\(\s*(["'])/g)) {
    add({kind: "converted-plural", namespace: readQuoted(text, match.index + match[0].length - 1).value, start: match.index});
  }
  for (const match of text.matchAll(/^([ \t]*)(export\s+)?const\s+([\w$]+)\s*(?::[^=\n]+)?=\s*\{/gm)) {
    const [, , exported, name] = match;
    if (!names.has(name)) continue;
    const usedHere = [`useMessages(${name})`, `deskMessage(${name},`].some(use => text.replaceAll(/\s+/g, "").includes(use)) ||
      new RegExp(`translateMessage\\(\\s*[^,()]+,\\s*${name.replace("$", "\\$")}\\s*,`).test(text);
    if (!usedHere && !exported) continue;
    add({kind: "plain", variable: name, start: match.index, first: match.index + match[0].length - 1});
  }
  for (const match of text.matchAll(/\{\s*(?:\/\/[^\n]*\n\s*)*en\s*:\s*\{/g)) {
    let object;
    try { object = parseObject(text, match.index); } catch { continue; }
    if (isPluralLiteral(object)) add({kind: "plural", start: match.index, object});
  }
  return found.sort((a, b) => a.start - b.start);
}

// ---------------------------------------------------------------------------------------------
// Conversion.

function readLocaleFiles() {
  const dir = join(admin, "src/locales");
  const files = new Map();
  if (existsSync(dir)) {
    for (const name of readdirSync(dir).filter(name => name.endsWith(".json")).sort()) {
      const raw = readFileSync(join(dir, name), "utf8");
      files.set(name.slice(0, -5), {raw, data: JSON.parse(raw)});
    }
  }
  return files;
}

function serializeLocale(data, eol) {
  const sorted = Object.fromEntries(Object.keys(data).sort().filter(namespace => Object.keys(data[namespace]).length)
    .map(namespace => [namespace, data[namespace]]));
  return (JSON.stringify(sorted, null, 2) + "\n").replaceAll("\n", eol);
}

function quote(value) {
  return JSON.stringify(value);
}

function keyList(entries, indent) {
  const lines = [];
  for (const entry of entries) {
    for (const comment of entry.comments ?? []) lines.push(indent + "  " + comment);
    lines.push(`${indent}  ${entry.keyName ?? quote(entry.key)},`);
  }
  return lines.join("\n");
}

// Resolves [name] keys to the text of a string constant declared in the same file.
function resolveKeys(text, object) {
  for (const entry of object.entries) {
    if (!entry.keyName) continue;
    const declaration = new RegExp(`\\bconst\\s+${entry.keyName.replace("$", "\\$")}\\s*(?::[^=]+)?=\\s*`).exec(text);
    const value = declaration && readString(text, declaration.index + declaration[0].length);
    if (!value) throw new ParseError(`the key [${entry.keyName}] is not a string constant of this file`);
    entry.key = value.value;
  }
}

function ensureImport(text, file, name) {
  const target = relative(dirname(file), join(admin, "src/desk-language-packs")).replaceAll("\\", "/");
  const specifier = target.startsWith(".") ? target : "./" + target;
  const pattern = new RegExp(`import \\{([^}]*)\\} from "${specifier.replaceAll(".", "\\.")}";`);
  const existing = pattern.exec(text);
  if (existing) {
    const imported = existing[1].split(",").map(part => part.trim()).filter(Boolean);
    if (imported.includes(name)) return text;
    const merged = [...imported, name].sort((a, b) => a.localeCompare(b));
    return text.slice(0, existing.index) + `import {${merged.join(", ")}} from "${specifier}";` + text.slice(existing.index + existing[0].length);
  }
  const imports = [...text.matchAll(/^import [^;]+;$/gm)];
  const at = imports.length ? imports.at(-1).index + imports.at(-1)[0].length : 0;
  const line = `import {${name}} from "${specifier}";`;
  return at ? text.slice(0, at) + "\n" + line + text.slice(at) : line + "\n" + text;
}

export function analyze() {
  const files = walk(join(admin, "src")).filter(file => !machinery.has(relative(join(admin, "src"), file).replaceAll("\\", "/")));
  const sources = new Map(files.map(file => [file, readFileSync(file, "utf8")]));
  const names = catalogNames(sources);
  const catalogs = new Map(files.map(file => [file, findCatalogs(file, sources.get(file).replaceAll("\r\n", "\n"), names)]));
  return {files, sources, catalogs};
}

export function convert({write = true} = {}) {
  const {files, sources, catalogs} = analyze();
  const problems = [];
  const changed = [];
  const locales = readLocaleFiles();
  const translations = new Map([...locales].map(([tag, file]) => [tag, structuredClone(file.data)]));
  const used = new Set();
  for (const list of catalogs.values()) for (const item of list) if (item.namespace) used.add(item.namespace);
  const keysByNamespace = new Map();

  for (const file of files) {
    const original = sources.get(file);
    const eol = original.includes("\r\n") ? "\r\n" : "\n";
    let text = original.replaceAll("\r\n", "\n");
    const items = catalogs.get(file).filter(item => item.kind === "define" || item.kind === "plain" || item.kind === "plural");
    if (!items.length) continue;
    const base = namespaceOf(file);
    const relativePath = relative(admin, file).replaceAll("\\", "/");
    const allocate = variable => {
      for (const candidate of [base, `${base}#${variable ?? "messages"}`]) {
        if (!used.has(candidate)) { used.add(candidate); return candidate; }
      }
      for (let n = 2; ; n++) if (!used.has(`${base}#${n}`)) { used.add(`${base}#${n}`); return `${base}#${n}`; }
    };
    const edits = [];
    let pluralNamespace;
    try {
      for (const item of items) {
        if (item.kind === "plural") continue;
        const object = parseObject(text, item.first);
        resolveKeys(text, object);
        const own = object.entries.filter(entry => !entry.spread);
        const included = object.entries.filter(entry => entry.spread).map(entry => entry.spread);
        if (own.some(entry => entry.computed || entry.key === undefined)) {
          throw new ParseError(`catalog ${item.variable ?? "at " + item.start} has computed entries; convert it by hand`);
        }
        if (own.some(entry => entry.value.kind !== "string")) throw new ParseError(`catalog ${item.variable} has non-text values`);
        let end = skipTrivia(text, object.end);
        if (text.startsWith("as const", end)) end = skipTrivia(text, end + "as const".length);
        const extra = {};
        if (item.kind === "define") {
          if (text[end] === ",") {
            end = skipTrivia(text, end + 1);
            if (text[end] === "{") {
              const second = parseObject(text, end);
              for (const entry of second.entries) {
                if (entry.computed || entry.value.kind !== "object") throw new ParseError("translations must be literal objects per locale");
                resolveKeys(text, entry.value);
                if (entry.value.entries.some(inner => inner.computed || inner.spread || inner.value.kind !== "string")) {
                  throw new ParseError(`${entry.key} translations of ${item.variable} have computed entries`);
                }
                extra[entry.key] = Object.fromEntries(entry.value.entries.map(inner => [inner.key, inner.value.value]));
              }
              end = skipTrivia(text, second.end);
              if (text[end] === ",") end = skipTrivia(text, end + 1);
            }
          }
          if (text[end] !== ")") throw new ParseError(`unexpected ${JSON.stringify(text.slice(end, end + 20))} after the catalog of ${item.variable}`);
        }
        const namespace = allocate(item.variable);
        if (!pluralNamespace) pluralNamespace = namespace;
        // Translations of an included catalog's keys stay with this catalog, so it lists them too.
        const listed = [...own];
        for (const messages of Object.values(extra)) {
          for (const key of Object.keys(messages)) if (!listed.some(entry => entry.key === key)) listed.push({key});
        }
        const keys = listed.map(entry => entry.key);
        keysByNamespace.set(namespace, new Set(keys));
        const perLocale = {uk: Object.fromEntries(own.map(entry => [entry.key, entry.value.value])), ...extra};
        mergeNamespace(translations, namespace, keys, perLocale);
        const indent = lineIndent(text, item.start);
        const replacement = `"${namespace}", [\n${keyList(listed, indent)}\n${indent}]` + (included.length ? `, [${included.join(", ")}]` : "");
        if (item.kind === "define") edits.push({start: item.first, end, text: replacement});
        else edits.push({start: item.first, end, text: `defineMessages(${replacement})`, import: "defineMessages"});
      }
      for (const item of items.filter(item => item.kind === "plural")) {
        const forms = Object.fromEntries(item.object.entries.map(entry => [entry.key, formsObject(entry.value)]));
        const key = forms.en.other;
        let namespace = pluralNamespace ?? catalogs.get(file).find(other => other.namespace && !other.namespace.includes("#"))?.namespace ??
          allocate("plurals");
        if (keysByNamespace.get(namespace)?.has(key)) namespace = allocate("plurals");
        pluralNamespace = namespace;
        const perLocale = Object.fromEntries(Object.entries(forms).filter(([tag]) => tag !== "en").map(([tag, value]) => [tag, {[key]: value}]));
        mergeNamespace(translations, namespace, [key], perLocale, true);
        const english = item.object.entries.find(entry => entry.key === "en").value;
        edits.push({start: item.start, end: item.object.end, import: "definePlural",
          text: `definePlural("${namespace}", ${text.slice(english.start, english.end)})`});
      }
    } catch (error) {
      if (!(error instanceof ParseError)) throw error;
      problems.push(`${relativePath}: ${error.message}`);
      continue;
    }
    for (const edit of edits.sort((a, b) => b.start - a.start)) text = text.slice(0, edit.start) + edit.text + text.slice(edit.end);
    for (const name of new Set(edits.map(edit => edit.import).filter(Boolean))) text = ensureImport(text, file, name);
    text = text.replaceAll("\n", eol);
    if (text !== original) {
      changed.push(relativePath);
      if (write) writeFileSync(file, text);
    }
  }

  for (const [tag, data] of translations) {
    const previous = locales.get(tag);
    const eol = previous?.raw.includes("\r\n") ? "\r\n" : "\n";
    const raw = serializeLocale(data, eol);
    if (raw !== previous?.raw) {
      changed.push(`src/locales/${tag}.json`);
      if (write) writeFileSync(join(admin, "src/locales", `${tag}.json`), raw);
    }
  }
  const list = JSON.stringify([...translations.keys()].sort()) + "\n";
  const listFile = join(admin, "src/desk-locales.json");
  if ((existsSync(listFile) ? readFileSync(listFile, "utf8").replaceAll("\r\n", "\n") : "") !== list) {
    changed.push("src/desk-locales.json");
    if (write) writeFileSync(listFile, list);
  }
  return {changed, problems};
}

// Sets a namespace's entries for each locale the old catalog carried, keeps other locales'
// translations of keys that still exist, and orders every namespace by the catalog's keys.
function mergeNamespace(translations, namespace, keys, perLocale, append = false) {
  for (const tag of Object.keys(perLocale)) {
    if (Intl.getCanonicalLocales(tag)[0] !== tag) throw new ParseError(`${tag} is not a canonical BCP 47 tag`);
    if (!translations.has(tag)) translations.set(tag, {});
  }
  for (const [tag, data] of translations) {
    const current = data[namespace] ?? {};
    const incoming = perLocale[tag] ?? {};
    // Plural forms share a file's namespace; reconverting its catalog keeps them.
    const next = append ? {...current} :
      Object.fromEntries(Object.entries(current).filter(([key, value]) => typeof value === "object" && !keys.includes(key)));
    for (const key of keys) {
      if (Object.hasOwn(incoming, key)) next[key] = incoming[key];
      else if (Object.hasOwn(current, key)) next[key] = current[key];
    }
    if (Object.keys(next).length) data[namespace] = next;
    else delete data[namespace];
  }
}

// ---------------------------------------------------------------------------------------------
// Verification for npm test and the integrator.

/** English messages declared by the desk, including the source forms of counted messages. */
export function sourceMessages() {
  const {files, sources, catalogs} = analyze();
  const findings = [];
  const defined = new Map();
  const declared = new Set();
  for (const file of files) {
    const text = sources.get(file).replaceAll("\r\n", "\n");
    const path = relative(admin, file).replaceAll("\\", "/");
    for (const item of catalogs.get(file)) {
      if (item.kind === "define" || item.kind === "plain" || item.kind === "plural") {
        findings.push(`${path}: an old-style catalog${item.variable ? " (" + item.variable + ")" : ""}; run node scripts/convert-catalogs.mjs`);
        continue;
      }
      const keys = defined.get(item.namespace) ?? new Map();
      if (item.kind === "converted") {
        if (declared.has(item.namespace)) findings.push(`${path}: namespace ${item.namespace} is defined twice`);
        declared.add(item.namespace);
        const open = skipTrivia(text, text.indexOf(",", item.start) + 1);
        if (text[open] === "[") {
          // Elements are string literals or string constants of the same file.
          const close = skipBalanced(text, open) - 1;
          for (let i = skipTrivia(text, open + 1); i < close; i = skipTrivia(text, i)) {
            if (text[i] === ",") { i++; continue; }
            const literal = readString(text, i);
            if (literal) { keys.set(literal.value, literal.value); i = literal.end; continue; }
            const name = /^[\w$]+/.exec(text.slice(i))?.[0];
            if (!name) { findings.push(`${path}: ${item.namespace} lists a key that is neither text nor a constant`); break; }
            const entry = {keyName: name};
            try { resolveKeys(text, {entries: [entry]}); keys.set(entry.key, entry.key); }
            catch { findings.push(`${path}: ${item.namespace} lists ${name}, which is not a string constant of this file`); }
            i += name.length;
          }
        }
      } else {
        const open = skipTrivia(text, text.indexOf(",", item.start) + 1);
        const forms = parseObject(text, open);
        const other = forms.entries.find(entry => entry.key === "other");
        if (other?.value.kind === "string") {
          keys.set(other.value.value, Object.fromEntries(forms.entries.map(entry => [entry.key, entry.value.value])));
        }
      }
      defined.set(item.namespace, keys);
    }
  }
  return {defined, findings};
}

/** Old-style catalogs, unknown namespaces and messages a locale file translates that no catalog defines. */
export function verify() {
  const {defined, findings} = sourceMessages();
  const locales = readLocaleFiles();
  for (const [tag, {data}] of locales) {
    if (Intl.getCanonicalLocales(tag)[0] !== tag) findings.push(`src/locales/${tag}.json is not named by a canonical BCP 47 tag`);
    for (const [namespace, messages] of Object.entries(data)) {
      const keys = defined.get(namespace);
      if (!keys) { findings.push(`src/locales/${tag}.json: no catalog defines namespace ${namespace}`); continue; }
      for (const [key, value] of Object.entries(messages)) {
        if (!keys.has(key)) findings.push(`src/locales/${tag}.json: ${namespace} has no message ${JSON.stringify(key)}`);
        const valid = typeof value === "string" || (value && typeof value === "object" && typeof value.other === "string" &&
          Object.entries(value).every(([form, text]) => pluralCategories.has(form) && typeof text === "string"));
        if (!valid) findings.push(`src/locales/${tag}.json: ${namespace} "${key}" must be text or plural forms with "other"`);
      }
    }
  }
  const listFile = join(admin, "src/desk-locales.json");
  const list = JSON.stringify([...locales.keys()].sort()) + "\n";
  if (!existsSync(listFile) || readFileSync(listFile, "utf8").replaceAll("\r\n", "\n") !== list) {
    findings.push("src/desk-locales.json does not list the catalogs in src/locales; run npm run build");
  }
  return findings;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  if (process.argv.includes("--check")) {
    const findings = verify();
    for (const finding of findings) console.error(finding);
    process.exitCode = findings.length ? 1 : 0;
  } else {
    const {changed, problems} = convert();
    for (const path of changed) console.log(`converted ${path}`);
    for (const problem of problems) console.error(`not converted: ${problem}`);
    const findings = verify();
    for (const finding of findings) console.error(finding);
    if (!changed.length && !problems.length) console.log("Every catalog is already converted.");
    process.exitCode = problems.length || findings.length ? 1 : 0;
  }
}
