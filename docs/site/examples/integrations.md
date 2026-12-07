# Analytics integrations: permissions, requests and consent

These examples accompany the [personal-key guide](../locales/en/api.integration-keys.json)
and [remote MCP guide](../locales/en/ai.remote-mcp.json). They describe the eleven
analytics operations implemented in `b8c37f89603b9ec9dd9fb9958c2cac1ba3e3227d`.
A personal key without the analytics capability, and an article MCP grant,
gain none of these operations.

## Create a key for one reporting job

Open **Profile → Integration keys**, choose **Create key**, and select only the
**Analytics** capability. It covers the reports, the analytics settings and the
export. Whole-site analytics cannot be combined with a language. Choose an
explicit expiry within 90 days before creating the key. Store the one-time
credential in the job's server-side secret manager.

The owner must hold the analytics capability without a language. The complete
[operation table](../../personal-integration-keys.md#what-a-key-may-do) maps
each operation to its capability and HTTP route.

## Read a report from a server process

This Node.js example expects the deployment to supply `PRESSPROUT_ADMIN_ORIGIN`
as the HTTPS Desk origin and `PRESSPROUT_INTEGRATION_KEY` through its secret
manager. The key must hold the analytics capability. Run it on the server, with no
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
article filter changes the report, not the key's capabilities.

For settings, GET `/api/v1/analytics/settings` (`getAnalyticsSettings`), retain
the strong `ETag` response header, then PUT both booleans with that exact tag in
`If-Match` (`setAnalyticsSettings`):

```json
{"enabled":true,"not_found_monitor":true}
```

An HTTP 409 means the setting changed: reread it and review the intended update.
A lost response can follow a committed change, so inspect current settings
before retrying. Article draft saves retain their separate HTTP 412 contract.

## Review the agent's consent screen

An administrator first turns on the `agents` built-in module in
**Settings › Modules** and allows the agent's host in Agent settings. Follow the
[registration example](operations.md#register-a-remote-mcp-client-and-inspect-its-tools)
for the remote MCP configuration file, and the
[Connect your agent](../locales/en/ai.connect-agent.json) guide for each agent.
The user's role must hold the **Connect AI agents** capability.

When the agent opens its authorization page, Desk shows the agent's name, how it
identified itself, where it returns, the requested scopes and the lifetime. The
scopes are area capabilities such as `analytics`, and none is selected for you.
Only the scopes your role can give are enabled. For a reporting assistant, select
only `analytics` and leave the rest off.

The connection is subject to your current role, language limit and the granted
scopes on every call. An account limited to one language cannot give the
`analytics` scope. A connection lasts for the site's connection lifetime, eight
hours unless an administrator sets up to 30 days, and ends sooner when you sign
out everywhere. Review or revoke it on **Connected agents**.

## Call the connection's tools

These are JSON-RPC request bodies for an already initialized, OAuth-authorized
MCP client. Let the client handle the negotiated protocol and authentication.
Discover the tools the connection offers and their schemas first.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}
```

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"getAnalyticsOverview","arguments":{}}}
```

The report's JSON projection matches the HTTP report. For settings access, `getAnalyticsSettings` returns JSON containing `setting` and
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
