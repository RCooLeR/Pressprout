# Platform Features

Pressprout goes far beyond traditional CMS publishing. Out of the box — in a single Go binary with zero third-party plugin bloat — it includes a complete **developer & operator platform**, **first-party security and privacy stack**, **AI & Remote MCP engine**, and **20 switchable built-in modules**.

---

## 1. Frontend Admin Bar & In-Page Debug Bar

Signed-in staff whose role grants the `admin_bar` capability see a sleek, non-intrusive **Admin Bar** at the top of every public page (never cached for anonymous visitors):
- **Environment badge** (`LOCAL`, `DEVELOPMENT`, `STAGING`, `PRODUCTION` via `--env` / `PRESSPROUT_ENV`)
- **Quick actions**: **Dashboard**, **Edit page** (jumps directly to the current article's Desk editor), **+ New** (Post/Page/custom types), **Design** (Visual Theme Designer), **HTML Cache: Purge** (1-click instant cache flush)
- **Debug Bar toggle**: For users holding `debug_bar`, toggles the live in-page **Debug Bar** directly from the public page (or per-user under Desk preferences).

![Public page with Admin Bar](../assets/screenshots/public-homepage-admin-bar.png)

### In-Page Debug Bar
When enabled for your account (`debug_bar` capability), every public request you load injects a collapsible **Debug Bar** drawer at the bottom of the screen displaying:
- Total request latency, HTTP status, matched route, active theme & selected template
- Exact **SQL query count, total query duration, individual query timings**, and automatic **N+1 query warnings**
- **HTML Cache status** (hit/miss/bypass + dependency generation)
- Live **request warnings & errors** captured during rendering

![In-Page Debug Bar drawer expanded on a public page](../assets/screenshots/public-debug-bar.png)

---

## 2. Telescope Request Diagnostics, Error Log & HTML Cache

Open **Tools › Diagnostics** (`/admin/tools/diagnostics`) for a Laravel Telescope-style operational inspector built directly into Pressprout:

![Tools Diagnostics Request Traces](../assets/screenshots/desk-diagnostics.png)

- **Requests (Traces)**: Inspect sampled public requests (`--trace-every 16` by default) plus all Debug Bar requests — full latency breakdown, SQL statements, route/template resolution, and cache state.
- **Errors & Warnings Log**: In-memory ring buffer (`slog` tee) capturing every server `WARN` and `ERROR` with structured attributes, filterable by level, source, and text — accessible in the Desk, via REST, and via Remote MCP (`list_diagnostic_logs`, `pressprout://diagnostics/logs`).
- **HTML Cache**: Live hit/miss counts, byte utilization, active entry count, cache epoch, and a **Purge HTML cache** action. The Desk and Remote MCP both advance the site's shared cache generation before clearing the local entries.
- **Publication Events**: Chronological journal of committed publishes, replacements, and withdrawals.
- **Prometheus `/metrics`**: Exposed on the private operations listener (`127.0.0.1:8081/metrics`) covering HTTP latencies, HTML cache hits/misses, job queue depth, worker heartbeats, and Remote MCP tool calls.

![Tools Diagnostics Errors & Warnings Log](../assets/screenshots/desk-diagnostics-logs.png)

---

## 3. Out-of-the-Box Durable Job Queue & Worker Pool

Open **Tools › Queue** (`/admin/tools/queue`) to monitor and control Pressprout's built-in Laravel Horizon-style SQL job queue — requiring **no Redis, RabbitMQ, or external broker**:

![Tools Queue & Workers Dashboard](../assets/screenshots/desk-queue-workers.png)

Use **Jobs › Load more** to continue back through the filtered history. The continuous worker polls active queues. `pressprout worker --once` takes one batch per active queue after processing due publications, outbox and mail.

- **Named queues**: Built-in `critical`, `default`, `webhooks`, and `bulk` queues plus any custom queue declared by compiled Go modules.
- **Durable execution**: Jobs persist in `background_jobs` with `FOR UPDATE SKIP LOCKED` (PostgreSQL/MySQL/MariaDB compatible claiming), exponential backoff retries, unique-key deduplication, per-attempt history (`background_job_attempts`), and dead-letter inspection.
- **Queue controls**: Pause or resume any queue live, retry failed jobs individually or in bulk, or cancel stuck jobs right from the Desk or Remote MCP.
- **Recurring Schedules**: Inspect and trigger built-in and custom-module `ScheduleSpec` recurring tasks (`scheduled_tasks`).
- **Worker Heartbeats**: Live status of running `pressprout worker` goroutine pools (host, PID, active concurrency, last heartbeat).
- **Zero-config startup**: Run `pressprout worker` with no extra flags on an initialized site — it automatically reads the site identity and starts polling.

---

## 4. Outbound Webhooks, Visual Form Builder & Audit Log

### Outbound Webhooks (`Tools › Webhooks`)
Point `serve` and every `worker` at the same persistent `PRESSPROUT_PRIVATE_FILES_DIR`.
On first start they create a private `webhook-secrets.key` in that directory. The directory
must support writes and hard links for creation. To use a separately managed key, set
`PRESSPROUT_WEBHOOK_SECRET_KEY_FILE` on every process to a file containing the same
32 random bytes encoded as 64 hexadecimal digits. An explicit path always takes precedence.

Keep a secure backup of the key separately from the site backup bundle. Restore it before
starting the restored site. Startup encrypts legacy signing secrets and checks existing
ciphertexts. A wrong key or a missing key for previously encrypted data stops startup when
key storage is configured. With neither setting, only unsigned webhooks work. Older database
backups may contain the original signing secrets.

Subscribe external services (CI/CD rebuilds, edge cache purgers, Slack/Discord bots, CRMs) to Pressprout lifecycle events (`content.published`, `content.unpublished`, `form.submitted`, `comment.created`, etc.):
- **HMAC-SHA256 request signing** with per-webhook secret verification headers
- The `webhooks` queue makes up to five attempts for real events and three for explicit tests, with exponential backoff. Each attempt appears in `outbound_webhook_deliveries`. If the receiver accepted a request but its history row could not be saved, the job completes without sending again and its attempt in **Tools › Queue** shows `delivery_unrecorded`. Deduplicate by `X-Pressprout-Delivery` because a lost acknowledgement can cause a repeat delivery. Retries follow URL corrections and skip disabled hooks or events that the hook no longer subscribes to. Explicit tests bypass the event filter.
- 1-click **Send test delivery** directly from the Desk.

![Tools Webhooks Screen](../assets/screenshots/desk-webhooks.png)

### Visual Form Builder (`Tools › Form builder`, `forms` module)
Create public contact, lead-gen, feedback, or custom module forms visually without writing HTML:
- Configure typed fields (text, email, textarea, select, checkbox, hidden), validation constraints, spam/rate limits, and CORS origins (`--public-form-origin`)
- Attach **Form notification actions** (email recipients or compiled-module Go `ActionSpec` handlers)
- Require a **Google reCAPTCHA v2** check on every public form (**Spam protection**): the site key is set here, the secret stays in a server file (`--recaptcha-secret-file`), visitors load the check only when they start it, and submissions are refused whenever the check cannot be verified ([details](../platform-services.md#recaptcha-for-public-forms))
- Review submissions inside the Desk under **Contributions**: filter them by form and site date, and export every match as CSV. The editorial API does the same (`GET /api/v1/form-submissions.csv`); an account narrowed to a language gets only that language

![Tools Form Builder Screen](../assets/screenshots/desk-form-builder.png)

### Audit Log (`Tools › Audit log`)
Filter the site's audit entries by action. Use **Load more** for older entries. **Export CSV** includes every entry matching the current action filter, including entries beyond the rows already displayed.

![Tools Audit Log Screen](../assets/screenshots/desk-audit-log.png)

---

## 5. SEO, Redirects, 404 Monitor & Crawler Readiness

- **Site & Article SEO**: Canonical URLs, `hreflang` language alternates, Open Graph & Twitter/X cards, structured JSON-LD, focus keyword tracking, and per-type `noindex` controls.
- **Sitemaps**: Automatic localized XML sitemaps plus optional **Google News sitemap** (`--news-publication-name`) for core Posts.
- **Redirects & 404 Monitor**: Automatic `308` redirects when published articles move, manual exact (`301`/`308`) and prefix/pattern redirect rules, and a built-in **404 Monitor** that aggregates missing URL hits so you can separate bot probes from broken human links and add redirects in one click (or let an AI agent run the `triage-404s` MCP prompt!).
- **Crawler Readiness**: Inspect `robots.txt`, sitemap reachability, and `/llms.txt` discovery from the Desk.

---

## 6. First-Party Analytics & Regional Consent (`analytics` & `consent`)

Reports of linked providers, such as Google and Microsoft, stay available while either **Analytics** or **Consent** is on. Visitor tags and declared services need **Consent**.

The Google dashboard reuses a PageSpeed report only for the same address and device. A manual test shows its results in the current view and leaves the configured dashboard cache alone. Refreshing Google credentials preserves the settings version. Changes and disconnects during a refresh take precedence.

Custom Plausible, Matomo and Umami API hosts must use public HTTPS URLs. Enter the final
base URL, including any installation path, without credentials, a query or a fragment.
The analytics client connects directly to public addresses and refuses redirects.

- **Privacy-First Built-in Analytics**: Cookie-free daily statistics for site traffic, top articles, listings, referrers, and reader search queries — stored in your own SQL database with zero third-party tracking scripts required.
- **Built-in Consent & Regional Policy**: Configure a lightweight, accessible consent banner with **regional geolocation rules** (via offline MaxMind/DB-IP GeoIP or trusted reverse-proxy headers), versioned consent policies, proof receipts, and built-in consent-gated vendor integrations (**GA4**, **Google Tag Manager**, **Google Ads**, **Microsoft Clarity**, **UET**, pixels, and embeds).

![Consent and Vendor Settings in Pressprout Desk](../assets/screenshots/desk-consent.png)

---

## 7. Security, Aegrail Gate & Maintenance Mode

- **Aegrail Gate (`aegrail-gate` module)**: Built-in application firewall filtering malicious public requests, rate-limiting abusive IPs, logging sanitized attack history, and integrating with offline GeoIP — configurable live in **Security › Aegrail Gate**.
- **IP Access Rules**: Explicit CIDR allowlists/denylists managed in **Security › IP rules**.
- **Maintenance Mode (`Settings › Operations`)**: Toggle a clean `503 Service Unavailable` maintenance screen with customizable message and `Retry-After` header while keeping Desk and authenticated staff access open for verification before reopening.

![Settings Modules Matrix](../assets/screenshots/desk-modules-matrix.png)

---

## 8. Built-in Modules Overview

All **20 switchable built-in modules** ship inside every binary and can be toggled live per site in **Settings › Modules** (`module_states`):

| Category | Modules |
| --- | --- |
| **Content & Community** | `forms`, `announcements`, `discussion`, `downloads`, `quality`, `collaboration`, `sections` |
| **AI, Search & APIs** | `agents`, `api-keys`, `headless-api`, `ai-assistant`, `image-generation`, `semantic-search` |
| **Analytics & Security** | `analytics`, `consent`, `aegrail-gate`, `sso` |
| **Scale & Migration** | `import`, `syndication`, `network` |

See the complete [Built-in Modules & Capabilities Matrix](../reference/modules-and-capabilities.md) for dependencies, owned capabilities, and required server flags.

### Announcements

Use an announcement for a product launch, an offer or a service update. A site operator with the site-wide `settings` capability can manage up to 32 messages.

1. Open **Settings › Modules** and turn on **Announcements**. New and upgraded sites start with it off.
2. Open **Settings › Announcements** and choose **Add announcement**. Write a message and optionally add a title. To include a button, provide both **Link text** and **Link URL**. Use a site path such as `/releases` or an HTTPS address.
3. Choose **Top bar**, **Corner card** or **Dialog**. The preview updates as you type. The delay runs from page load and can be up to 60 seconds.
4. Choose a language or keep **All languages**. Leave **Path** empty to reach all eligible pages. Use `/` for the default homepage, or enter a public path such as `/uk/news`. **Include subpages** also matches `/uk/news/today` while keeping `/uk/newsletter` separate. Omit the domain, query and fragment.
5. Set optional start and end times in UTC. Turn on **Publish** and click **Save changes**. Leaving **Publish** off saves a draft. To pause a message, switch **Publish** off and save again.

Visitors see the first active match in list order. Use the arrows to move a time-limited offer above a general update. When the offer ends, the next matching message appears on the next page load. Closing a message hides that version for the rest of the browser tab's session if session storage is available. A changed message can appear again.

Delivery requires JavaScript. [Public rendering and caching](../themes-and-modules.md#announcements) work without editing the theme. Switching the module off retains your messages.

#### Announcement analytics

1. Enable **Announcements**, **Consent** and **Analytics** in **Settings › Modules**. Make sure your public templates include [the consent slot](../consent.md#public-templates-and-services).
2. Open **Analytics › Services & Consent › Add service**, choose **Announcement analytics** and click **Add to site**. The service starts paused. In **Banner texts, regions & advanced policy**, review its description, local storage use, privacy link, translations and regional rules. Mark **Data uses reviewed** and set the data uses to match your setup. Services marked as using sensitive data or requiring separate authorization stay paused. Save the changes.
3. For Google events, also configure and review [GA4 or an analytics-category Tag Manager container](../consent.md#announcement-events). Local reporting works without a Google account.
4. Open **Analytics › Announcements** with site-wide analytics access. Choose a period or enter both dates and select **Apply**. The default covers the last 30 days. Dates include both endpoints in the site time zone.

Start with **All announcements** to compare the totals for each message. Choose one from the menu or click its name in the table to see just its views, link clicks and dismissals. You can bookmark the filtered report. Each chart has its own scale and **Show as table** gives the exact numbers. CTR is link clicks divided by views.

Charts show daily totals for up to 90 days. Longer ranges show calendar months, counting only the days inside the range. Pressprout retains 730 days of history. Daily counts start with the upgrade to schema 385. Earlier totals have no dates, so they stay in **Settings › Announcements**.

With both site-wide settings and analytics access, use **Refresh statistics** in **Settings › Announcements** for lifetime totals and estimated browsers. Click a name there to open its charts. Readers with analytics access alone see a short ID in place of the title for previously measured messages that are no longer public.

A view counts once per display when at least half the message is in the viewport of a visible tab. Granting consent while it is still visible can count that view. A link click includes middle-clicking to open a new tab. The close button and Escape on a dialog count as dismissals. Expiry and giving way to the consent controls do not. Actions taken before permission are never replayed.

Browser estimates use local flags per announcement and action. Shared browsers, multiple devices, clearing storage, withdrawing consent, blocked storage and concurrent tabs can affect them. A person using two browsers can count twice. Edits and pauses preserve the message's history. Create a new announcement for a fresh campaign. **Removing an announcement and saving also deletes its local statistics.**
