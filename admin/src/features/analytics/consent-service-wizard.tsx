import {useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import type {Category, Service, ServiceKind, StorageDeclaration} from "@rcooler/consent";
import type {ConsentSettingsValue} from "@rcooler/consent-react";
import {useMessages} from "../../desk-language";
import {consentWizardMessages} from "./consent-wizard-messages";

export interface ConsentVendorPreset {
  kind: Exclude<ServiceKind, "ga4" | "iframe" | "script" | "custom">;
  group: "analytics" | "advertising" | "media";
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
  badgeText: string;
  badgeBg: string;
  badgeColor: string;
}

export const consentVendorPresets: readonly ConsentVendorPreset[] = [
  {
    kind: "gtm", group: "analytics", id: "gtm", name: "Google Tag Manager", provider: "Google LLC",
    category: "analytics", description: "Loads site tags according to Google Consent Mode signals.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "_ga", type: "cookie"}],
    requiresTagID: true, tagLabel: "Container ID", tagPlaceholder: "GTM-XXXXXXX", tagPattern: /^GTM-[A-Z0-9]{4,16}$/,
    tagHelp: "Find your Container ID (starts with GTM-) in the top bar of your Google Tag Manager workspace.",
    badgeText: "GTM", badgeBg: "#e8f0fe", badgeColor: "#1a73e8",
  },
  {
    kind: "clarity", group: "analytics", id: "clarity", name: "Microsoft Clarity", provider: "Microsoft Corporation",
    category: "analytics", description: "Session heatmaps and behavioral analytics via Clarity Consent API v2.",
    policyURL: "https://privacy.microsoft.com/privacystatement",
    storage: [{name: "_clck", type: "cookie"}, {name: "_clsk", type: "cookie"}],
    requiresTagID: true, tagLabel: "Project ID", tagPlaceholder: "k2m9x7q1ab", tagPattern: /^[a-z0-9]{4,32}$/,
    tagHelp: "Find your lowercase Project ID in Microsoft Clarity › Settings › Overview.",
    badgeText: "CL", badgeBg: "#e6f4fb", badgeColor: "#0a7ab8",
  },
  {
    kind: "google_ads", group: "advertising", id: "google-ads", name: "Google Ads", provider: "Google LLC",
    category: "marketing", description: "Conversion measurement and remarketing via Google Consent Mode.",
    policyURL: "https://policies.google.com/privacy",
    storage: [{name: "_gcl_aw", type: "cookie"}],
    requiresTagID: true, tagLabel: "Conversion ID", tagPlaceholder: "AW-123456789", tagPattern: /^AW-[0-9]{5,20}$/,
    tagHelp: "Find your Conversion ID (starts with AW-) in Google Ads › Goals › Conversions.",
    badgeText: "Ads", badgeBg: "#fef7e0", badgeColor: "#b06000",
  },
  {
    kind: "uet", group: "advertising", id: "microsoft-uet", name: "Microsoft Advertising UET", provider: "Microsoft Corporation",
    category: "marketing", description: "Microsoft Advertising Universal Event Tracking with UET consent mode.",
    policyURL: "https://privacy.microsoft.com/privacystatement",
    storage: [{name: "_uetvid", type: "cookie"}, {name: "_uetsid", type: "cookie"}],
    requiresTagID: true, tagLabel: "UET Tag ID", tagPlaceholder: "12345678", tagPattern: /^[0-9]{4,20}$/,
    tagHelp: "Find your numeric UET Tag ID in Microsoft Advertising › Tools › UET tags.",
    badgeText: "UET", badgeBg: "#e8f5e9", badgeColor: "#1b5e20",
  },
  {
    kind: "meta_pixel", group: "advertising", id: "meta-pixel", name: "Meta Pixel", provider: "Meta Platforms, Inc.",
    category: "marketing", description: "Measures conversions and ad performance after marketing consent.",
    policyURL: "https://www.facebook.com/privacy/policy/",
    storage: [{name: "_fbp", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "123456789012345", tagPattern: /^[0-9]{5,20}$/,
    tagHelp: "Find your numeric Dataset / Pixel ID in Meta Events Manager › Data Sources › Settings.",
    badgeText: "Meta", badgeBg: "#e7f3ff", badgeColor: "#1877f2",
  },
  {
    kind: "tiktok_pixel", group: "advertising", id: "tiktok-pixel", name: "TikTok Pixel", provider: "TikTok Ltd.",
    category: "marketing", description: "Measures ad conversions after marketing consent.",
    policyURL: "https://www.tiktok.com/legal/privacy-policy",
    storage: [{name: "_ttp", type: "cookie"}],
    requiresTagID: true, tagLabel: "Pixel ID", tagPlaceholder: "C1234567890ABCDEF", tagPattern: /^[A-Z0-9]{10,40}$/,
    tagHelp: "Find your uppercase Pixel ID in TikTok Ads Manager › Tools › Events › Web Events.",
    badgeText: "TT", badgeBg: "#f3e8ff", badgeColor: "#6b21a8",
  },
  {
    kind: "linkedin_insight", group: "advertising", id: "linkedin-insight", name: "LinkedIn Insight Tag", provider: "LinkedIn Corporation",
    category: "marketing", description: "Tracks website conversions and audiences after marketing consent.",
    policyURL: "https://www.linkedin.com/legal/privacy-policy",
    storage: [{name: "li_gc", type: "cookie"}],
    requiresTagID: true, tagLabel: "Partner ID", tagPlaceholder: "1234567", tagPattern: /^[0-9]{3,12}$/,
    tagHelp: "Find your numeric Partner ID in LinkedIn Campaign Manager › Analyze › Insight Tag.",
    badgeText: "in", badgeBg: "#e8f1f8", badgeColor: "#0a66c2",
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

function presetForKind(kind: ServiceKind): ConsentVendorPreset | undefined {
  return consentVendorPresets.find(p => p.kind === kind);
}

export function ConsentServiceCatalog({
  draft,
  onChange,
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
}: {
  draft: ConsentSettingsValue;
  onChange: (next: ConsentSettingsValue) => void;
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
}) {
  const t = useMessages(consentWizardMessages);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [editingGA, setEditingGA] = useState(false);
  const [activePreset, setActivePreset] = useState<ConsentVendorPreset>();
  const [editingServiceID, setEditingServiceID] = useState<string>();
  const [tagInput, setTagInput] = useState("");

  const hasGTM = draft.services.some(s => s.kind === "gtm");
  const gaActive = Boolean(gaEnabled && gaID);
  const ga4Delivery = draft.vendors?.google?.ga4_delivery ?? "direct";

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
    setEditingServiceID(existing?.id);
    setTagInput(existing?.tag_id ?? "");
    setPickerOpen(false);
    setEditingGA(false);
  };

  const normalizeTag = (preset: ConsentVendorPreset, raw: string) => {
    const trimmed = raw.trim();
    if (preset.kind === "gtm" || preset.kind === "google_ads" || preset.kind === "tiktok_pixel") return trimmed.toUpperCase();
    if (preset.kind === "clarity") return trimmed.toLowerCase();
    return trimmed;
  };

  const normalizedTag = activePreset ? normalizeTag(activePreset, tagInput) : "";
  const tagValid = !activePreset || !activePreset.requiresTagID || Boolean(activePreset.tagPattern?.test(normalizedTag));

  const savePresetService = () => {
    if (!activePreset || !tagValid) return;
    const serviceID = editingServiceID ?? activePreset.id;
    const existing = draft.services.find(s => s.id === serviceID);
    const nextService: Service = {
      id: serviceID,
      name: existing?.name || activePreset.name,
      description: existing?.description || activePreset.description,
      provider: existing?.provider || activePreset.provider,
      category: existing?.category || activePreset.category,
      kind: activePreset.kind,
      ...(activePreset.requiresTagID ? {tag_id: normalizedTag} : {}),
      policy_url: existing?.policy_url || activePreset.policyURL,
      storage: existing?.storage?.length ? existing.storage : activePreset.storage,
      ...(existing?.processing ? {processing: existing.processing} : {}),
    };
    const nextServices = existing
      ? draft.services.map(s => (s.id === serviceID ? nextService : s))
      : [...draft.services, nextService];
    onChange({...draft, services: nextServices});
    setActivePreset(undefined);
    setEditingServiceID(undefined);
    setTagInput("");
  };

  const removeService = (id: string) => {
    onChange({...draft, services: draft.services.filter(s => s.id !== id)});
    if (editingServiceID === id) {
      setActivePreset(undefined);
      setEditingServiceID(undefined);
    }
  };

  const existingKinds = new Set(draft.services.map(s => s.kind));
  const categoryLabel = (cat: Category) => cat === "analytics" ? t("Analytics") : cat === "marketing" ? t("Advertising") : t("Embedded media");

  return <div className="ps-consent-catalog">
    <p className="ps-muted">{t("Each optional service loads only after the visitor consents to its category.")}</p>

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
          <span className="ps-consent-chip is-wait">{t("Loads only after consent")}</span>
        </div>
        <div className="ps-consent-card-actions">
          <button type="button" className="rc-button" disabled={disabled || gaPending} onClick={() => { setEditingGA(v => !v); setActivePreset(undefined); setPickerOpen(false); }}>
            {t("Configure")}
          </button>
        </div>
      </div>}

      {draft.services.map(service => {
        const preset = presetForKind(service.kind);
        const isMedia = service.kind === "youtube" || service.kind === "google_maps" || service.kind === "iframe";
        return <div key={service.id} className="ps-consent-card">
          <div className="ps-consent-card-top">
            <span className="ps-consent-logo" style={{background: preset?.badgeBg ?? "#eef2ee", color: preset?.badgeColor ?? "#2f3d34"}}>
              {preset?.badgeText ?? service.kind.slice(0, 3).toUpperCase()}
            </span>
            <div className="ps-consent-card-meta">
              <strong>{service.name}</strong>
              <span className="ps-consent-card-id" lang="en">{service.tag_id || service.measurement_id || service.id}</span>
            </div>
            <span className="ps-consent-chip is-on">{t("Enabled")}</span>
          </div>
          <div className="ps-consent-card-tags">
            <span className="ps-consent-chip">{categoryLabel(service.category)}</span>
            <span className="ps-consent-chip is-wait">{isMedia ? t("Placeholder until consent") : t("Loads only after consent")}</span>
          </div>
          <div className="ps-consent-card-actions">
            {preset && <button type="button" className="rc-button" disabled={disabled} onClick={() => openPreset(preset, service)}>{t("Configure")}</button>}
            <button type="button" className="rc-button" disabled={disabled} onClick={() => removeService(service.id)}>{t("Remove")}</button>
          </div>
        </div>;
      })}

      <button type="button" className="ps-consent-add-card" disabled={disabled} onClick={() => { setPickerOpen(v => !v); setActivePreset(undefined); setEditingGA(false); }}>
        <strong>+ {t("Add service")}</strong>
        <span>{t("Analytics, advertising, video, maps, or custom")}</span>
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
      {(["analytics", "advertising", "media"] as const).map(group => {
        const items = consentVendorPresets.filter(p => p.group === group);
        const title = group === "analytics" ? t("Analytics") : group === "advertising" ? t("Advertising") : t("Embedded media");
        return <div key={group} className="ps-consent-picker-group">
          <div className="ps-consent-picker-heading">{title}</div>
          <div className="ps-consent-picker-grid">
            {items.map(item => {
              const alreadyAdded = existingKinds.has(item.kind);
              return <button key={item.kind} type="button" className={`ps-consent-pick ${alreadyAdded ? "is-added" : ""}`}
                disabled={disabled || alreadyAdded} onClick={() => openPreset(item)}>
                <span className="ps-consent-logo" style={{background: item.badgeBg, color: item.badgeColor}}>{item.badgeText}</span>
                <span className="ps-consent-pick-text">
                  <strong>{item.name}</strong>
                  <small>{alreadyAdded ? t("Added") : item.provider}</small>
                </span>
              </button>;
            })}
          </div>
        </div>;
      })}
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
      {activePreset.requiresTagID
        ? <FormTable>
          <FormTableRow label={activePreset.tagLabel ?? t("Service ID")} description={activePreset.tagHelp}>
            {control => <div>
              <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false}
                placeholder={activePreset.tagPlaceholder} value={tagInput} disabled={disabled}
                onChange={e => setTagInput(e.target.value)}/>
              {tagInput.trim() && !tagValid && <p className="ps-consent-field-error">
                {t("Invalid ID format. Expected: {example}", {example: activePreset.tagPlaceholder ?? ""})}
              </p>}
            </div>}
          </FormTableRow>
        </FormTable>
        : <p className="ps-muted">{t("No ID required — embeds show a privacy placeholder until the visitor consents.")}</p>}
      <FormActions>
        <button type="button" className="ps-primary btn btn-primary" disabled={disabled || !tagValid} onClick={savePresetService}>
          {editingServiceID ? t("Update service") : t("Add to site")}
        </button>
        <button type="button" className="rc-button" onClick={() => { setActivePreset(undefined); setEditingServiceID(undefined); }}>{t("Cancel")}</button>
      </FormActions>
    </div>}
  </div>;
}
