# Documentation screenshots

These images render the committed Pressprout Desk UI with synthetic article,
language, revision and session responses. They contain no production content,
live credentials or user account details. They illustrate the interface; they
are not evidence of a live database or publication transaction.

The article screenshots use UI source commit `15bc87cb1df653e1bde90687cd6936009c38173f`.
Capture used Chrome 158.0.8127.89 and the existing
[`admin/test/analytics-fixture.mjs`](../../../admin/test/analytics-fixture.mjs)
browser renderer with an invented seed-packet article. English is the Desk
language; the scheduling field uses the local browser's date-entry formatting.

| Image | Pixel dimensions | Capture |
| --- | --- | --- |
| `article-editor-english.png` | 1440 × 1000 | Desktop viewport |
| `article-editor-english-mobile.png` | 390 × 844 | Mobile viewport |
| `article-scheduling-english.png` | 303 × 757 | Expanded Publish panel in the desktop viewport |
| `article-revision-comparison.png` | 861 × 990 | Revisions panel, body comparison expanded, in a 1440 × 1400 viewport |

The analytics screenshots use UI source commit
`b8c37f89603b9ec9dd9fb9958c2cac1ba3e3227d`, the same browser version and renderer,
and synthetic key-policy and MCP request responses. They contain no generated
credential. The expiry in the consent screen is an example; the key form leaves
its expiry unset. No create, approve or settings request was sent during capture.

| Image | Pixel dimensions | Capture |
| --- | --- | --- |
| `analytics-key-english.png` | 976 × 1099 | Key form with one analytics permission selected |
| `analytics-consent-english.png` | 880 × 982 | Consent main area with all eleven analytics choices initially off |

The [analytics integration examples](../examples/integrations.md) explain the
controls and provide HTTP and MCP request templates alongside these images.

Refresh screenshots when the documented controls or their labels change. Keep
the interface source identifiable, use safe sample data, and capture the real
rendered components. Prefer a focused element capture for a detailed action and
a complete viewport when the surrounding navigation helps the reader. Check
that text is legible at its intended display size and that no private data or
credential has appeared before adding an image to the documentation.

The [illustrated guide](../illustrations.md) supplies alt text, captions and the
workflow around each image. The current documentation JSON bundle does not
embed these assets or invent installation-specific media IDs. A consuming site
must upload them through its ordinary media workflow and place the images in
the normal documentation articles. Keep the core source image as the original
when creating destination media variants.
