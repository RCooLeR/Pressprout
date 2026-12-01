# Reload a local theme during development

Run a local Pressprout installation with its normal database and site configuration, adding:

```text
pressprout serve --theme-dir ./journal-theme --watch-theme
```

`--watch-theme` is an explicit development option and requires `--theme-dir`. The first theme must load successfully before the server starts. Afterwards, a request checks the directory at most once per second and compiles a candidate from its templates, partials, locale catalogs and supported local theme declarations. Refresh the browser to see a valid edit. Even same-size edits that preserve file timestamps are reloaded.

When compilation or reading fails, requests keep using the last valid renderer and the server logs the error. Repeated identical failures do not produce a warning on every request. After correcting the source, the next eligible request selects the valid candidate. Other requests can continue using the previous renderer while a candidate compiles. A directory that disappears temporarily also leaves the last valid renderer available.

The check is driven by requests and owns no background process. It rebuilds the bounded local renderer at each eligible check, even if the source has not changed, so this option is intended for development. It does not provide browser push updates, frontend HMR, immutable package installation or compiled Go reloads. Run the chosen frontend development tool separately for HMR, and rebuild/restart a custom Go host after changing its compiled modules.

The local theme loader does not use installed package inheritance or the managed asset service. Prepare frontend assets with the existing local theme workflow; use `theme inspect` and `theme install` to validate and package an immutable release. Existing local-theme restrictions remain: managed theme switching is unavailable on that process, and private draft previews require the built-in theme or an installed release. Anonymous, password-protected and other public theme presentations use the same selected local renderer.

Use reviewed immutable packages and ordinary activation for production. Content publication already updates the site independently of template reloads.
