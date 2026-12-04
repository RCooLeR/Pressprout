# Build an editorial API client

Use the private API from a server process or an explicitly connected MCP client.
Public headless themes use the [public content API](../../public-content-api.md).
Keep personal keys out of browser bundles and theme assets.

Start with the [key permission reference](../../personal-integration-keys.md)
and [MCP reference](../../remote-mcp.md). Grant each operation deliberately:

| Task | Exact permission | HTTP request |
| --- | --- | --- |
| Count accounts by role | `countManagedUsers` | `GET /api/v1/users/counts` |
| Find role holders | `listManagedUsers` | `GET /api/v1/users` |
| Inspect one account | `getManagedUser` | `GET /api/v1/users/{id}` |
| Trace role and account activity | `listAccountActivity` | `GET /api/v1/users/activity` |
| Compare one account’s grants | `listManagedUserGrantHistory` | `GET /api/v1/users/{id}/grant-history` |
| Read built-in role capabilities | `listGrantCapabilities` | `GET /api/v1/users/capabilities` |
| List custom roles | `listManagedUserRoles` | `GET /api/v1/users/roles` |
| Create a custom role | `createManagedUserRole` | `POST /api/v1/users/roles` |
| Replace a custom role | `updateManagedUserRole` | `PUT /api/v1/roles/{role}` |
| Delete an unused custom role | `deleteManagedUserRole` | `DELETE /api/v1/roles/{role}` |
| Discover article layouts | `listLayouts` | `GET /api/v1/layouts` |
| Inspect type settings | `getTypeSettings` | `GET /api/v1/types/{id}/settings` |
| Read a field group definition | `getFieldGroup` | `GET /api/v1/field-groups/{location}/{key}` |
| Find available content types | `listTypes` | `GET /api/v1/types` |
| Inspect the current field schema | `typeSchema` | `GET /api/v1/types/{id}` |
| Discover enabled module field names | `listEditorialModuleFields` | `GET /api/v1/types/{id}/module-fields` |
| Find readable articles | `listArticles` | `GET /api/v1/content` |
| Find an article's readable translations | `listTranslations` | `GET /api/v1/content/{id}/translations` |
| Start a linked translation draft | `createTranslation` | `POST /api/v1/content/{id}/translations` |
| Create an unpublished draft | `createDraft` | `POST /api/v1/content` |
| Read a saved draft | `article` | `GET /api/v1/content/{id}` |
| Save a draft with a version precondition | `save` and `article` | `PUT /api/v1/content/{id}` |
| Restore a retained revision as a new draft | `restoreRevision` | `POST /api/v1/content/{id}/revisions/{revision}/restore` |
| Read an article's review history | `listArticleEditorialReviews` | `GET /api/v1/content/{id}/reviews` |
| Find eligible reviewers | `listEligibleEditorialReviewers` | `GET /api/v1/content/{id}/reviewers` |
| Request review of the current draft | `requestEditorialReview` | `POST /api/v1/content/{id}/reviews` |
| Approve a review or request changes | `decideEditorialReview` | `POST /api/v1/content/{id}/reviews/{revision}/decision` |
| Read the scoped review queue | `listEditorialReviews` | `GET /api/v1/reviews` |
| Read a review's comments | `listEditorialReviewComments` | `GET /api/v1/content/{id}/reviews/{revision}/comments` |
| Add a review comment | `appendEditorialReviewComment` | `POST /api/v1/content/{id}/reviews/{revision}/comments` |
| Check the core database schema | `getSiteHealth` | `GET /api/v1/site/health` |
| Inspect crawler settings | `getCrawlerReadiness` | `GET /api/v1/site/crawler-readiness` |
| Find exact article aliases | `listSiteRedirects` | `GET /api/v1/redirects` |
| List prefix rules | `listPrefixRedirects` | `GET /api/v1/redirects/patterns` |
| Find drafts for SEO editing | `listEditorialSEODrafts` | `GET /api/v1/seo/drafts` |
| Read the scoped SEO overview | `getSEOOverview` | `GET /api/v1/seo/overview` |
| Read private article focus phrases | `getArticleSEOFocus` | `GET /api/v1/content/{id}/seo-focus` |
| Read public SEO defaults | `getSiteSEOSettings` | `GET /api/v1/site/seo` |
| Patch draft SEO overrides | `saveEditorialSEO` | `PATCH /api/v1/content/{id}/seo` |
| Replace private focus phrases | `setArticleSEOFocus` | `PUT /api/v1/content/{id}/seo-focus` |
| Replace site SEO defaults | `setSiteSEOSettings` | `PUT /api/v1/site/seo` |
| Publish a reviewed revision | `publish` | `POST /api/v1/content/{id}/publication` |
| Withdraw the current publication | `unpublish` | `DELETE /api/v1/content/{id}/publication` |
| Inspect a publication schedule | `getSchedule` | `GET /api/v1/content/{id}/schedule` |
| Create or change a publication schedule | `schedule` | `PUT /api/v1/content/{id}/schedule` |
| Cancel a pending schedule | `cancelSchedule` | `DELETE /api/v1/content/{id}/schedule` |
| Read the GA4 destination | `getMeasurementSettings` | `GET /api/v1/measurement/settings` |
| Change the GA4 destination | `setMeasurementSettings` | `PUT /api/v1/measurement/settings` |
| Inspect visitor consent settings | `getConsentSettings` | `GET /api/v1/consent/settings` |
| Replace visitor consent settings | `setConsentSettings` | `PUT /api/v1/consent/settings` |
| Inspect recent policy snapshots | `getConsentPolicies` | `GET /api/v1/consent/policies` |
| Inspect recent receipt summaries | `getConsentReceipts` | `GET /api/v1/consent/receipts` |
| Find existing terms | `listTaxonomyTerms` | `GET /api/v1/taxonomy/terms` |
| Check deletion impact | `taxonomyTermUsage` | `GET /api/v1/taxonomy/terms/{id}/usage?locale=en` |
| List localized labels and slugs | `listTaxonomyTranslations` | `GET /api/v1/taxonomy/terms/{id}/translations` |
| List former slugs in one locale | `listTaxonomyAliases` | `GET /api/v1/taxonomy/terms/{id}/aliases?locale=en` |
| Create a category or tag | `createTaxonomyTerm` | `POST /api/v1/taxonomy/terms` |
| Edit a term in an existing locale | `updateTaxonomyTerm` | `PUT /api/v1/taxonomy/terms/{id}` |
| Remove a term in one locale | `deleteTaxonomyTerm` | `DELETE /api/v1/taxonomy/terms/{id}?locale=en` |
| Page through private form receipts | `listFormSubmissions` | `GET /api/v1/form-submissions` |
| Read one receipt's visible fields | `getFormSubmission` | `GET /api/v1/form-submissions/{key}/{id}` |
| Create a draft from a receipt | `createDraftFromFormSubmission` | `POST /api/v1/form-submissions/{key}/{id}/draft` |
| Read default alt text and caption | `getMediaTexts` | `GET /api/v1/media/versions/{id}/texts?locale=en` |
| Replace default alt text and caption | `setMediaTexts` | `PUT /api/v1/media/versions/{id}/texts?locale=en` |
| Browse the media picker | `listMediaSelections` | `GET /api/v1/media/selections` |
| Refresh selected versions | `mediaSelectionSummaries` | `GET /api/v1/media/selections/summaries?ids={version_ids}` |
| List library months | `listMediaMonths` | `GET /api/v1/media/files/months` |
| Read an image description | `getImageDescription` | `GET /api/v1/media/versions/{id}/description` |
| Save or clear an image description | `setImageDescription` | `PUT /api/v1/media/versions/{id}/description` |
| Read current rights | `getMediaRights` | `GET /api/v1/media/versions/{id}/rights` |
| Read rights history | `listMediaRightsHistory` | `GET /api/v1/media/versions/{id}/rights/history` |
| Replace the rights for a territory | `saveMediaRights` | `PUT /api/v1/media/versions/{id}/rights` |
| Read a navigation menu | `getNavigationMenu` | `GET /api/v1/navigation/{locale}/{key}` |
| Replace a navigation menu | `saveNavigationMenu` | `PUT /api/v1/navigation/{locale}/{key}` |
| Read theme locations and assignments | `getNavigationLocations` | `GET /api/v1/navigation-locations/{locale}` |
| Change selected location assignments | `assignNavigationLocations` | `PUT /api/v1/navigation-locations/{locale}` |
| Delete a saved menu | `deleteNavigationMenu` | `DELETE /api/v1/navigation/{locale}/{key}` |

The owner's current permissions remain the upper bound. Schema discovery follows
field visibility; discovering module fields also needs edit rights. Locale,
content-type and article restrictions apply to reads before pagination. An
article-restricted credential cannot discover other translation identities or
create a new article. Creation can be restricted by locale and type instead.

Navigation permissions require an unrestricted site operator and cannot share a
key with editorial selectors. Use a separate key when the editorial job needs
those restrictions. Adding one permission does not add any of the others, and
existing credentials never inherit newly introduced operations.

## Supply credentials on the server

This Node.js helper expects an HTTPS Desk origin and a personal integration key
from the deployment's secret manager. It sends no browser cookie or Origin
header, refuses redirects and bounds the request time. It deliberately has no
automatic retry policy.

```javascript
const origin = new URL(process.env.PRESSPROUT_ADMIN_ORIGIN);
const credential = process.env.PRESSPROUT_INTEGRATION_KEY;
if (origin.protocol !== "https:" || origin.username || origin.password ||
    origin.pathname !== "/" || origin.search || origin.hash || !credential) {
  throw new Error("Configure the HTTPS Desk origin and server credential");
}
async function request(path, options = {}) {
  return fetch(new URL(path, origin), {
    ...options,
    headers: {
      Authorization: `Bearer ${credential}`,
      Accept: "application/json",
      ...(options.body ? {"Content-Type": "application/json"} : {}),
      ...options.headers,
    },
    redirect: "error",
    signal: AbortSignal.timeout(30_000),
  });
}
```

Do not log the credential or include it in a source file. Follow `next` cursors
returned by list endpoints; a cursor is neither a snapshot nor a permission.

## Check who holds a role

Give a current unrestricted site operator only the reads needed for the
job. To count accounts by role, grant `countManagedUsers` alone. To see
names and assignments, grant `listManagedUsers`. To inspect one account,
grant `getManagedUser`. These site-wide reads reject keys restricted to a
language, type or article. MCP uses `admin:read` and separate tool approvals.

```javascript
const accountCounts = {
  path: "/api/v1/users/counts",
  mcp: {name: "countManagedUsers", arguments: {}},
};

function trainingReaders(after) {
  const args = {role: "custom:training-reader", limit: 25};
  if (after) args.after = after;
  return {
    path: "/api/v1/users?" + new URLSearchParams(args),
    mcp: {name: "listManagedUsers", arguments: args},
  };
}

function accountDetail(user_id) {
  return {
    path: "/api/v1/users/" + encodeURIComponent(user_id),
    mcp: {name: "getManagedUser", arguments: {user_id}},
  };
}
```

For the breakdown, call `await request(accountCounts.path)` or pass
`accountCounts.mcp` as the parameters of `tools/call`. Send no filters or
page size. The result has a site-wide `total` and a `roles` array of
`role` and `count` pairs. Unused roles are absent. More than 1,024 distinct
held roles cause HTTP 503 or an MCP tool error. Never treat a failed request
as zero accounts or a partial total.

Before deleting the sample training role, use `trainingReaders()` to check
its holders. Keep the same filters and call `trainingReaders(page.next)`
only when `next` is present. The cursor is the last username. Lists default
to 50 entries, accept 1 through 100, and can also filter by username
`prefix`. A filtered page cannot establish the count for the whole site.

For a nonempty page, use `accountDetail(page.items[0].user_id)` to read
that account by UUID. HTTP returns the account with a strong `ETag`.
MCP wraps it in `data` with an `etag`. The `authenticator` and
`linked_sign_in` booleans describe sign-in methods. No email address,
provider identity or credential is returned. Keep the results private.
Account reads confer no permission to change grants or credentials.

## Trace a role change or an account grant

A role definition can change while an account keeps the same role ID.
To check who changed a custom role, use `listAccountActivity`. To compare
the grants assigned to one live account, use `listManagedUserGrantHistory`.
Grant each read separately to a current unrestricted site operator.
Personal keys cannot have a language, type or article restriction. MCP
uses the exact approved tool under `admin:read`.

```javascript
function roleActivity(role, before) {
  const page = {kind: "role", limit: 20};
  if (before) page.before = before;
  return {
    path: "/api/v1/users/activity?" + new URLSearchParams({role, ...page}),
    mcp: {name: "listAccountActivity", arguments: {role_id: role, ...page}},
  };
}

function grantHistory(user_id, before) {
  const page = {limit: 20};
  if (before) page.before = before;
  return {
    path: "/api/v1/users/" + encodeURIComponent(user_id) +
      "/grant-history?" + new URLSearchParams(page),
    mcp: {name: "listManagedUserGrantHistory", arguments: {user_id, ...page}},
  };
}
```

For example, use `const audit = roleActivity("custom:training-reader")`.
Call `await request(audit.path)` with the server helper or pass
`audit.mcp` as the parameters of `tools/call`. For events about a particular
account, use `kind=account` and replace HTTP `role` with `user` or MCP
`role_id` with `user_id`. Supply the subject account's UUID. The account
and custom role filters are mutually exclusive.

To see assignments, call `grantHistory(account.user_id)` using a live
account from the preceding example. Compare each change's `before` and
`after` grants, including the language and article restrictions.

Both reads return `items` newest first. The default page size is 50,
with a maximum of 100. Pass `next` unchanged as the second argument to
the same function. The activity cursor is an audit UUID. The grant history
cursor is a decimal version string. Keep it as a string in JavaScript.

Keep the results private. An erased account can still have an ID in the
audit, with no username. A local operator action may omit the actor ID.
The reports do not include credentials or recovery addresses.

## Compare built-in and custom roles

Use an unrestricted site operator and grant each read separately. A personal
key for these operations cannot carry language, content type or article
restrictions. The two reads expose role definitions. They grant no access
to individual accounts and cannot change assignments or roles.

Use the server-side `request` helper above. Call only the function for the
permission you granted. The matrix includes the capability names, each
built-in role's capabilities and its allowed scope. Custom roles have an
`id`, `label`, `capabilities` and `version`.

```javascript
async function builtInRoles() {
  const response = await request("/api/v1/users/capabilities");
  if (!response.ok) throw new Error("Cannot read built-in capabilities");
  return response.json();
}

async function* customRoles() {
  const query = new URLSearchParams({limit: "25"});
  for (;;) {
    const response = await request("/api/v1/users/roles?" + query);
    if (!response.ok) throw new Error("Cannot read custom roles");
    const page = await response.json();
    yield* page.items;
    if (!page.next) return;
    query.set("after", page.next);
  }
}
```

For MCP, approve the corresponding tools under `admin:read`. These are
separate `tools/call` parameter objects.

```json
{"name":"listGrantCapabilities","arguments":{}}
```

```json
{"name":"listManagedUserRoles","arguments":{"limit":25}}
```

Custom roles are ordered by ID. The default page size is 50 and the range
is 1 to 100. When the result includes `next`, pass it unchanged as `after`
on the next call. For example, if the last returned ID is `custom:copy-editor`
and the response gives that value as `next`, continue with this call.

```json
{"name":"listManagedUserRoles","arguments":{"limit":25,"after":"custom:copy-editor"}}
```

Stop when `next` is absent. The built-in matrix needs no cursor.

## Create, rename or delete a custom role

Use an unrestricted site operator. Grant only the operation needed for each
change. The read permissions above are separate. Neither the HTTP key nor
the MCP client can change built-in roles. A custom role cannot include
`site.operate`. Every nonempty capability list must include
`content.read_draft`.

The following example prepares equivalent HTTP and MCP requests for one
training role without sending them. Choose one transport for an approved
change. Use the server-side `request` helper above for HTTP, or approve the
exact MCP tool under `admin:write` and pass `tool` as the `tools/call`
parameters. Keep the colon in the HTTP role path literal.

```javascript
function planRoleChange(method, id, definition, etag) {
  const names = new Map([
    ["POST", "createManagedUserRole"],
    ["PUT", "updateManagedUserRole"],
    ["DELETE", "deleteManagedUserRole"],
  ]);
  if (!names.has(method) || !/^custom:[a-z][a-z0-9-]{0,39}$/.test(id)) {
    throw new Error("Choose a valid custom role and operation");
  }
  const create = method === "POST";
  const remove = method === "DELETE";
  if (!create && !/^"[1-9][0-9]*"$/.test(etag)) {
    throw new Error("Use the current quoted role version");
  }
  if (!remove && (!definition?.label || !Array.isArray(definition.capabilities))) {
    throw new Error("Send the label and a complete capabilities array");
  }
  const fields = remove ? {} : {
    label: definition.label,
    capabilities: [...definition.capabilities],
  };
  const options = {method};
  if (!create) options.headers = {"If-Match": etag};
  if (!remove) options.body = JSON.stringify(create ? {id, ...fields} : fields);
  return {
    path: create ? "/api/v1/users/roles" : "/api/v1/roles/" + id,
    options,
    tool: {
      name: names.get(method),
      arguments: {id, ...fields, ...(create ? {} : {if_match: etag})},
    },
  };
}

const roleId = "custom:training-reader";
const createRole = planRoleChange("POST", roleId, {
  label: "Training reader", capabilities: ["content.read_draft"],
});
```

Creation returns HTTP 201 and a strong `ETag`. MCP returns `data` and
`etag`. An existing ID causes a conflict. Read the existing role before
deciding whether it should change.

To rename the role, review the saved definition and keep its complete
capability list. For example, suppose the creation result has tag `"1"`
and the single capability shown above.

```javascript
const renameRole = planRoleChange("PUT", roleId, {
  label: "Training reviewer", capabilities: ["content.read_draft"],
}, '"1"');
```

An omitted or null `capabilities` value is invalid. Use `[]` only to remove
all capabilities deliberately. A rename alone keeps holders signed in.
Changing capabilities ends their sessions and clears outstanding password
reset links. The update returns `signed_out`, the count of affected
accounts. Repeating an unchanged definition keeps the current version.

Deletion needs a fresh review. For example, if the renamed role now has
tag `"2"` and nobody holds it, prepare a separate request.

```javascript
const deleteRole = planRoleChange("DELETE", roleId, undefined, '"2"');
```

A successful delete returns HTTP 204 with no body or MCP
`{"data":{"deleted":true}}`. HTTP 409 means the role still has holders.
Reassign those accounts in Desk before attempting deletion. A stale update
or delete returns 412. Read the current version and reconsider the change.

If the connection drops, HTTP returns 503 with `outcome-unknown`, or the
MCP error reports `"outcome":"unknown"`, the change may have committed.
Do not replay it automatically. Inspect the role in Desk or page through
`listManagedUserRoles` with a separate read grant. Compare the ID, label,
capabilities and version before deciding whether any change remains.

## Read type settings and private field definitions

To inspect the editor and archive settings for one active content type,
grant `getTypeSettings`. To inspect one named field group outside a content
type, grant `getFieldGroup`. The reads require a current unrestricted site
operator. Keys with language, type or article restrictions cannot use them.
Use the exact approved tool under `admin:read` for MCP.

```javascript
function typeSettings(type_id) {
  return {
    path: "/api/v1/types/" + encodeURIComponent(type_id) + "/settings",
    mcp: {name: "getTypeSettings", arguments: {type_id}},
  };
}

function fieldGroup(location, key) {
  if (!["options", "category", "tag", "users"].includes(location) ||
      !/^[a-z][a-z0-9-]{0,63}$/.test(key)) {
    throw new Error("Choose an existing field group location and key");
  }
  return {
    path: "/api/v1/field-groups/" + location + "/" + key,
    mcp: {name: "getFieldGroup", arguments: {location, key}},
  };
}
```

For an options group named `footer`, use
`const group = fieldGroup("options", "footer")`. Call
`await request(group.path)` or pass `group.mcp` as the parameters to
`tools/call`. Use the same pattern with `typeSettings(type_id)` and the
UUID of an active type. Neither HTTP request takes a query string.

HTTP returns the document with a strong `ETag`. MCP returns `data` and
`etag`. An active type with no saved settings has version 0 and tag `"0"`.
If `settings.supports` is absent, all editor boxes are available. An empty
array leaves only the title and the type's fields.

The group document contains `location`, `key`, `title`, `version` and
`fields`. An empty group returns `fields: []`. Definitions can include
private instructions, choices, conditions and default text. Keep them
out of public pages and logs. Saved profile, taxonomy and options values
are excluded. For the fields on articles of a given type, use the separate
`typeSchema` read. None of these reads allows a configuration change.

## Find a layout before editing an article

Grant `listLayouts` to a draft reader. The request takes no filters. The
server applies the account and credential restrictions, including any
selected article or content type. The active theme supplies the names.

```javascript
async function findArticleLayout(wantedKey) {
  const response = await request("/api/v1/layouts");
  if (!response.ok) throw new Error("Cannot read article layouts");
  const {layouts} = await response.json();
  return layouts.find(layout => layout.key === wantedKey) ?? null;
}
```

For MCP, approve `listLayouts` under `admin:read`. Use these `tools/call`
parameters.

```json
{"name":"listLayouts","arguments":{}}
```

Both routes return a `layouts` array sorted by key. Display the `label`
and use the `key` for an explicitly selected `layout_key` in a separately
authorized draft save. For example, `{"key":"brief","label":"News brief"}`
uses `brief`. A theme switch can change the choices, so refresh them if a
save rejects the selection. An empty list can mean the theme offers only
the default hierarchy or that the current restrictions leave no eligible
scope. Preserve the saved layout until the editor chooses a change.

## Read the schema, then create one draft

Configure `PRESSPROUT_CONTENT_TYPE` with an actual type UUID from your site and
`PRESSPROUT_CONTENT_LOCALE` with its intended language. This example requires
`typeSchema` and `createDraft`. The chosen type must allow an empty body without
additional required field values. For a richer type, use the returned field
schema and the documented native `values` representation to construct its
input; hidden fields are not writable merely because the client knows their IDs.

```javascript
const typeID = process.env.PRESSPROUT_CONTENT_TYPE;
const locale = process.env.PRESSPROUT_CONTENT_LOCALE;
if (!/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(typeID ?? "") || !locale) {
  throw new Error("Configure the site's content type UUID and locale");
}
const schemaResponse = await request(`/api/v1/types/${typeID}`);
if (!schemaResponse.ok) throw new Error(`Schema unavailable (${schemaResponse.status})`);
const schema = await schemaResponse.json();
if (!schema.definition || !Array.isArray(schema.definition.fields ?? [])) {
  throw new Error("Unexpected schema response");
}

const input = {
  type_id: typeID, locale,
  title: "A draft from the editorial client",
  slug: "editorial-client-draft",
  body: [],
};
let created;
try {
  const response = await request("/api/v1/content", {
    method: "POST", body: JSON.stringify(input),
  });
  if (response.status !== 201) {
    throw new Error(`Creation returned HTTP ${response.status}`);
  }
  created = await response.json();
  console.log(JSON.stringify({content_id: created.content_id, version: created.version}));
} catch (error) {
  // A timeout, lost reply or withheld receipt can follow a committed creation.
  throw new Error("Creation was not confirmed. Inspect the article list before creating again.", {cause: error});
}
```

Success creates an unpublished identity and its first revision. The response
includes `Location`, a strong `ETag` and the native Article representation. It
does not grant subsequent read/save access or publish anything. Use Desk, or a
separately permitted `listArticles` request, to investigate an uncertain result.
Creation has no idempotency key: repeating a successful request creates another
article.

For later saves, read the article with `article`, keep its exact `ETag`, and send
that value in `If-Match` with the native draft payload. A stale save returns 412.
Reread and reconcile the change before sending a new write.

## Request a review before publication

Review requests and decisions have different preconditions. A request uses the
current **article** ETag and pins its current draft revision. A decision uses the
**review** ETag. Neither operation publishes the article or grants the other
operation. Review listing and reviewer discovery are also separate permissions.

The helper below requires `article` plus `requestEditorialReview`. Pass the
revision that the requester intends to submit; it refuses to substitute a newer
draft. Obtain an optional reviewer UUID from `listEligibleEditorialReviewers`.
Omitting it creates an unassigned review. This function is defined without
invoking it.

```javascript
async function requestReview({contentID, revision, reviewerID, note = ""}) {
  const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
  if (!uuid.test(contentID ?? "") || !Number.isSafeInteger(revision) || revision < 1 ||
      (reviewerID !== undefined && !uuid.test(reviewerID)) || typeof note !== "string") {
    throw new Error("Supply the intended article revision and optional reviewer UUID");
  }
  const target = `/api/v1/content/${contentID}`;
  const currentResponse = await request(target);
  if (!currentResponse.ok) throw new Error(`Article unavailable (${currentResponse.status})`);
  const etag = currentResponse.headers.get("ETag");
  const current = await currentResponse.json();
  if (!/^"[1-9]\d*"$/.test(etag ?? "") || current.draft_revision !== revision) {
    throw new Error("The draft changed. Check the intended revision before requesting review.");
  }
  const input = {revision, note, ...(reviewerID === undefined ? {} : {reviewer_id: reviewerID})};
  try {
    const response = await request(`${target}/reviews`, {
      method: "POST", headers: {"If-Match": etag}, body: JSON.stringify(input),
    });
    if (response.status !== 201) {
      throw new Error(`Review request returned HTTP ${response.status}`);
    }
    return {review: await response.json(), etag: response.headers.get("ETag")};
  } catch (error) {
    throw new Error("Review request was not confirmed. Inspect current reviews before retrying.", {cause: error});
  }
}
```

The request leaves the article version unchanged and returns the review's ETag.
Only one request exists per revision. Entering review activates the native
approval requirement for subsequent publication of that article. Native notification delivery is queued
transactionally when configured; the HTTP handler does not send mail directly.

The reviewer needs their own credential with `decideEditorialReview`, current
publication rights and native reviewer eligibility. They must differ from both
the requester and article owner; an assigned review belongs to its assignee.
Read the intended revision through an authorized article/history workflow and
inspect the current review before deciding. The `can_decide` flag reports native
eligibility; it is not an extra credential permission.

Send the decision to the exact review revision route with the current strong
**review** `If-Match`. For a request to revise the article:

```json
{"decision":"changes_requested","note":"Please add a source for the release date."}
```

A nonblank note is required for `changes_requested`. Use `approved` only after
reviewing that revision. A pending review changes once to a terminal decision;
a superseded draft cannot be decided. HTTP 412 requires a fresh review read,
and 409 may indicate that its state no longer permits the action. There is no
reopen, reassign or revoke operation. Notes allow at most 4,000 UTF-8 bytes.
Approval itself never publishes; publication remains a separately authorized
step. A lost response or `outcome-unknown` is not a replay receipt: inspect the
review state before deciding whether any further request is appropriate.

## Read the review queue and append comments

`GET /api/v1/reviews?pending=true&assigned_to_me=true` selects pending reviews
of current drafts assigned explicitly to the credential's real account. It
does not include unassigned work. Optional `locale`, `after` and `limit` refine
the page; the default limit is 50 and the cap is 100. Owner and credential
restrictions apply before pagination. Results use ascending review IDs, and
`next` continues as `after`; this differs from an article's revision-ordered
review history.

Comments have their own read and append permissions. Append requires current
draft-read rights and either edit rights or native reviewer eligibility for that review. It
can be available on historical and terminal reviews, so do not infer its
availability from whether the review can still be decided. `can_comment`
describes native eligibility; it does not add the append permission.

Read comments with GET on the exact article and review revision's `/comments`
route. Pages use ascending comment IDs and `next` as `after`. Appending takes a
nonzero `request_id` and a nonblank `body` of at most 4,000 UTF-8 bytes. It does
not use an article or review ETag and does not approve or publish anything.

Create a request UUID once, and persist it together with the intended article,
revision and exact body **before sending**. The following helper accepts that
persisted intent; it never generates a replacement UUID or retries internally.
It uses the server-side `request` helper defined earlier.

```javascript
async function appendReviewComment({contentID, revision, requestID, body}) {
  const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
  if (!uuid.test(contentID ?? "") || !uuid.test(requestID ?? "") ||
      requestID === "00000000-0000-0000-0000-000000000000" ||
      !Number.isSafeInteger(revision) || revision < 1 ||
      typeof body !== "string" || !body.trim() ||
      new TextEncoder().encode(body).length > 4_000) {
    throw new Error("Supply a persisted review-comment intent");
  }
  const path = `/api/v1/content/${contentID}/reviews/${revision}/comments`;
  let response;
  try {
    response = await request(path, {
      method: "POST", body: JSON.stringify({request_id: requestID, body}),
    });
  } catch (error) {
    throw new Error("Comment outcome is unconfirmed. Retain and retry the same intent.", {cause: error});
  }
  if (response.status !== 201) {
    throw new Error(`Comment returned HTTP ${response.status}. Inspect the rejection; retain the original intent.`);
  }
  try {
    return await response.json();
  } catch (error) {
    throw new Error("Comment receipt is unreadable. Retain and retry the same intent.", {cause: error});
  }
}
```

An exact replay returns the same comment with 201 while current authority and
eligibility still permit it. Request IDs are unique across the site: using one
for another review, body or author conflicts. After a timeout or
`outcome-unknown`, use only the original request ID, target and body. A newly
generated ID could append a duplicate comment. Revocation or changed rights
can reject a replay; the request ID grants no continuing access.

The MCP operations use the same names. For append, send `content_id`, positive
`revision`, the persisted `request_id` and `body` as the tool arguments. Neither
an article-read grant nor review-decision permission implicitly adds comment
access. Discover the approved tool schema before constructing the call.

## Compare database and crawler settings with the deployment

Grant `getSiteHealth` or `getCrawlerReadiness` independently to a current
unrestricted operator. Personal keys cannot carry locale, type or article
restrictions. Send the GET path without query parameters or a trailing
`?`. For MCP, approve the exact tool under `admin:read` and pass an empty
argument object.

```javascript
const healthReport = {
  path: "/api/v1/site/health",
  mcp: {name: "getSiteHealth", arguments: {}},
};
const crawlerReport = {
  path: "/api/v1/site/crawler-readiness",
  mcp: {name: "getCrawlerReadiness", arguments: {}},
};

function schemaStatus({schema}) {
  if (schema.dirty) return "Inspect the migration journal";
  return schema.version === schema.required
    ? "Core schema matches this build"
    : "Check which build last migrated the database";
}

function discoveryStatus({runtime}) {
  if (runtime === null) return "Host configuration unknown";
  if (!runtime.public_content_api) return "Public API disabled";
  return runtime.llms_txt
    ? "Public API and reading index enabled"
    : "Public API enabled, reading index disabled";
}
```

For example, use `await request(crawlerReport.path)` and pass the JSON
from a successful response to `discoveryStatus`. With MCP, pass
`crawlerReport.mcp` to `tools/call` and parse its text result as JSON.
Treat a failed request as a missing report. Only a returned runtime object
with explicit false flags establishes that a service is disabled.

The health report includes `database.engine` and the leading numeric
`database.server_version` alongside the core schema journal. A matching
schema makes no claim about backups, mail delivery or the active theme.

The crawler report includes the configured public origin, robots and
sitemap URLs. A reporting host can supply up to 32 entries in
`runtime.configured_routes`. A configured path may be unpublished or
redirect elsewhere. The report does not fetch those URLs or test whether
a crawler can reach or index the pages.

## Check which redirects apply on the public host

Use `listSiteRedirects` to find exact article aliases and
`listPrefixRedirects` to review wildcard rules. Both use the publication
host configured on the server. Grant each read separately to an unrestricted
site operator. A key cannot carry a language, type or article restriction.
For MCP, approve the selected tools under `admin:read`.

```javascript
function exactAliases(after) {
  const args = {q: "/legacy/", limit: 20};
  if (after) args.after = after;
  return {
    path: "/api/v1/redirects?" + new URLSearchParams(args),
    mcp: {name: "listSiteRedirects", arguments: args},
  };
}

function prefixRules(after) {
  const args = {limit: 20};
  if (after) args.after = after;
  return {
    path: "/api/v1/redirects/patterns?" + new URLSearchParams(args),
    mcp: {name: "listPrefixRedirects", arguments: args},
  };
}
```

For example, call `await request(exactAliases().path)` or pass
`exactAliases().mcp` as the parameters of `tools/call`. Only the exact
list accepts `q`. It matches a literal, case-sensitive path fragment of
up to 256 UTF-8 bytes. Both lists default to 50 entries and accept a
`limit` from 1 to 100. If a page has `next`, pass that value unchanged to
the same function. An exact cursor is a normalized path. A prefix cursor
includes the final `/*`. Let `URLSearchParams` encode the cursor once.

Check `public` before linking to an article. A private publication can
retain aliases with `public: false` and no `target_path`. Withdrawal removes
the article's aliases. Exact entries include the article version and the
publication title when present, otherwise the draft title.

On a prefix page, check `enabled` before reporting that the deployment
applies the rules. Operators can prepare rules while the feature is off.
Each prefix rule has its own version. Neither read grants redirect changes.

## Inspect SEO within the credential's scope

`listEditorialSEODrafts` and `getSEOOverview` require both draft-read and edit
rights in scope. `getArticleSEOFocus` needs read rights on the target article;
focus phrases are private editorial metadata. `getSiteSEOSettings` requires an
unrestricted site operator, so use a separate key when the editorial job has
locale, type or article selectors.

The draft list uses `after`, `limit`, `locale` and the native type key in `type`.
Its default limit is 50 and its cap is 100. The overview is live, not a frozen
export; inspect its `complete` flag because it has a 5,000-draft ceiling.
Overview, focus and site-default key requests accept no query parameters.

An approved MCP client can read focus phrases with this placeholder request:

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"getArticleSEOFocus","arguments":{"content_id":"00000000-0000-4000-8000-000000000001"}}}
```

Focus and site-default MCP responses contain `data` and `etag`; HTTP returns the
native JSON plus an ETag header. The tag belongs to that resource, not the
article draft or a review. Each read is independent and grants no SEO write or
publication. Discover approved tools and their schemas with `tools/list`.

## Change SEO with the correct version

SEO changes have three independent write permissions. `saveEditorialSEO` and
`setArticleSEOFocus` require current draft-read and edit rights in scope.
`setSiteSEOSettings` requires an unrestricted operator and cannot be combined
with global content selectors. Each write uses the ETag of its own resource:

| Write | Read the precondition from | Stale response |
| --- | --- | --- |
| Draft SEO patch | Current article or SEO draft row's article version | 412 with current SEO state and ETag |
| Focus phrases | GET article SEO focus | 412 with current focus and its ETag |
| Site defaults | GET site SEO settings | 409 and current settings ETag; reread the settings |

Preserve the strong ETag's quotes in `If-Match`. The initial focus or site-default
version can be zero; an article version is positive. Do not substitute a review
version or an SEO-focus version for the article's version.

For a draft SEO change, PATCH only the intended overrides to the article's
`/seo` route. This body changes the SEO description while retaining its other
SEO fields:

```json
{"description":"Install a Pressprout site and publish its first article."}
```

An empty string clears a text override. A changed patch creates a new draft
revision while preserving unrelated body, fields, terms, media and module
data. It does not change the selected public revision. An unchanged normalized
patch does not manufacture another revision.

Focus phrases are private editorial metadata. PUT the required `phrases`
array to `/seo-focus`; include `related` only when replacing the related phrase
groups as well. Omission preserves those groups, while `related: []` clears
them. For example:

```json
{"phrases":["Pressprout setup"],"related":[["CMS installation","first publication"]]}
```

For site defaults, GET `/api/v1/site/seo`, retain its ETag, and edit the returned
`settings` object. PUT that complete settings object as the request body,
without the outer `version`/`settings` response wrapper. Omitted settings
return to defaults; this is not a partial patch. Changes can affect existing
public titles, robots rules, verification metadata and sitemap eligibility
immediately. Newly selected images need public renditions.

An MCP client uses `if_match` plus `patch` for `saveEditorialSEO`, `phrases`
and optional `related` for `setArticleSEOFocus`, or the complete `settings`
for `setSiteSEOSettings`. Article operations also require `content_id`.
Successful tool responses contain `data` and `etag`. On a stale version,
reload the correct resource and reconcile the edit. After an uncertain write
or an unreadable receipt, inspect current state before considering another
write; these SEO operations do not use the comment request-ID replay protocol.

## Restore a retained revision as a new draft

Suppose an editor chooses revision 3 of an article currently at version 9.
Confirm both numbers before writing. The revision identifies the saved
content to recover. The current version protects newer work from an
unintentional overwrite.

With `restoreRevision` permission, send one request to the Desk origin using
the server credential. No body is needed. If your key also needs to inspect
the history or current draft, grant `history` or `article` separately.

```http
POST /api/v1/content/00000000-0000-4000-8000-000000000001/revisions/3/restore HTTP/1.1
Host: desk.example
If-Match: "9"
```

Alternatively, approve `restoreRevision` through a general MCP connection
requesting `admin:write`. Use the current version as a number. A selected
article’s history permission cannot authorize this call.

```json
{
  "jsonrpc": "2.0",
  "id": 4,
  "method": "tools/call",
  "params": {
    "name": "restoreRevision",
    "arguments": {
      "content_id": "00000000-0000-4000-8000-000000000001",
      "revision": 3,
      "expected_version": 9
    }
  }
}
```

Both transports require current rights to read and edit the draft. The
article must be outside Trash. Inspect the new Article and `dropped_term_ids`
before asking for review. The restore keeps current protected values and
does not publish or cancel an existing schedule. If the old version is
stale, reconcile the intervening edits. If the outcome is unknown, inspect
the current draft before deciding whether another restore is needed.

## Publish the revision that was reviewed

Publication has its own permission. A key with `createDraft` or `save` does not
acquire `publish`, and a key with `publish` does not acquire `unpublish`. The
owner still needs current draft-read and publication rights for the target.
Native revision review, section approval and route checks remain in effect.

The function below uses the server helper above and needs `article` plus
`publish`. Call it only with the revision, path and visibility chosen for this
publication. It rereads the article to obtain a current strong ETag, refuses to
substitute a later draft revision and sends one conditional write. The function
is defined here without invoking it.

```javascript
async function publishReviewedRevision({contentID, revision, path, visibility}) {
  if (!/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(contentID ?? "") ||
      !Number.isSafeInteger(revision) || revision < 1 ||
      typeof path !== "string" || !["public", "private"].includes(visibility)) {
    throw new Error("Supply the reviewed article, revision, path and visibility");
  }
  const target = `/api/v1/content/${contentID}`;
  const currentResponse = await request(target);
  if (!currentResponse.ok) throw new Error(`Article unavailable (${currentResponse.status})`);
  const etag = currentResponse.headers.get("ETag");
  const current = await currentResponse.json();
  if (!/^"[1-9]\d*"$/.test(etag ?? "") || current.draft_revision !== revision) {
    throw new Error("The draft changed. Review the intended revision before publishing.");
  }

  let response;
  try {
    response = await request(`${target}/publication`, {
      method: "POST", headers: {"If-Match": etag},
      body: JSON.stringify({revision, path, visibility}),
    });
  } catch (error) {
    throw new Error("Publication was not confirmed. Inspect the article before retrying.", {cause: error});
  }
  if (response.status === 412) {
    throw new Error("The article changed. Reread and reconcile before publishing.");
  }
  if (!response.ok) {
    throw new Error(`Publication returned HTTP ${response.status}. Inspect the article and rejection before retrying.`);
  }
  try {
    return {article: await response.json(), etag: response.headers.get("ETag")};
  } catch (error) {
    throw new Error("The publication receipt was unreadable. Inspect the article before retrying.", {cause: error});
  }
}
```

`public` makes the selected revision publicly readable; `private` retains the
native private-publication behavior. Neither grants password management. The
receipt is the native Article with its new version and publication event ID.
Its draft fields describe the working draft; `published_revision` identifies the
released revision.

Withdrawal uses `DELETE` on the same publication route, with a freshly read
strong `If-Match` and no request body. It returns the updated Article. Require
`unpublish` explicitly. For either operation, `outcome-unknown`, a timeout or an
unreadable success response calls for inspecting the current article before
another write; the server does not automatically replay an uncertain commit.

## Schedule an exact revision

Scheduling uses three independent permissions. All require the owner's current
draft-read and publication rights for the target article. A `schedule` grant
does not grant immediate `publish`, schedule inspection or cancellation.

Read the article and its current schedule before preparing a change. A PUT
requires the article's strong `If-Match` and the schedule's
`expected_generation`. Use zero only when the article has never had a schedule;
canceled and completed records retain their generations. The generation check
prevents replacing another editor's schedule unnoticed.

For the first publication of an unpublished article, the body has this shape.
Replace the revision, path and date with the reviewed revision, chosen public
URL and intended future instant. The date below is an example, not a default.

```json
{"action":"publish","expected_generation":0,"revision":4,"path":"/en/launch","visibility":"public","due_at":"2030-01-15T09:00:00Z","timezone":"UTC"}
```

The native `replace` and `withdraw` actions also require the expected current
public revision and publication generation. An optional `end_at` creates a
publication window and must follow `due_at`. See the
[editorial workflow reference](../../editorial-workflows.md) for edition and
window rules. Exact revision review still applies.

To cancel a pending schedule, send DELETE with its current generation:

```json
{"expected_generation":1}
```

Cancellation uses the schedule generation, so it does not require an article
`If-Match`. A later draft save does not silently replace or cancel the scheduled
revision. Successful writes return the native schedule record; inspect its
`state` and `generation` before the next change. A stale generation requires a
fresh read and an explicit decision about the new state.

A committed schedule retains the actor who requested it. The worker checks that
actor's publication rights when it runs. Revoking the API key or MCP connection
later does not cancel an already committed schedule; cancel it separately when
that is the intended result. After an uncertain write, inspect the schedule
before retrying.

## Discover translations without widening access

An MCP client with an approved `listTranslations` operation can use this request
body after initialization. Replace the example UUID with a readable source
article. Personal integration keys do not authenticate MCP; use its OAuth flow.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"listTranslations","arguments":{"content_id":"00000000-0000-4000-8000-000000000001","limit":25}}}
```

The result is a page of native article summaries with an optional `next` cursor.
A locale restriction can leave the page empty because the other translations
belong to different locales. An article selector covers only that identity, so
it cannot reveal sibling identities. This operation discovers existing content;
it neither translates text nor creates translations.

The schema and creation MCP tools use the exact names in the table. Discover
approved tools with `tools/list` first. `typeSchema` returns `{data,etag}`;
`createDraft` returns the native Article JSON. Legacy selected-article MCP grants
remain separate from these per-call permissions.

## Create a linked translation draft

Use `createTranslation` when a new edition belongs to an existing article.
`createDraft` would create an unrelated article. The new edition starts
unpublished. Supply the translated text yourself.

Read the current source with `article` and retain two separate values.
For example, a response can have ETag `"7"`, article `version` 7 and
`draft_revision` 4. The version protects the source article. The revision
identifies the saved draft you translated. Both must still match at commit.
A history read cannot authorize an older source revision.

Assume the source has no French edition and its type accepts an empty body
without required translated fields. Choose **one** transport. Replace the
sample ID, versions, locale and text with your reviewed inputs.

For HTTP, send `POST /api/v1/content/{id}/translations` on the Desk origin
with the source ID in the path, `Content-Type: application/json`, the normal
API key authorization and the exact source header `If-Match: "7"`.

```json
{
  "source_revision": 4,
  "locale": "fr",
  "title": "Horaires de la bibliothèque",
  "slug": "horaires",
  "body": [],
  "values": []
}
```

A successful request returns HTTP 201. Retain the new article ID, Location and
ETag separately from the source. For MCP, request `admin:write` and have the
owner approve `createTranslation`. Use numeric `expected_version` with the
source `content_id` in the arguments.

```json
{
  "jsonrpc": "2.0",
  "id": 3,
  "method": "tools/call",
  "params": {
    "name": "createTranslation",
    "arguments": {
      "content_id": "00000000-0000-4000-8000-000000000001",
      "expected_version": 7,
      "source_revision": 4,
      "locale": "fr",
      "title": "Horaires de la bibliothèque",
      "slug": "horaires",
      "body": [],
      "values": []
    }
  }
}
```

Parse the successful tool’s text as Article JSON. The server assigns the
identity and translation group and takes the layout and permitted shared and
copy-once fields from the current source. Supply translated fields and any
needed terms or module overrides. Private media selection is unavailable,
including through copied fields. Restricted source values or references can
block creation.

The account needs source draft read plus destination create and read.
Locale and article restrictions prevent this operation. A type restriction
must cover the source, destination and selected references. An existing
edition occupies its locale even in Trash. If a response is lost, inspect the
group with a separately authorized `listTranslations` read or ask an editor
to check Desk before trying again.

## Pause GA4 without losing the destination

Grant `getMeasurementSettings` and `setMeasurementSettings` independently.
Both require an unrestricted site-wide operator. Use a separate credential
from any job limited to specific articles, types or locales.

This example reads the saved destination and prepares a conditional change.
The caller chooses when to submit it. The ID stays available for later use
even while measurement is disabled.

```javascript
function pauseMeasurement(settings, etag) {
  if (!/^"(0|[1-9][0-9]*)"$/.test(etag) ||
      !/^G-[A-Z0-9]{1,32}$/.test(settings.measurement_id)) {
    throw new Error("Read the saved destination and its strong ETag first");
  }
  const body = {enabled: false, measurement_id: settings.measurement_id};
  return {
    http: {method: "PUT", headers: {"If-Match": etag}, body: JSON.stringify(body)},
    mcp: {name: "setMeasurementSettings", arguments: {if_match: etag, ...body}},
  };
}

async function prepareMeasurementPause() {
  const response = await request("/api/v1/measurement/settings");
  if (!response.ok) throw new Error("Cannot read measurement settings");
  return pauseMeasurement(await response.json(), response.headers.get("ETag"));
}
```

For HTTP, use `const pause = await prepareMeasurementPause()`. Review the
destination, then submit `request("/api/v1/measurement/settings", pause.http)`
once. For MCP, call `getMeasurementSettings` with `{}` and parse the text
result. Use `pauseMeasurement(result.data, result.etag).mcp` as the `params`
of one `tools/call` request. Approve the read under `admin:read` and the
change under `admin:write`.

Use the measurement settings' own strong ETag, including the quotes. On HTTP
409 or an MCP conflict, reread the settings. On a 503 with `outcome-unknown`
or an MCP unknown outcome, check the saved state before considering another
write. Success returns the committed setting and advances the consent policy.
Turning measurement back on still requires visitor opt-in before GA4 runs.

The `default_article_slot` diagnostic recognizes both `{{.Consent}}` and
`{{.Measurement}}`. Check [the layout and visitor flow](operations.md#place-and-check-the-ga4-slot)
on a real article too.

## Change visitor consent settings without losing regional rules

Use an unrestricted site operator for the four visitor consent operations.
Select only the operations the job needs. The settings read includes the
current policy and a `default_article_slot` diagnostic for the default article
template. A missing slot is a reason to check that template. An unknown result
means the service could not confirm its status.

The function below prepares a proposed edit. It does not perform a write.
It copies only editable properties and keeps the current regional policy.
Review the proposal before submitting it. Sending null or omitting `regional`
resets regional rules to the defaults.

```javascript
function consentProposal(settings, etag, days) {
  if (!Number.isInteger(days) || days < 1 || days > 730) {
    throw new Error("Choose a lifetime from 1 through 730 days");
  }
  if (!etag || !/^"[0-9]+"$/.test(etag)) {
    throw new Error("Read the current consent settings ETag");
  }
  if (settings.regional == null) {
    throw new Error("Read the current regional policy before preparing a change");
  }
  const {enabled, notices, receipt_retention_days, services, regional} = settings;
  const body = {
    enabled, notices, choice_ttl_days: days, receipt_retention_days,
    services, regional,
  };
  return {
    http: {method: "PUT", headers: {"If-Match": etag}, body: JSON.stringify(body)},
    mcp: {name: "setConsentSettings", arguments: {if_match: etag, ...body}},
  };
}
```

Choose one transport for the entire edit.

- **HTTP** uses `GET /api/v1/consent/settings`. With a successful `response`,
  call `consentProposal(await response.json(), response.headers.get("ETag"), 90)`.
  To apply the reviewed proposal once, pass `proposal.http` to the server
  helper as `request("/api/v1/consent/settings", proposal.http)`.
- **MCP** uses `getConsentSettings` with `{}`. Parse its text as JSON and pass
  `result.data` and `result.etag` to `consentProposal` along with the new
  lifetime. Use `proposal.mcp` as the `params` of one `tools/call` request.
  Request `admin:read` for the read and `admin:write` for the replacement,
  then approve the exact tools.

Inspect the new ETag and policy on success. On HTTP 409 or an MCP conflict,
read the latest settings and reconsider the change. If the result is
uncertain, check the current state before sending another write. Use the
measurement settings to change GA4.

For a history-only job, approve `getConsentPolicies` or `getConsentReceipts`
separately. Use the corresponding GET route in the table or call the tool
with `{}`. The results contain up to 128 recent policy snapshots or 50 recent
receipt summaries, subject to an 8 MiB response limit. Receipt summaries omit
page URLs and client identifiers.

## Create a category and rename it safely

Use `listTaxonomyTerms` to find existing terms before creating one. Request
`GET /api/v1/taxonomy/terms?locale=en&kind=category`, or call the MCP tool with
`{"locale":"en","kind":"category"}`. Follow `next` by passing it as `after`
with the same locale and kind. Read access requires draft-read rights in that
language. A key may restrict the locale, but cannot restrict the article or
type. Request site-wide published counts only as an unrestricted operator,
using `counts=1` over HTTP or `counts: true` in MCP.

For creation and updates, grant `createTaxonomyTerm` and `updateTaxonomyTerm`
separately to a site-wide operator without locale, type or article restrictions.
MCP uses `admin:read` for discovery and `admin:write` for either change.
Approve the exact tools the job needs. A client generated from the native
OpenAPI document may call the POST operation `saveTaxonomyTerm`. The
delegated create permission and tool name are `createTaxonomyTerm`.

To create a top-level category, POST the following JSON to
`/api/v1/taxonomy/terms` or use it as the arguments to `createTaxonomyTerm`.
Keep the returned `term_id`. HTTP creation returns 201.

```json
{"kind":"category","locale":"en","label":"Walks","slug":"walks"}
```

To rename an existing term, take its unmodified record from the chosen
locale's `items`. The example builds two equivalent requests. Submit only
one, after reviewing the proposed label.

```javascript
function renameTerm(term, label) {
  const {term_id, kind, locale, slug} = term;
  const expected_state = {
    label: term.label,
    slug,
    description: term.description ?? "",
    parent_id: term.parent_id ?? "00000000-0000-0000-0000-000000000000",
  };
  const body = {kind, locale, label, slug, expected_state};
  return {
    path: "/api/v1/taxonomy/terms/" + encodeURIComponent(term_id),
    http: {method: "PUT", body: JSON.stringify(body)},
    mcp: {name: "updateTaxonomyTerm", arguments: {term_id, ...body}},
  };
}
```

For example, use `const edit = renameTerm(term, "Guided walks")`. Send
`request(edit.path, edit.http)` with the server helper, or use `edit.mcp` as
the `params` of a `tools/call` request. An update returns the saved term.
The HTTP route takes its ID from the path. MCP requires it in the arguments.

Keep all four old values inside `expected_state`. If the response omits the
description, supply an empty string. If it omits the parent, use the all-zero
UUID. The example omits the outer `description` and `parent_id` to preserve them. To move a
category, supply the new parent's UUID as the outer `parent_id`. To move it
to the top level, pass an empty string there. The parent applies to **every
localization** of the category. Tags have no hierarchy.

If the snapshot changed, the HTTP 409 response includes `current` and MCP asks
you to reload. Compare again before editing. After a lost response, check the
current terms before retrying, especially after a create.

## Inspect a term before changing it

Grant only the inspections the operator needs. Each requires a current
unrestricted site operator and a separate permission. A key with a locale,
type or article restriction cannot use these operations. In MCP, select
the matching tools under `admin:read`.

For example, before removing the English localization of a category, check
which other languages exist, which old English slugs still lead to it and
which articles, schedules and menus a deletion could affect. This example
builds the requests without sending them. Use the term UUID from
`listTaxonomyTerms` in place of the sample value.

```javascript
function termInspections(term_id, locale, translationAfter, aliasAfter) {
  const base = "/api/v1/taxonomy/terms/" + encodeURIComponent(term_id);
  function read(name, route, params) {
    return {
      path: base + "/" + route + "?" + new URLSearchParams(params),
      mcp: {name, arguments: {term_id, ...params}},
    };
  }
  return {
    usage: read("taxonomyTermUsage", "usage", {locale}),
    translations: read("listTaxonomyTranslations", "translations", {
      limit: 20, ...(translationAfter ? {after: translationAfter} : {}),
    }),
    aliases: read("listTaxonomyAliases", "aliases", {
      locale, limit: 20, ...(aliasAfter ? {after: aliasAfter} : {}),
    }),
  };
}

const checks = termInspections("00000000-0000-4000-8000-000000000001", "en");
```

Use `await request(checks.usage.path)` for HTTP, or pass `checks.usage.mcp`
as the parameters of `tools/call`. The five advisory counts are `articles`,
`published`, `schedules`, `menus` and `menu_items`. A pending revision alone
can place an article in the count. The counts can change before deletion.

For either list, read `items` and continue only if that list returned `next`.
Pass it back unchanged as `after` on the same list. Translations use a
canonical locale. Aliases use a decoded historical slug, excluding the
current slug. Let `URLSearchParams` encode the slug once. Both lists default
to 50 items and accept 1 through 100.

Use the translation page to compare labels and slugs. It omits the
description and shared parent even when set. Before updating or deleting,
read the complete localization with `listTaxonomyTerms` for `expected_state`.
None of the three inspections grants a change.

## Remove a category or tag from one language

Grant `deleteTaxonomyTerm` separately to an unrestricted site-wide operator.
MCP uses `admin:write`. Review the term in Desk with its attached articles,
scheduled publications and menu links. Removing the term can republish live
articles and change schedules and menus. Removing the last localization can
move the term's children to its parent.

This helper prepares the two alternatives without sending either. Pass the
unmodified term from the requested language. The personal-key DELETE request
needs a JSON body. Ensure the HTTP client and proxy preserve it.

```javascript
function planTermRemoval(term) {
  const {term_id, locale, label, slug} = term;
  const expected_state = {
    label, slug,
    description: term.description ?? "",
    parent_id: term.parent_id ?? "00000000-0000-0000-0000-000000000000",
  };
  return {
    path: "/api/v1/taxonomy/terms/" + encodeURIComponent(term_id) +
      "?" + new URLSearchParams({locale}),
    http: {method: "DELETE", body: JSON.stringify({expected_state})},
    mcp: {name: "deleteTaxonomyTerm", arguments: {term_id, locale, expected_state}},
  };
}
```

After review, choose one transport. For HTTP, pass `plan.path` and `plan.http`
from `const plan = planTermRemoval(term)` to the server helper. For MCP, use
`plan.mcp` as the parameters of `tools/call`.

Inspect the result even on HTTP 409 or an MCP tool error. A `complete`
status means removal finished. A `stale` snapshot or an `in_use` refusal can
follow earlier article commits. Check `progress` for confirmed rewrites.
After `partial`, `unknown` or a lost response, inspect the term and affected
articles before deciding whether to continue. Counts may be unavailable if
authority changed after a commit. Never retry deletion automatically.

## Review a private form response

Use `listFormSubmissions` for the inbox and `getFormSubmission` for detail.
Grant them separately. The owner needs `forms.review` and the normal baseline
for that role. The key does not need access to article drafts. Personal keys
can narrow review by language and submitted content type. Article restrictions
are incompatible with form review.

This server example reads just one page. Choose a receipt deliberately before
using the detail helper. Keep visitor data out of application logs.

```javascript
async function receiptPage(after) {
  const query = new URLSearchParams({limit: "25"});
  if (after) query.set("after", after);
  const response = await request("/api/v1/form-submissions?" + query);
  if (!response.ok) throw new Error("Cannot read the receipt list");
  return response.json();
}

function receiptDetail({form_key, submission_id}) {
  return {
    path: "/api/v1/form-submissions/" + encodeURIComponent(form_key) +
      "/" + encodeURIComponent(submission_id),
    mcp: {name: "getFormSubmission", arguments: {form_key, submission_id}},
  };
}
```

Start with `const page = await receiptPage()`. For another page, pass
`page.next_cursor` to `receiptPage` only when the cursor is present. The
default page size is 50 and the maximum is 100. With MCP, approve the same
reads under `admin:read` and use `limit` and `after` with
`listFormSubmissions`.

Given a selected member of `page.items`, call `receiptDetail(selected)`.
For HTTP, send a GET to the returned path without a query string. For MCP,
use the returned `mcp` object as the parameters for `tools/call`. Detail
contains a `fields` array of label and value pairs. Labels reflect the form
at submission time. Current field visibility still applies. Preserve integer
and decimal strings as returned. An optional `content_id` identifies a linked
draft without granting permission to read it.

## Create a draft from a reviewed response

Grant `createDraftFromFormSubmission` explicitly. For MCP, approve it
under `admin:write`. The account needs both `forms.review` and
`content.edit`. Its current field permissions and the active schema must
allow the submitted values. Account and key language restrictions intersect.
A personal key can also restrict the submitted content type. An article
restriction prevents promotion.

Use the selected receipt from the preceding example. Inspect the visitor's
submission before choosing an editorial title and slug. The helper builds
two alternatives and sends neither. It refuses to prepare another creation
when the selected receipt already has a link.

```javascript
function planPromotion(receipt, title, slug, legacyLocale) {
  if (receipt.content_id) throw new Error("Inspect the linked content first");
  const {form_key, submission_id, locale} = receipt;
  if (!locale && !legacyLocale) throw new Error("Choose a language for this legacy receipt");
  const input = {title, slug};
  if (!locale) input.locale = legacyLocale;
  return {
    path: receiptDetail(receipt).path + "/draft",
    http: {method: "POST", body: JSON.stringify(input)},
    mcp: {
      name: "createDraftFromFormSubmission",
      arguments: {form_key, submission_id, ...input},
    },
  };
}
```

For example, prepare
`const plan = planPromotion(selected, "Bird survey", "bird-survey", "en")`.
The last argument is used only for the first promotion of a legacy receipt
without a language. For a receipt with a language, omit `locale` or match
that language. Use **one** of the following after review.

- For a personal key, call `await request(plan.path, plan.http)`. The POST
  takes no query parameters. HTTP 201 means a new private draft was created
  and HTTP 200 means the receipt already had a link.
- For MCP, pass `plan.mcp` as the parameters of `tools/call`. Send only the
  named arguments. The service copies the submitted values from the receipt.

Both return only `content_id`. Promotion does not publish content or grant
article access. While the link exists, a repeat returns the linked ID without
changing the item. A linked replay can omit the locale. If supplied it must
match the linked content, which may already be published or in Trash.

**Recover a missing reply before deciding to retry.** After HTTP 503, an MCP
unknown outcome or a lost connection, inspect the current receipt in Desk.
With separate `getFormSubmission` permission, use the path or MCP parameters
from `receiptDetail(selected)` to reread it. If it has a `content_id`, inspect
that item. Permanent purge clears the link. If purge or restore may have
intervened, confirm that a new draft is wanted before promoting again.

## Find an image and refresh selected versions

Use `listMediaSelections` to browse the Desk picker. Use
`mediaSelectionSummaries` when you already have version IDs. Grant each
read separately. MCP uses `admin:read`. A draft reader sees versions shared
with editors. A site-wide operator also sees private versions. These are
library-wide reads, so personal keys cannot carry a locale, content type or
article restriction.

The example builds equivalent requests for each transport. For HTTP, use
`await request(search.path)` with the server helper. For MCP, pass
`search.mcp` as the `tools/call` parameters.

```javascript
function findImages(before) {
  const args = {kind: "image", prefix: "coast-", limit: 20};
  if (before) args.before = before;
  return {
    path: "/api/v1/media/selections?" + new URLSearchParams(args),
    mcp: {name: "listMediaSelections", arguments: args},
  };
}

function selectedVersions(versionIds) {
  if (!Array.isArray(versionIds) || versionIds.length < 1 || versionIds.length > 100) {
    throw new Error("Supply 1 to 100 version IDs");
  }
  const query = new URLSearchParams({ids: versionIds.join(",")});
  return {
    path: "/api/v1/media/selections/summaries?" + query,
    mcp: {name: "mediaSelectionSummaries", arguments: {version_ids: versionIds}},
  };
}

const search = findImages();
```

The prefix matches the beginning of a filename literally. Use `kind: "file"`
to include all types, including images. The list defaults to 50 items and
accepts 1 through 100. Read `items` in descending version UUID order. If
`page.next` exists, call `findImages(page.next)` to continue with the same
filters. The cursor parameter is `before`.

To refresh the visible choices from a nonempty page, call
`selectedVersions(page.items.map(item => item.version_id))`. HTTP takes
one comma-separated `ids` parameter. MCP takes a `version_ids` array.
Match results by `version_id`, not array position. Repeated IDs collapse,
and missing versions, versions from other sites and inaccessible versions
are omitted. Never silently replace an omitted version with another one.

Each item identifies the immutable version and its logical `file_id`.
The `bytes` field is a length. The `featured_rendition` and
`inline_rendition` flags describe available renditions. Neither read
delivers the file or grants permission to publish it.

## Edit library metadata without replacing the file

Use an unrestricted site-wide operator. Each row in the permission table
requires its own grant. For MCP request `admin:read` for reads and
`admin:write` for changes. A write grant alone cannot read current terms.
Use an immutable `version_id` from an approved `listMedia` or
`listMediaVersions` result. The logical `file_id` identifies a group of
versions and cannot select one version's metadata.

`listMediaMonths` takes no arguments and groups files by the UTC month
of the newest version. For an eligible image, `getImageDescription` takes
`version_id`. To clear its searchable library text, pass an empty
`description` to `setImageDescription` with the matching description tag.
This leaves placement captions and alt text alone.

For rights, choose `GLOBAL` (the default) or a two-letter uppercase territory.
**Saving replaces the complete record for that territory.** An omitted text
field clears. Text fields must be strings. An omitted or null date clears.
The following helper reads the current record and prepares a credit change.
It retains the other terms and leaves the actual save for review.

```javascript
async function planCreditChange(version_id, territory, credit) {
  const path = "/api/v1/media/versions/" + encodeURIComponent(version_id) +
    "/rights?" + new URLSearchParams({territory});
  const response = await request(path);
  if (!response.ok) throw new Error("Cannot read the current rights");
  const tag = response.headers.get("etag");
  const current = await response.json();
  if (!tag || current.version_id !== version_id || current.territory !== territory) {
    throw new Error("Check the selected version, territory and ETag");
  }
  const {creator, license, source, use_scope, valid_from, expires_at} = current;
  const terms = {creator, credit, license, source, use_scope, valid_from, expires_at};
  return {
    path,
    http: {method: "PUT", headers: {"If-Match": tag}, body: JSON.stringify(terms)},
    mcp: {name: "saveMediaRights", arguments: {version_id, territory, if_match: tag, ...terms}},
  };
}
```

For example, inspect the result of
`await planCreditChange(versionID, "UA", "Photo by Alex")` and send only
the intended request. Using MCP alone, get the same fields with
`getMediaRights`. Convert its `rights_revision` to the quoted string needed
by `if_match`. For descriptions use `revision` instead. A first save uses
`"0"`. Here is an example of the actual JSON escaping in MCP arguments.

```json
{"name":"setImageDescription","arguments":{"version_id":"1cd16bc4-ce6d-4be7-a2b3-7401c7e2f7bc","if_match":"\"0\"","description":"Oak trees around a pond"}}
```

HTTP returns the saved metadata and its new or unchanged `ETag`. MCP returns
`data` and `etag`. After a stale HTTP 412 or MCP conflict, reload the matching
resource and review concurrent edits. After a lost reply or unknown outcome,
check what was actually saved before trying again.

For the rights trail, call `listMediaRightsHistory` with the same version and
territory. HTTP adds `/history` before the query string. History is newest
first. Keep the same selectors and send the returned `next` revision as
`before` until `next` is absent. The default limit is 50, with a range of
1 to 100. A short page can still have a continuation because the encoded
response is bounded to 1 MiB.

## Read the default caption and alt text for one language

Grant `getMediaTexts` separately. Operators can read any version on the
site. Other draft readers can read versions shared with editors. These are
library defaults. A personal key with this permission cannot carry language,
content type or article restrictions. The request language selects a set of
defaults independently of the account’s editorial language.

```javascript
async function readLibraryText(versionId, locale) {
  const path = "/api/v1/media/versions/" + encodeURIComponent(versionId)
    + "/texts?" + new URLSearchParams({locale});
  const response = await request(path);
  if (!response.ok) throw new Error("Cannot read the library text");
  const data = await response.json();
  const etag = response.headers.get("ETag");
  if (data.version_id !== versionId || etag !== '"' + data.revision + '"') {
    throw new Error("Check the version and revision before editing");
  }
  return {data, etag};
}
```

For MCP, approve `getMediaTexts` under `admin:read` and supply only these
two arguments in `tools/call`.

```json
{"name":"getMediaTexts","arguments":{"version_id":"1cd16bc4-ce6d-4be7-a2b3-7401c7e2f7bc","locale":"en"}}
```

The helper and the MCP result both expose `data` and a quoted `etag`.
Check the returned canonical `locale` and `version_id` before using that
tag. A language with no saved defaults returns empty `alt` and `caption`
strings and revision 0. The read grants no download or write access.

## Set the default caption and alt text for one language

Use `setMediaTexts` with an unrestricted site-wide operator. Review the current
library text and revision in Desk or with a separate `getMediaTexts` grant.
Match the exact immutable version and language. These defaults are copied
into new placements. An existing article keeps its own text.

For example, suppose an English version already has revision 3. To clear
the caption while keeping its alt text, copy the current alt text into the
request and send an empty caption. For HTTP use
`PUT /api/v1/media/versions/{id}/texts?locale=en` with `If-Match: "3"`.

```json
{"alt":"Oak trees around a pond","caption":""}
```

For MCP, approve `setMediaTexts` under `admin:write`. The equivalent
`tools/call` parameters include the quoted revision.

```json
{"name":"setMediaTexts","arguments":{"version_id":"1cd16bc4-ce6d-4be7-a2b3-7401c7e2f7bc","locale":"en","if_match":"\"3\"","alt":"Oak trees around a pond","caption":""}}
```

Each locale starts with its own revision 0. Supply both strings on every
save. Repeating the same saved values after trimming keeps the revision.
The write grant alone cannot read the defaults. On a stale or uncertain
result, read the saved values again before deciding on another change.

## Manage navigation and theme locations

Read the exact locale/key with `getNavigationMenu` and retain its strong ETag.
A valid menu that has never been saved has version zero. Submit the intended
complete entry tree with `saveNavigationMenu` and that exact `If-Match` header;
this replaces the tree, rather than appending one entry. For example:

```json
{"name":"Primary navigation","entries":[{"label":"Home","url":"/"}]}
```

The native limit is 100 entries in total and four levels. Use article or taxonomy
targets when the link should follow a managed identity; native target validation
also checks the locale. A stale write returns 412. A lost or unknown save outcome
requires a fresh read before retrying.

Location assignments have different concurrency semantics. Read
`getNavigationLocations` for the locale to discover the active theme's locations
and retained assignments. The response includes the immutable theme reference
and reports unavailable theme metadata when it has to use the native fallback.
It cannot activate or install a theme.

`assignNavigationLocations` updates only the named locations. Its request has
no `If-Match` or version comparison: the last committed change to a named
location wins. Unmentioned locations keep their assignments. For example:

```json
{"assignments":[{"location":"primary","menu_key":"main"},{"location":"footer","menu_key":""}]}
```

The `main` menu must already exist in the same locale. An empty `menu_key`
removes the explicit assignment; the location then falls back to a menu whose
key matches its name. Use a deliberate empty string for clearing, and send at
most 64 unique location names. Read the resulting assignments before deciding
whether an uncertain request needs another write.

Deleting a saved menu uses `deleteNavigationMenu` and its current strong
`If-Match`. Success is HTTP 204 with no JSON body. Native deletion removes its
references and explicit location assignments in that locale, retaining the
audit history. If the menu is recreated, its version continues forward, so an
old ETag cannot silently delete the replacement.

These examples use placeholder identities and authored sample text. They are
syntax-checked integration templates, not requests executed against a live site.
The [illustrated integration guide](integrations.md) shows the key and MCP consent
screens; its screenshots use synthetic data.
