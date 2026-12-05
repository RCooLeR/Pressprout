# Built-in consent

Desk → Analytics → Consent configures visitor choices, localized notices, declared services, choice lifetime and receipt retention. Site-wide operators can edit these settings and inspect retained policy and consent history. Concurrent edits require reloading the current revision before saving.

Google Analytics keeps its existing configuration at Analytics → Google Analytics. The consent policy exposes that destination as the reserved ga4 analytics service. Do not add a second GA4 declaration. Existing API routes and the .Measurement theme slot remain available, but the old runtime's configuration endpoint no longer authorizes analytics. The new runtime requires a fresh choice at cutover.

## Public templates and services

The bundled public templates emit {{.Consent}} or the compatible {{.Measurement}} slot. Custom themes should place that host-owned slot in the document head and may declare consent.preferences-v1. Existing {{.Measurement}} and measurement.ga4-consent remain supported. Rendering both slots initializes one UI. The Desk diagnostic samples the default article; conditional and other layouts need their own verification.

Declarations appear in the preferences inventory. A declaration alone does not activate a script or embed: the theme integration must register it with the browser controller and leave scripts, iframes, pixels and preconnects absent or inert until activation. The browser bundle registers GA4 and every declared vendor service (see Vendor tags) automatically; generic `iframe` and `script` services still need the theme's markup or registration. Generic services can activate on eligible public article paths and attached archive Pages after explicit registration. Other listing/search routes expose choices and inventory without granting service activation until a host page gate supports them. It preserves the existing eligible-public-article restrictions; a consent control on another public layout does not enable GA4 there.

The browser bundle and stylesheet are served under /_pressprout/consent/, with same-origin configuration and receipt endpoints. Use the host-generated slot rather than constructing tags manually. Content remains readable if consent infrastructure or JavaScript is unavailable; optional integrations remain off.

## Vendor tags

Besides GA4, a site can declare Google Tag Manager (`gtm`), Google Ads (`google_ads`), Microsoft Clarity (`clarity`), Microsoft Advertising UET (`uet`), the Meta, TikTok and LinkedIn pixels (`meta_pixel`, `tiktok_pixel`, `linkedin_insight`) and YouTube or Google Maps embeds (`youtube`, `google_maps`). Each is an ordinary declared service with a `kind` and, except for embeds, a `tag_id` such as `GTM-ABC123`; each tagged kind can appear once. The consent library documents the identifier formats, the allowed categories and each vendor's behaviour in its `docs/vendors.md`. Like other services, a vendor runs only on eligible public pages and only after the visitor allows its category.

The optional `vendors` block of the consent settings holds the adapter options. `mode` is `basic` (the default, also when the block is absent: no vendor tag loads before a choice) or `advanced` (GA4, Google Ads, Tag Manager, Clarity and UET load before a choice with denied signals). The `google` options are `ga4_delivery`, `wait_for_update_ms`, `ads_data_redaction`, `url_passthrough` and, in advanced mode only, `region_defaults`, which relax Google's defaults in named regions and are the operator's legal decision; leaving them empty keeps opt-in everywhere.

When GA4 measurement and a Tag Manager container are both on, `ga4_delivery` must say which one loads GA4: `direct` (gtag.js) or `gtm` (the container, which must be in the analytics category; its GA4 tag reads the `rcooler_ga4_measurement_id` and `rcooler_page_location` data layer variables). Saving consent or GA4 settings that would load GA4 twice is refused. While GA4 is off, a stored `gtm` delivery is left out of the policy and applies again when GA4 is turned back on. Do not also hard-code the container in a theme; Tag Manager triggers use the `rcooler_consent_update` event and the `rcooler_consent.*` variables.

Pressprout sends no Content-Security-Policy on public article and archive pages. A policy added by a reverse proxy must allow the scripts the adapters insert (`www.googletagmanager.com`, `www.clarity.ms`, `bat.bing.com`, `connect.facebook.net`, `analytics.tiktok.com`, `snap.licdn.com`), frames from `www.youtube-nocookie.com` and `www.google.com`, and each vendor's collection hosts. An article address keeps its consent slot when its query holds only ad click identifiers and campaign tags, each once: `gclid`, `gbraid`, `wbraid`, `gad_source`, `dclid`, `msclkid`, `fbclid`, `ttclid`, `li_fat_id`, `twclid` and the `utm_*` parameters, so a visitor who allows the category can be attributed to an ad click. Such addresses render outside the shared page cache. Any other query, such as a token or a search, renders no slot, and vendor tags never run there.

Embeds in server-rendered content need no script: `<div data-consent-embed="SERVICE_ID" data-consent-src="https://www.youtube.com/embed/ID" data-consent-title="…"></div>` stays inert until the named service is allowed, and offers click-to-load for one frame.

The settings are stored from schema 308. A downgrade below it is refused while any site has vendor settings or a vendor service, or a retained policy contains them.

## Choices and history

Optional categories default off. Visitors can accept all, reject optional categories, customize them and reopen preferences. A grant waits for the local database to acknowledge its receipt. Refusal and withdrawal apply immediately even if recording fails. An active SDK that cannot reliably stop is denied and the page reloads. Previously transmitted requests, third-party cookies and provider-held data require provider-specific follow-up.

Choices are scoped to the site, policy version and installation epoch. Material changes require a fresh choice. The default choice lifetime is 180 days, and receipt retention is 365 days; both are configurable product defaults. Records retain policy snapshots and decisions without collecting page URLs, IP addresses or user-agent fingerprints. Retention cleanup removes expired records and unreferenced snapshots; backups have their own retention lifecycle.

Native backup and restore includes policy and receipt history. Restore disables consent-managed services and obtains a fresh installation epoch. Operators must review and re-enable settings; old browser grants cannot become active on the restored site.

## Regional profiles and privacy signals

Current policies include the versioned regional catalogue and preserve optional-service opt-in everywhere. Desk regional settings can add applicable profiles, profile notices and localized request/appeal links. They cannot remove automatically applicable protections or make optional services run without permission. The catalogue covers the EEA, UK, Switzerland, Brazil, Canada and Quebec, the US and every state plus DC, Australia, New Zealand, Japan, South Korea, South Africa and India. Catalogue coverage is not a finding that a location's laws have been reviewed; consult the consent project's versioned source metadata and obtain the relevant legal review.

Location is approximate, coarse host input, not proof of residence or applicable law. Missing, unsupported or malformed location selects global-strict. Pressprout performs no remote IP lookup and discloses no visitor IP to a geolocation service. Region rules, profile, resolver configuration hash and policy changes invalidate earlier choices. Historical receipts retain their exact policy and selected context; pre-regional receipts remain interpretable as legacy global choices.

Proxy region headers are ignored by default. To opt in, add `--consent-region-proxy CIDR` to the serving deployment, repeating it for each immediate trusted proxy network, or set `PRESSPROUT_CONSENT_REGION_PROXIES`. This is separate from `--trusted-proxy`, which handles client-address forwarding. The immediate network peer must be in this explicit region list. That proxy must strip visitor-provided `X-Pressprout-Country` and `X-Pressprout-Subdivision` before supplying a single uppercase country code and optional full subdivision code, such as `US` and `US-CA`. X-Forwarded-For, browser locale, query strings and visitor-submitted region fields never establish this trust. Raw region forwarding headers are removed after resolution. Receipts store only a configuration hash, not proxy CIDRs or visitor IPs.

The browser's Global Privacy Control and `Sec-GPC` request header combine restrictively. A false browser field cannot override a true header. Sale, sharing and targeted-advertising restrictions remain independent of category choices; visitors can also restrict sensitive-data processing. Optional services with missing processing declarations are treated as unknown and blocked while any processing restriction applies. Marketing is blocked by GPC. The native GA4 declaration remains unclassified and therefore stays blocked under those restrictions. Public article, authentication, password, preview, query/fragment and archive exclusions still apply separately.

## Local development

Pressprout resolves github.com/RCooLeR/consent through go.mod and go.sum. Desk uses the exact @rcooler/consent and @rcooler/consent-react releases recorded in admin/package.json and admin/package-lock.json. A Go build embeds the checked-in Desk assets. To rebuild Desk from the Pressprout root, run npm ci --prefix admin and npm run build --prefix admin, then rebuild the executable.

For coordinated Go development only, use a temporary workspace or an explicit replacement in the consuming main module. Go does not inherit a dependency's replacements. Check the release build with GOWORK=off and the committed module and npm lockfiles.

Consent storage, HTTP and native backup/restore contracts run with scripts/test-storage.ps1 -MeasurementOnly for each supported engine and floor/current line. Visitor tests intercept local provider fixtures; no test needs a real analytics account.

Integration keys and delegated MCP can be granted `getConsentSettings`, `setConsentSettings`, `getConsentPolicies`, and `getConsentReceipts` separately. Each operation requires the owner's current site-wide operator grant; language, content type and article restrictions cannot be combined with these site operations. Reads include the same default-article theme-slot diagnostic as Desk. History returns at most 128 policy snapshots or 50 receipt summaries, subject to an 8 MiB encoded response bound. Writes require the current strong ETag, return the committed settings and policy, and never retry an uncertain commit; read the settings before retrying if the outcome is unknown. These permissions do not include administration email.

GA4 settings also have exact delegated `getMeasurementSettings` and `setMeasurementSettings` operations. Native Desk, personal-key HTTP and MCP use the same site-wide authority, conditional write and consent-policy transaction. The default article diagnostic recognizes both `.Consent` and the compatibility `.Measurement` slot. Changing the GA4 destination never grants consent for a visitor.
