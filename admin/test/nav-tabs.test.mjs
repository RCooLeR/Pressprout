import assert from "node:assert/strict";
import {readdir, readFile} from "node:fs/promises";
import path from "node:path";
import test from "node:test";
import {fileURLToPath} from "node:url";

const srcRoot = fileURLToPath(new URL("../src/", import.meta.url));

async function listSources(dir) {
  const entries = await readdir(dir, {withFileTypes: true});
  const files = [];
  for (const entry of entries) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      files.push(...await listSources(full));
    } else if (entry.name.endsWith(".ts") || entry.name.endsWith(".tsx")) {
      files.push(full);
    }
  }
  return files;
}

// @rcooler/react-ui Tabs (used by NavTabs) renders an <a> link without an onClick
// handler whenever item.href is defined, silently ignoring item.onSelect. In-place
// view-switching tabs must omit href so they render <button type="button"> elements.
test("NavTabs and Tabs items never combine href with onSelect", async () => {
  const files = await listSources(srcRoot);
  const violations = [];
  for (const file of files) {
    const text = await readFile(file, "utf8");
    const rel = path.relative(srcRoot, file);
    for (const match of text.matchAll(/<(?:NavTabs|Tabs)\b[^>]*\bitems=\{([\s\S]*?)\}\s*\/?>/g)) {
      const itemsBlock = match[1];
      if (/\bhref\s*:/.test(itemsBlock) && /\bonSelect\s*:/.test(itemsBlock)) {
        const line = text.slice(0, match.index).split(/\r?\n/).length;
        violations.push(`${rel}:${line}`);
      }
    }
  }
  assert.deepEqual(violations, [], `NavTabs/Tabs with both href and onSelect ignore onSelect: ${violations.join(", ")}`);
});
