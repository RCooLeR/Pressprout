import {mkdir, readFile, writeFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const root = fileURLToPath(new URL("./", import.meta.url));
const license = (await readFile(new URL("node_modules/htmx.org/LICENSE", import.meta.url), "utf8")).replaceAll("\r\n", "\n");
const result = await build({
  absWorkingDir: root, entryPoints: ["src/main.ts"], bundle: true, write: false,
  format: "iife", target: "es2022", minify: true, metafile: true,
  supported: {"template-literal": false}, legalComments: "inline",
  banner: {js: `/*! htmx.org 2.0.11 — retained 0BSD notice\n${license.replaceAll("*/", "* /")}\n*/`},
});
if (result.outputFiles.length !== 1 || result.outputFiles[0].contents.length > 96 * 1024 ||
    Object.values(result.metafile.outputs).some(output => output.imports.length > 0)) {
  throw new Error("Preview must be one self-contained asset below 96 KiB.");
}
const css = await build({absWorkingDir: root, entryPoints: ["src/signal.css"],
  write: false, minify: true, target: "es2022"});
if (css.outputFiles.length !== 1 || css.outputFiles[0].contents.length > 24 * 1024) {
  throw new Error("Signal CSS must be one asset below 24 KiB.");
}
await mkdir(new URL("theme/assets/", import.meta.url), {recursive: true});
await writeFile(new URL("theme/assets/preview.js", import.meta.url), result.outputFiles[0].contents);
await writeFile(new URL("theme/assets/signal.css", import.meta.url), css.outputFiles[0].contents);
process.stdout.write(`Preview: ${result.outputFiles[0].contents.length} bytes; CSS: ${css.outputFiles[0].contents.length} bytes\n`);
