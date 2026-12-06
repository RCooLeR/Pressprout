# Standalone headless frontends

These examples build separately from a Pressprout server and use its anonymous
[public content API](../../docs/public-content-api.md). Each folder contains its
own source, dependency lock, built browser assets and setup instructions.

| Example | Framework | Starting point |
| --- | --- | --- |
| [Reading Room server](reading-room-react/README.md#run-the-server-rendered-reader) | React and Node.js 24+ | HTML without browser JavaScript, collection paging and revalidation after publication changes |
| [Reading Room browser](reading-room-react/README.md#run-the-browser-reader) | React | Public content, search, native translation links and browser history |
| [Field Notes](field-notes-vue/README.md) | Vue | A composable reader state, structured block rendering and responsive RTL UI |

Turn on the `headless-api` [built-in module](../../README.md#turn-built-in-modules-on-and-off) on the CMS with `pressprout module enable --module headless-api`. For either browser reader, configure
the CMS public origin and allow the exact frontend origin in the CMS CORS
settings. The React server uses `PRESSPROUT_PUBLIC_ORIGIN` and reads the
public API directly from Node. It needs no browser CORS entry.

All readers use anonymous requests and mark their pages `noindex`. Article
links lead back to the canonical CMS site for the full presentation.
Keep admin credentials out of both the frontend and the reader server.

For server-rendered themes with frontend enhancements, use the separate
[theme examples](../themes/README.md).
