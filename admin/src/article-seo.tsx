import {Tabs} from "@rcooler/react-ui";
import {useMemo, useState} from "react";
import {writeJSON} from "./api";
import {readBlockDocument} from "./blocks";
import {blockMessages} from "./block-messages";
import {useMessages} from "./desk-language";
import {SEOFocusPanel} from "./seo-focus";
import {focusDocument} from "./seo-focus-values";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages({
  ...blockMessages,
  "SEO": "SEO",
  "General": "Загальні",
  "Social": "Соцмережі",
  "Advanced": "Розширені",
  "Search preview": "Вигляд у пошуку",
  "Social preview": "Вигляд у соцмережах",
  "Untitled article": "Стаття без назви",
} as const, {pl: {
  "Untitled article": "Artykuł bez tytułu",
}});
const views = ["General", "Social", "Advanced"] as const;
type View = typeof views[number];
type Draft = {title: string; slug: string; body: string; locale: string};
const textFields = [
  {key:"title", label:"Search title", view:"General", limit:256},
  {key:"description", label:"Search description", view:"General", limit:512},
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
const utf8 = new TextEncoder();

export function ArticleSEOPanel({draft, articleID, path, origin, disabled, focusEditable, sectionOnly, onChange}: {
  draft: Draft; articleID?: string; path?: string; origin?: string; disabled: boolean;
  focusEditable: boolean; sectionOnly?: boolean; onChange: (body: string) => void;
}) {
  const t = useMessages(messages);
  const [view, setView] = useState<View>("General");
  const {doc} = useMemo(() => readBlockDocument(draft.body), [draft.body]);
  const content = useMemo(() => focusDocument(draft.body), [draft.body]);
  const hasMetadata = doc?.format === "pressprout.blocks" && doc.version === 1 && Array.isArray(doc.blocks);
  const hasAnalysis = articleID && !sectionOnly;
  if (!hasMetadata && !hasAnalysis) return null;
  const metadata = (doc?.seo && typeof doc.seo === "object" && !Array.isArray(doc.seo) ? doc.seo : {}) as Record<string, unknown>;
  const set = (key: string, value: string | number | boolean) => {
    const next = {...metadata};
    if (value === "" || value === false) delete next[key];
    else next[key] = value;
    onChange(writeJSON({...doc, seo:Object.keys(next).length ? next : undefined}, true));
  };
  const title = string(metadata.title) || draft.title || t("Untitled article");
  const description = string(metadata.description) || string(doc?.excerpt) || content?.body.join(" ") || "";
  const url = origin ? origin.replace(/\/$/, "") + (path?.startsWith("/") && !path.startsWith("//") ? path : "") : "";
  const numberError = t("Enter a whole number from -1 through 2147483647, or leave blank.");
  const validNumber = (value: string) => /^-?\d+$/.test(value) && Number(value) >= -1 && Number(value) <= 2147483647;
  return <details className="ps-metabox ps-article-seo" open onInvalidCapture={event => {
    // The draft form owns these controls even when the author is on another tab.
    const control = event.target as HTMLInputElement;
    const section = control.closest<HTMLElement>("[data-seo-view]");
    if (!section || !section.hidden && event.currentTarget.open) return;
    event.currentTarget.open = true;
    setView(section.dataset.seoView as View);
    requestAnimationFrame(() => control.focus());
  }}>
    <summary>{t("SEO")}</summary>
    {hasMetadata && <>
      <Tabs label={t("Search and social metadata")} className="ps-seo-tabs" items={views.map(item => ({
        key:item, label:t(item), current:view === item, onSelect:() => setView(item),
      }))}/>
      {(["General", "Social"] as const).map(group => <div key={group} data-seo-view={group} className="ps-seo-view" hidden={view !== group}>
        <div className="ps-seo-snippet-editor">
        <div className="ps-snippet" aria-label={t(group === "General" ? "Search preview" : "Social preview")} role="group">
          <div className="ps-snippet-label">{t(group === "General" ? "Search preview" : "Social preview")}</div>
          {url && <bdi className="ps-snippet-path">{url}</bdi>}
          <strong lang={draft.locale}>{group === "Social" ? string(metadata.social_title) || title : title}</strong>
          <p lang={draft.locale}>{group === "Social" ? string(metadata.social_description) || description : description}</p>
        </div>
        <div className="ps-snippet-fields">{textFields.filter(field => field.view === group).map(field =>
          <label key={field.key}>{t(field.label)}
            <input form={form} lang={draft.locale || undefined} value={string(metadata[field.key])} disabled={disabled}
              ref={input => {
                if (!input) return;
                const problem = /\p{Cc}/u.test(input.value) ? t("Use plain text without control characters.") :
                  utf8.encode(input.value).length > field.limit ? t("Use at most {limit} UTF-8 bytes.", {limit:field.limit}) : "";
                input.setCustomValidity(problem);
              }} onChange={event => set(field.key,event.currentTarget.value)}/>
          </label>)}</div>
        </div>
      </div>)}
      <div data-seo-view="Advanced" className="ps-seo-view" hidden={view !== "Advanced"}>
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
    {hasAnalysis && <div className="ps-seo-analysis">
      <SEOFocusPanel key={articleID} articleID={articleID} draft={draft} editable={focusEditable}/>
    </div>}
  </details>;
}
