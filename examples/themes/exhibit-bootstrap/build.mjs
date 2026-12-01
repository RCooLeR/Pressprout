import {readFile, writeFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const root = fileURLToPath(new URL("./", import.meta.url));
const notices = await Promise.all([["bootstrap", "LICENSE"], ["jquery", "LICENSE.txt"]].map(async ([name, file]) =>
  `${name}\n${await readFile(new URL(`node_modules/${name}/${file}`, import.meta.url), "utf8")}`));
const result = await build({absWorkingDir: root, entryPoints: ["src/gallery.js"],
  bundle: true, write: false, format: "iife", target: "es2022", minify: true, metafile: true,
  legalComments: "inline", banner: {js: `/*!\n${notices.join("\n\n").replaceAll("*/", "* /")}\n*/`},
});
if (result.outputFiles.length !== 1 || result.outputFiles[0].contents.length > 128 * 1024 ||
    Object.values(result.metafile.outputs).some(output => output.imports.length > 0)) {
  throw new Error("The complete gallery bundle must be one asset below 128 KiB.");
}
await writeFile(new URL("theme/assets/gallery.js", import.meta.url), result.outputFiles[0].contents);
// Bootstrap's RTL build is selected by the server, without a client direction switch.
for (const [source, target] of [["bootstrap.min.css", "bootstrap.css"], ["bootstrap.rtl.min.css", "bootstrap-rtl.css"]]) {
  const css = await readFile(new URL(`node_modules/bootstrap/dist/css/${source}`, import.meta.url), "utf8");
  const license = notices[0].replaceAll("*/", "* /");
  const output = `/*!\n${license}\n*/\n` + css.replace(/\/\*# sourceMappingURL=[^*]*\*\//g, "");
  if (Buffer.byteLength(output) > 300 * 1024) throw new Error("Bootstrap CSS exceeds its 300 KiB budget.");
  await writeFile(new URL(`theme/assets/${target}`, import.meta.url), output.replaceAll("\r\n", "\n"));
}
process.stdout.write(`Gallery bundle: ${result.outputFiles[0].contents.length} bytes\n`);
const css = (await readFile(new URL("src/exhibit.css", import.meta.url), "utf8")).replaceAll("\r\n", "\n");
if (Buffer.byteLength(css) > 24 * 1024) throw new Error("Exhibit CSS exceeds its 24 KiB budget.");
await writeFile(new URL("theme/assets/exhibit.css", import.meta.url), css);
