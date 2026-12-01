# Connect a remote MCP client

A site can offer a read-only MCP connection to a pre-registered public client. The editor explicitly
chooses one saved article and selects which text, search description or eligible cover images to
share. A connection cannot save or publish content. The existing article-specific stdio connection
remains separate.

The deployment owns a JSON configuration file with its canonical HTTPS desk origin and exact client
redirects. For example, replace the example origins with those registered for the deployment:

```json
{
  "issuer": "https://desk.example.org/oauth",
  "resource": "https://desk.example.org/mcp",
  "clients": [{
    "id": "editor-client",
    "name": "Editor client",
    "redirect_uris": ["https://client.example.org/callback"]
  }]
}
```

Issuer and resource must use the configured admin origin with exactly `/oauth` and `/mcp`. The
configuration file contains no client secrets. This version supports pre-registered public clients,
exact redirects including exact loopback ports, authorization code with required S256 PKCE and no
refresh tokens. It does not fetch client metadata or provide dynamic client registration. Clients
must support pre-registration with this site's authorization server. The protocol rejects requests
from cross-origin browser JavaScript; use a native client or a same-origin browser application. A
browser may navigate across origins to the authorization landing and registered client callback.

Initialize or change the active configuration with the current generation, then restart each serving
process with the same file. For example:

```sh
pressprout remote-mcp status --site-id <site-uuid>
pressprout remote-mcp configure --site-id <site-uuid> --expected-generation <generation> --config-file <path>
pressprout serve --remote-mcp-config-file <path>
```

`configure` advances the durable generation even when restoring an earlier file. Existing requests
and grants no longer work. A serving process starts the remote feature only when its validated file
matches the active stored fingerprint; it does not activate or rewrite configuration at startup.
Restart all processes after changing configuration. `remote-mcp disable` takes the site ID and
expected generation, immediately invalidating the old generation. Remove the serve flag or explicitly
configure a fresh generation before restarting a disabled installation. The separate
`--remote-mcp-allow-loopback-http` serve flag and `--allow-loopback-http` configure flag permit
explicitly registered loopback HTTP development origins; do not use them for remote deployments.

The client opens the authorization URL. The landing page is in English and asks the user to continue
to the desk; it does not grant access. The editor signs in if needed, reviews the client, account,
resource and redirect, selects a saved article and explicitly selects fields before allowing or
denying the request. The approval is tied to that desk session and article revision. The request
expires after five minutes; an authorization code lasts at most one minute. A granted connection lasts
at most 15 minutes from approval and never outlives its approving desk session. Logging out, account
recovery, permission changes, a saved revision change, explicit revocation or expiration can stop it
earlier. The desk's Connected clients screen lists the account's own retained connection metadata;
its expiry and revoke fields are not a promise that access is currently valid.

The authorization endpoint admits at most one request per second per serving process and the
shared site retains at most 1,000 pending requests and 1,000 connection records. Expired pending
requests and grants are reclaimed in small bounded batches during admission and approval, even if
the worker is stopped. The worker also expires records in bounded batches. These are per-process
admission and shared database limits; a multi-process deployment does not have one global rate
limiter. Restore disarms the remote configuration and advances its generation before release; the
operator must review and explicitly configure it again. The database stores digests of codes, browser flow credentials and access tokens; application logs do
not contain those credentials.

A connection's tool results can be sent to the model chosen by its client. Treat draft content and
client output as untrusted. See the [MCP authorization specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)
and [Streamable HTTP requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http).

## Verify the integration

Run the native authority, consent and populated restore contracts with
`pwsh -File scripts/test-storage.ps1 -RemoteMCPOnly`. Use `-Engine` and `-Line`
to select a supported database family and version line.

After building Desk with its locked dependencies, run
`node --test test/remote-mcp-host.integration.mjs` from `admin/`. The browser
contract builds the stock executable from the published dependency pins with
Go workspaces disabled. It requires cached Go modules and Docker images plus
installed Chrome; `PRESSPROUT_BROWSER_CHANNEL` can select another installed
Playwright browser channel. It creates and removes an isolated PostgreSQL site
and checks cross-site navigation, explicit consent, scope reset, the request
body deadline, immediate revocation and Arabic RTL. It does not connect a real
agent account or publish a site.
