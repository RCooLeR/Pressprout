// Three-step SEO Quick-Start Wizard mounted inside the SEO Dashboard so site managers can
// populate missing title patterns, default meta description, and organization publisher schema
// in one guided flow with a live search snippet preview.
import {useState} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {JSONInteger} from "../../api";
import {DeskIcon} from "../../desk-icons";
import {useMessages} from "../../desk-language";
import {applyPattern, byteLength, defaultTitleSeparator, limits, siteSEORequest, titleSeparators} from "./seo-api";
import type {SiteSEO} from "./seo-api";
import {seoMessages} from "./seo-messages";

export function SEOQuickStartWizard({settings, version, origin, onSaved, onClose}: {
  settings: SiteSEO;
  version: JSONInteger;
  origin: string;
  onSaved: () => void;
  onClose: () => void;
}) {
  const t = useMessages(seoMessages);
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [titlePattern, setTitlePattern] = useState(settings.title_pattern || "{title} {sep} {site}");
  const [separator, setSeparator] = useState(settings.title_separator || "");
  const [description, setDescription] = useState(settings.description || "");
  const [orgName, setOrgName] = useState(settings.organization_name || "");
  const [orgURL, setOrgURL] = useState(settings.organization_url || origin || "");
  const [xHandle, setXHandle] = useState(settings.x_username || "");
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState("");

  const sampleTitle = t("Planting a rain garden");
  const sampleSite = orgName.trim() || t("Garden Commons");
  const previewTitle = applyPattern(titlePattern || "{title} {sep} {site}", sampleTitle, sampleSite, separator);
  const previewURL = (orgURL.trim() || origin || "https://example.org").replace(/\/$/, "") + "/planting-a-rain-garden";

  const save = async () => {
    if (saving) return;
    setSaving(true);
    setProblem("");
    try {
      const next: SiteSEO = {
        ...settings,
        title_pattern: titlePattern.trim() || undefined,
        title_separator: separator.trim() || undefined,
        description: description.trim() || undefined,
        organization_name: orgName.trim() || undefined,
        organization_url: orgURL.trim() || undefined,
        x_username: xHandle.trim().replace(/^@/, "") || undefined,
      };
      const controller = new AbortController();
      await siteSEORequest("PUT", next, version, controller.signal);
      onSaved();
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <section className="ps-wizard" aria-label={t("Quick setup wizard")}>
    <div className="ps-wizard-head">
      <h2 className="ps-inline-icon-heading"><DeskIcon name="wand" size={18}/><span>{t("Quick setup wizard")}</span></h2>
      <button type="button" className="rc-button" disabled={saving} onClick={onClose}>{t("Close wizard")}</button>
    </div>
    <p className="ps-seo-note">{t("Set your site-wide search title pattern, default description, and publisher schema in three quick steps.")}</p>
    {problem && <Notice tone="error"><span lang="en">{problem}</span></Notice>}

    <ol className="ps-wizard-steps" aria-label={t("Quick setup wizard")}>
      {([
        [1, t("1. Titles")],
        [2, t("2. Description")],
        [3, t("3. Organization")],
      ] as const).map(([id, label]) => <li key={id}>
        <button type="button" className={`ps-wizard-step${step === id ? " is-active" : step > id ? " is-done" : ""}`}
          aria-current={step === id ? "step" : undefined} disabled={saving} onClick={() => setStep(id)}>
          <span>{label}</span>
        </button>
      </li>)}
    </ol>

    <div className="ps-wizard-serp" aria-label={t("Search result preview")}>
      <span className="ps-wizard-serp-url">{previewURL}</span>
      <span className="ps-wizard-serp-title">{previewTitle}</span>
      <p className="ps-wizard-serp-desc">{description.trim() || t("No default search description yet.")}</p>
    </div>

    <form onSubmit={event => {
      event.preventDefault();
      if (step < 3) setStep((step + 1) as 2 | 3);
      else void save();
    }}>
      {step === 1 && <FormTable>
        <FormTableRow label={t("Title pattern")} description={t("{used} of {limit} bytes", {used: byteLength(titlePattern), limit: limits.title})}>
          {control => <input {...control} className="form-control ps-seo-text" value={titlePattern} disabled={saving}
            placeholder="{title} {sep} {site}" onChange={event => setTitlePattern(event.target.value)}/>}
        </FormTableRow>
        <FormTableRow label={t("Separator")} group>
          {() => <div className="ps-seo-separators" role="radiogroup">
            {titleSeparators.map(option => <label key={option} className="ps-seo-separator">
              <input type="radio" name="ps-seo-wizard-sep" checked={(separator || defaultTitleSeparator) === option} disabled={saving}
                onChange={() => setSeparator(option === defaultTitleSeparator ? "" : option)}/>
              <span>{option}</span>
            </label>)}
          </div>}
        </FormTableRow>
      </FormTable>}

      {step === 2 && <FormTable>
        <FormTableRow label={t("Default search description")}
          description={t("{used} of {limit} bytes", {used: byteLength(description), limit: limits.description})}>
          {control => <textarea {...control} className="form-control ps-seo-text" rows={3} value={description} disabled={saving}
            onChange={event => setDescription(event.target.value)}/>}
        </FormTableRow>
      </FormTable>}

      {step === 3 && <FormTable>
        <FormTableRow label={t("Organization name")}>
          {control => <input {...control} className="form-control ps-seo-text" value={orgName} disabled={saving}
            onChange={event => setOrgName(event.target.value)}/>}
        </FormTableRow>
        <FormTableRow label={t("Organization address")}>
          {control => <input {...control} className="form-control ps-seo-text" type="url" lang="en" value={orgURL} disabled={saving}
            placeholder="https://example.org" onChange={event => setOrgURL(event.target.value)}/>}
        </FormTableRow>
        <FormTableRow label={t("X username")}>
          {control => <div className="ps-seo-prefix">
            <span aria-hidden="true">@</span>
            <input {...control} className="form-control" lang="en" value={xHandle} disabled={saving}
              onChange={event => setXHandle(event.target.value)}/>
          </div>}
        </FormTableRow>
      </FormTable>}

      <div className="ps-wizard-actions">
        {step > 1 && <button type="button" className="rc-button" disabled={saving} onClick={() => setStep((step - 1) as 1 | 2)}>{t("Back")}</button>}
        {step < 3
          ? <button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t("Next step")}</button>
          : <button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t("Save SEO defaults")}</button>}
      </div>
    </form>
  </section>;
}
