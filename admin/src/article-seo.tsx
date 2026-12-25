import {Tabs} from "@rcooler/react-ui";
import {useId, useMemo, useState} from "react";
import type {ReactNode} from "react";
import {writeJSON, type Session} from "./api";
import {DestinationSearch} from "./features/settings/destination-search";
import {applyPattern} from "./features/seo/seo-api";
import {readBlockDocument} from "./blocks";
import {blockMessages} from "./block-messages";
import {useDeskLanguage, useMessages} from "./desk-language";
import {primaryPhrases, SEOFocusPanel, useSEOFocus} from "./seo-focus";
import {focusDocument} from "./seo-focus-values";
import {defineMessages} from "./desk-language-packs";
import {bodyImageAlts, extractCustomFieldText, seoCheckGroups, seoChecks, seoLimits} from "./features/editor/seo-checks";
import type {SEOAnalysis, SEOCheckGroup, SEOCheckState} from "./features/editor/seo-checks";
import {seoCheckMessages} from "./features/editor/seo-check-messages";

const messages = defineMessages("article-seo", [
  "SEO",
  "Only accounts with the SEO capability change these fields.",
  "General",
  "Social",
  "Advanced",
  "Canonical page",
  "Use this page",
  "Search preview",
  "Suggested snippet from article text",
  "Social preview",
  "Untitled article",
  "Preview width",
  "Desktop",
  "Mobile",
  "{count} / {limit} characters",
  "Use at most {limit} characters.",
], [blockMessages]);
const views = ["General", "Social", "Advanced"] as const;
type View = typeof views[number];
type Draft = {title: string; slug: string; body: string; locale: string; values?: string};
const textFields = [
  {key:"title", label:"Search title", view:"General", limit:256, meter:seoLimits.title},
  {key:"description", label:"Search description", view:"General", limit:512, meter:seoLimits.description},
  {key:"social_title", label:"Social title", view:"Social", limit:256},
  {key:"social_description", label:"Social description", view:"Social", limit:512},
  {key:"twitter_title", label:"Twitter title", view:"Social", limit:256},
  {key:"twitter_description", label:"Twitter description", view:"Social", limit:512},
] as const;
const directives = [
  ["noindex", "Exclude this translation from search indexes and the sitemap"],
  ["nofollow", "Prevent crawlers from following links"],
  ["noarchive", "Hide cached copies"],
  ["nosnippet", "Hide search snippets"],
  ["noimageindex", "Exclude images from search indexes"],
  ["notranslate", "Disable translation offers"],
] as const;
const numberFields = [
  ["max_snippet", "Maximum snippet length"],
  ["max_video_preview", "Maximum video preview (seconds)"],
] as const;
const form = "article-draft-form";
const string = (value: unknown) => typeof value === "string" ? value : "";
const groupLabels: Record<SEOCheckGroup, "Basic SEO" | "Additional" | "Title readability" | "Content readability"> =
  {basic:"Basic SEO", additional:"Additional", title:"Title readability", readability:"Content readability"};
const stateLabels: Record<SEOCheckState, "Passed" | "Needs improvement" | "Failed"> = {pass:"Passed", improve:"Needs improvement", fail:"Failed"};

/** Text as a search result shows it: cut at a word near the limit, with an ellipsis. */
function clip(text: string, limit: number) {
  const characters = Array.from(text.trim());
  if (characters.length <= limit) return characters.join("");
  const cut = characters.slice(0, limit).join("");
  const space = cut.lastIndexOf(" ");
  return (space > limit * 0.6 ? cut.slice(0, space) : cut) + "…";
}

function CheckIcon({state, label}: {state: SEOCheckState; label: string}) {
  return <svg className="ps-seo-check-icon" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2.4"
    strokeLinecap="round" strokeLinejoin="round" role="img" aria-label={label}>
    {state === "pass" ? <path d="M5 12l5 5 9-10"/> : state === "improve" ? <path d="M12 7v6M12 17h.01"/> : <path d="M6 6l12 12M18 6L6 18"/>}
  </svg>;
}

function SEOChecks({analysis, validDraft}: {analysis: SEOAnalysis; validDraft: boolean}) {
  const c = useMessages(seoCheckMessages);
  const {locale} = useDeskLanguage();
  const number = new Intl.NumberFormat(locale, {maximumFractionDigits:1});
  return <section className="ps-seo-checks" aria-label={c("SEO checks")}>
    <p className="ps-muted">{c("The checks use the current draft and update as you type.")}</p>
    {!validDraft && <p role="status">{c("Fix the draft JSON to check the text.")}</p>}
    {seoCheckGroups.map(group => {
      const checks = analysis.checks.filter(check => check.group === group);
      if (!checks.length) return null;
      const failed = checks.filter(check => check.state === "fail").length;
      const improve = checks.filter(check => check.state === "improve").length;
      return <details key={group} className={`ps-seo-check-group ps-seo-group-${group}`} open={failed + improve > 0 || undefined}>
        <summary><span>{c(groupLabels[group])}</span>
          <span className={`ps-seo-count-badge ${failed ? "is-fail" : improve ? "is-improve" : "is-pass"}`}>
            {failed ? c("Errors: {count}", {count:number.format(failed)}) : improve ? c("To improve: {count}", {count:number.format(improve)}) : c("All good")}
          </span>
        </summary>
        <ul>{checks.map(check => <li key={check.id} className={`is-${check.state}`} data-seo-check={check.id}>
          <CheckIcon state={check.state} label={c(stateLabels[check.state])}/>
          <span>{c(check.message, check.values && Object.fromEntries(Object.entries(check.values).map(([key, value]) => [key, number.format(value)])))}</span>
        </li>)}</ul>
      </details>;
    })}
  </section>;
}

/**
 * The SEO box, in the familiar plugin layout: the search snippet with its fields and length
 * meters, the focus phrases, the checks and readability; social and robots settings on their
 * own tabs. The score goes in the box header (`badge`).
 */
export function useSEOBox({draft, defaults, typeKey, articleID, path, origin, disabled, readOnlySEO, focusEditable, sectionOnly, onChange, onReveal}: {
  draft: Draft; defaults?: Session["seo_preview"]; typeKey?: string; articleID?: string; path?: string; origin?: string; disabled: boolean;
  /** The account edits the article but not its SEO fields, which the box then explains. */
  readOnlySEO?: boolean;
  focusEditable: boolean; sectionOnly?: boolean; onChange: (body: string) => void;
  /** Opens the box, so a control inside it can report a problem. */
  onReveal: () => void;
}): {available: boolean; badge?: ReactNode; body: ReactNode} {
  const t = useMessages(messages);
  const c = useMessages(seoCheckMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const [view, setView] = useState<View>("General");
  const [device, setDevice] = useState<"desktop" | "mobile">("desktop");
  const meterID = useId();
  const [canonicalChoice, setCanonicalChoice] = useState<{id: string; label: string}>();
  const {doc} = useMemo(() => readBlockDocument(draft.body), [draft.body]);
  const content = useMemo(() => focusDocument(draft.body), [draft.body]);
  const hasMetadata = doc?.format === "pressprout.blocks" && doc.version === 1 && Array.isArray(doc.blocks);
  const hasAnalysis = !!articleID && !sectionOnly;
  const focus = useSEOFocus(hasAnalysis ? articleID : undefined);
  const metadata = (doc?.seo && typeof doc.seo === "object" && !Array.isArray(doc.seo) ? doc.seo : {}) as Record<string, unknown>;
  const type = defaults?.types[typeKey ?? ""];
  const defaultTitle = applyPattern(type?.title_pattern || defaults?.title_pattern || "", draft.title,
    defaults?.site_titles[draft.locale], defaults?.title_separator);
  const searchTitle = string(metadata.title) || defaultTitle;
  const defaultDescription = type?.description || defaults?.description || "";
  const writtenDescription = string(metadata.description) || defaultDescription;
  const phrases = primaryPhrases(focus);
  const imageAlts = useMemo(() => bodyImageAlts(draft.body), [draft.body]);
  const extraText = useMemo(() => extractCustomFieldText(draft.values), [draft.values]);
  const analysis = useMemo(() => seoChecks({locale:draft.locale || "en", phrases, title:searchTitle, description:writtenDescription,
    slug:draft.slug, path:path ?? "", doc:content, imageAlts, extraText}),
  [draft.locale, phrases.join("\n"), searchTitle, writtenDescription, draft.slug, path, content, imageAlts, extraText]);
  const available = hasMetadata || hasAnalysis;
  if (!available) return {available, body:null};
  const number = new Intl.NumberFormat(deskLocale);
  const score = analysis.score;
  const badge = <span className={`ps-seo-score ${score === undefined ? "is-unset" : score >= 80 ? "is-good" : score >= 50 ? "is-ok" : "is-poor"}`}>
    {score === undefined ? c("No focus phrase") : c("SEO score {score} / 100", {score:number.format(score)})}</span>;
  const set = (key: string, value: string | number | boolean) => {
    const next = {...metadata};
    if (value === "" || value === false) delete next[key];
    else next[key] = value;
    onChange(writeJSON({...doc, seo:Object.keys(next).length ? next : undefined}, true));
  };
  const title = searchTitle || t("Untitled article");
  const suggestion = string(doc?.excerpt) || content?.body.join(" ");
  const socialDescription = string(metadata.social_description) || defaults?.social_description || writtenDescription;
  const url = origin ? origin.replace(/\/$/, "") + (path?.startsWith("/") && !path.startsWith("//") ? path : "") : "";
  let host = "", crumbs = "";
  try {
    const parsed = new URL(url);
    host = parsed.host;
    crumbs = [parsed.origin, ...parsed.pathname.split("/").filter(Boolean).map(part => {
      try { return decodeURIComponent(part); } catch { return part; }
    })].join(" › ");
  } catch { /* No address yet. */ }
  const numberError = t("Enter a whole number from -1 through 2147483647, or leave blank.");
  const validNumber = (value: string) => /^-?\d+$/.test(value) && Number(value) >= -1 && Number(value) <= 2147483647;
  const meterText = (count: number, limit: number) => t("{count} / {limit} characters", {count:number.format(count), limit:number.format(limit)});
  const analysisSection = hasAnalysis || hasMetadata ? <div className="ps-seo-analysis">
    {hasAnalysis && <SEOFocusPanel focus={focus} draft={draft} editable={focusEditable}/>}
    <SEOChecks analysis={analysis} validDraft={!!content}/>
  </div> : null;
  const body = <div className="ps-seo-box-content" onInvalidCapture={event => {
    // The draft form owns these controls even when the author is on another tab or the box is closed.
    const control = event.target as HTMLInputElement;
    const section = control.closest<HTMLElement>("[data-seo-view]");
    if (!control.closest("[hidden]")) return;
    onReveal();
    if (section?.hidden) setView(section.dataset.seoView as View);
    requestAnimationFrame(() => control.focus());
  }}>
    {readOnlySEO && <p className="ps-muted">{t("Only accounts with the SEO capability change these fields.")}</p>}
    {hasMetadata && <>
      <Tabs label={t("Search and social metadata")} className="ps-seo-tabs" items={views.map(item => ({
        key:item, label:t(item), current:view === item, onSelect:() => setView(item),
      }))}/>
      {(["General", "Social"] as const).map(group => <div key={group} data-seo-view={group} className="ps-seo-view" hidden={view !== group}>
        <div className="ps-seo-snippet-editor">
        {group === "General" ? <div className={`ps-snippet ps-snippet-search is-${device}`} aria-label={t("Search preview")} role="group">
          <div className="ps-snippet-top">
            <span className="ps-snippet-label">{t("Search preview")}</span>
            <span className="ps-snippet-devices" role="group" aria-label={t("Preview width")}>
              <button type="button" aria-pressed={device === "desktop"} onClick={() => setDevice("desktop")}>{t("Desktop")}</button>
              <button type="button" aria-pressed={device === "mobile"} onClick={() => setDevice("mobile")}>{t("Mobile")}</button>
            </span>
          </div>
          {url && <div className="ps-snippet-site">
            <span className="ps-snippet-icon" aria-hidden="true">{host.slice(0, 1).toUpperCase()}</span>
            <span className="ps-snippet-address"><span className="ps-snippet-host">{host}</span><bdi className="ps-snippet-path" title={url}>{crumbs}</bdi></span>
          </div>}
          <strong lang={draft.locale}>{clip(title, seoLimits.title)}</strong>
          {!writtenDescription && suggestion && <span className="ps-muted">{t("Suggested snippet from article text")}</span>}
          <p lang={draft.locale}>{clip(writtenDescription || suggestion || "", seoLimits.description)}</p>
        </div> : <div className="ps-snippet" aria-label={t("Social preview")} role="group">
          <div className="ps-snippet-label">{t("Social preview")}</div>
          {url && <bdi className="ps-snippet-path">{url}</bdi>}
          <strong lang={draft.locale}>{string(metadata.social_title) || defaults?.social_title || title}</strong>
          {socialDescription && <p lang={draft.locale}>{socialDescription}</p>}
        </div>}
        <div className="ps-snippet-fields">{textFields.filter(field => field.view === group).map(field => {
          const shown = field.key === "title" ? searchTitle : field.key === "description" ? writtenDescription : "";
          const count = Array.from(shown.trim()).length;
          const meter = "meter" in field ? field.meter : 0;
          return <div key={field.key} className="ps-seo-field"><label>{t(field.label)}
            <input form={form} lang={draft.locale || undefined} value={string(metadata[field.key])} disabled={disabled}
              aria-describedby={meter > 0 ? `${meterID}-${field.key}` : undefined}
              placeholder={field.key === "title" ? defaultTitle : field.key === "description" ? defaultDescription : undefined}
              ref={input => {
                if (!input) return;
                const problem = /\p{Cc}/u.test(input.value) ? t("Use plain text without control characters.") :
                  Array.from(input.value).length > field.limit ? t("Use at most {limit} characters.", {limit:field.limit}) : "";
                input.setCustomValidity(problem);
              }} onChange={event => set(field.key,event.currentTarget.value)}/></label>
            {meter > 0 && <span className={`ps-seo-meter ${!count ? "is-empty" : count > meter ? "is-over" : "is-fit"}`}>
              <span className="ps-seo-meter-bar" aria-hidden="true"><span style={{width:`${Math.min(100, Math.round(100 * count / meter))}%`}}/></span>
              <span className="ps-seo-meter-text" id={`${meterID}-${field.key}`}>{meterText(count, meter)}</span>
            </span>}
          </div>;
        })}</div>
        </div>
        {group === "General" && analysisSection}
      </div>)}
      <div data-seo-view="Advanced" className="ps-seo-view" hidden={view !== "Advanced"}>
        <fieldset disabled={disabled || readOnlySEO}>
          <legend>{t("Canonical page")}</legend>
          {string(metadata.canonical_content_id) && <p>
            <code>{canonicalChoice?.id === metadata.canonical_content_id ? canonicalChoice?.label : string(metadata.canonical_content_id)}</code>{" "}
            <button className="rc-button" type="button" onClick={() => set("canonical_content_id", "")}>{t("Use this page")}</button>
          </p>}
          {view === "Advanced" && !readOnlySEO && <DestinationSearch label={t("Canonical page")} onSelect={item => {
            setCanonicalChoice({id: item.content_id, label: item.path || item.title});
            set("canonical_content_id", item.content_id === articleID ? "" : item.content_id);
          }}/>}
        </fieldset>
        {directives.map(([key,label]) => <label className="ps-checkbox" key={key}><input form={form} type="checkbox"
          disabled={disabled} checked={metadata[key] === true} onChange={event => set(key,event.currentTarget.checked)}/> {t(label)}</label>)}
        <div className="ps-snippet-fields ps-seo-advanced-fields">{numberFields.map(([key,label]) =>
          <label key={key}>{t(label)}<input form={form} inputMode="numeric" disabled={disabled}
            value={typeof metadata[key] === "number" ? String(metadata[key]) : string(metadata[key])}
            ref={input => {if (input) input.setCustomValidity(!input.value || validNumber(input.value) ? "" : numberError);}}
            onChange={event => {const value = event.currentTarget.value; set(key,validNumber(value) ? Number(value) : value);}}/></label>)}
          <label>{t("Maximum image preview")}<select form={form} aria-label={t("Maximum image preview")} disabled={disabled} value={string(metadata.max_image_preview)}
            onChange={event => set("max_image_preview", event.currentTarget.value)}>
            <option value="">{t("Inherit")}</option><option value="none">{t("None")}</option>
            <option value="standard">{t("Standard")}</option><option value="large">{t("Large")}</option>
          </select></label>
        </div>
      </div>
    </>}
    {!hasMetadata && analysisSection}
  </div>;
  return {available, badge, body};
}
