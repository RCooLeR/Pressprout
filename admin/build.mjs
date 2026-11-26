import {readFile, readdir, rm, writeFile} from "node:fs/promises";
import {resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Code splitting keeps the editing engine off the sign-in and read-only paths.
const root = fileURLToPath(new URL("./", import.meta.url));
const result = await build({
  absWorkingDir: root,
  entryPoints: {admin: "src/main.tsx"},
  outdir: "dist",
  chunkNames: "chunks/[name]-[hash]",
  bundle: true,
  format: "esm",
  splitting: true,
  minify: true,
  target: "es2022",
  legalComments: "linked",
  metafile: true,
});

// Some dependencies ship their license only as a package file. Include those
// texts in the standalone binary alongside esbuild's preserved source comments.
const packages = new Set();
for (const input of Object.keys(result.metafile.inputs)) {
  const dependency = input.match(/^(?:.*\/)?node_modules\/(?:@[^/]+\/)?[^/]+/);
  if (dependency) packages.add(dependency[0]);
}
const licenses = [];
for (const pkg of [...packages].sort()) {
  const dir = resolve(root, pkg);
  const {name, version} = JSON.parse(await readFile(resolve(dir, "package.json"), "utf8"));
  const notices = (await readdir(dir)).filter(file => /^(?:licen[sc]e|copying|notice)(?:\.|$)/i.test(file)).sort();
  if (!notices.length) throw new Error(`Missing bundled license for ${name}@${version}`);
  const texts = await Promise.all(notices.map(file => readFile(resolve(dir, file), "utf8")));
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
const entryNotices = resolve(root, "dist/admin.js.LEGAL.txt");
if (!outputs.has(entryNotices)) await rm(entryNotices, {force: true});
