# Preview a prepared theme package

Use `--theme-source` on a local development installation to render a prepared package with its declared assets, design tokens, locale messages and exact installed parent closure:

```text
pressprout theme scaffold --id studio.journal --output ./journal-theme
pressprout serve --theme-source ./journal-theme --themes-dir ./installed-themes --watch-theme
```

Supply the installation's normal database and site configuration. The scaffold output must be new and its parent directory must exist. A standalone source can be previewed before the theme repository directory exists; a child requires its exact parent releases to be installed there first.

The server validates and compiles the initial package before starting. It serves declared assets from the same in-memory candidate that produced their fingerprinted URLs. Generated token CSS stays in memory. The command does not install, activate or rewrite a release, write files into the source directory, or change a site's theme selection.

With `--watch-theme`, a request checks the source at most once per second. Changed, valid bytes select a new renderer and new asset URLs together. If source reading or compilation fails, the previous renderer and assets remain available and the error is logged. Unchanged package digests reuse the renderer. Refresh the browser after an edit; this is not browser push or frontend HMR. Build frontend assets into the prepared package with the frontend's own tooling. Keep source files, dependency directories and development tooling outside the prepared install directory.

The asset handler retains the four most recent distinct candidate snapshots. Each package already has the ordinary 16 MiB package bound, and only its declared asset bytes are retained for older candidates. Requests holding an older, evicted development URL may receive 404 unless those exact bytes also belong to an installed release. Installed parent assets use the normal immutable repository handler: keep those exact releases available while the preview is running. No template or other undeclared source file is served as an asset.

Editable preview sources may differ from an installed release with the same ID and version; installed bytes remain untouched. Before shipping an update, give it a new release version, run `theme inspect`, install the validated package and activate it using the site's current generation. Preview is not a reservation, publisher authenticity check or production deployment process.

`--theme-source` and the bare local-template option `--theme-dir` are mutually exclusive. Either may use `--watch-theme`; neither enables managed theme switching or private draft previews on that serving process. Other public theme presentations, including password-protected articles, use the same development renderer. Content continues to follow its normal publication and access rules.
