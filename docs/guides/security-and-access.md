# Security & Access Control Guide

Pressprout ships with defense-in-depth built directly into the core executable: fine-grained **role capabilities**, **scoped editorial grants**, **TOTP 2FA**, **OIDC single sign-on**, **session & device management**, **Aegrail Gate application firewall**, **IP CIDR rules**, **offline GeoIP**, and **strict secret isolation**.

---

## 1. Roles, 21 Capabilities & Multi-Grant Scoped Access

Open **Users › Roles** (`/admin/users/roles`) to inspect the **8 built-in roles** or create **Custom Roles** (`custom:<slug>`) combining any subset of the **21 role capabilities**.

![Users Roles and Capabilities Matrix](../assets/screenshots/desk-roles-capabilities.png)

### Built-in Roles
- **Administrator (`admin`)**: Holds all 21 capabilities (`content`, `seo`, `publish`, `media`, `menus`, `taxonomy`, `discussion`, `forms`, `themes`, `analytics`, `downloads`, `users`, `settings`, `agents`, `admin_bar`, `debug_bar`, `view`, `own_content`, `review`, `trash`, `comment`) across the whole site.
- **Garden Admin (`garden_admin`)**: Scoped to selected gardens (and their child gardens), holding the 11 garden-scoped area capabilities (`content`, `seo`, `publish`, `media`, `menus`, `taxonomy`, `discussion`, `forms`, `downloads`, `users`, `settings`) plus `admin_bar`, `view`, `own_content`, `review`, and `trash` within those gardens. Whole-site capabilities (`themes`, `analytics`) stay site-wide.
- **Editor (`editor`)**: `content`, `seo`, `media`, `taxonomy`, `discussion`, `forms`, `admin_bar`.
- **Publisher (`publisher`)**: `publish`, `admin_bar` (implies draft read/preview, review, and trash).
- **Translator (`translator`)**: `content`, `seo`, `admin_bar` (typically paired with specific language grants such as `uk` or `de`).
- **Author (`author`)**: `own_content`, `media`, `admin_bar` (creates and edits own drafts without editing others' drafts).
- **Reviewer (`reviewer`)**: `view`, `review`, `admin_bar` (reads/previews drafts and approves or requests changes on reviews without publishing).
- **Viewer (`viewer`)**: `view`, `admin_bar` (read-only draft and preview access).

### Scoped User Grants
Beyond a user's role, site administrators can scope an account to **specific gardens** (automatically including child gardens), **specific languages**, and **specific content types** (e.g. a Japanese editor in a sub-garden can edit `ja` content and browse or upload media within that garden, while foreign gardens stay closed).

- **Media library**: Media files belong to a garden (or are shared across all gardens) and have no language. Image uploads from the Desk automatically share with editors and prepare public renditions (`featured` and `inline`) unless **Keep private** is selected. A grant holding `media` narrowed to specific languages or content types may browse, preview, choose, upload into its gardens, write alt/caption texts in its own languages, enable public renditions on its own unused uploads, and change, replace, or delete only its own uploads while unused outside its limits. Managing media rights, public videos, sharing across all gardens, garden moves, and changing or deleting files uploaded by others require an unrestricted `media` grant covering all languages and content types of that garden; withdrawing a public rendition or public video shown on a live page, removing or replacing the poster of a video that a live page plays, and deleting a picture that only the SEO settings of a live page name additionally require `publish` covering every live page using it.
- **Categories and tags**: Each garden has its own. An unrestricted `taxonomy` grant for a garden, covering all its languages and content types, may create, rename, translate, merge and delete them there. A term that a menu of another garden links can be deleted only by a site-wide `taxonomy` grant. Custom fields of terms are configured for the whole site.
- **Review comments**: Commenting on an editorial review requires draft read access plus the `comment` capability (implied by `content`, `own_content`, `publish`, and `review`, and assignable explicitly on custom roles; read-only `viewer` accounts cannot comment unless granted `comment`). Deciding a review needs `review` or `publish`.
- **Downloads**: A download package belongs to one garden, together with its grants, statistics and log. An unrestricted `downloads` grant for a garden manages the downloads there and sees no others. A package holds files of its garden or files shared with all gardens. Packages from before this rule belong to the garden of their article, or to the main garden; their addresses did not change.
- **Permanent deletion (purge)**: Permanently deleting a trashed article requires `publish` and `settings` covering that article's garden (e.g. `garden_admin` inside its own gardens, or a site-wide `admin`).
- **Site-wide resources**: **Analytics overview**, **SEO settings**, **Discussion settings**, **Themes**, and site-wide **Settings** belong to the whole site and require an unrestricted site-wide grant. Garden-scoped **Users**, **Reading settings**, **Languages**, **Site options**, and **Redirects** are available to `garden_admin` for their assigned gardens. Form submissions are isolated to each form's owning garden (and submissions of `all_gardens` forms require an all-gardens `forms` grant).

The Desk opens on the first screen the account can use and shows only the screens its grant allows. An account narrowed to a language keeps its articles, SEO drafts, Contributions, and (when holding `media`) its garden's Media library. Multi-language garden screens such as **Redirects**, **404 report**, **Menus**, and **Form builder** require the capability for that garden without a language restriction.

Narrowing or removing any active grant (or forcing revocation via **Sign out & revoke keys**) **immediately revokes existing browser sessions, personal integration keys, and Remote MCP connections** so downgraded permissions take effect instantaneously. Strictly additive or widening grant edits (for example, adding a new language or garden without narrowing any existing active grant) preserve active sessions, keys, and agent connections while bumping the access generation. Every state-changing Desk, personal-key, and Remote MCP write also proves its issuing credential, effective access, and restore epoch inside the database transaction before commit, stopping in-flight writes if access was revoked or narrowed after authentication.

See the complete [Built-in Modules & Capabilities Matrix](../reference/modules-and-capabilities.md).

---

## 2. Authentication, TOTP 2FA, OIDC SSO & Account Recovery

### Passwords & Sessions
- Local passwords require at least 15 characters and are hashed with **PBKDF2-SHA256** with 600,000 iterations. Pass `--breached-passwords-file` (`PRESSPROUT_BREACHED_PASSWORDS_FILE`) with a newline-delimited SHA-1 hash list (standard HIBP `HASH` or `HASH:COUNT` format) to reject known breached passwords offline during account creation, password change, and password reset.
- Over HTTPS, Pressprout issues a hardened `__Host-pressprout` cookie (`HttpOnly`, `Secure`, `SameSite=Strict`) and enforces strict `Origin` header checks on every state-changing Desk API request.
- Brute-force sign-in throttling is enforced per `(account, client IP)` pair and per client IP (`sign_in_limits`), preventing single-IP lockout attacks against legitimate sessions while still blocking password spraying and preserving admin visibility and clearing in **Security › Lockouts**.
- Users can inspect remembered devices, sign out everywhere, and click **Export my account** to download `pressprout-account.json`.
- Every state-changing Desk API request proves its issuing session, current grant, and restore epoch inside the database transaction before commit. Revoking a session, changing a user's grant, or narrowing a custom role invalidates in-flight writes before they commit.

### Two-Factor Authentication (TOTP)
Configure `--authenticator-key-file` (base64 AES-256 key) on `pressprout serve` to enable authenticator-app 2FA and single-use recovery codes for every staff account. Administrators can require TOTP enrollment per role (or for all staff via `*`) in **Security › Login security** (`GET/PUT /api/v1/security/totp-policy`); unenrolled users matching the policy are restricted to authenticator enrollment endpoints until setup completes.

### OpenID Connect Single Sign-On (`sso` module)
Enable the `sso` module and supply `--oidc-config-file` (private JSON outside the repo). By default, Pressprout enforces a strict **explicit linking** security model:
- An external Identity Provider proves control of one exact `(issuer, subject)` pair — by default it **never** auto-links by email address and **never** grants roles dynamically.
- An operator or the password-confirmed local account holder explicitly links the OIDC subject to a local Pressprout user.

#### Optional Enterprise OIDC Group Mapping & Verified-Domain JIT Linking
Organizations using enterprise IdPs (Okta, Microsoft Entra ID, Keycloak, Google Workspace) may opt in by adding a `group_mapping` block to the private `--oidc-config-file`:

```json
{
  "issuer": "https://idp.example.org",
  "client_id": "pressprout-desk",
  "client_secret_file": "/etc/pressprout/oidc.secret",
  "group_mapping": {
    "groups_claim": "groups",
    "group_roles": {
      "cms-admins": "admin",
      "cms-editors": "editor",
      "cms-reviewers": "reviewer"
    },
    "auto_provision_domains": ["example.org"],
    "default_role": "viewer"
  }
}
```

- **`group_roles`**: Maps exact upstream claim values from `groups_claim` (ID token or `UserInfo`) to Pressprout role IDs, syncing grants for linked accounts on sign-in while never removing the site's last administrator.
- **`auto_provision_domains`**: Opt-in just-in-time (JIT) provisioning for accounts whose OIDC token asserts `email_verified: true` with an email address on an explicitly listed domain, creating a passwordless local account bound to `(issuer, subject)` with the resolved role(s) or `default_role`. When `group_mapping` is omitted, JIT provisioning and group sync stay completely disabled.

### Account Recovery
- **Self-service email reset**: Configure `--account-recovery-key-file`, `--account-recovery-from`, and mail delivery on `serve` and `worker`.
- **Operator CLI recovery** (works even without mail):
  ```sh
  pressprout user recover --site-id "$SITE_ID" --username owner --password-file /private/new-owner.password
  ```

---

## 3. Aegrail Gate Built-in Firewall & IP Rules

Pressprout includes **Aegrail Gate** (`aegrail-gate` built-in module, enabled by default) — a zero-dependency inbound application firewall protecting your public routes without requiring an external WAF proxy.

![Security Aegrail Gate and Status Screen](../assets/screenshots/desk-security-aegrail.png)

### Activating Aegrail Gate
Gate requires an admin origin for policy management. If your server only serves the public site, configure `--admin-origin` when enabling Gate. See the [server startup example](../aegrail-gate.md).

Pass `--aegrail-gate-state /var/lib/pressprout/aegrail/state.json` to `pressprout serve`. You can also set `--aegrail-gate-history-dir`.

- Without `--aegrail-gate-state`, Aegrail Gate runs safely in pass-through mode.
- With it active, configure sensitivity, rate limits, bot/probe blocking, country rules (via offline MaxMind/DB-IP GeoIP), and sanitized attack history inspection right in **Security › Aegrail Gate**.

### IP Access Rules & Offline GeoIP
- Manage explicit IPv4/IPv6 CIDR allowlists and denylists in **Security › IP rules** (`security_ip_rules`).
- Drop a MaxMind GeoLite2-City / DB-IP City MMDB file into `<private-files-dir>/geoip/GeoLite2-City.mmdb` (or configure `--maxmind-license-key-file` for automatic 6-hour updates) for 100% offline geolocation used by both **Aegrail Gate** and **Regional Consent**.

---

## 4. Personal Integration Keys & AI Agent Security

- **Personal Integration Keys (`api-keys` module)**: Users create scoped, expiring Bearer tokens (max 30 days for Remote MCP) for CI/CD jobs or scripts. Every key use is logged in `site_api_key_events`.
- **Remote MCP OAuth 2.1 + Approval Inbox (`agents` module)**:
  - Requires `agents` capability on the user's role + site-level enablement + allowlisted client host (or opt-in loopback-only DCR).
  - High-impact live mutations (`publish`, `unpublish`, `schedule`, `cancelSchedule`, `trashArticle`, `purgeCache`, `saveSiteDesign`, `createContentType`, `updateContentTypeSchema`) queue in **AI & Agents › Approval inbox** for explicit human review.
- **Secret `*_FILE` Discipline**: Every secret (DB DSN, recovery key, TOTP key, download grant key, OIDC secret, Ollama key, MaxMind license key) is read from a private file path (`0400`/`0600`) outside the repository and is never written into SQL, logs, traces, exports, or backups.
