import { readFile, writeFile } from "node:fs/promises";
import { build } from "esbuild";
const names = ["vue", "@vue/runtime-dom", "@vue/runtime-core", "@vue/reactivity", "@vue/shared"];
const licenses = await Promise.all(names.map(async name => `${name}\n${await readFile(new URL(`node_modules/${name}/LICENSE`, import.meta.url), "utf8")}`));
const result = await build({entryPoints:["src/main.ts"], bundle:true, write:false, format:"iife", target:"es2022", minify:true, metafile:true, alias:{vue:"vue/dist/vue.runtime.esm-bundler.js"}, define:{"process.env.NODE_ENV":'"production"',__VUE_OPTIONS_API__:"false",__VUE_PROD_DEVTOOLS__:"false",__VUE_PROD_HYDRATION_MISMATCH_DETAILS__:"false"}, legalComments:"inline", banner:{js:`/*!\n${licenses.join("\n\n").replaceAll("*/","* /")}\n*/`}});
if (result.outputFiles.length !== 1 || result.outputFiles[0].contents.length > 256*1024 || Object.values(result.metafile.outputs).some(x=>x.imports.length) || Object.keys(result.metafile.inputs).some(x=>x.includes("compiler-"))) throw new Error("Reader bundle must be self-contained and under 256 KiB");
await writeFile("public/reader.js", result.outputFiles[0].contents);
console.log(`Reader: ${result.outputFiles[0].contents.length} bytes`);
