#!/usr/bin/env node
// Moves the translations of the built-in mail texts out of internal/mail/templates into
// internal/mail/templates/locales/<tag>.json, keeping only English in the Go code.
//
// Before: a notification carried every language inline,
//   builtIn: map[string]Text{"en": {"Subject", "Body"}, "uk": {"Тема", "Текст"}},
// and testmessage.go kept testMessages per language. After: the notification keeps
//   english: Text{"Subject", "Body"},
// and uk.json holds {"account.password_reset": {"subject": "Тема", "body": "Текст"},
// "mail.test": {"prefix": "[Тест]", "subject": "…", "body": "…"}}.
//
// Run it from the repository root after merging a branch that still adds built-in texts the
// old way; converted notifications are left alone and existing locale files are merged.
//
//   node scripts/convert-mail-builtins.mjs

import {execFileSync} from "node:child_process";
import {existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync} from "node:fs";
import {join} from "node:path";

const dir = "internal/mail/templates";
const localesDir = join(dir, "locales");

// A Go interpreted string literal at index; returns its value and end.
function goString(text, index) {
  if (text[index] !== '"') throw new Error(`expected a string at ${index}: ${text.slice(index, index + 30)}`);
  let i = index + 1;
  while (text[i] !== '"') {
    if (text[i] === "\\") i++;
    if (text[i] === "\n" || i >= text.length) throw new Error("unterminated string");
    i++;
  }
  const literal = text.slice(index, i + 1);
  // Go's escapes in these texts (\n, \", \\, \uXXXX) read the same in JSON.
  return {value: JSON.parse(literal.replace(/\\x([0-9a-fA-F]{2})/g, "\\u00$1")), literal, end: i + 1};
}

function skipSpace(text, i) {
  while (/\s/.test(text[i] ?? "")) i++;
  return i;
}

function readLocales() {
  const files = new Map();
  if (existsSync(localesDir)) {
    for (const name of readdirSync(localesDir).filter(name => name.endsWith(".json"))) {
      const raw = readFileSync(join(localesDir, name), "utf8");
      files.set(name.slice(0, -5), {raw, data: JSON.parse(raw)});
    }
  }
  return files;
}

const templatesFile = join(dir, "templates.go");
const raw = readFileSync(templatesFile, "utf8");
const eol = raw.includes("\r\n") ? "\r\n" : "\n";
let text = raw.replaceAll("\r\n", "\n");
const constants = Object.fromEntries([...text.matchAll(/^\s*(\w+)\s*=\s*("(?:[^"\\]|\\.)*")/gm)].map(match => [match[1], JSON.parse(match[2])]));
const locales = readLocales();
const translations = new Map([...locales].map(([tag, file]) => [tag, structuredClone(file.data)]));
const put = (tag, key, value) => {
  if (Intl.getCanonicalLocales(tag)[0] !== tag) throw new Error(`${tag} is not a canonical BCP 47 tag`);
  if (!translations.has(tag)) translations.set(tag, {});
  translations.get(tag)[key] = value;
};
let converted = 0;
for (;;) {
  const start = text.indexOf("builtIn: map[string]Text{");
  if (start < 0) break;
  // The notification's key: the nearest "Key:" before the block.
  const keyMatch = [...text.slice(0, start).matchAll(/Key:\s*(\w+|"(?:[^"\\]|\\.)*")/g)].at(-1);
  if (!keyMatch) throw new Error("built-in texts without a notification key");
  const key = keyMatch[1].startsWith('"') ? JSON.parse(keyMatch[1]) : constants[keyMatch[1]];
  if (!key) throw new Error(`unknown notification key ${keyMatch[1]}`);
  let i = start + "builtIn: map[string]Text{".length;
  let english;
  for (;;) {
    i = skipSpace(text, i);
    if (text.startsWith("//", i)) { i = text.indexOf("\n", i); continue; }
    if (text[i] === "}") { i++; break; }
    const tag = goString(text, i);
    i = skipSpace(text, tag.end);
    if (text[i] !== ":") throw new Error(`expected ":" after ${tag.literal}`);
    i = skipSpace(text, i + 1);
    if (text[i] !== "{") throw new Error(`expected a Text for ${tag.value}`);
    const subject = goString(text, skipSpace(text, i + 1));
    i = skipSpace(text, subject.end);
    if (text[i] !== ",") throw new Error("expected a body");
    const body = goString(text, skipSpace(text, i + 1));
    i = skipSpace(text, body.end);
    if (text[i] !== "}") throw new Error("expected the end of a Text");
    i = skipSpace(text, i + 1);
    if (text[i] === ",") i++;
    if (tag.value === "en") english = `english: Text{${subject.literal}, ${body.literal}}`;
    else put(tag.value, key, {subject: subject.value, body: body.value});
  }
  if (!english) throw new Error(`${key} has no English built-in text`);
  text = text.slice(0, start) + english + text.slice(i);
  converted++;
}
// gofmt realigns the struct fields; the files keep their line endings.
const gofmt = source => execFileSync("gofmt", {input: source, encoding: "utf8"});
if (converted) writeFileSync(templatesFile, gofmt(text).replaceAll("\n", eol));

const testFile = join(dir, "testmessage.go");
const testRaw = readFileSync(testFile, "utf8");
const testEol = testRaw.includes("\r\n") ? "\r\n" : "\n";
let testText = testRaw.replaceAll("\r\n", "\n");
const testStart = testText.indexOf("var testMessages = map[string]struct{ prefix, subject, body string }{");
if (testStart >= 0) {
  const end = testText.indexOf("\n}\n", testStart) + 3;
  let english;
  for (const line of testText.slice(testStart, end).split("\n").slice(1, -2)) {
    const match = /^\s*"([^"]+)":\s*\{/.exec(line);
    if (!match) continue;
    let i = line.indexOf("{") + 1;
    const values = [];
    for (let n = 0; n < 3; n++) {
      const value = goString(line, skipSpace(line, i));
      values.push(value);
      i = skipSpace(line, value.end) + 1;
    }
    if (match[1] === "en") english = values.map(value => value.literal);
    else put(match[1], "mail.test", {prefix: values[0].value, subject: values[1].value, body: values[2].value});
  }
  if (!english) throw new Error("the test message has no English text");
  testText = testText.slice(0, testStart) + `// englishTest is the test message in English; locales/<tag>.json translates it as "mail.test".
var englishTest = testText{${english.join(", ")}}
` + testText.slice(end);
  writeFileSync(testFile, gofmt(testText).replaceAll("\n", testEol));
  converted++;
}

mkdirSync(localesDir, {recursive: true});
for (const [tag, data] of translations) {
  const previous = locales.get(tag);
  const fileEol = previous?.raw.includes("\r\n") ? "\r\n" : "\n";
  const sorted = Object.fromEntries(Object.keys(data).sort().map(key => [key, data[key]]));
  const out = (JSON.stringify(sorted, null, 2) + "\n").replaceAll("\n", fileEol);
  if (out !== previous?.raw) writeFileSync(join(localesDir, `${tag}.json`), out);
}
console.log(converted ? `Converted ${converted} built-in text blocks.` : "Every built-in mail text is already converted.");
