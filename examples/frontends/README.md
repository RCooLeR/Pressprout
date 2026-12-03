# Standalone headless frontends

These examples build separately from a Pressprout server and use its anonymous
[public content API](../../docs/public-content-api.md). Each folder contains its
own source, dependency lock, built browser assets and setup instructions.

| Example | Framework | Starting point |
| --- | --- | --- |
| [Reading Room](reading-room-react/README.md) | React | Public content, search, native translation links and browser history |
| [Field Notes](field-notes-vue/README.md) | Vue | A composable reader state, structured block rendering and responsive RTL UI |

Configure the exact CMS public origin and allow the frontend's origin in the
CMS. These clients do not need an admin API key. They intentionally render only
their supported public presentation and link back to the canonical site for
unsupported content. Their JavaScript shells are marked `noindex`.

For server-rendered themes with frontend enhancements, use the separate
[theme examples](../themes/README.md).
