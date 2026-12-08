# Development examples

These three walkthroughs use separate starting points. The site executable builds in an empty directory. Theme preview and the public reader use an existing local installation with its usual database and public origin. Shell examples use a POSIX shell. The module inventory, theme release and API examples also use `jq`.

## Build a site executable that registers a block

Use the Go version specified in the core checkout’s `go.mod`. Start in a new site directory outside the core checkout. Set `CORE` to the absolute path of Pressprout. The example uses the `main` package and manifest together in `cmd/site`.

```sh
CORE=/absolute/path/to/Pressprout
mkdir -p cmd/site
cp "$CORE"/examples/site/cmd/site/*.go "$CORE"/examples/site/cmd/site/module.json cmd/site/
go mod init example.org/my-site
go mod edit -require=github.com/RCooLeR/Pressprout@v0.0.0 "-replace=github.com/RCooLeR/Pressprout=$CORE"
GOWORK=off go test -mod=mod ./cmd/site
GOWORK=off go build -mod=mod -o site ./cmd/site
```

Keep the local Pressprout replacement. Its `v0.0.0` is a placeholder. The selected [core module](../../../go.mod) pins `github.com/RCooLeR/consent` to a public commit using a Go pseudo-version. From the site directory, run `GOWORK=off go list -m github.com/RCooLeR/consent` to see the version Go selected. Keep the site’s `go.mod` and `go.sum` with its source.

The Go build embeds existing Desk assets. To rebuild Desk, run `npm ci --prefix admin` and `npm run build --prefix admin` from the Pressprout root before compiling the executable. The [Desk manifest](../../../admin/package.json) pins exact versions of `@rcooler/consent` and `@rcooler/consent-react`. The [lockfile](../../../admin/package-lock.json) records the package integrity hashes.

The local Pressprout replacement reads the working tree. Record its revision and any uncommitted changes with the binary checksum. The four copied files implement and exercise a callout that accepts a `text` attribute. Inside `register.go`, this code binds the manifest to its handler.

```go
//go:embed module.json
var moduleFiles embed.FS

func register(builder *extension.Builder) error {
	return builder.ModuleWithHandlers(moduleFiles, extension.Handlers{
		Renderers: map[string]extension.BlockRenderer{"example.callout": renderCallout},
	})
}
```

The host passes `register` to `host.Run`. `renderCallout` trims the input string and returns text for the active theme to escape. Run these checks on the executable you just built.

```sh
./site module check
./site module list | jq -r '.[].id'
./site version --sha256 | jq -r '.sha256'
```

Look for `"valid": true`, `example.callout` among the module IDs, and a 64-character hexadecimal checksum. If the block is missing, inspect the registration passed to `host.Run` and confirm that the command starts `./site`. The checksum identifies the entire binary, including its handlers.

[Project structure article source](../locales/en/projects.structure.json) · [Complete custom host and its manifest](../../../examples/site/cmd/site/) · [Independent consumer build](../../../examples/site/external_test.go)

## Add a language chooser to a prepared theme

Work in a directory where `journal-theme` does not exist. Configure two reading languages and publish linked editions of an article on the local site to exercise a link between languages. From the working directory run the following commands.

```sh
pressprout theme scaffold --id studio.journal --output ./journal-theme
pressprout theme capabilities
```

Open `journal-theme/theme.json`. Keep its existing members and add `"requires": ["content.translations", "design.tokens"]`. In `templates/single.html`, place this fragment after the article title. The current edition and target language come from the server’s publication choices.

```html
{{if .Content.Translations}}
  <nav aria-label="{{.Content.TranslationsLabel}}">
    <ul>
      {{range .Content.Translations}}
        <li>
          {{if .URL}}
            <a href="{{.URL}}" hreflang="{{.TargetLocale}}" lang="{{.Locale}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a>
          {{else}}
            <span lang="{{.Locale}}">{{.Label}}</span>
          {{end}}
          {{with .Note}}<small>{{.}}</small>{{end}}
        </li>
      {{end}}
    </ul>
  </nav>
{{end}}
```

For right-to-left readers, give the document’s root element the same direction handling as the Reading Room example.

```html
<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}>
```

Start a local server with the installation’s usual configuration and this package as its development theme.

```sh
pressprout serve --theme-source ./journal-theme --themes-dir ./installed-themes --watch-theme
```

Open the published article and follow its language link. A choice with an empty URL should be a text label. Change `assets/reading.css` and refresh the page after a second. A valid update switches the rendered page and its asset URLs together. If a broken template leaves the previous page on screen, read the server log and correct the template. The `--theme-dir` loader is for bare local templates and cannot supply the scaffold’s managed assets.

Stop the preview before checking activation on an ordinary local server. Inspect the release and its exact parents. Keep the inspected digest in this shell so installation can verify those same bytes.

```sh
review=$(pressprout theme inspect --source ./journal-theme --themes-dir ./installed-themes) || exit 1
printf '%s\n' "$review" | jq '{release: .release, parents: .parents, installed: .installed}'
digest=$(printf '%s\n' "$review" | jq -er '.release.digest') || exit 1
pressprout theme install --source ./journal-theme --themes-dir ./installed-themes --expected-digest "$digest"
```

For the new scaffold, version `1.0.0` identifies the installed bytes. Set `SITE_UUID` to the UUID of your local site. Use the site’s database configuration for all selection commands, and configure the ordinary server with the same theme repository.

```sh
SITE_UUID=your-local-site-uuid
pressprout theme status --site-id "$SITE_UUID"
```

Read the current and previous selections above. Substitute the observed generation for `CURRENT_GENERATION`, then activate your reviewed release.

```sh
pressprout theme activate --site-id "$SITE_UUID" --id studio.journal --version 1.0.0 \
  --expected-generation CURRENT_GENERATION --themes-dir ./installed-themes
pressprout theme status --site-id "$SITE_UUID"
```

Expect `active.id` to be `studio.journal` and `active.version` to be `1.0.0`. If the generation has advanced since you read it, inspect the site’s new selection before deciding what to do. To undo this theme switch, use `theme rollback` with the site UUID, a freshly observed generation and the same `--themes-dir`. Preserve the previous release and its exact parents for that operation.

[Theme development article source](../locales/en/themes.development.json) · [Reading Room template](../../../examples/themes/reading-room-react/theme/templates/single.html) · [Prepared preview workflow](../../prepared-theme-preview.md)

## Read a published article over the public API

Turn on the `headless-api` built-in module with `pressprout module enable --module headless-api`; a running server applies it within a second. In another shell, set `ORIGIN` to the configured public origin with no trailing slash. Read its languages and choose one that has at least one public article. The shell commands below use English as an example.

```sh
ORIGIN=https://cms.example
API="$ORIGIN/_pressprout/api/v1"
curl -fsS "$API/locales" | jq '{default_locale, locales}'
LOCALE=en
curl -fsSG "$API/types" --data-urlencode "locale=$LOCALE" | jq '.items[] | {label, selector}'
page=$(curl -fsSG "$API/content" --data-urlencode "locale=$LOCALE" --data-urlencode 'limit=1') || exit 1
printf '%s\n' "$page" | jq '.items[] | {title, canonical_url, detail_url, markdown_url}'
```

`canonical_url` opens the published HTML page. The two API URLs already encode the path, including Unicode. If `items` is empty, select a configured language with an eligible publication or publish an article before continuing.

```sh
detail=$(printf '%s\n' "$page" | jq -er '.items[0].detail_url') || exit 1
markdown=$(printf '%s\n' "$page" | jq -er '.items[0].markdown_url') || exit 1
curl -fsSL "$detail" | jq '{title, locale, format: .body.format, version: .body.version, translations}'
curl -fsSIL "$markdown"
```

Expect `pressprout.public-blocks`, version `1`, in the JSON. The Markdown response identifies its content language and canonical HTML link. Check `X-Pressprout-Markdown-Incomplete` when displaying a text edition. A `true` value means some content needs another representation.

If `page` includes a cursor, pass it back on the same list request.

```sh
cursor=$(printf '%s\n' "$page" | jq -r '.next_cursor // empty')
if [ -n "$cursor" ]; then
  curl -fsSG "$API/content" --data-urlencode "locale=$LOCALE" \
    --data-urlencode 'limit=1' --data-urlencode "after=$cursor" | jq '.items[] | .title'
fi
```

For a table of contents, use the field query below if the example documentation schema is installed and has current public articles with these field values. Supply the exact selector returned by `/types`.

```sh
curl -fsSG "$API/content" \
  --data-urlencode "locale=$LOCALE" --data-urlencode 'type=site/documentation' \
  --data-urlencode 'filter.software_release=v1.0.0' \
  --data-urlencode 'filter.section_key=getting-started' --data-urlencode 'sort=display_order' \
  | jq '.items[] | {title, canonical_url}'
```

To search keywords across current public articles, use the search endpoint. A query with no eligible matches returns an empty `items` array. Keep its cursor with that search query. Keyword search also accepts ordinary public field filters with an exact type. Hybrid search rejects field filters, types and continuation cursors.

```sh
curl -fsSG "$API/search" --data-urlencode "locale=$LOCALE" \
  --data-urlencode 'q=reading' --data-urlencode 'limit=5' | jq '{mode, items, next_cursor}'
```

For release-specific keyword results, combine `q` with the ordinary public field filter. The schema and publication requirements are the same as in the table-of-contents example. Keep the exact query, locale, type and filters when continuing with `after`; start a new search if the field policy changes. Continue whenever `next_cursor` is present, including an empty page left by publication rechecks. Field matching happens before page selection. Search remains newest-publication-first and does not accept `sort`.

```sh
curl -fsSG "$API/search" --data-urlencode "locale=$LOCALE" \
  --data-urlencode 'q=reading' --data-urlencode 'type=site/documentation' \
  --data-urlencode 'filter.software_release=v1.0.0' --data-urlencode 'limit=5' \
  | jq '{mode, items, next_cursor}'
```

A frontend on a separate origin needs an explicit public API origin allowlist. Turn on the `headless-api` built-in module and configure the serving process with `--public-content-api-origin https://frontend.example`. From that frontend, issue an anonymous read.

```js
const url = new URL('/_pressprout/api/v1/content', 'https://cms.example');
url.search = new URLSearchParams({ locale: 'en', limit: '1' }).toString();
const response = await fetch(url, { credentials: 'omit' });
if (!response.ok) throw new Error(`Public API returned ${response.status}`);
const page = await response.json();
for (const article of page.items) console.log(article.title, article.canonical_url);
```

[Public API article source](../locales/en/api.public.json) · [Example public documentation schema](../../../examples/content-types/documentation/schema.json) · [Reading Room frontend client](../../../examples/frontends/reading-room-react/src/api.ts) · [Public API reference](../../public-content-api.md)
