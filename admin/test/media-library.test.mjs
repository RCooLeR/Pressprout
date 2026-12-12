import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The library's address state and API paths, without a browser.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export {defaultLibraryQuery, libraryParams, parseLibraryQuery, sameListing} from './features/media/library-query';
      export {extension, fileSize, libraryPath, monthLabel} from './features/media/media-api';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts",
  }});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

const item = "70000000-0000-4000-8000-000000000109";
const version = "70000000-0000-4000-8000-000000000009";

test("library addresses keep valid filters and the open attachment, and drop the rest", async () => {
  const {defaultLibraryQuery, libraryParams, parseLibraryQuery} = await load();
  const parsed = parseLibraryQuery(new URLSearchParams(`mode=list&type=image&month=2026-11&unattached=1&s=plot_&item=${item.toUpperCase()}&version=${version}&tab=rights`));
  assert.deepEqual(parsed, {mode:"list", type:"image", month:"2026-11", unattached:true, search:"plot_", item, version, tab:"rights"});
  assert.deepEqual(libraryParams(parsed), {mode:"list", type:"image", month:"2026-11", unattached:"1", s:"plot_", item, version, tab:"rights"});
  assert.deepEqual(parseLibraryQuery(new URLSearchParams("mode=table&type=font&month=2026-13&unattached=yes&s=a/b&item=1&version=2&tab=secret")),
    defaultLibraryQuery);
  assert.deepEqual(parseLibraryQuery(new URLSearchParams(`version=${version}&tab=rights`)), defaultLibraryQuery, "a version needs its file");
  assert.deepEqual(libraryParams(defaultLibraryQuery), {});
  assert.deepEqual(libraryParams({...defaultLibraryQuery, version, tab:"usage"}), {}, "no file, no attachment state");
});

test("opening an attachment keeps the listing; filters change it", async () => {
  const {defaultLibraryQuery, sameListing} = await load();
  assert.equal(sameListing(defaultLibraryQuery, {...defaultLibraryQuery, item, mode:"list"}), true);
  assert.equal(sameListing(defaultLibraryQuery, {...defaultLibraryQuery, type:"video"}), false);
  assert.equal(sameListing(defaultLibraryQuery, {...defaultLibraryQuery, search:"a"}), false);
});

test("library requests name the file view, filters and cursor", async () => {
  const {libraryPath} = await load();
  assert.equal(libraryPath({}), "/media/files?view=files");
  assert.equal(libraryPath({type:"document", month:"2026-11", unattached:true, prefix:"a b"}, {before:version, limit:40}),
    `/media/files?view=files&type=document&month=2026-11&unattached=1&prefix=a+b&limit=40&before=${version}`);
  assert.equal(libraryPath({}, {fileID:item, limit:100}), `/media/files/${item}/versions?limit=100`);
});

test("months, sizes and extensions read naturally", async () => {
  const {extension, fileSize, monthLabel} = await load();
  assert.equal(monthLabel("2026-11", "en"), "November 2026");
  assert.equal(monthLabel("2026-01", "uk"), "січень 2026 р.");
  assert.equal(monthLabel("bad", "en"), "bad");
  assert.equal(fileSize(512, "en"), "512 byte");
  assert.equal(fileSize(1536, "en"), "1.5 kB");
  assert.equal(fileSize(461 * 1024, "uk"), "461 кБ");
  assert.equal(fileSize(5 * 1024 * 1024, "en"), "5 MB");
  assert.equal(extension("plot-map.final.pdf"), "PDF");
  assert.equal(extension("README"), "");
});
