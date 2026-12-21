import {useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {serviceRestricted, type Category, type Service, type ServiceKind, type StorageDeclaration} from "@rcooler/consent";
import type {ConsentSettingsValue} from "@rcooler/consent-react";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {consentWizardMessages} from "./consent-wizard-messages";
import {saveProviderConnection, type ProviderConnectionView, type ProviderID} from "./provider-api";

export interface ConsentVendorPreset {
  kind: Exclude<ServiceKind, "ga4" | "iframe" | "script">;
  group: "analytics" | "advertising" | "media";
  providerHub?: ProviderID;
  id: string;
  name: string;
  provider: string;
  category: Exclude<Category, "necessary">;
  description: string;
  policyURL: string;
  storage: StorageDeclaration[];
  requiresTagID: boolean;
  tagLabel?: string;
  tagPlaceholder?: string;
  tagPattern?: RegExp;
  tagHelp?: string;
  destinationMode?: "optional" | "required";
  destinationLabel?: string;
  destinationPlaceholder?: string;
  destinationHelp?: string;
  badgeText: string;
  badgeBg: string;
  badgeColor: string;
}

export interface SearchPerfPreset {
  id: "google_search_console" | "google_pagespeed" | "bing_webmaster";
  providerHub: "google" | "microsoft";
  name: string;
  provider: string;
  description: string;
  badgeText: string;
  badgeBg: string;
  badgeColor: string;
}

export const searchPerfPresets: readonly SearchPerfPreset[] = [
  {
    id: "google_search_console",
    providerHub: "google",
    name: "Google Search Console",
    provider: "Google LLC",
    description: "Impressions, clicks, CTR, and top search keywords inside the Google dashboard.",
    badgeText: "GSC", badgeBg: "#e8f0fe", badgeColor: "#1a73e8",
  },
  {
    id: "google_pagespeed",
    providerHub: "google",
    name: "PageSpeed Insights",
    provider: "Google LLC",
    description: "Core Web Vitals (LCP, CLS, TBT, TTFB) and Lighthouse scores for mobile and desktop.",
    badgeText: "PSI", badgeBg: "#e6f4ea", badgeColor: "#137333",
  },
  {
    id: "bing_webmaster",
    providerHub: "microsoft",
    name: "Bing Webmaster Tools",
    provider: "Microsoft Corporation",
    description: "Bing search clicks, impressions, top queries, and crawl health inside the Microsoft dashboard.",
    badgeText: "Bing", badgeBg: "#e6f4fb", badgeColor: "#0a7ab8",
  },
];

export const consentVendorPresets: readonly ConsentVendorPreset[] = [
  {
    kind: "custom", group: "analytics", id: "announcement-analytics", name: "Announcement analytics", provider: "Pressprout",
    category: "analytics", description: "Counts announcement views, link clicks and dismissals. Remembers which actions this browser has already counted. Also sends events to Google Analytics or Tag Manager when configured and allowed.",
    policyURL: "/", storage: [{name: "pressprout-announcements", type: "localStorage"}],
    requiresTagID: false, badgeText: "PP", badgeBg: "#e0f6ef", badgeColor: "#00685b",
  },
  {
    kind: "gtm", group: "analytics", providerHub: "google", id: "gtm", name: "Google Tag Manager", provider: "Google LLC",
    category: "analytics", description: "Loads site tags according to Google Consent Mode signals.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "_ga", type: "cookie"}],
    requiresTagID: true, tagLabel: "Container ID", tagPlaceholder: "GTM-XXXXXXX", tagPattern: /^GTM-[A-Z0-9]{4,16}$/,
    tagHelp: "Find your Container ID (starts with GTM-) in the top bar of your Google Tag Manager workspace.",
    badgeText: "GTM", badgeBg: "#e8f0fe", badgeColor: "#1a73e8",
  },
  {
    kind: "clarity", group: "analytics", providerHub: "microsoft", id: "clarity", name: "Microsoft Clarity", provider: "Microsoft Corporation",
    category: "analytics", description: "Session heatmaps and behavioral analytics via Clarity Consent API v2.",
    policyURL: "https://privacy.microsoft.com/privacystatement",
    storage: [{name: "_clck", type: "cookie"}, {name: "_clsk", type: "cookie"}],
    requiresTagID: true, tagLabel: "Project ID", tagPlaceholder: "k2m9x7q1ab", tagPattern: /^[a-z0-9]{4,32}$/,
    tagHelp: "Find your lowercase Project ID in Microsoft Clarity › Settings › Overview.",
    badgeText: "CL", badgeBg: "#e6f4fb", badgeColor: "#0a7ab8",
  },
  {
    kind: "plausible", group: "analytics", providerHub: "plausible", id: "plausible", name: "Plausible Analytics", provider: "Plausible Insights OÜ",
    category: "analytics", description: "Lightweight web analytics loaded after analytics consent (cloud or self-hosted).",
    policyURL: "https://plausible.io/privacy",
    storage: [],
    requiresTagID: true, tagLabel: "Site domain", tagPlaceholder: "example.com", tagPattern: /^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$/,
    tagHelp: "Enter the domain registered in Plausible (e.g. pressprout.org).",
    destinationMode: "optional", destinationLabel: "Self-hosted script URL (optional)",
    destinationPlaceholder: "https://plausible.io/js/script.js",
    destinationHelp: "Leave blank for Plausible Cloud, or enter your self-hosted script URL.",
    badgeText: "PL", badgeBg: "#eef2ff", badgeColor: "#4f46e5",
  },
  {
    kind: "matomo", group: "analytics", providerHub: "matomo", id: "matomo", name: "Matomo Analytics", provider: "Matomo",
    category: "analytics", description: "Self-hosted or cloud Matomo tracking loaded after analytics consent.",
    policyURL: "https://matomo.org/privacy-policy/",
    storage: [{name: "_pk_id", type: "cookie"}, {name: "_pk_ses", type: "cookie"}],
    requiresTagID: true, tagLabel: "Site ID", tagPlaceholder: "1", tagPattern: /^[0-9]{1,10}$/,
    tagHelp: "Find your numeric Site ID in Matomo › Administration › Websites › Manage.",
    destinationMode: "required", destinationLabel: "Matomo base URL",
    destinationPlaceholder: "https://analytics.example.com",
    destinationHelp: "Required HTTPS URL of your Matomo instance (without matomo.js).",
    badgeText: "MT", badgeBg: "#e0f2fe", badgeColor: "#0369a1",
  },
  {
    kind: "umami", group: "analytics", providerHub: "umami", id: "umami", name: "Umami Analytics", provider: "Umami Software",
    category: "analytics", description: "Privacy-focused analytics loaded after analytics consent (cloud or self-hosted).",
    policyURL: "https://umami.is/privacy",
    storage: [],
    requiresTagID: true, tagLabel: "Website ID", tagPlaceholder: "12345678-1234-4123-8123-1234567890ab",
    tagPattern: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
    tagHelp: "Find your Website UUID in Umami › Settings › Websites › Edit.",
    destinationMode: "optional", destinationLabel: "Self-hosted script URL (optional)",
    destinationPlaceholder: "https://cloud.umami.is/script.js",
    destinationHelp: "Leave blank for Umami Cloud, or enter your self-hosted script.js URL.",
    badgeText: "UM", badgeBg: "#f3f4f6", badgeColor: "#1f2937",
  },
  {
    kind: "posthog", group: "analytics", providerHub: "posthog", id: "posthog", name: "PostHog", provider: "PostHog, Inc.",
    category: "analytics", description: "Product analytics and session insights loaded after analytics consent.",
    policyURL: "https://posthog.com/privacy",
    storage: [{name: "ph_posthog", type: "localStorage"}],
    requiresTagID: true, tagLabel: "Project API Key", tagPlaceholder: "phc_...", tagPattern: /^phc_[A-Za-z0-9_-]{10,80}$/,
    tagHelp: "Find your Project API Key (starts with phc_) in PostHog › Project Settings.",
    destinationMode: "optional", destinationLabel: "API host (optional)",
    destinationPlaceholder: "https://eu.i.posthog.com",
    destinationHelp: "Defaults to https://us.i.posthog.com. Use https://eu.i.posthog.com for EU Cloud or your self-hosted URL.",
    badgeText: "PH", badgeBg: "#fef3c7", badgeColor: "#b45309",
  },
  {
    kind: "hotjar", group: "analytics", providerHub: "hotjar", id: "hotjar", name: "Hotjar", provider: "Contentsquare / Hotjar",
    category: "analytics", description: "Heatmaps and visitor feedback loaded after analytics consent.",
    policyURL: "https://www.hotjar.com/legal/policies/privacy/",
    storage: [{name: "_hjSessionUser", type: "cookie"}],
    requiresTagID: true, tagLabel: "Site ID", tagPlaceholder: "1234567", tagPattern: /^[0-9]{4,12}$/,
    tagHelp: "Find your numeric Site ID in Hotjar › Sites & Organizations.",
    badgeText: "HJ", badgeBg: "#fee2e2", badgeColor: "#dc2626",
  },
  {
    kind: "cloudflare_analytics", group: "analytics", providerHub: "cloudflare", id: "cloudflare-analytics", name: "Cloudflare Web Analytics", provider: "Cloudflare, Inc.",
    category: "analytics", description: "Cloudflare Web Analytics beacon loaded after analytics consent.",
    policyURL: "https://www.cloudflare.com/privacypolicy/",
    storage: [],
    requiresTagID: true, tagLabel: "Beacon Token", tagPlaceholder: "0123456789abcdef0123456789abcdef",
    tagPattern: /^[0-9a-f]{32}$/,
    tagHelp: "Copy the 32-character hex token from Cloudflare › Analytics & Logs › Web Analytics.",
    badgeText: "CF", badgeBg: "#ffedd5", badgeColor: "#c2410c",
  },
  {
    kind: "google_ads", group: "advertising", providerHub: "google", id: "google-ads", name: "Google Ads", provider: "Google LLC",
    category: "marketing", description: "Conversion measurement and remarketing via Google Consent Mode.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "_gcl_aw", type: "cookie"}],
    requiresTagID: true, tagLabel: "Conversion ID", tagPlaceholder: "AW-123456789", tagPattern: /^AW-[0-9]{5,20}$/,
    tagHelp: "Find your Conversion ID (starts with AW-) in Google Ads › Goals › Conversions.",
    badgeText: "Ads", badgeBg: "#fef7e0", badgeColor: "#b06000",
  },
  {
    kind: "uet", group: "advertising", providerHub: "microsoft", id: "microsoft-uet", name: "Microsoft Advertising UET", provider: "Microsoft Corporation",
    category: "marketing", description: "Microsoft Advertising Universal Event Tracking with UET consent mode.",
    policyURL: "https://privacy.microsoft.com/privacystatement",
    storage: [{name: "_uetvid", type: "cookie"}, {name: "_uetsid", type: "cookie"}],
    requiresTagID: true, tagLabel: "UET Tag ID", tagPlaceholder: "12345678", tagPattern: /^[0-9]{4,20}$/,
    tagHelp: "Find your numeric UET Tag ID in Microsoft Advertising › Tools › UET tags.",
    badgeText: "UET", badgeBg: "#e8f5e9", badgeColor: "#1b5e20",
  },
  {
    kind: "meta_pixel", group: "advertising", providerHub: "meta", id: "meta-pixel", name: "Meta Pixel", provider: "Meta Platforms, Inc.",
    category: "marketing", description: "Measures conversions and ad performance after marketing consent.",
    policyURL: "https://www.facebook.com/privacy/policy/",
    storage: [{name: "_fbp", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "123456789012345", tagPattern: /^[0-9]{5,20}$/,
    tagHelp: "Find your numeric Dataset / Pixel ID in Meta Events Manager › Data Sources › Settings.",
    badgeText: "Meta", badgeBg: "#e7f3ff", badgeColor: "#1877f2",
  },
  {
    kind: "linkedin_insight", group: "advertising", providerHub: "linkedin", id: "linkedin-insight", name: "LinkedIn Insight Tag", provider: "LinkedIn Corporation",
    category: "marketing", description: "Tracks website conversions and audiences after marketing consent.",
    policyURL: "https://www.linkedin.com/legal/privacy-policy",
    storage: [{name: "li_gc", type: "cookie"}],
    requiresTagID: true, tagLabel: "Partner ID", tagPlaceholder: "1234567", tagPattern: /^[0-9]{3,12}$/,
    tagHelp: "Find your numeric Partner ID in LinkedIn Campaign Manager › Analyze › Insight Tag.",
    badgeText: "in", badgeBg: "#e8f1f8", badgeColor: "#0a66c2",
  },
  {
    kind: "tiktok_pixel", group: "advertising", providerHub: "tiktok", id: "tiktok-pixel", name: "TikTok Pixel", provider: "TikTok Ltd.",
    category: "marketing", description: "Measures ad conversions after marketing consent.",
    policyURL: "https://www.tiktok.com/legal/privacy-policy",
    storage: [{name: "_ttp", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "C1234567890ABCDEF", tagPattern: /^[A-Z0-9]{10,40}$/,
    tagHelp: "Find your uppercase Pixel ID in TikTok Ads Manager › Tools › Events › Web Events.",
    badgeText: "TT", badgeBg: "#f3e8ff", badgeColor: "#6b21a8",
  },
  {
    kind: "pinterest_tag", group: "advertising", providerHub: "pinterest", id: "pinterest-tag", name: "Pinterest Tag", provider: "Pinterest, Inc.",
    category: "marketing", description: "Tracks Pinterest ad conversions and audiences after marketing consent.",
    policyURL: "https://policy.pinterest.com/privacy-policy",
    storage: [{name: "_pin_unauth", type: "cookie"}],
    requiresTagID: true, tagLabel: "Tag ID", tagPlaceholder: "2612345678901", tagPattern: /^[0-9]{8,20}$/,
    tagHelp: "Find your 13-digit Tag ID in Pinterest Ads Manager › Conversions › Tag manager.",
    badgeText: "Pin", badgeBg: "#fde8e8", badgeColor: "#bd081c",
  },
  {
    kind: "x_pixel", group: "advertising", providerHub: "x", id: "x-pixel", name: "X (Twitter) Pixel", provider: "X Corp.",
    category: "marketing", description: "Measures X Ads conversions and remarketing after marketing consent.",
    policyURL: "https://x.com/privacy",
    storage: [{name: "muc_ads", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "o1a2b", tagPattern: /^[a-z0-9]{4,16}$/,
    tagHelp: "Find your lowercase Pixel ID in X Ads Manager › Tools › Events Manager.",
    badgeText: "X", badgeBg: "#eef0f2", badgeColor: "#111827",
  },
  {
    kind: "reddit_pixel", group: "advertising", providerHub: "reddit", id: "reddit-pixel", name: "Reddit Pixel", provider: "Reddit, Inc.",
    category: "marketing", description: "Measures Reddit ad conversions after marketing consent.",
    policyURL: "https://www.reddit.com/policies/privacy-policy",
    storage: [{name: "_rdt_uuid", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "a2_abc123def4", tagPattern: /^[at]2_[a-z0-9]{4,24}$/,
    tagHelp: "Find your Pixel ID (starts with a2_ or t2_) in Reddit Ads › Events Manager.",
    badgeText: "r/", badgeBg: "#fff1eb", badgeColor: "#d93a00",
  },
  {
    kind: "snapchat_pixel", group: "advertising", providerHub: "snapchat", id: "snapchat-pixel", name: "Snapchat Pixel", provider: "Snap Inc.",
    category: "marketing", description: "Measures Snapchat ad conversions after marketing consent.",
    policyURL: "https://values.snap.com/privacy/privacy-policy",
    storage: [{name: "_scid", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "12345678-1234-4123-8123-1234567890ab",
    tagPattern: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
    tagHelp: "Find your lowercase UUID Pixel ID in Snapchat Ads Manager › Events Manager.",
    badgeText: "Snap", badgeBg: "#fef9c3", badgeColor: "#854d0e",
  },
  {
    kind: "youtube", group: "media", id: "youtube", name: "YouTube", provider: "Google LLC",
    category: "preferences", description: "Embedded YouTube videos held behind a placeholder until consent.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "YSC", type: "cookie"}],
    requiresTagID: false,
    badgeText: "YT", badgeBg: "#fde8e8", badgeColor: "#d93025",
  },
  {
    kind: "google_maps", group: "media", id: "google-maps", name: "Google Maps", provider: "Google LLC",
    category: "preferences", description: "Embedded interactive maps held behind a placeholder until consent.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "NID", type: "cookie"}],
    requiresTagID: false,
    badgeText: "Map", badgeBg: "#e6f4ea", badgeColor: "#137333",
  },
];

function presetForService(service: Service): ConsentVendorPreset | undefined {
  return consentVendorPresets.find(p => p.kind === service.kind && (p.kind !== "custom" || p.id === service.id));
}

function validHttpsURL(raw: string): boolean {
  try {
    const u = new URL(raw);
    return u.protocol === "https:" && Boolean(u.hostname);
  } catch {
    return false;
  }
}

export function ConsentServiceCatalog({
  draft,
  announcements,
  onChange,
  onReview,
  disabled,
  gaEnabled,
  gaID,
  gaDirty,
  gaValid,
  gaPending,
  gaNotice,
  onGAChange,
  onGASave,
  onDismissGANotice,
  dismissLabel,
  providers,
  publicOrigin,
  onProviderSaved,
}: {
  draft: ConsentSettingsValue;
  announcements: boolean;
  onChange: (next: ConsentSettingsValue) => void;
  onReview: () => void;
  disabled: boolean;
  gaEnabled?: boolean;
  gaID?: string;
  gaDirty?: boolean;
  gaValid?: boolean;
  gaPending?: boolean;
  gaNotice?: {tone: "success" | "error"; text: string};
  onGAChange?: (enabled: boolean, id: string) => void;
  onGASave?: () => void;
  onDismissGANotice?: () => void;
  dismissLabel: string;
  providers?: Partial<Record<ProviderID, ProviderConnectionView>>;
  publicOrigin?: string;
  onProviderSaved?: (provider: ProviderConnectionView) => Promise<void>;
}) {
  const t = useMessages(consentWizardMessages);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [editingGA, setEditingGA] = useState(false);
  const [activePreset, setActivePreset] = useState<ConsentVendorPreset>();
  const [editingServiceID, setEditingServiceID] = useState<string>();
  const [tagInput, setTagInput] = useState("");
  const [destInput, setDestInput] = useState("");

  // Search & Performance wizard state
  const [activeSearchPreset, setActiveSearchPreset] = useState<SearchPerfPreset>();
  const [spSiteURL, setSpSiteURL] = useState("");
  const [spSecret, setSpSecret] = useState("");
  const [spSaving, setSpSaving] = useState(false);
  const [spNotice, setSpNotice] = useState<{tone: "success" | "error"; text: string}>();

  const hasGTM = draft.services.some(s => s.kind === "gtm");
  const gaActive = Boolean(gaEnabled && gaID);
  const ga4Delivery = draft.vendors?.google?.ga4_delivery ?? "direct";

  const googleConn = providers?.google;
  const microsoftConn = providers?.microsoft;
  const gscEnabled = Boolean(googleConn?.enabled && (googleConn.config.search_console_enabled || googleConn.config.search_console_site));
  const psiEnabled = Boolean(googleConn?.enabled && (googleConn.config.pagespeed_enabled || googleConn.has_secrets.pagespeed_api_key));
  const bingEnabled = Boolean(microsoftConn?.enabled && (microsoftConn.config.bing_enabled || microsoftConn.config.bing_site_url || microsoftConn.has_secrets.bing_api_key));

  const setGA4Delivery = (delivery: "direct" | "gtm") => {
    onChange({
      ...draft,
      vendors: {
        mode: draft.vendors?.mode ?? "basic",
        ...draft.vendors,
        google: {...draft.vendors?.google, ga4_delivery: delivery},
      },
    });
  };

  const openPreset = (preset: ConsentVendorPreset, existing?: Service) => {
    setActivePreset(preset);
    setActiveSearchPreset(undefined);
    setEditingServiceID(existing?.id);
    setTagInput(existing?.tag_id ?? "");
    setDestInput(existing?.destination ?? "");
    setPickerOpen(false);
    setEditingGA(false);
  };

  const openSearchPreset = (preset: SearchPerfPreset) => {
    setActiveSearchPreset(preset);
    setActivePreset(undefined);
    setEditingGA(false);
    setPickerOpen(false);
    setSpNotice(undefined);
    setSpSecret("");
    if (preset.id === "google_search_console") {
      setSpSiteURL(String(googleConn?.config.search_console_site ?? publicOrigin ?? ""));
    } else if (preset.id === "google_pagespeed") {
      setSpSiteURL(String(googleConn?.config.pagespeed_url ?? publicOrigin ?? ""));
    } else {
      setSpSiteURL(String(microsoftConn?.config.bing_site_url ?? publicOrigin ?? ""));
    }
  };

  const saveSearchPreset = async () => {
    if (!activeSearchPreset || spSaving) return;
    setSpSaving(true);
    setSpNotice(undefined);
    try {
      const target = activeSearchPreset.providerHub;
      const current = providers?.[target];
      const version = current?.version ?? 0;
      let provider: ProviderConnectionView;
      if (activeSearchPreset.id === "google_search_console") {
        provider = await saveProviderConnection("google", version, {
          enabled: true,
          config: {search_console_enabled: true, search_console_site: spSiteURL.trim()},
        });
      } else if (activeSearchPreset.id === "google_pagespeed") {
        provider = await saveProviderConnection("google", version, {
          enabled: true,
          config: {pagespeed_enabled: true, pagespeed_url: spSiteURL.trim()},
          ...(spSecret.trim() ? {secrets: {pagespeed_api_key: spSecret.trim()}} : {}),
        });
      } else {
        provider = await saveProviderConnection("microsoft", version, {
          enabled: true,
          config: {bing_enabled: true, bing_site_url: spSiteURL.trim()},
          ...(spSecret.trim() ? {secrets: {bing_api_key: spSecret.trim()}} : {}),
        });
      }
      setSpNotice({tone: "success", text: t("Integration saved.")});
      setActiveSearchPreset(undefined);
      await onProviderSaved?.(provider);
    } catch (problem) {
      setSpNotice({tone: "error", text: errorText(problem)});
    } finally {
      setSpSaving(false);
    }
  };

  const normalizeTag = (preset: ConsentVendorPreset, raw: string) => {
    const trimmed = raw.trim();
    if (preset.kind === "gtm" || preset.kind === "google_ads" || preset.kind === "tiktok_pixel") return trimmed.toUpperCase();
    if (
      preset.kind === "clarity" || preset.kind === "x_pixel" || preset.kind === "reddit_pixel" ||
      preset.kind === "snapchat_pixel" || preset.kind === "plausible" || preset.kind === "umami" ||
      preset.kind === "cloudflare_analytics"
    ) return trimmed.toLowerCase();
    return trimmed;
  };

  const normalizedTag = activePreset ? normalizeTag(activePreset, tagInput) : "";
  const trimmedDest = destInput.trim();
  const tagValid = !activePreset || !activePreset.requiresTagID || Boolean(activePreset.tagPattern?.test(normalizedTag));
  const destValid = !activePreset || !activePreset.destinationMode ||
    (activePreset.destinationMode === "optional" && trimmedDest === "") ||
    validHttpsURL(trimmedDest);

  const savePresetService = () => {
    if (!activePreset || !tagValid || !destValid) return;
    const existing = draft.services.find(s => s.id === editingServiceID);
    let serviceID = existing?.id ?? activePreset.id;
    for (let n = 2; !existing && draft.services.some(s => s.id === serviceID); n++) {
      serviceID = activePreset.id + "-" + n;
    }
    const nextService: Service = {
      id: serviceID,
      name: existing?.name || activePreset.name,
      description: existing?.description || activePreset.description,
      ...(existing?.descriptions ? {descriptions: existing.descriptions} : {}),
      provider: existing?.provider || activePreset.provider,
      category: existing?.category || activePreset.category,
      kind: activePreset.kind,
      ...(activePreset.requiresTagID ? {tag_id: normalizedTag} : {}),
      ...(trimmedDest ? {destination: trimmedDest} : {}),
      policy_url: existing?.policy_url || (activePreset.kind === "custom" && draft.notices.en?.privacy_url) || activePreset.policyURL,
      storage: existing?.storage?.length ? existing.storage : activePreset.storage,
      ...(existing?.processing ? {processing: existing.processing} : {}),
      ...(existing?.requires_authorization ? {requires_authorization: true} : {}),
    };
    const nextServices = existing
      ? draft.services.map(s => (s.id === serviceID ? nextService : s))
      : [...draft.services, nextService];
    onChange({...draft, services: nextServices});
    setActivePreset(undefined);
    setEditingServiceID(undefined);
    setTagInput("");
    setDestInput("");
  };

  const removeService = (id: string) => {
    onChange({...draft, services: draft.services.filter(s => s.id !== id)});
    if (editingServiceID === id) {
      setActivePreset(undefined);
      setEditingServiceID(undefined);
    }
  };

  const advanced = draft.vendors?.mode === "advanced";
  const existingKinds = new Set<string>(draft.services.map(s => s.kind));
  const categoryLabel = (cat: Category) => cat === "analytics" ? t("Analytics") : cat === "marketing" ? t("Advertising") : t("Embedded media");
  const isSearchAdded = (id: SearchPerfPreset["id"]) =>
    id === "google_search_console" ? gscEnabled : id === "google_pagespeed" ? psiEnabled : bingEnabled;

  return <div className="ps-consent-catalog">
    <p className="ps-muted">{advanced ? t("Advanced mode can load Google and Microsoft tags before visitors choose. Storage permissions follow the configured consent signals.") : t("Connect analytics, search consoles, advertising pixels, and embeds. Consent-gated services load only after visitors opt in.")}</p>

    {spNotice && <Notice tone={spNotice.tone} inline dismissLabel={dismissLabel} onDismiss={() => setSpNotice(undefined)}>{spNotice.text}</Notice>}

    <div className="ps-consent-service-grid">
      {onGAChange && <div className={`ps-consent-card ${gaActive ? "" : "is-off"}`}>
        <div className="ps-consent-card-top">
          <span className="ps-consent-logo" style={{background: "#fff3e0", color: "#e37400"}}>GA4</span>
          <div className="ps-consent-card-meta">
            <strong>{t("Google Analytics 4")}</strong>
            <span className="ps-consent-card-id" lang="en">{gaID || "G-…"}</span>
          </div>
          <span className={`ps-consent-chip ${gaActive ? "is-on" : "is-off"}`}>{gaActive ? t("Enabled") : t("Paused")}</span>
        </div>
        <div className="ps-consent-card-tags">
          <span className="ps-consent-chip">{t("Analytics")}</span>
          <span className="ps-consent-chip is-wait">{advanced ? t("Can load before a choice") : t("Loads only after consent")}</span>
        </div>
        <div className="ps-consent-card-actions">
          <button type="button" className="rc-button" disabled={disabled || gaPending} onClick={() => { setEditingGA(v => !v); setActivePreset(undefined); setActiveSearchPreset(undefined); setPickerOpen(false); }}>
            {t("Configure")}
          </button>
          {gaActive && <a className="rc-button" href={deskHref("analytics/google")}>{t("Dashboard")}</a>}
        </div>
      </div>}

      {draft.services.map(service => {
        const preset = presetForService(service);
        const isMedia = service.kind === "youtube" || service.kind === "google_maps" || service.kind === "iframe";
        const hub = preset?.providerHub;
        const paused = serviceRestricted(service, {sale: false, sharing: false, targeted_advertising: false, sensitive_data: false});
        return <div key={service.id} className={`ps-consent-card ${paused ? "is-off" : ""}`}>
          <div className="ps-consent-card-top">
            <span className="ps-consent-logo" style={{background: preset?.badgeBg ?? "#eef2ee", color: preset?.badgeColor ?? "#2f3d34"}}>
              {preset?.badgeText ?? service.kind.slice(0, 3).toUpperCase()}
            </span>
            <div className="ps-consent-card-meta">
              <strong>{service.name}</strong>
              <span className="ps-consent-card-id" lang="en">{service.tag_id || service.measurement_id || service.id}</span>
            </div>
            <span className={`ps-consent-chip ${paused ? "is-off" : "is-on"}`}>{paused ? t("Paused") : t("Enabled")}</span>
          </div>
          <div className="ps-consent-card-tags">
            <span className="ps-consent-chip">{categoryLabel(service.category)}</span>
            {paused
              ? <button type="button" className="ps-consent-chip is-wait" onClick={onReview}>{t("Banner texts, regions & advanced policy")}</button>
              : <span className="ps-consent-chip is-wait">{isMedia ? t("Placeholder until consent") : advanced && ["gtm", "ga4", "google_ads", "clarity", "uet"].includes(service.kind) ? t("Can load before a choice") : t("Loads only after consent")}</span>}
          </div>
          <div className="ps-consent-card-actions">
            {preset && <button type="button" className="rc-button" disabled={disabled} onClick={() => openPreset(preset, service)}>{t("Configure")}</button>}
            {hub && <a className="rc-button" href={deskHref(`analytics/${hub}`)}>{t("Dashboard")}</a>}
            <button type="button" className="rc-button" disabled={disabled} onClick={() => removeService(service.id)}>{t("Remove")}</button>
          </div>
        </div>;
      })}

      {searchPerfPresets.filter(sp => isSearchAdded(sp.id)).map(sp => {
        const subtitle = sp.id === "google_search_console"
          ? String(googleConn?.config.search_console_site ?? "")
          : sp.id === "google_pagespeed"
            ? String(googleConn?.config.pagespeed_url ?? publicOrigin ?? "")
            : String(microsoftConn?.config.bing_site_url ?? "");
        return <div key={sp.id} className="ps-consent-card">
          <div className="ps-consent-card-top">
            <span className="ps-consent-logo" style={{background: sp.badgeBg, color: sp.badgeColor}}>{sp.badgeText}</span>
            <div className="ps-consent-card-meta">
              <strong>{sp.name}</strong>
              <span className="ps-consent-card-id" lang="en">{subtitle || sp.provider}</span>
            </div>
            <span className="ps-consent-chip is-on">{t("Connected")}</span>
          </div>
          <div className="ps-consent-card-tags">
            <span className="ps-consent-chip">{t("Search & Performance")}</span>
            <span className="ps-consent-chip">{t("Server API — no visitor script")}</span>
          </div>
          <div className="ps-consent-card-actions">
            <button type="button" className="rc-button" disabled={disabled} onClick={() => openSearchPreset(sp)}>{t("Configure")}</button>
            <a className="rc-button" href={deskHref(`analytics/${sp.providerHub}`)}>{t("Dashboard")}</a>
          </div>
        </div>;
      })}

      <button type="button" className="ps-consent-add-card" disabled={disabled} onClick={() => { setPickerOpen(v => !v); setActivePreset(undefined); setActiveSearchPreset(undefined); setEditingGA(false); }}>
        <strong>+ {t("Add service")}</strong>
        <span>{t("Analytics, search consoles, ad pixels, or embeds")}</span>
      </button>
    </div>

    {editingGA && onGAChange && onGASave && <div className="ps-consent-drawer">
      <div className="ps-consent-drawer-head">
        <strong>{t("Google Analytics 4")}</strong>
        <button type="button" className="rc-button" onClick={() => setEditingGA(false)}>{t("Close")}</button>
      </div>
      {gaNotice && <Notice tone={gaNotice.tone} inline dismissLabel={dismissLabel} onDismiss={onDismissGANotice}>{gaNotice.text}</Notice>}
      <FormTable>
        <FormTableRow label={t("Google Analytics 4")}>
          {control => <label className="ps-an-switch">
            <input {...control} type="checkbox" className="form-check-input" checked={Boolean(gaEnabled)} disabled={gaPending}
              onChange={e => onGAChange(e.target.checked, gaID ?? "")}/>
            <span>{t("Enable Google Analytics on eligible public pages")}</span>
          </label>}
        </FormTableRow>
        <FormTableRow label={t("Measurement ID")} description="G-XXXXXXXXXX">
          {control => <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false} maxLength={34}
            placeholder="G-XXXXXXXXXX" value={gaID ?? ""} disabled={gaPending}
            onChange={e => onGAChange(Boolean(gaEnabled), e.target.value)}/>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="button" className="ps-primary btn btn-primary" disabled={!gaDirty || !gaValid || gaPending} onClick={onGASave}>
          {t("Save Google Analytics")}
        </button>
        <button type="button" className="rc-button" onClick={() => setEditingGA(false)}>{t("Cancel")}</button>
      </FormActions>
    </div>}

    {gaActive && hasGTM && <div className="ps-consent-gtm-choice">
      <strong>{t("GA4 and Google Tag Manager are both enabled. How should GA4 load?")}</strong>
      <div className="ps-consent-choice-grid">
        <label className={`ps-consent-choice-card ${ga4Delivery === "gtm" ? "is-selected" : ""}`}>
          <input type="radio" name="ps-ga4-delivery" checked={ga4Delivery === "gtm"} disabled={disabled} onChange={() => setGA4Delivery("gtm")}/>
          <div>
            <strong>{t("Through Tag Manager")}</strong>
            <p>{t("GA4 is configured inside your GTM container. Pressprout does not load a second GA4 script.")}</p>
          </div>
        </label>
        <label className={`ps-consent-choice-card ${ga4Delivery === "direct" ? "is-selected" : ""}`}>
          <input type="radio" name="ps-ga4-delivery" checked={ga4Delivery === "direct"} disabled={disabled} onChange={() => setGA4Delivery("direct")}/>
          <div>
            <strong>{t("Directly")}</strong>
            <p>{t("Pressprout loads GA4 directly with the Measurement ID above. Do not add a duplicate GA4 tag in GTM.")}</p>
          </div>
        </label>
      </div>
    </div>}

    {pickerOpen && <div className="ps-consent-drawer">
      <div className="ps-consent-drawer-head">
        <strong>{t("Choose a service to add")}</strong>
        <button type="button" className="rc-button" onClick={() => setPickerOpen(false)}>{t("Close")}</button>
      </div>

      <div className="ps-consent-picker-group">
        <div className="ps-consent-picker-heading">{t("Search & Performance")}</div>
        <div className="ps-consent-picker-grid">
          {searchPerfPresets.map(sp => {
            const added = isSearchAdded(sp.id);
            return <button key={sp.id} type="button" className={`ps-consent-pick ${added ? "is-added" : ""}`}
              disabled={disabled} onClick={() => openSearchPreset(sp)}>
              <span className="ps-consent-logo" style={{background: sp.badgeBg, color: sp.badgeColor}}>{sp.badgeText}</span>
              <span className="ps-consent-pick-text">
                <strong>{sp.name}</strong>
                <small>{added ? t("Connected") : sp.provider}</small>
              </span>
            </button>;
          })}
        </div>
      </div>

      {(["analytics", "advertising", "media"] as const).map(group => {
        const items = consentVendorPresets.filter(p => p.group === group && (p.kind !== "custom" || announcements));
        const title = group === "analytics" ? t("Analytics & UX") : group === "advertising" ? t("Advertising & Social") : t("Embedded media");
        return <div key={group} className="ps-consent-picker-group">
          <div className="ps-consent-picker-heading">{title}</div>
          <div className="ps-consent-picker-grid">
            {items.map(item => {
              const alreadyAdded = item.kind === "custom" ? draft.services.some(s => s.id === item.id) : existingKinds.has(item.kind);
              return <button key={item.kind} type="button" className={`ps-consent-pick ${alreadyAdded ? "is-added" : ""}`}
                disabled={disabled || alreadyAdded} onClick={() => openPreset(item)}>
                <span className="ps-consent-logo" style={{background: item.badgeBg, color: item.badgeColor}}>{item.badgeText}</span>
                <span className="ps-consent-pick-text">
                  <strong>{item.kind === "custom" ? t("Announcement analytics") : item.name}</strong>
                  <small>{alreadyAdded ? t("Added") : item.provider}</small>
                </span>
              </button>;
            })}
          </div>
        </div>;
      })}
    </div>}

    {activeSearchPreset && <div className="ps-consent-drawer">
      <div className="ps-consent-drawer-head">
        <div className="ps-consent-drawer-title">
          <span className="ps-consent-logo" style={{background: activeSearchPreset.badgeBg, color: activeSearchPreset.badgeColor}}>
            {activeSearchPreset.badgeText}
          </span>
          <div>
            <strong>{activeSearchPreset.name}</strong>
            <p className="ps-muted">{activeSearchPreset.description}</p>
          </div>
        </div>
        <button type="button" className="rc-button" onClick={() => setActiveSearchPreset(undefined)}>{t("Cancel")}</button>
      </div>
      <FormTable>
        <FormTableRow label={t("Site URL")}>
          {control => <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false}
            placeholder={publicOrigin || "https://example.com/"} value={spSiteURL} disabled={spSaving}
            onChange={e => setSpSiteURL(e.target.value)}/>}
        </FormTableRow>
        {activeSearchPreset.id !== "google_search_console" && <FormTableRow
          label={activeSearchPreset.id === "bing_webmaster" ? t("Bing Webmaster API key") : t("API key (optional)")}>
          {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password"
            value={spSecret} disabled={spSaving} onChange={e => setSpSecret(e.target.value)}/>}
        </FormTableRow>}
      </FormTable>
      {activeSearchPreset.id === "google_search_console" && <p className="ps-muted">{t("Open provider dashboard to finish OAuth or Service Account connection.")}</p>}
      <FormActions>
        <button type="button" className="ps-primary btn btn-primary" disabled={spSaving || !spSiteURL.trim()} onClick={() => void saveSearchPreset()}>
          {t("Save integration")}
        </button>
        <a className="rc-button" href={deskHref(`analytics/${activeSearchPreset.providerHub}`)}>{t("Dashboard")}</a>
        <button type="button" className="rc-button" onClick={() => setActiveSearchPreset(undefined)}>{t("Cancel")}</button>
      </FormActions>
    </div>}

    {activePreset && <div className="ps-consent-drawer">
      <div className="ps-consent-drawer-head">
        <div className="ps-consent-drawer-title">
          <span className="ps-consent-logo" style={{background: activePreset.badgeBg, color: activePreset.badgeColor}}>{activePreset.badgeText}</span>
          <div>
            <strong>{activePreset.name}</strong>
            <p className="ps-muted">{activePreset.description}</p>
          </div>
        </div>
        <button type="button" className="rc-button" onClick={() => { setActivePreset(undefined); setEditingServiceID(undefined); }}>{t("Cancel")}</button>
      </div>
      {activePreset.requiresTagID || activePreset.destinationMode
        ? <FormTable>
          {activePreset.requiresTagID && <FormTableRow label={activePreset.tagLabel ?? t("Service ID")} description={activePreset.tagHelp}>
            {control => <div>
              <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false}
                placeholder={activePreset.tagPlaceholder} value={tagInput} disabled={disabled}
                onChange={e => setTagInput(e.target.value)}/>
              {tagInput.trim() && !tagValid && <p className="ps-consent-field-error">
                {t("Invalid ID format. Expected: {example}", {example: activePreset.tagPlaceholder ?? ""})}
              </p>}
            </div>}
          </FormTableRow>}
          {activePreset.destinationMode && <FormTableRow label={activePreset.destinationLabel ?? t("Instance or script URL")} description={activePreset.destinationHelp}>
            {control => <div>
              <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false}
                placeholder={activePreset.destinationPlaceholder} value={destInput} disabled={disabled}
                onChange={e => setDestInput(e.target.value)}/>
              {trimmedDest && !destValid && <p className="ps-consent-field-error">{t("Enter a valid https:// URL.")}</p>}
            </div>}
          </FormTableRow>}
        </FormTable>
        : activePreset.kind !== "custom" && <p className="ps-muted">{t("No ID required — embeds show a privacy placeholder until the visitor consents.")}</p>}
      <FormActions>
        <button type="button" className="ps-primary btn btn-primary" disabled={disabled || !tagValid || !destValid} onClick={savePresetService}>
          {editingServiceID ? t("Update service") : t("Add to site")}
        </button>
        <button type="button" className="rc-button" onClick={() => { setActivePreset(undefined); setEditingServiceID(undefined); }}>{t("Cancel")}</button>
      </FormActions>
    </div>}
  </div>;
}
