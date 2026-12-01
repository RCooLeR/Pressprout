# Frontend theme examples

These themes render native Pressprout articles, language choices, archives and search on the server. Each adds a different browser enhancement and owns its frontend source, exact dependency lockfile, build, licenses and prepared `theme/` package. Install the prepared package through the normal theme workflow; rebuild it when changing its frontend source.

| Example | Browser enhancement |
| --- | --- |
| [Reading Room — React](reading-room-react/README.md) | Reading controls and section navigation |
| [Field Atlas — Vue](field-atlas-vue/README.md) | Filtering and sorting the entries on the current archive page |
| [Exhibit — Bootstrap and jQuery](exhibit-bootstrap/README.md) | Keyboard-accessible viewing of already delivered public images |
| [Bench Notes — Svelte](bench-notes-svelte/README.md) | An exact-decimal materials calculator using public custom fields |
| [Signal Desk — HTMX](signal-desk-htmx/README.md) | Bounded archive/search previews with ordinary links to full results |

The browser enhancement does not own publication state or maintain a separate article URL map. Article choices come from `.Content.Translations`; publishing, moving or withdrawing a language edition changes those native choices without rebuilding the theme. Marketing content and the ordinary navigation remain readable without JavaScript. Each example documents the limits of its enhancement and its fallback behavior.

The examples include English, Ukrainian and Arabic interface copy, with English fallback for other content languages. Native content can use the site's other configured languages. Theme interface copy is separate from the 30-language Desk interface and release documentation.

Version 1.1.0 of each example requires `images.responsive` and renders approved featured-image candidates through `.Content.FeaturedImageSrcSet`, with a `sizes` hint for its layout. The original approved image remains the `src` fallback. External and private preview URLs do not acquire public variants. Adjust the hint when changing the layout; responsive URLs do not require rebuilding the browser runtime. Install this as a new immutable release and activate its exact identity through the normal theme workflow. Existing installed 1.0.0 packages are not overwritten.

## Verify native publication behavior

Run from the repository root with PowerShell 7 and Docker:

```powershell
pwsh -File scripts/test-storage.ps1 -ThemeExamplesOnly -Engine postgres -Line floor
```

The isolated contract installs all five prepared packages, activates each on a fresh site, and serves native English, Ukrainian and Arabic publications through two handlers backed by independent database pools. It checks that publishing a linked edition updates both warmed handlers, an unpublished correction stays hidden, a changed canonical path replaces the language destination, withdrawal removes it, Arabic retains RTL, and the selected theme identity remains unchanged. It runs no browser JavaScript and does not contact a public site.

Normal full storage runs include this contract. Each example's own tests separately cover its frontend interaction, keyboard use and responsive layout; use the commands in that example's README. The native contract is not a replacement for those browser checks or a production deployment rehearsal.
