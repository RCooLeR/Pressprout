# Analytics integrations: permissions, requests and consent

These examples accompany the [personal-key guide](../locales/en/api.integration-keys.json)
and [remote MCP guide](../locales/en/ai.remote-mcp.json). They describe the eleven
analytics operations implemented in `b8c37f89603b9ec9dd9fb9958c2cac1ba3e3227d`.
An existing article key or article MCP grant gains none of these permissions.

## Create a key for one reporting job

![Integration key form named Nightly traffic report, with only Read analytics overview selected among the analytics operations and content selectors disabled.](../assets/images/analytics-key-english.png)

Open **Profile → Integration keys**, choose **Create key**, and select **Read
analytics overview**. Leave unused permissions off. Whole-site analytics cannot
be combined with a language, content type or article restriction. The screenshot
leaves expiry blank; choose an explicit expiry within 90 days before creating
the key. Store the one-time credential in the job's server-side secret manager.

The owner needs site-wide analytics-reader rights. Settings read and write each
require an operator owner and their own explicit permission. Export also has a
separate permission. The complete [operation table](../../personal-integration-keys.md#exact-site-analytics-authority)
maps each choice to its HTTP route.

## Read a report from a server process

This Node.js example expects the deployment to supply `PRESSPROUT_ADMIN_ORIGIN`
as the HTTPS Desk origin and `PRESSPROUT_INTEGRATION_KEY` through its secret
manager. The key must grant `getAnalyticsOverview`. Run it on the server, with no
Desk cookie or browser `Origin` header. Its output is private reporting data.

```javascript
const origin = new URL(process.env.PRESSPROUT_ADMIN_ORIGIN);
const credential = process.env.PRESSPROUT_INTEGRATION_KEY;
if (origin.protocol !== "https:" || origin.username || origin.password ||
    origin.pathname !== "/" || origin.search || origin.hash || !credential) {
  throw new Error("Configure the HTTPS Desk origin and server credential");
}

const response = await fetch(new URL("/api/v1/analytics/overview", origin), {
  headers: {Authorization: `Bearer ${credential}`, Accept: "application/json"},
  redirect: "error",
  signal: AbortSignal.timeout(30_000),
});
if (!response.ok) throw new Error(`Analytics request failed (${response.status})`);
const overview = await response.json();
console.log(JSON.stringify({
  from: overview.from, to: overview.to, views: overview.totals.views,
}));
```

The default overview uses the last 30 site-calendar days through today. For a
specific interval, set `from` and `to` query parameters as `YYYY-MM-DD`. Report
dates follow the site's calendar and native retention rules. Calls read live
counters; separate requests are not one consistent snapshot. A date, locale or
article filter changes the report, not the key's permission scope.

For settings, GET `/api/v1/analytics/settings` with `getAnalyticsSettings`, retain
the strong `ETag` response header, then PUT both booleans with that exact tag in
`If-Match` and `setAnalyticsSettings` permission:

```json
{"enabled":true,"not_found_monitor":true}
```

An HTTP 409 means the setting changed: reread it and review the intended update.
A lost response can follow a committed change, so inspect current settings
before retrying. Article draft saves retain their separate HTTP 412 contract.

## Review the client's exact MCP request

![MCP consent screen showing an example reporting client, its callback and resource, and eleven analytics operations with every checkbox initially clear and Allow access disabled.](../assets/images/analytics-consent-english.png)

The operator first enables `shared_site_operations` through an explicit remote
MCP configuration generation and restarts serving processes. Follow the
[registration example](operations.md#register-a-remote-mcp-client-and-inspect-its-tools)
for the existing client and PKCE setup. The flag is independent of the article
full-read and history options.

The screenshot uses invented account/client data and a sample expiry. It shows
a client requesting all three presets: `admin:read`, `admin:write` and
`admin:transfer`. A reporting assistant usually needs a smaller request. Review
the displayed identities, then select only the individual operations it needs.
Every choice starts off. Presets freeze the current exact operation IDs and
versions; later operations do not enter an already approved connection.

For a reporting-only connection, select **Read analytics overview** and leave
settings changes and export off. The connection remains subject to the approving
account's current rights, Desk session, expiry and revocation. An article-scoped
account cannot approve whole-site reports.

## Call approved tools

These are JSON-RPC request bodies for an already initialized, OAuth-authorized
MCP client. Let the client handle the negotiated protocol and authentication;
a personal integration key is not an MCP credential. Discover the approved
tools and their schemas first.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}
```

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"getAnalyticsOverview","arguments":{}}}
```

The report's JSON projection matches the HTTP report. For separately approved
settings access, `getAnalyticsSettings` returns JSON containing `setting` and
`etag`. Pass that exact quoted tag as `if_match` along with both booleans to
`setAnalyticsSettings`. This illustrative request uses a placeholder tag; obtain
the actual value from your own read:

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"setAnalyticsSettings","arguments":{"if_match":"\"CURRENT_VERSION\"","enabled":true,"not_found_monitor":true}}}
```

A stale write returns an MCP error containing `conflict:true` and the current
`etag`. Read and compare before resubmitting. Approval can permit repeated calls
without another human prompt, so the client should make each intended change
clear before writing.

## Continue an export with its returned cursor

`exportAnalytics` requires its own explicit approval. Its initial request can
omit the report and dates to use `days` and the last 30 site-calendar days:

```json
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"exportAnalytics","arguments":{"limit":25}}}
```

The result contains `report`, `from`, `to`, `columns`, `rows`, `total_rows`,
`total_csv_bytes`, and optionally `next`. If `next` is present, copy its exact
value into the following request's `cursor`; the value below is a placeholder:

```json
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"exportAnalytics","arguments":{"cursor":"RETURNED_NEXT_VALUE","limit":25}}}
```

Do not repeat the initial filters with a cursor. Each page has at most 100 rows
and 64 KiB of encoded cells. The full CSV-equivalent report must fit 100,000 data
rows and 16 MiB; reduce the initial date range if it exceeds that ceiling. Rows
preserve native order and spreadsheet escaping. Continuations reread live data
and recheck authority; the cursor is neither a credential nor a snapshot.

The HTTP `GET /api/v1/analytics/export.csv` endpoint returns a CSV file under
the same transfer ceiling. MCP returns structured rows. The client can choose
how to present those rows without receiving an arbitrary download URL.

The screenshots show rendered Desk components with synthetic responses, not a
live site's data. See [capture provenance](../assets/README.md). Code examples
have been checked for syntax and agreement with the implemented contracts;
they are templates to configure for your installation.
