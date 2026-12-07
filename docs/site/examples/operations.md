# Operator examples

These examples accompany the English guides to upgrades, local search, GA4, personal integration keys and remote MCP. Shell examples use a POSIX shell. Replace example domains, file paths, reader languages and article IDs with values from the installation you are operating.

## Rehearse an upgrade

Use two explicit executable paths throughout the rehearsal. Configure native dump and restore tools for the source engine. The commands below assume PostgreSQL, an existing installation and prepared credential files. For a MySQL or MariaDB installation, set the actual engine on every command and recover onto the same family.

```sh
export PRESSPROUT_DB_ENGINE=postgres
OLD=/opt/pressprout/current/pressprout
NEW=/opt/pressprout/candidate/pressprout
RUNTIME=/run/secrets/pressprout-runtime.dsn

"$NEW" version --sha256
"$NEW" --dsn-file "$RUNTIME" upgrade plan --sha256
```

Read the JSON fields `status`, `core`, `modules` and `not_checked`. A `review_required` result is the starting point for rehearsal. A `blocked` report also produces an unsuccessful exit. Resolve its named blocker before running the migrator. The pending SQL list does not include Go data upgrades.

After freezing writers, use the matching old executable to make the recovery point. Set `PRESSPROUT_SITE_ID` to the actual installation UUID, available from `site show` on an initialized installation. Supply a backup-capable source DSN and choose a new bundle directory whose parent already exists.

```sh
BUNDLE=/backups/library-before-upgrade
PRIVATE=/srv/library/private
THEMES=/srv/library/themes

"$OLD" --dsn-file /run/secrets/pressprout-backup.dsn backup \
  --site-id "$PRESSPROUT_SITE_ID" --output "$BUNDLE" \
  --private-files-dir "$PRIVATE" --themes-dir "$THEMES"
```

Verify recovery in isolation. For example, use an empty rehearsal database and a new asset directory, with mail, workers and inbound integrations disconnected. The restore checks the bundle and holds the restored installation in maintenance. Review retained drafts, paths, media and held jobs before releasing *this isolated copy*.

```sh
RESTORE=/run/secrets/rehearsal-restore.dsn
ASSETS=/srv/rehearsal/recovered

"$OLD" --dsn-file "$RESTORE" restore --input "$BUNDLE" --assets-dir "$ASSETS"
"$OLD" --dsn-file "$RESTORE" verify --site-id "$PRESSPROUT_SITE_ID" \
  --private-files-dir "$ASSETS/private" --themes-dir "$ASSETS/themes"
```

After the review, finish restore maintenance on the rehearsal copy with `"$OLD" --dsn-file "$RESTORE" restore finish --site-id "$PRESSPROUT_SITE_ID" --assets-dir "$ASSETS"`. Rehearse the following sequence using **rehearsal** DSNs and the restored asset roots. Repeat it in production only after draining every writer and verifying its final recovery point. Run each command separately and inspect its result before proceeding.

```sh
REHEARSAL_RUNTIME=/run/secrets/rehearsal-runtime.dsn
REHEARSAL_SCHEMA=/run/secrets/rehearsal-schema.dsn

"$NEW" --dsn-file "$REHEARSAL_RUNTIME" upgrade plan --sha256
"$NEW" --dsn-file "$REHEARSAL_SCHEMA" migrate
"$NEW" --dsn-file "$REHEARSAL_RUNTIME" check
"$NEW" --dsn-file "$REHEARSAL_RUNTIME" verify --site-id "$PRESSPROUT_SITE_ID" \
  --private-files-dir "$ASSETS/private" --themes-dir "$ASSETS/themes"
```

Start the matching processes against the migrated state, then probe their private operations listener. Adjust the URL if your deployment changed the binding.

```sh
"$NEW" healthcheck --url http://127.0.0.1:8081/readyz
```

A healthy probe prints `Ready.`. Before reopening traffic, also verify sign-in, a saved draft and its public revision, a translation, private media and provider queues. To recover after a schema change, restore the pre-update bundle with `"$OLD"` onto a clean target. Reconcile uncertain external work before allowing that target to dispatch jobs.

## Index and evaluate local reader search

This example uses a separate PostgreSQL database with pgvector and an already installed Qwen3 model in loopback Ollama. Set the normal primary database, site and host configuration first. The primary engine may also be MySQL or MariaDB. Install pgvector in the secondary database’s `public` schema, grant the indexer rights to prepare its schema and temporary tables, and give the serving account read access to its index tables.

Check the installed tag and digest. The shell example uses `curl` and `jq`, and prints public model metadata only.

```sh
export PRESSPROUT_SEARCH_VECTOR_ENGINE=postgres
export PRESSPROUT_SEARCH_VECTOR_DSN_FILE=/run/secrets/search-indexer.dsn
export PRESSPROUT_SEARCH_MODEL=qwen3-embedding:0.6b

curl -fsS http://127.0.0.1:11434/api/tags |
  jq -r --arg name "$PRESSPROUT_SEARCH_MODEL" \
    '.models[] | select(.name == $name) | [.name, .digest] | @tsv'
```

After checking the tag, set `PRESSPROUT_SEARCH_MODEL_DIGEST` to its complete SHA-256 digest. A truncated digest or a tag pointing to different bytes will not work. Use the same profile for every command below. On a manually configured site, add the matching `--site-id` and `--host-id`. Here English and Ukrainian are the host’s configured reader languages.

```sh
pressprout search index --locale en
pressprout search index --locale uk
```

A completed pass prints a JSON receipt with `embedded_articles`, `embedded_passages` and `reused_articles`. Start serving with the same model, digest, width and vector database, using the serving account’s DSN. In Desk, select Settings → Search settings → Ranked search. Open a real search in the public host. To include other reader languages, use a URL such as `/_pressprout/en/search?q=fix+a+flat&mode=hybrid&scope=all`. Check the language and canonical path of the first match. To refresh indexes continuously, supervise a separate `search index --locale … --every 5m` process for each served language.

Save editorial judgments in UTF-8 JSON. Replace the paths with canonical editions that exist on the chosen publication host. Use an empty list when the editor expects the site to have no answer.

```json
{
  "queries": [
    {"locale":"en","query":"how do I fix a flat","relevant_paths":["/en/repair-a-puncture"]},
    {"locale":"uk","scope":"all","query":"як залатати камеру","relevant_paths":["/uk/remont-kamery","/en/repair-a-puncture"]},
    {"locale":"en","query":"next lunar eclipse","relevant_paths":[]}
  ]
}
```

```sh
pressprout search evaluate --judgments-file /private/reader-judgments.json
```

Compare the first five paths and first relevant result in `hybrid` and `paired_keyword`. Review `fallbacks` and `partial_languages` before attributing a change to the model. For a run that must have complete vectors, add `--require-complete-vectors`. That mode fails without a report when a case falls back or has incomplete language coverage.

## Place and check the GA4 slot

Use the shared control in the **existing head** of a custom article template.
Keep the other metadata in place.

```html
<head>
  <title>{{.Content.Title}}</title>
  {{.Consent}}
</head>
```

An existing `{{.Measurement}}` slot also loads the shared runtime. A new theme
can declare `consent.preferences-v1`. Both **Analytics → Consent** and
**Analytics → Google Analytics** recognize either slot on the default article
template. Verify each layout using a real public article. For a conditional
settings update, see [Pause GA4 without losing the destination](editorial-api.md#pause-ga4-without-losing-the-destination).

In **Analytics → Google Analytics**, enable the intended `G-` measurement ID
and save it. In **Analytics → Consent**, check **Enable consent controls**,
the notices, privacy links and service inventory. The site supplies the
reserved `ga4` entry automatically. See the [shared consent guide](../../consent.md)
for regional profiles, privacy signals and the build dependencies.

Check the HTML with a POSIX shell and a signed-out public URL. Both supported
slots emit the same configuration attribute.

```sh
ARTICLE_URL=https://public.example.org/en/repair-a-puncture
curl -fsS "$ARTICLE_URL" | grep -o 'data-consent-config="/_pressprout/consent/config"'
```

A match confirms that the template emitted the control. To check activation,
use a fresh signed-out profile with the Network panel open.

1. Open the canonical URL without a query or fragment. Look for the first-party
   configuration request. Expect no Google traffic from this integration.
2. Choose **Reject optional**, reload and reopen **Privacy preferences**.
   Confirm GA4 remains off.
3. For an eligible test profile, allow **Analytics** and save preferences.
   Check that the site acknowledges `/_pressprout/consent/receipts` before
   the first Google request. Look for one explicit host `page_view`.
4. Repeat with Global Privacy Control active. The unclassified GA4 service
   stays blocked even if the analytics category is allowed. A failed grant
   receipt must also leave optional services off.
5. Withdraw permission in a second tab. Check that the active integration
   stops. Previous transmissions cannot be recalled.

If the consent UI is missing, check the active template and saved site settings.
For an absent event, check page eligibility, the receipt, privacy restrictions,
browser controls and the public Content Security Policy. A fragment is visible
only to the browser. A preferences control on a search page or archive does
not authorize a GA4 request there.

## Fetch a private draft, then save one change

Use a server with `curl` and `jq`. For the write example, select a **disposable saved draft** that the key owner can edit. Issue the key through the owner’s Desk profile with `article` and `save` plus an article selector for that UUID. Add `history` only if you intend to run the history request below.

Have the service’s secret manager mount a private text file containing exactly one header line, `Authorization: Bearer` followed by a space and the one-time key. Keep it outside the checkout. The examples pass only the filename to curl. Use a private working directory for the response files, which contain unpublished material. Set `ARTICLE_ID` to the saved UUID before running these commands.

```sh
set -eu
umask 077
work=$(mktemp -d)
auth=/run/secrets/pressprout-authorization.header
url="https://desk.example.org/api/v1/content/$ARTICLE_ID"

curl -fsS --header "@$auth" --etag-save "$work/article.etag" \
  --output "$work/article.json" "$url"
jq '{content_id, version, draft_revision}' "$work/article.json"
```

GET should return the selected article and a quoted strong tag. Build the request from **that response**, carrying forward all other editable properties. Review the proposed difference before sending it. Use a title you intend to save.

```sh
jq --arg new_title 'Repair a puncture in a bicycle tube' \
  '{title: $new_title, slug, body, values, term_ids, layout_key}
   + (with_entries(select(.key == "featured_image_version_id" or .key == "module_overrides")))' \
  "$work/article.json" > "$work/draft.json"

etag=$(cat "$work/article.etag")
test -n "$etag"
curl -fsS --request PUT --header "@$auth" \
  --header "If-Match: $etag" --header 'Content-Type: application/json' \
  --data-binary "@$work/draft.json" --output "$work/receipt.json" "$url"
jq '{content_id, version, draft_revision}' "$work/receipt.json"
```

The receipt identifies the committed draft revision. If the server returns 412, fetch the current draft again and review the difference. If the response was lost, inspect the saved state before deciding whether to submit a further edit. Clean up the private example files when finished.

With `history` granted, list two revisions, then fetch the newest item returned.

```sh
curl -fsS --header "@$auth" "$url/revisions?limit=2" \
  --output "$work/revisions.json"
jq '{revisions: [.items[].revision], next}' "$work/revisions.json"
revision=$(jq -er '.items[0].revision' "$work/revisions.json")
curl -fsS --header "@$auth" "$url/revisions/$revision" \
  --output "$work/revision.json"
```

Use a returned `next` value as `before` to continue listing older revisions. History has no current-draft ETag. Reopen the owner’s Profile → Integration keys to reduce or revoke the key when the job is done.

## Register a remote MCP client and inspect its tools

This deployment example lets an editor choose full-article reads, draft saves or retained history. Each grant still needs the corresponding client request and editor consent. For selected-field sharing only, set both `shared_article_operations` and `shared_article_history` to false. Replace the domains and client registration with the values agreed for your deployment. Save the configuration outside the checkout, for example at `/etc/pressprout/remote-mcp.json`.

```json
{
  "issuer": "https://desk.example.org/oauth",
  "resource": "https://desk.example.org/mcp",
  "shared_article_operations": true,
  "shared_article_history": true,
  "clients": [
    {
      "id": "editor-client",
      "name": "Editorial review client",
      "redirect_uris": ["https://client.example.org/callback"]
    }
  ]
}
```

With the usual database configuration and `PRESSPROUT_SITE_ID` set, inspect the current state. Set `GENERATION` to the number returned by `status` after reviewing it. A configuration change invalidates previous requests and grants.

```sh
CONFIG=/etc/pressprout/remote-mcp.json
pressprout remote-mcp status --site-id "$PRESSPROUT_SITE_ID"
```

```sh
pressprout remote-mcp configure --site-id "$PRESSPROUT_SITE_ID" \
  --expected-generation "$GENERATION" --config-file "$CONFIG"
```

The response should show `enabled: true` and an advanced generation. Restart every serving instance with its normal deployment options and `--remote-mcp-config-file "$CONFIG"`. In the registered client, set the requested scopes to `article:full-read` plus `article:history` for comparison, or add `article:save` for editing; discovery lists only the agent scopes, which cannot be combined with these. Complete the authorization flow and select the saved article in Desk.

This file configures selected-article sharing. Agent connections need no entry in it: the `clients` list may be empty. An administrator turns on the `agents` built-in module in **Settings › Modules** and adds the agents' hosts in Agent settings, and each user connects their own agent as described in [Connect your agent](../locales/en/ai.connect-agent.json). To register an installed command-line client yourself, add `"native": true` and its loopback redirects to its entry. Remove a leftover `shared_site_operations` option before configuring: the file rejects it.

After the client completes OAuth and MCP initialization, these are individual JSON-RPC tool requests. Let the client’s transport supply its OAuth bearer and protocol headers.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_saved_article","arguments":{}}}
```

Parse the JSON string inside the single returned text item. Its `article` contains the selected article within the editor’s current rights, and `etag` is the quoted strong version. For a history-enabled connection, list two retained revisions.

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_article_revisions","arguments":{"limit":2}}}
```

Use a positive revision from that actual response for the next request. The value 4 below illustrates a revision reported by a list.

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_article_revision","arguments":{"revision":4}}}
```

For a client integrating save, this JavaScript function constructs the tool parameters from a successful read. Pass the parsed inner JSON from `get_saved_article`. Review the proposed title before submitting a `tools/call`. Only a grant explicitly approved for save exposes this tool.

```js
function titleChange(saved, title) {
  const draft = { title };
  for (const key of [
    "slug", "body", "values", "term_ids", "layout_key",
    "featured_image_version_id", "module_overrides"
  ]) {
    if (Object.hasOwn(saved.article, key)) draft[key] = saved.article[key];
  }
  return { name: "save_draft", arguments: { if_match: saved.etag, draft } };
}
```

After a successful write the same connection can read its new draft. An edit in Desk or by a different grant invalidates the old binding. A disconnected client must compare the current saved state before retrying a write. The editor can revoke the grant from Connected clients. The operator can disable the entire deployment generation with `remote-mcp disable` and its current expected generation.
