import {readFile, writeFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const root = fileURLToPath(new URL("./", import.meta.url));
// A single self-contained asset fits the CMS manifest's named-asset URLs. No
// import paths, CDN runtime, source map or node_modules enter the theme package.
const licenses = await Promise.all(["react", "react-dom", "scheduler"].map(async name => {
  const file = new URL(`node_modules/${name}/LICENSE`, import.meta.url);
  return `${name}\n${(await readFile(file, "utf8")).replaceAll("\r\n", "\n")}`;
}));
const result = await build({absWorkingDir: root, entryPoints: ["src/main.tsx"],
  bundle: true, write: false, format: "iife", target: "es2022", minify: true,
  define: {"process.env.NODE_ENV": '"production"'}, legalComments: "inline",
  banner: {js: `/*!\n${licenses.join("\n\n").replaceAll("*/", "* /")}\n*/`},
});
if (result.outputFiles.length !== 1 || result.outputFiles[0].contents.length > 256 * 1024) {
  throw new Error("The reading-tools asset must be one file under 256 KiB.");
}
await writeFile(new URL("theme/assets/reading-tools.js", import.meta.url), result.outputFiles[0].contents);
process.stdout.write(`Reading tools: ${result.outputFiles[0].contents.length} bytes\n`);
