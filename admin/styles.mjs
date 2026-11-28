import {dirname, resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {compileAsync, NodePackageImporter} from "sass";

const root = fileURLToPath(new URL("./", import.meta.url));

// Keep one Sass configuration for production and browser fixtures. CSS-only
// imports may remain for esbuild; pkg: imports follow package exports in Sass.
export function deskSassPlugin({onCompile} = {}) {
  return {
    name: "desk-sass",
    setup(build) {
      build.onLoad({filter: /\.scss$/}, async ({path}) => {
        const result = await compileAsync(path, {
          loadPaths: [resolve(root, "node_modules")],
          importers: [new NodePackageImporter(root)],
          style: "expanded",
          charset: false,
          quietDeps: true,
        });
        const files = result.loadedUrls.filter(url => url.protocol === "file:").map(url => fileURLToPath(url));
        onCompile?.(files);
        return {contents: result.css, loader: "css", resolveDir: dirname(path), watchFiles: files};
      });
    },
  };
}
