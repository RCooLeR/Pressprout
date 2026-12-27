import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const loadContrast = async () => {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/features/themes/site-design-model.ts", import.meta.url))],
    bundle: true,
    platform: "node",
    format: "esm",
    write: false,
  });
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
};

function expandHex(color) {
  const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(color.trim());
  if (!m) throw new Error(`unexpected hex color: ${color}`);
  return m[1].length === 3
    ? "#" + m[1].split("").map(ch => ch + ch).join("")
    : "#" + m[1];
}

function readPaletteColor(scss, paletteName, key) {
  const blockRe = new RegExp(`\\$${paletteName}:\\s*\\(([\\s\\S]*?)\\);`);
  const block = blockRe.exec(scss);
  assert.ok(block, `missing $${paletteName} palette`);
  const entryRe = new RegExp(`"${key}":\\s*(#[0-9a-fA-F]{3,6})`);
  const match = entryRe.exec(block[1]);
  assert.ok(match, `missing ${key} in $${paletteName} palette`);
  return expandHex(match[1]);
}

test("garden switcher uses surface text and background tokens with >= 4.5:1 contrast in light and dark desk", async () => {
  const {contrastRatio} = await loadContrast();
  const css = readFileSync(fileURLToPath(new URL("../dist/admin.css", import.meta.url)), "utf8");
  const palette = readFileSync(fileURLToPath(new URL("../styles/_palette.scss", import.meta.url)), "utf8");

  const switcherRule = /\.ps-admin\s+select\.ps-garden-switcher\{([^}]*)\}/.exec(css);
  assert.ok(switcherRule, "compiled admin.css must style .ps-admin select.ps-garden-switcher");
  assert.match(switcherRule[1], /background-color:\s*var\(--ps-paper\)/, "switcher must use --ps-paper surface");
  assert.match(switcherRule[1], /color:\s*var\(--ps-ink\)/, "switcher must use --ps-ink foreground");
  assert.doesNotMatch(switcherRule[1], /color:\s*inherit/, "switcher must not inherit top-bar white text");

  const optionRule = /\.ps-admin\s+select\.ps-garden-switcher\s+option\{([^}]*)\}/.exec(css);
  assert.ok(optionRule, "compiled admin.css must style .ps-admin select.ps-garden-switcher option");
  assert.match(optionRule[1], /background-color:\s*var\(--ps-paper\)/, "switcher options must use --ps-paper surface");
  assert.match(optionRule[1], /color:\s*var\(--ps-ink\)/, "switcher options must use --ps-ink foreground");

  for (const mode of ["light", "dark"]) {
    const paper = readPaletteColor(palette, mode, "paper");
    const ink = readPaletteColor(palette, mode, "ink");
    const ratio = contrastRatio(ink, paper);
    assert.ok(ratio >= 4.5, `${mode} desk garden switcher contrast (${ink} on ${paper}) is ${ratio.toFixed(2)}:1, want >= 4.5:1`);
  }
});
