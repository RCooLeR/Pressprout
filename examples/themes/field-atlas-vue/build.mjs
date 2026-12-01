import {readFile, writeFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const licenses = await Promise.all(["vue", "@vue/runtime-dom", "@vue/runtime-core", "@vue/reactivity", "@vue/shared"].map(async name =>
  `${name}\n${(await readFile(new URL(`node_modules/${name}/LICENSE`, import.meta.url), "utf8")).replaceAll("\r\n", "\n")}`));
const result = await build({
  absWorkingDir: fileURLToPath(new URL("./", import.meta.url)), entryPoints: ["src/main.ts"],
  bundle: true, write: false, format: "iife", target: "es2022", minify: true, metafile: true,
  alias: {vue: "vue/dist/vue.runtime.esm-bundler.js"},
  define: {"process.env.NODE_ENV": '"production"', __VUE_OPTIONS_API__: "false", __VUE_PROD_DEVTOOLS__: "false", __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: "false"},
  legalComments: "inline", banner: {js: `/*!\n${licenses.join("\n\n").replaceAll("*/", "* /")}\n*/`},
});
if (result.outputFiles.length !== 1 || result.outputFiles[0].contents.length > 128 * 1024 ||
    Object.values(result.metafile.outputs).some(output => output.imports.length > 0) ||
    Object.keys(result.metafile.inputs).some(name => name.includes("compiler-"))) {
  throw new Error("Atlas tools must be one runtime-only self-contained file under 128 KiB.");
}
await writeFile(new URL("theme/assets/atlas-tools.js", import.meta.url), result.outputFiles[0].contents);
process.stdout.write(`Atlas tools: ${result.outputFiles[0].contents.length} bytes\n`);

const css = await build({absWorkingDir: fileURLToPath(new URL("./", import.meta.url)),
  entryPoints: ["src/atlas.css"], write: false, minify: true, target: "es2022"});
if (css.outputFiles.length !== 1 || css.outputFiles[0].contents.length > 24 * 1024) {
  throw new Error("Atlas CSS must remain one file under 24 KiB.");
}
await writeFile(new URL("theme/assets/atlas.css", import.meta.url), css.outputFiles[0].contents);
process.stdout.write(`Atlas CSS: ${css.outputFiles[0].contents.length} bytes\n`);
