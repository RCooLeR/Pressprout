# Aegrail Gate local integration

The optional `aegrailgate` build tag enables the inbound firewall adapter. Standard
Pressprout builds have no Gate module dependency. With the two repositories beside
one another, use the local AegrailGate workspace (its `use` paths are relative):

```powershell
$env:GOWORK = (Resolve-Path ..\AegrailGate\go.work).Path
go run -tags aegrailgate ./cmd/pressprout serve <ordinary site and database options> --admin-origin http://desk.localhost:8080 --aegrail-gate-state <private-state-file>
```

That workspace points at the sibling `Pressprout` checkout. Another checkout, such
as a git worktree, needs its own `go.work` outside the repository whose `use`
lines name that checkout and the AegrailGate checkout by absolute Windows paths
(Git Bash `/d/...` paths fail). Never commit a workspace file;
`github.com/RCooLeR/AegrailGate` stays out of `go.mod`.

The adapter is the `pkg/aegrailgate` package, which builds only with the tag.
`cmd/pressprout` imports it from a tagged file, and a site executable turns Gate on
the same way:

```go
//go:build aegrailgate

package main

import _ "pressprout/pkg/aegrailgate"
```

No package a site imports otherwise refers to Gate, so `go mod tidy` works in a site
without access to the Gate repository.

Use an installation-owned private state file outside the public document root.
Without `--aegrail-gate-state`, Gate is disabled. The flag requires an admin origin;
startup fails if the state cannot be read or compiled. A new state starts in
`detect-only` mode. The ordinary serve adapter always uses Gate's bundled rules;
it does not enable the demonstration marker.

Sign in normally and open **Security** in the publishing desk. Its Status,
Traffic, IP lists, Rate limits and Login security screens read Gate's scoped
JSON state (below) and change the mode, the allow and block lists, the request
rates and the brute-force settings through Gate's versioned JSON apply, beside
Pressprout's own IP lists and sign-in limits (repository README, "Protect the
site from the Security section"). With a Gate checkout whose JSON state carries
live traffic and temporary blocks, Traffic shows the live requests (refreshed
every five seconds while the screen is open, with a block action) and Login
security lists the temporary blocks with a release action; an older Gate keeps
both in its panel and the desk links there. **Security > Aegrail Gate** embeds Gate's own
panel; a desk address such as `/admin/security/aegrail-gate?tab=traffic` opens
one of its tabs. The shared server-rendered dashboard has Overview, Rules, Access, Rate limiting,
Brute force, Live traffic, Rule events and History sections. Rules show the real
installed catalog, effective status, paranoia level and source. Search by rule
ID or description, filter by category or status, and page through the results.
Eligible detectors can be enabled or disabled individually. Setup and hard safety
controls remain managed by their dedicated settings.

Overview supports validation, mode changes and one-click recommended protection.
Access manages explicit IP/CIDR lists, temporary lockouts and exact route/method
rule exceptions. Rate and login controls expose the actual thresholds and paths.
Ordinary section updates merge into the active policy and preserve unrelated
settings. Version checks reject stale edits; invalid updates retain the active
policy. History rollback restores the complete previous policy, including its
schema, and records a new revision. Legacy policies migrate to schema 2 while
retaining their previous WAF mode; new installations start in detect-only.

Live traffic refreshes every five seconds only while that dedicated tab is open.
Pause it to keep a fixed view. Filters cover peer IP or request ID, redacted route,
HTTP method/status, traffic class and Gate action. A backend 403 or 429 is not
counted as a Gate block. Rule links open the corresponding catalog entry; detected
request links drill into Rule events. The block action adds that peer to the
site's explicit block list. Traffic and temporary counters are bounded and local
to one process; they reset at restart. Request bodies, credentials, query strings
and arbitrary headers are never shown in either traffic or rule events.

The desk embeds the shared page in a same-origin frame. Its strict Content
Security Policy prohibits scripts and allows forms only to the same origin.
An extra iframe sandbox would prevent native automatic refresh, so it is not
used. The same-origin referrer policy preserves the Origin header required by
Pressprout's native form CSRF checks.

Public routes, including discussions, feeds, forms, public assets and downloads,
pass through Gate before reaching Pressprout. On a shared hostname the desk
and preview paths retain their own handling. The desk inspects these POST endpoints:

- `/api/v1/session`
- `/api/v1/account-recovery/request`
- `/api/v1/account-recovery/reset`

Login failures use the actual application's 401/403 response; recovery controls
count attempts independently of account existence or response details. Session
reads, sign-out, authenticated security management, other administration routes,
private previews and the separate operations listener retain their original
routing. Security management stays available to a signed-in operator during a
public-site or login lockout. Authority matching follows the CMS's exact,
case-insensitive host-and-port dispatch.

Gate reuses the existing configured trusted-proxy resolver for each inspected
request. It supplies the resolved peer to protection controls while preserving
the original TCP peer for downstream CMS diagnostics. Deployment settings and
module/runtime versions are visible read-only in Overview; database connections,
passwords and other credentials are excluded.

The site-scoped endpoint `/api/v1/security/aegrail-gate` serves HTML by default or
JSON for `Accept: application/json`. Every request authenticates the real
Pressprout session and requires the site-wide `users` capability. Every
mutation passes the existing exact admin-Origin CSRF check before the panel
handler runs. Foreign-site sessions cannot access it.

## Disposable HTTP and browser fixture

`TestAegrailGateHTTPStack` requires a new, dedicated loopback PostgreSQL database
named `ps_gate_http`. It rejects other database names or hosts. Never point the
fixture at an existing installation. Set `PRESSPROUT_TEST_DISPOSABLE=1`,
`PRESSPROUT_TEST_DATABASE=ps_gate_http`, and `PRESSPROUT_TEST_DSN` to that disposable
connection, then run:

```powershell
go test -tags aegrailgate ./pkg/aegrailgate -run '^TestAegrailGateHTTPStack$' -count=1 -v
```

Set `PRESSPROUT_TEST_GATE_BROWSER=1` to also open the normal embedded desk in
headless Chrome, switch the mode to enforce and back from the Security status
screen, validate policy in the embedded panel and verify that a new ordinary
public request appears automatically in the panel's Live traffic and in the
desk's Traffic screen. The existing admin
Playwright dependency is used; `PRESSPROUT_BROWSER_CHANNEL` can select a different
installed browser channel.

Only this fixture calls `gate.OpenDemo`. Its harmless marker is the header
`X-AegrailGate-Demo: marker`, with detector ID `100001`. The fixture publishes an
ordinary article and checks normal login, embedded assets, anonymous and foreign
sessions, operator permission, CSRF, detect/enforce behavior, a narrow exception,
invalid updates, rollback and persisted state after reopening. All state and
HTTP listeners belong to the fixture and are removed when it finishes.
