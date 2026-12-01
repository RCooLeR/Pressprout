import {readFile, readdir, rm, writeFile} from "node:fs/promises";
import {relative, resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "./styles.mjs";

// Code splitting keeps the editing engine off the sign-in and read-only paths.
const root = fileURLToPath(new URL("./", import.meta.url));
const sassInputs = new Set();

// The desk languages are the catalog files in src/locales. Record their tags for the loader
// (src/desk-locales.json), so adding a language means adding its catalog and rebuilding.
const catalogs = (await readdir(resolve(root, "src/locales"))).filter(name => name.endsWith(".json")).map(name => name.slice(0, -5)).sort();
for (const tag of catalogs) {
  if (Intl.getCanonicalLocales(tag)[0] !== tag) throw new Error(`src/locales/${tag}.json must be named by a canonical BCP 47 tag`);
}
const languageList = JSON.stringify(catalogs) + "\n";
const languageFile = resolve(root, "src/desk-locales.json");
if ((await readFile(languageFile, "utf8").catch(() => "")).replaceAll("\r\n", "\n") !== languageList) await writeFile(languageFile, languageList);
const result = await build({
  absWorkingDir: root,
  entryPoints: [{in: "src/main.tsx", out: "admin"}, {in: "styles/desk.scss", out: "admin"}],
  outdir: "dist",
  chunkNames: "chunks/[name]-[hash]",
  bundle: true,
  plugins: [deskSassPlugin({onCompile: files => {
    for (const file of files) sassInputs.add(relative(root, file).replaceAll("\\", "/"));
  }})],
  external: ["/admin/*"],
  format: "esm",
  charset: "utf8",
  splitting: true,
  minify: true,
  target: "es2022",
  legalComments: "linked",
  metafile: true,
});

// Some dependencies ship their license only as a package file. Include those
// texts in the standalone binary alongside esbuild's preserved source comments.
const packages = new Set();
for (const input of [...Object.keys(result.metafile.inputs), ...sassInputs]) {
  const dependency = input.match(/^(?:.*\/)?node_modules\/(?:@[^/]+\/)?[^/]+/);
  if (dependency) packages.add(dependency[0]);
}
const licenses = [];
for (const pkg of [...packages].sort()) {
  const dir = resolve(root, pkg);
  const {name, version} = JSON.parse(await readFile(resolve(dir, "package.json"), "utf8"));
  const notices = (await readdir(dir)).filter(file => /^(?:licen[sc]e|copying|notice)(?:\.|$)/i.test(file)).sort();
  const noticePaths = notices.map(file => resolve(dir, file));
  if (!noticePaths.length) throw new Error(`Missing bundled license for ${name}@${version}`);
  const texts = await Promise.all(noticePaths.map(file => readFile(file, "utf8")));
  licenses.push([`${name}@${version}`, ...texts.map(text => text.replace(/\r\n/g, "\n").trimEnd())].join("\n\n"));
}
await writeFile(resolve(root, "dist/third-party-licenses.txt"), licenses.join("\n\n") + "\n");

// The Go binary embeds dist. Retire obsolete generated chunks only after a
// successful build so repeated builds package exactly the current dependency graph.
const outputs = new Set(Object.keys(result.metafile.outputs).map(path => resolve(root, path)));
const chunkDir = resolve(root, "dist/chunks");
for (const entry of await readdir(chunkDir, {withFileTypes: true})) {
  if (!entry.isFile() || !/^[\w-]+-[A-Z0-9]{8}\.js(?:\.LEGAL\.txt)?$/.test(entry.name)) continue;
  const path = resolve(chunkDir, entry.name);
  if (!outputs.has(path)) await rm(path);
}
for (const name of ["admin.js.LEGAL.txt", "admin.css.LEGAL.txt"]) {
  const notice = resolve(root, "dist", name);
  if (!outputs.has(notice)) await rm(notice, {force: true});
}
