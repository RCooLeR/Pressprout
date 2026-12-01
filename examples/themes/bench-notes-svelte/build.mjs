import {mkdir, readFile, writeFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {compile} from "svelte/compiler";

const root = fileURLToPath(new URL("./", import.meta.url));
const compiled = {
  name: "bench-svelte",
  setup(build) {
    build.onLoad({filter: /\.svelte$/}, async args => {
      const result = compile(await readFile(args.path, "utf8"), {
        filename: "src/BatchPlanner.svelte", generate: "client", dev: false,
        css: "external", runes: true,
      });
      if (result.warnings.length > 0 || result.css?.code) {
        throw new Error("Svelte components must compile without warnings or inline styles.");
      }
      return {contents: result.js.code, loader: "js", resolveDir: fileURLToPath(new URL("./src/", import.meta.url))};
    });
  },
};
const result = await build({
  absWorkingDir: root, entryPoints: ["src/main.ts"], plugins: [compiled],
  conditions: ["browser", "production"], bundle: true, write: false,
  format: "iife", target: "es2022", minify: true, metafile: true,
  // Escape meaningful whitespace in runtime string literals for tracked output.
  supported: {"template-literal": false},
  define: {"process.env.NODE_ENV": '"production"'}, legalComments: "inline",
});
const packages = new Set(Object.keys(result.metafile.inputs).flatMap(input => {
  const match = input.replaceAll("\\", "/").match(/node_modules\/((?:@[^/]+\/)?[^/]+)/);
  return match ? [match[1]] : [];
}));
const notices = await Promise.all([...packages].sort().map(async name => {
  let body;
  for (const filename of ["LICENSE", "LICENSE.md", "LICENSE.txt"]) {
    try {
      body = await readFile(new URL(`node_modules/${name}/${filename}`, import.meta.url), "utf8");
      break;
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
  }
  if (!body) throw new Error(`Missing retained license for bundled package ${name}`);
  return `${name}\n${body.replaceAll("\r\n", "\n")}`;
}));
const js = `/*!\n${notices.join("\n\n").replaceAll("*/", "* /")}\n*/\n${result.outputFiles[0].text}`;
if (result.outputFiles.length !== 1 || Buffer.byteLength(js) > 96 * 1024 ||
    Object.values(result.metafile.outputs).some(output => output.imports.length > 0) ||
    Object.keys(result.metafile.inputs).some(input => /node_modules[\\/]svelte[\\/](?:src[\\/])?compiler[\\/]/.test(input))) {
  throw new Error("Planner must be one self-contained production asset below 96 KiB without a runtime compiler.");
}
await mkdir(new URL("theme/assets/", import.meta.url), {recursive: true});
await writeFile(new URL("theme/assets/batch-planner.js", import.meta.url), js);
const css = await build({absWorkingDir: root, entryPoints: ["src/bench.css"],
  write: false, minify: true, target: "es2022"});
if (css.outputFiles.length !== 1 || css.outputFiles[0].contents.length > 24 * 1024) {
  throw new Error("Bench CSS must be one asset below 24 KiB.");
}
await writeFile(new URL("theme/assets/bench.css", import.meta.url), css.outputFiles[0].contents);
process.stdout.write(`Planner: ${Buffer.byteLength(js)} bytes; CSS: ${css.outputFiles[0].contents.length} bytes\n`);
