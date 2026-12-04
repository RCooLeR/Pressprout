import { build } from "esbuild";
import { readFile, writeFile } from "node:fs/promises";
const licenses = await Promise.all(
  ["react", "react-dom", "scheduler"].map(async (name) =>
    `${name}\n${
      (await readFile(
        new URL(`node_modules/${name}/LICENSE`, import.meta.url),
        "utf8",
      )).replaceAll("\r\n", "\n")
    }`
  ),
);
const result = await build({
  entryPoints: ["src/main.tsx"],
  bundle: true,
  write: false,
  format: "iife",
  target: "es2022",
  minify: true,
  define: { "process.env.NODE_ENV": '"production"' },
  legalComments: "inline",
  banner: { js: `/*!\n${licenses.join("\n\n").replaceAll("*/", "* /")}\n*/` },
});
if (
  result.outputFiles.length !== 1 ||
  result.outputFiles[0].contents.length > 256 * 1024
) throw new Error("Reader bundle exceeds 256 KiB");
await writeFile("public/reader.js", result.outputFiles[0].contents);
process.stdout.write(
  `Reader: ${result.outputFiles[0].contents.length} bytes\n`,
);

await build({
  entryPoints: ["src/Server.tsx"], bundle: true, platform: "node", format: "esm",
  target: "node24", outfile: "server/render.mjs", external: ["react", "react-dom"],
});
