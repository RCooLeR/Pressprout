import { build } from "esbuild";
import { createRequire } from "node:module";
import { mkdir, readdir, readFile, writeFile } from "node:fs/promises";
import { relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createHash } from "node:crypto";

const root = fileURLToPath(new URL("./", import.meta.url));
const namespace = /^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$/;
const same = (a, b) => a.ID === b.ID && a.Version === b.Version && a.Digest === b.Digest;
// The entry is deployment source compiled here, never an uploaded script or URL.
export async function buildDesk({ entry, outdir, modules, manifest, cwd = process.cwd() }) {
  if (
    modules?.api !== "pressprout.admin" || modules.version !== 1 || manifest?.api !== "pressprout.admin" ||
    manifest.version !== 1 || !Array.isArray(manifest.extensions) || manifest.extensions.length > 32
  ) throw new Error("Unsupported desk build manifest.");
  const owners = [], paths = [], ids = new Set();
  for (const extension of manifest.extensions) {
    const binding = modules.modules.find((module) => same(module.package, extension.owner));
    if (
      !binding || owners.some((owner) => owner.ID === extension.owner.ID) || !Array.isArray(extension.views) ||
      extension.views.length > 16 || !Array.isArray(extension.widgets) || extension.widgets.length > 32
    ) throw new Error("Desk owner differs from the compiled module registry.");
    owners.push(extension.owner);
    for (const definition of [...extension.views, ...extension.widgets]) {
      if (
        typeof definition.id !== "string" || !namespace.test(definition.id) ||
        !definition.id.startsWith(extension.owner.ID + ".") || definition.id.length > 96 || definition.version !== 1 ||
        ids.has(definition.id)
      ) throw new Error("Invalid namespaced desk declaration.");
      ids.add(definition.id);
    }
    for (const view of extension.views) {
      if (
        view.aggregates.some((id) => !binding.aggregates.includes(id)) ||
        view.commands.some((id) =>
          !binding.commands.some((command) => command.id === id && view.aggregates.includes(command.aggregate))
        )
      ) throw new Error("A view requests an undeclared owned operation.");
      paths.push("extensions/" + view.id.replaceAll(".", "/"));
    }
  }
  const output = resolve(cwd, outdir), consumer = createRequire(resolve(cwd, "package.json"));
  await mkdir(output, { recursive: true });
  if ((await readdir(output)).length) {
    throw new Error("Build into an empty output directory; existing assets were preserved.");
  }
  const result = await build({
    absWorkingDir: cwd,
    entryPoints: { admin: resolve(cwd, entry) },
    outdir: output,
    bundle: true,
    format: "esm",
    splitting: true,
    chunkNames: "chunks/[name]-[hash]",
    target: "es2022",
    minify: true,
    jsx: "automatic",
    legalComments: "linked",
    metafile: true,
    plugins: [{
      name: "desk-single-react",
      setup(builder) {
        builder.onResolve({ filter: /^react(?:-dom)?(?:\/|$)/ }, (args) => ({ path: consumer.resolve(args.path) }));
      },
    }],
  });

  const produced = new Set(Object.keys(result.metafile.outputs).map((file) => resolve(cwd, file)));
  const allowedAsset = (file) =>
    /^(?:admin\.(?:js|css)(?:\.LEGAL\.txt)?|chunks\/[A-Za-z0-9_-]+-[A-Z0-9]{8}\.js(?:\.LEGAL\.txt)?)$/.test(file);
  for (const [file, metadata] of Object.entries(result.metafile.outputs)) {
    const absolute = resolve(cwd, file), local = relative(output, absolute).replaceAll("\\", "/");
    if (!allowedAsset(local)) throw new Error("The compiled desk emitted an unsupported asset.");
    for (const imported of metadata.imports) {
      // Browser scripts are entirely in this deployment closure; no import maps,
      // remote modules, runtime bare-package resolution, or external scripts.
      if (imported.external || !produced.has(resolve(cwd, imported.path))) {
        throw new Error("The compiled desk has an external or missing import.");
      }
    }
  }
  const notices = [await readFile(resolve(root, "third-party-licenses.txt"), "utf8")], packages = new Set();
  for (const input of Object.keys(result.metafile.inputs)) {
    const normalized = resolve(cwd, input).replaceAll("\\", "/"), index = normalized.lastIndexOf("/node_modules/");
    if (index < 0) continue;
    const parts = normalized.slice(index + 14).split("/"),
      name = parts[0].startsWith("@") ? parts.slice(0, 2).join("/") : parts[0];
    const path = normalized.slice(0, index + 14) + name;
    if (packages.has(path)) continue;
    packages.add(path);
    const pkg = JSON.parse(await readFile(resolve(path, "package.json"), "utf8"));
    // The SDK already includes its bundled third-party notices; it is private host code.
    if (pkg.name === "pressprout-admin") continue;
    const files = (await readdir(path)).filter((name) => /^(?:licen[sc]e|copying|notice)(?:\.|$)/i.test(name)).sort();
    if (!files.length) throw new Error(`Missing license for bundled dependency ${pkg.name}.`);
    notices.push(
      `${pkg.name}@${pkg.version}\n\n` +
        (await Promise.all(files.map((file) => readFile(resolve(path, file), "utf8")))).join("\n\n"),
    );
  }
  const entryCSS = resolve(output, "admin.css");
  const ownCSS = await readFile(entryCSS, "utf8").catch((error) => {
    if (error.code === "ENOENT") return "";
    throw error;
  });
  await writeFile(entryCSS, await readFile(resolve(root, "style.css"), "utf8") + "\n" + ownCSS);
  const cssLegal = await readFile(resolve(root, "style.css.LEGAL.txt"), "utf8").catch((error) => {
    if (error.code === "ENOENT") return "";
    throw error;
  });
  if (cssLegal) {
    const ownLegal = await readFile(resolve(output, "admin.css.LEGAL.txt"), "utf8").catch((error) => {
      if (error.code === "ENOENT") return "";
      throw error;
    });
    await writeFile(resolve(output, "admin.css.LEGAL.txt"), cssLegal + "\n" + ownLegal);
  }
  await writeFile(resolve(output, "third-party-licenses.txt"), [...new Set(notices)].join("\n\n"));
  const files = [];
  async function inventory(path) {
    for (const entry of await readdir(path, { withFileTypes: true })) {
      const absolute = resolve(path, entry.name);
      if (entry.isDirectory()) {
        if (entry.name !== "chunks") throw new Error("Unsupported desk asset directory.");
        await inventory(absolute);
      } else {
        const bytes = await readFile(absolute);
        files.push({
          path: relative(output, absolute).replaceAll("\\", "/"),
          size: bytes.length,
          sha256: createHash("sha256").update(bytes).digest("hex"),
        });
      }
    }
  }
  await inventory(output);
  files.sort((a, b) => a.path.localeCompare(b.path, "en"));
  if (files.some((file) => file.path !== "third-party-licenses.txt" && !allowedAsset(file.path))) {
    throw new Error("The desk inventory contains an unsupported asset.");
  }
  if (files.length > 256 || files.reduce((sum, file) => sum + file.size, 0) > 32 << 20) {
    throw new Error("Desk asset closure exceeds its bounds.");
  }
  owners.sort((a, b) => a.ID.localeCompare(b.ID, "en"));
  // Stock routes remain available; only extension routes declared here get custom fallback.
  const prefixes = [
    "overview",
    "articles",
    "packages",
    "analytics",
    "media",
    "reviews",
    "contributions",
    "calendar",
    "quality",
    "writing-guides",
    "downloads",
    "seo",
    "themes",
    "appearance",
    "menus",
    "navigation",
    "users",
    "agents",
    "remote-mcp",
    "profile",
    "tools",
    "settings",
    "types",
    "security",
    "network",
    "diagnostics",
    "options",
    "reading",
    "writing",
    "taxonomies",
    "taxonomy",
    "trash",
    ...paths,
  ].sort();
  await writeFile(
    resolve(output, "admin-bundle.json"),
    JSON.stringify({ api: "pressprout.admin", version: 1, owners, spa_prefixes: prefixes, files }, null, 2) + "\n",
  );
  return { files: files.length, bytes: files.reduce((sum, file) => sum + file.size, 0), owners };
}
