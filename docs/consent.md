# Built-in consent

Consent is the `consent` [built-in module](../README.md#turn-built-in-modules-on-and-off), off by default on a new site. While it is off, the banner, the policy and every vendor tag are absent and the consent routes answer 404 `module_disabled`. Turn it on in **Settings › Modules** or with `pressprout module enable --module consent`. The editor's "Enable consent controls" checkbox is that module: it shows checked, and saving with it cleared turns the module off.

Desk → Analytics → Consent configures visitor choices, localized notices, declared services, choice lifetime and receipt retention. Site-wide operators can edit these settings and inspect retained policy and consent history. Concurrent edits require reloading the current revision before saving.

Google Analytics keeps its existing configuration at Analytics → Google Analytics. The consent policy exposes that destination as the reserved ga4 analytics service. Do not add a second GA4 declaration. Existing API routes and the .Measurement theme slot remain available, but the old runtime's configuration endpoint no longer authorizes analytics. The new runtime requires a fresh choice at cutover.

## Public templates and services

Review each service in **Banner texts, regions & advanced policy**. Select **Data uses reviewed** and declare any sale, sharing, targeted advertising or sensitive data use. A service stays paused until reviewed. Services that process sensitive data or require separate authorization also stay paused. The built-in GA4 service declares sharing, so a sharing restriction or Global Privacy Control prevents activation. The updated policy asks visitors for a fresh choice.

The bundled public templates emit {{.Consent}} or the compatible {{.Measurement}} slot. Custom themes should place that host-owned slot in the document head and may declare consent.preferences-v1. Existing {{.Measurement}} and measurement.ga4-consent remain supported. Rendering both slots initializes one UI. The Desk diagnostic samples the default article; conditional and other layouts need their own verification.

Declarations appear in the preferences inventory. A declaration alone does not activate a script or embed: the theme integration must register it with the browser controller and leave scripts, iframes, pixels and preconnects absent or inert until activation. The browser bundle registers GA4 and every declared vendor service (see Vendor tags) automatically; generic `iframe` and `script` services still need the theme's markup or registration. Generic services can activate on eligible public article paths and attached archive Pages after explicit registration. Other listing/search routes expose choices and inventory without granting service activation until a host page gate supports them. It preserves the existing eligible-public-article restrictions; a consent control on another public layout does not enable GA4 there.

The browser bundle and stylesheet are served under /_pressprout/consent/, with same-origin configuration and receipt endpoints. Use the host-generated slot rather than constructing tags manually. Content remains readable if consent infrastructure or JavaScript is unavailable; optional integrations remain off.

## Vendor tags

Besides GA4, a site can declare Google Tag Manager, Google Ads, Microsoft Clarity, Microsoft Advertising UET, Meta, TikTok, LinkedIn, Pinterest, X, Reddit, Snapchat, Plausible, Matomo, Umami, PostHog, Hotjar, Cloudflare Analytics and YouTube or Google Maps embeds. Choose a preset or supply a service `kind` and, except for embeds, a `tag_id` such as `GTM-ABC123`. Each tagged kind can appear once. Use `descriptions` for translations of a service's description. The consent library documents identifier formats, allowed categories and vendor behavior in its `docs/vendors.md`.

The optional `vendors` block of the consent settings holds the adapter options. `mode` is `basic` (the default, also when the block is absent: no vendor tag loads before a choice) or `advanced` (GA4, Google Ads, Tag Manager, Clarity and UET load before a choice with denied signals). The `google` options are `ga4_delivery`, `wait_for_update_ms`, `ads_data_redaction`, `url_passthrough` and, in advanced mode only, `region_defaults`, which relax Google's defaults in named regions and are the operator's legal decision; leaving them empty keeps opt-in everywhere.

When GA4 measurement and a Tag Manager container are both on, `ga4_delivery` must say which one loads GA4: `direct` (gtag.js) or `gtm` (the container, which must be in the analytics category; its GA4 tag reads the `rcooler_ga4_measurement_id` and `rcooler_page_location` data layer variables). Saving consent or GA4 settings that would load GA4 twice is refused. While GA4 is off, a stored `gtm` delivery is left out of the policy and applies again when GA4 is turned back on. Do not also hard-code the container in a theme; Tag Manager triggers use the `rcooler_consent_update` event and the `rcooler_consent.*` variables.

Pressprout sends no Content-Security-Policy on public article and archive pages. A policy added by a reverse proxy must allow the scripts the adapters insert (`www.googletagmanager.com`, `www.clarity.ms`, `bat.bing.com`, `connect.facebook.net`, `analytics.tiktok.com`, `snap.licdn.com`), frames from `www.youtube-nocookie.com` and `www.google.com`, and each vendor's collection hosts. An article address keeps its consent slot when its query holds only ad click identifiers and campaign tags, each once: `gclid`, `gbraid`, `wbraid`, `gad_source`, `dclid`, `msclkid`, `fbclid`, `ttclid`, `li_fat_id`, `twclid` and the `utm_*` parameters, so a visitor who allows the category can be attributed to an ad click. Such addresses render outside the shared page cache. Any other query, such as a token or a search, renders no slot, and vendor tags never run there.

Embeds in server-rendered content need no script: `<div data-consent-embed="SERVICE_ID" data-consent-src="https://www.youtube.com/embed/ID" data-consent-title="…"></div>` stays inert until the named service is allowed, and offers click-to-load for one frame.

## Announcement events

[Set up Announcement analytics](guides/platform-features.md#announcement-analytics) to declare the `announcement-analytics` custom service in the analytics category. Keep its ID and the `pressprout-announcements` local storage declaration. The existing consent controller clears these browser flags on withdrawal. The display and the functional dismissal setting work independently of analytics.

The loader waits for an acknowledged analytics choice and checks service eligibility on every action. DNT, GPC, staff credentials, browser exclusions and excluded IPs suppress measurement. A page with no consent slot or an unavailable controller shows the announcement without recording it. The local counter can run on listing pages. This does not extend vendor eligibility beyond the existing page and regional rules.

| Event | Trigger |
| --- | --- |
| `announcement_view` | The message becomes visible while consent is active. |
| `announcement_click` | The visitor activates its link. |
| `announcement_dismiss` | The visitor closes the message. |

Each event includes `announcement_id` (the ID shown in the editor) and `announcement_placement` (`bar`, `card` or `dialog`). The loader sends no announcement text, target URL or receipt reference to Google. Review the page information and other variables your own tags collect.

- **Direct GA4** uses the [Google tag event command](https://developers.google.com/tag-platform/gtagjs/reference#event) for the approved measurement ID and the same page address restrictions as direct page views. If GTM is present with direct delivery, the loader sends only the direct command. Register the two parameters as event-scoped custom dimensions if you want to break down GA4 reports by them.
- **GTM** uses a [data layer event](https://developers.google.com/tag-platform/tag-manager/datalayer) for an approved analytics container when GA4 delivery is `gtm` or the container runs alone. Create a Custom Event trigger matching `^announcement_(view|click|dismiss)$` with regex matching enabled. Map the two parameters as Data Layer Variables. In a GA4 Event tag, use the event name variable, the two parameters and the approved `rcooler_ga4_measurement_id` when using managed GA4 delivery. Require `rcooler_consent.analytics` and analytics storage consent. Test the container in Preview before publishing it.

The loader never installs a second Google tag. Even in advanced mode it sends no announcement events under denied consent. Ad blockers, tag startup timing and network failures can make vendor counts differ from local totals.

Turning off **Analytics** stops local recording and hides the local report. Google delivery follows the consent policy independently. To stop both kinds of measurement while keeping the messages visible, remove **Announcement analytics** from **Services & Consent** and save. Existing counters stay with each announcement.

## Choices and history

Optional categories default off. Visitors can accept all, reject optional categories, customize them and reopen preferences. A grant waits for the local database to acknowledge its receipt. Refusal and withdrawal apply immediately even if recording fails. An active SDK that cannot reliably stop is denied and the page reloads. Previously transmitted requests, third-party cookies and provider-held data require provider-specific follow-up.

Choices are scoped to the site, policy version and installation epoch. Material changes require a fresh choice. Timed choices default to 180 days and receipt retention defaults to 365 days. Receipt retention must cover the full choice lifetime. On upgrade, a longer legacy choice is shortened to the configured retention period.

To keep choices until a visitor changes them or the policy is replaced, enable **Remember choices until changed or the policy is replaced** (`remember_until_change`). Cleanup retains receipts for that policy while it is current and for at least the configured retention period from receipt. Once both conditions end, cleanup removes expired receipts and unreferenced snapshots. Records preserve decisions and policy snapshots without collecting page URLs, IP addresses or user-agent fingerprints. Backups have their own retention lifecycle.

Native backup and restore includes policy and receipt history. Restore turns the consent module off, advances the policy once and obtains a fresh installation epoch. Operators must review and re-enable settings; old browser grants cannot become active on the restored site.

## Regional profiles and privacy signals

The versioned regional catalogue includes country profiles, the EEA, and subdivisions in the US, Canada and Australia. Desk regional settings can add applicable profiles, notices, and localized request and appeal links for a profile (`profile_rights`) or globally (`rights`). Use `blocked_services` to exclude a service in a profile. Country exclusions carry over to its subdivisions. Additional profiles cannot remove automatically applicable protections. Check the consent project's source metadata and obtain the relevant legal review for your site.

Location is approximate, coarse host input, not proof of residence or applicable law. Missing, unsupported or malformed location selects global-strict. Pressprout performs no remote IP lookup and discloses no visitor IP to a geolocation service. Region rules, profile, resolver configuration hash and policy changes invalidate earlier choices. Historical receipts retain their exact policy and selected context; pre-regional receipts remain interpretable as legacy global choices.

Proxy region headers are ignored by default. To opt in, add `--consent-region-proxy CIDR` to the serving deployment, repeating it for each immediate trusted proxy network, or set `PRESSPROUT_CONSENT_REGION_PROXIES`. This is separate from `--trusted-proxy`, which handles client-address forwarding. The immediate network peer must be in this explicit region list. That proxy must strip visitor-provided `X-Pressprout-Country` and `X-Pressprout-Subdivision` before supplying a single uppercase country code and optional full subdivision code, such as `US` and `US-CA`. X-Forwarded-For, browser locale, query strings and visitor-submitted region fields never establish this trust. Raw region forwarding headers are removed after resolution. Receipts store only a configuration hash, not proxy CIDRs or visitor IPs.

The browser's Global Privacy Control and `Sec-GPC` request header combine restrictively. A false browser field cannot override a true header. Sale, sharing and targeted-advertising restrictions remain independent of category choices. GPC blocks marketing and services that declare any of those uses, including the built-in GA4 service. Public article, authentication, password, preview, query/fragment and archive exclusions still apply separately. Signed-in staff sessions, browsers carrying the first-party exclusion cookie (`__Host-pressprout-no-track` / `pressprout_dev_no_track` from **Analytics › Analytics settings**), and requests whose verified client IP matches `--analytics-exclude-ip` or the site's excluded IP list also bypass the anonymous HTML cache, omit `{{.Consent}}` / `{{.Measurement}}`, and receive empty `AllowedServices` from `/_pressprout/consent/config`.

## Local development

Pressprout resolves github.com/RCooLeR/consent through go.mod and go.sum. Desk uses the exact @rcooler/consent and @rcooler/consent-react releases recorded in admin/package.json and admin/package-lock.json. A Go build embeds the checked-in Desk assets. To rebuild Desk from the Pressprout root, run npm ci --prefix admin and npm run build --prefix admin, then rebuild the executable.

For coordinated Go development only, use a temporary workspace or an explicit replacement in the consuming main module. Go does not inherit a dependency's replacements. Check the release build with GOWORK=off and the committed module and npm lockfiles.

Consent storage, HTTP and native backup/restore contracts run with scripts/test-storage.ps1 -MeasurementOnly for each supported engine and floor/current line. Visitor tests intercept local provider fixtures; no test needs a real analytics account.

Delegated MCP can be granted `getConsentSettings`, `setConsentSettings`, `getConsentPolicies`, and `getConsentReceipts` separately; a personal key reaches them with the `settings` capability. Each operation requires the owner's current settings capability without a language. Reads include the same default-article theme-slot diagnostic as Desk. History returns at most 128 policy snapshots or 50 receipt summaries, subject to an 8 MiB encoded response bound. Writes require the current strong ETag, return the committed settings and policy, and never retry an uncertain commit; read the settings before retrying if the outcome is unknown. These permissions do not include administration email.

GA4 settings also have exact delegated `getMeasurementSettings` and `setMeasurementSettings` operations. Native Desk, personal-key HTTP and MCP use the same site-wide authority, conditional write and consent-policy transaction. The default article diagnostic recognizes both `.Consent` and the compatibility `.Measurement` slot. Changing the GA4 destination never grants consent for a visitor.
