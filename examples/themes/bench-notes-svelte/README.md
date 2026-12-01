# Bench Notes — Svelte theme example

Bench Notes is a workshop journal with a native material sheet and a small batch planner. Its warm paper, violet headings, coral annotations and tabular quantities are designed for practical methods and things made by hand. Articles, published quantities, navigation, language choices, search and pagination stay usable without JavaScript. The optional Svelte panel estimates quantities for a different batch size.

## Build and prepared package

The package identity is `pressprout.bench-notes-svelte@1.1.0`. Install only `theme/`; source, tests, the illustrative schema and npm tooling remain outside it. The manifest requires theme API `^1.0.0` and additive contracts including `content.fields`, `content.translations`, `navigation.render` and `images.responsive`.

From this example directory:

```sh
npm ci
npm test
npm run build
```

The example uses exact locked Svelte 5.59.2, svelte-check 4.7.9, TypeScript 6.0.3, esbuild 0.28.2 and Playwright 1.65.1. TypeScript 6 matches the checker's supported peer range. Verification uses Node 26; arithmetic tests import the type-stripped TypeScript module directly.

`src/BatchPlanner.svelte` is a real runes component using `$props`, `$state` and `$derived`. `svelte-check` must report no errors or warnings. The build compiles the component at build time and bundles one production IIFE, retaining the license notices of every npm package included in that asset. No compiler, source map, CDN, external font or node_modules enters the prepared package. JavaScript is capped at 96 KiB and CSS at 24 KiB; current sizes are 75,014 and 9,583 bytes. Generated theme-token CSS comes from the host.

Edit `src/BatchPlanner.svelte`, `src/main.ts`, `src/quantities.ts` or `src/bench.css`, then rebuild. Templates and catalogs are authored in `theme/`; its two built assets are generated. A release intended for immutable installation needs a new version when its bytes change.

## Native public-field contract

The planner is optional. The theme works as a journal without these fields. To supply a material sheet, add the following fields to an appropriate article type:

| Key | Kind / layout | Parent | Public | Meaning |
| --- | --- | --- | --- | --- |
| `batch_yield` | `integer` | root | yes | Published number of pieces |
| `materials` | `container` / `repeater` | root | yes | Ordered material rows |
| `name` | `text`, plain editor | `materials` | yes | Material label |
| `amount` | `decimal` | `materials` | yes | Published amount in its original unit |
| `unit` | `text`, plain editor | `materials` | yes | Unit label, such as sheets or m |

[`schema.example.json`](schema.example.json) is a complete illustrative `storage.TypeDefinition` using the committed field kinds, parent identities and repeater layout. Its shape passes `storage.ValidateTypeDefinition` in the core fixture test without accessing a database. Replace its illustrative site/type/field UUIDs for your own installation. For an existing type, preserve its durable field identities and unrelated definitions when adapting the schema through the normal schema workflow. The example does not create or alter a type when installed.

A sample published batch has `batch_yield` 12 and three rows: reclaimed paper / 120 / sheets; linen thread / 7.5 / m; cover stock / 12 / sheets. Amounts are decimal field values, including values with no fractional part. Do not use JSON or rich-text fields for this contract.

The server receives only `.Content.Fields`, the host's approved public projection. A field and every container ancestor must have theme access in the publication's retained schema and the current schema. Current opt-out removes access; a later opt-in does not expose values captured under a private policy. The template renders only the named fields, using `renderField` for their native presentation. It never enumerates unrelated fields or serializes a revision/body/field-value JSON envelope.

The published batch size and material table remain server-rendered. A missing batch size or incomplete row disables the calculator while preserving every legitimately supplied native cell and the article. Missing fields do not become zero. Wrong kinds, nulls, rich-text labels and malformed quantities also leave the page readable without a partial calculated result.

## What the planner calculates

The empty `data-bench-planner` element is Svelte's only mount target. The island reads escaped public integer/decimal values from explicitly marked attributes and material/unit labels from native table-cell text. Row layout, field kind/state and plain-text flags are checked before any calculation. It does not hydrate, replace or rewrite the article or original table.

The complete source must have 1–32 repeater rows; labels are limited to 120 characters and units to 24. Base and target counts must be canonical ASCII whole numbers from 1 through 1000. Published amounts must be positive canonical dot decimals, at most six integer digits and six fractional digits, no larger than 999999.999999. Zero amounts may make sense in other content, but this example's calculator accepts positive amounts only; the original zero remains visible in the table.

Length and grammar checks run before `BigInt` construction. Exponents, signs, leading-zero counts, whitespace, comma decimals, nonfinite strings and oversized values are rejected. Invalid input produces a localized message and no estimate, preserving focus on the input. Reset returns to the published count without moving focus.

Calculation scales each published amount by `target / base` using integer millionths and rational arithmetic. It rounds half up to six decimal places. A positive result smaller than the display resolution gets a less-than marker instead of silently becoming zero. Integer and fractional parts are formatted separately, keeping exact quantities out of binary floating-point conversion; locale formatters are reused across rows and edits. Units remain exactly as published. This is a proportional material estimate, with no unit conversion or added waste assumption.

No request, API opt-in, preference storage, cookie, editor write or background job is needed. The panel uses [Svelte's native mounting API](https://svelte.dev/docs/svelte/imperative-component-api) and [derived state](https://svelte.dev/docs/svelte/$derived); the [compiler](https://svelte.dev/docs/svelte/svelte-compiler) runs only in the build. Modern browsers supporting BigInt and the Svelte 5 runtime are the enhancement target; native reading remains available if JavaScript is unavailable.

## Other native views and languages

The article uses native blocks, approved featured-image presentation and discussion links. `.Content.Translations` supplies canonical language destinations, target locale, current state and unavailable-edition notes, so publication can change a destination without rebuilding the theme. Navigation uses `renderNavigation`, including nested groups. Archives use only committed Title, URL, Excerpt and PublishedAt fields. Search keeps the core GET form, available language/relevance controls, actual result locales, pagination and keyword/fallback information.

EN, UK and AR interface catalogs are supplied. Other supported reader locales use the English interface fallback; CJK content uses system fonts. Native `rtl` and CSS logical properties govern Arabic layout. Editorial names, units, article text, site labels and language labels remain the host's public content.

## Inspect, install or preview

From this example directory, with an operator-selected theme repository:

```sh
pressprout theme capabilities
pressprout theme inspect --source ./theme --themes-dir /path/to/installed-themes
pressprout theme install --source ./theme --themes-dir /path/to/installed-themes
pressprout theme status --site-id SITE_UUID
pressprout theme activate --site-id SITE_UUID --id pressprout.bench-notes-svelte --version 1.1.0 --expected-generation CURRENT_GENERATION --themes-dir /path/to/installed-themes
```

Use the site's ordinary database configuration for status/activation. Obtain only the current generation from status; the target version comes from the installed package. Installation alone does not select the theme, and stale activation generations are rejected.

For the prepared-package development workflow, serve the existing installation with `--theme-source /absolute/path/to/bench-notes-svelte/theme --watch-theme` and its normal database/site/origin/themes-directory configuration. Rebuild edited Svelte/CSS source and refresh the browser. This mode keeps the previous valid renderer/assets on rejection and does not overwrite installed bytes; managed switching and private draft previews are disabled in that development process. Production uses immutable installation and activation.

## Verify

From the core repository:

```sh
go test ./internal/themes -run '^TestBenchNotes' -count=1
```

This installs the actual package, loads its immutable renderer, validates the schema example, renders EN/UK/AR/JA article fixtures, changes native language links, preserves partial public material rows, exercises search/archive/404 and serves every declared fingerprinted asset. Set `PRESSPROUT_BENCH_NOTES_FIXTURES` to an absolute temporary directory for that test to export rendered pages/assets.

With the same variable set, run `npm run test:browser` here. An installed Chrome runs headless against a loopback fixture server. Optional `PRESSPROUT_BENCH_NOTES_SCREENSHOT` is an absolute PNG destination for desktop/Arabic mobile captures. Tests cover no-JavaScript content, keyboard navigation/reset, unchanged source tables, valid/invalid counts, missing/private-omitted/null/wrong-kind/malformed/oversized sources, a valid 32-row calculation, positive values below display resolution, escaped labels, Arabic mobile RTL, Ukrainian/CJK fallback, long labels and native discovery. The three arithmetic tests cover exact scaling, rounding, numeric bounds, localized output and enormous rejected strings.

Fixtures supply synthetic prepared public fields and exercise presentation contracts; they are not a database permission or Desk-publication acceptance test. Before releasing a site's theme, publish its real fields and linked editions, check current field-policy changes and native language destinations, and repeat keyboard, no-JavaScript and Arabic mobile checks with that site's content. These three interface catalogs do not constitute native-speaker approval for every supported content language.
