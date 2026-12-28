import {useEffect, useId, useMemo, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {api, errorText} from "../../../api";
import type {Article, ContentType, Session} from "../../../api";
import {newID} from "../../../blocks";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {useAdminPatternLabels} from "../../../desk/admin-pattern-labels";
import {deskHref} from "../../../desk/router";
import {GardenSelect, useNewItemGarden} from "../../../desk/garden-switcher";
import {gardensMessages} from "../../settings/gardens-messages";
import {languageChoices} from "../../settings/permalinks";
import {typeDisambiguatedLabel, typeQueryValue} from "../../types/type-ref";
import {articleHref} from "../overview-api";
import type {ContentCounts, LibraryPage, OverviewPaths} from "../overview-api";
import {useSummaries, useSummary} from "../overview-data";
import {overviewMessages} from "../overview-messages";

/** The body of a quick draft: one paragraph block per paragraph of the text. */
export function quickDraftBody(text: string) {
  const paragraphs = text.split(/\n\s*\n/).map(part => part.replace(/\s*\n\s*/g, " ").trim()).filter(Boolean);
  return {format: "pressprout.blocks", version: 1, blocks: paragraphs.map(paragraph =>
    ({id: newID(), type: "core.paragraph", version: 1, attrs: {text: paragraph}}))};
}

type Result = {tone: "success"; article: {id: string; title: string; locale: string}} | {tone: "error"; detail: string};

// The overview owns the form so moving or hiding its box cannot discard unsaved work.
export function useQuickDraft(session: Session, types: ContentType[], onDirty: (dirty: boolean) => void) {
  const [typeID, setTypeID] = useState(types[0]?.type_id ?? "");
  const [title, setTitle] = useState("");
  const [text, setText] = useState("");
  const [chosenLocale, setChosenLocale] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Result>();
  const garden = useNewItemGarden(session);
  const type = types.find(item => item.type_id === typeID) ?? types[0];
  // A type whose saved settings leave out the editor has no body: its drafts save an empty one.
  const bodyless = type?.settings?.supports !== undefined && !type.settings.supports.includes("editor");
  const dirty = title.trim() !== "" || text.trim() !== "";
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  return {type, setTypeID, garden, bodyless, title, setTitle, text, setText, chosenLocale, setChosenLocale, busy, setBusy, result, setResult};
}

export function QuickDraft({session, types, paths, draft, onBusy}: {
  session: Session; types: ContentType[]; paths: OverviewPaths; draft: ReturnType<typeof useQuickDraft>; onBusy: (busy: boolean) => void;
}) {
  const {type, setTypeID, garden, bodyless, title, setTitle, text, setText, chosenLocale, setChosenLocale, busy, setBusy, result, setResult} = draft;
  const t = useMessages(overviewMessages);
  const tg = useMessages(gardensMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const store = useSummaries();
  const id = useId();
  const drafts = useSummary<LibraryPage>(paths.drafts);
  const locales = session.locale ? [] : languageChoices(session, garden.garden?.garden_id);
  const manual = !session.locale && !locales.length;
  const counts = useSummary<ContentCounts>(manual ? paths.counts : null);
  const locale = session.locale || (locales.length ? locales.find(tag => tag === chosenLocale) ?? locales[0] : chosenLocale.trim());
  const dates = useMemo(() => new Intl.DateTimeFormat(deskLocale, {day: "numeric", month: "short"}), [deskLocale]);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!type || busy || !locale || !title.trim()) return;
    setBusy(true);
    onBusy(true);
    setResult(undefined);
    try {
      const created = await api<Article>("/content", "POST", {type_id: type.type_id, locale, title: title.trim(), slug: "",
        body: quickDraftBody(bodyless ? "" : text), values: [], ...(garden.garden && !garden.garden.main ? {garden_id: garden.garden.garden_id} : {})});
      setResult({tone: "success", article: {id: created.content_id, title: created.title, locale: created.locale}});
      setTitle("");
      setText("");
      store.reloadMatching(["/content?", "/content/counts", "/content/recent-edits"]);
    } catch (error) {
      setResult({tone: "error", detail: errorText(error)});
    } finally {
      setBusy(false);
      onBusy(false);
    }
  };

  if (!type) return <p className="ps-muted">{t("No content type accepts new drafts.")}</p>;
  return <div className="ps-quick-draft">
    {result?.tone === "success" && <Notice tone="success" inline onDismiss={() => setResult(undefined)} dismissLabel={labels.dismiss}>
      <p>{t("Draft saved.")} <a href={articleHref(result.article.id)}>
        {t("Edit “{title}”", {title: result.article.title})}</a></p>
    </Notice>}
    {result?.tone === "error" && <Notice tone="error" inline onDismiss={() => setResult(undefined)} dismissLabel={labels.dismiss}>
      <p>{t("The draft was not saved.")} <span lang="en">{result.detail}</span></p>
      <p><a href={deskHref("articles/new", {type: typeQueryValue(type, types), garden: garden.garden?.key})}>{t("Open the full editor")}</a></p>
    </Notice>}
    <form className="ps-quick-draft-form" onSubmit={event => void save(event)} aria-busy={busy || undefined}>
      <div className="ps-quick-draft-choices">
        {garden.gardens.length > 1 && <div className="ps-quick-draft-field"><label htmlFor={`${id}-garden`}>{tg("Garden")}</label>
          <GardenSelect item={garden} id={`${id}-garden`} className="rc-input" disabled={busy}/>
        </div>}
        {types.length > 1 && <div className="ps-quick-draft-field"><label htmlFor={`${id}-type`}>{t("Type")}</label>
          <select id={`${id}-type`} className="rc-input" value={type.type_id} onChange={event => setTypeID(event.target.value)} disabled={busy}>
            {types.map(item => <option key={item.type_id} value={item.type_id}>{typeDisambiguatedLabel(item.label, item, types)}</option>)}
          </select>
        </div>}
        {manual && <div className="ps-quick-draft-field"><label htmlFor={`${id}-locale`}>{t("Language")}</label>
          <input id={`${id}-locale`} className="rc-input" list={`${id}-languages`} value={chosenLocale}
            onChange={event => setChosenLocale(event.target.value)} required disabled={busy}/>
          <datalist id={`${id}-languages`}>
            {counts.state === "ready" && counts.data.locales.map(tag => <option key={tag} value={tag}/>)}
          </datalist>
        </div>}
        {locales.length > 1 && <div className="ps-quick-draft-field"><label htmlFor={`${id}-locale`}>{t("Language")}</label>
          <select id={`${id}-locale`} className="rc-input" value={locale} onChange={event => setChosenLocale(event.target.value)} disabled={busy}>
            {locales.map(item => <option key={item} value={item}>{item}</option>)}
          </select>
        </div>}
      </div>
      <div className="ps-quick-draft-field"><label htmlFor={`${id}-title`}>{t("Title")}</label>
        <input id={`${id}-title`} className="rc-input" value={title} onChange={event => setTitle(event.target.value)} maxLength={1024}
          lang={locale} required disabled={busy}/>
      </div>
      {!bodyless && <>
        <div className="ps-quick-draft-field"><label htmlFor={`${id}-text`}>{t("Content")}</label>
          <textarea id={`${id}-text`} className="rc-input" value={text} onChange={event => setText(event.target.value)} rows={4} lang={locale}
            disabled={busy} aria-describedby={`${id}-hint`}/>
        </div>
        <p className="ps-quick-draft-hint" id={`${id}-hint`}>{t("Each paragraph becomes a text block; edit the rest in the editor.")}</p>
      </>}
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || !locale || !title.trim()}>
        {busy ? t("Saving…") : t("Save draft")}
      </button>
    </form>
    {paths.drafts && <section className="ps-quick-draft-recent" aria-labelledby={`${id}-recent`}>
      <h3 id={`${id}-recent`}>{t("Your recent drafts")}</h3>
      {drafts.state === "loading" && <p className="ps-muted" role="status">{t("Loading…")}</p>}
      {drafts.state === "failed" && <p className="ps-muted" role="alert">{t("Could not load this list.")}{" "}
        <button type="button" className="rc-button" onClick={() => paths.drafts && store.reload([paths.drafts])}>{t("Retry")}</button></p>}
      {drafts.state === "ready" && (drafts.data.items.length === 0 ? <p className="ps-muted">{t("No drafts yet.")}</p> :
        <ul className="ps-quick-draft-list">{drafts.data.items.map(item => <li key={item.content_id}>
          <a href={articleHref(item.content_id)}><span lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</span></a>
          <time dateTime={item.modified_at}>{dates.format(new Date(item.modified_at))}</time>
        </li>)}</ul>)}
    </section>}
  </div>;
}
