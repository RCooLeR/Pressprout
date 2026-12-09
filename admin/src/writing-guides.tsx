// Site-managed instructions are shared only after an editor reads and selects that version.
import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {Session} from "./api";
import {recoveryAccount} from "./draft-recovery-store";
import {useDeskLanguage, useMessages} from "./desk-language";
import {useSiteLocales} from "./hooks/use-site-locales";
import {writingGuideMessages} from "./writing-guide-messages";

interface WritingGuide {locale:string; requested_locale?:string; instructions:string; version:number;}
const limit = 4096;
const encoder = new TextEncoder();
const languageTag = /^[a-z]{1,8}(?:-[a-z0-9]{1,8})*$/i;
const endpoint = (locale:string) => "/ai/writing-guides/" + encodeURIComponent(locale);
const staleGuide = (error:unknown) => error instanceof APIError && error.status === 412 &&
  (error.payload as {type?:unknown} | null)?.type === "urn:pressprout:problem:writing_guide_stale";
const accessChanged = (error:unknown) => error instanceof APIError && [401,403].includes(error.status);

async function readGuide(locale:string, signal:AbortSignal, save?:{text:string; version:number}) {
  const result = await api<WritingGuide>(endpoint(locale), save ? "PUT" : "GET", save ? {instructions:save.text} : undefined, save?.version, signal);
  // The server applies the same canonicalizer as the article endpoint. The
  // original spelling must still match the request when the canonical form differs.
  if (typeof result?.locale !== "string" || result.locale === "und" || result.locale.length > 35 || !languageTag.test(result.locale) ||
      (result.requested_locale ?? result.locale) !== locale || typeof result.instructions !== "string" || typeof result.version === "string" ||
      !/^(0|[1-9]\d*)$/.test(String(result.version)) || encoder.encode(result.instructions).length > limit) {
    throw new Error("The server returned an invalid writing guide.");
  }
  return result;
}

export function useWritingGuide(locale:string, session:Session, disabled:boolean) {
  const t = useMessages(writingGuideMessages);
  const available = !!session.ai_writing_guides && !!locale;
  const scope = JSON.stringify([locale, recoveryAccount(session), session.role, session.locale, available]);
  const [review,setReview] = useState<{scope:string; guide?:WritingGuide; selected?:boolean; loading?:boolean; problem?:string}>();
  const request = useRef<AbortController>(undefined);
  useEffect(() => {
    setReview(undefined);
    return () => request.current?.abort();
  },[scope]);
  const current = review?.scope === scope ? review : undefined;
  const version = available && current?.selected ? current.guide?.version : undefined;

  const preview = async () => {
    if (!available || disabled || current?.loading) return;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setReview({scope,loading:true});
    try {
      const guide = await readGuide(locale,AbortSignal.any([controller.signal,AbortSignal.timeout(10_000)]));
      if (!controller.signal.aborted) setReview({scope,guide});
    } catch (error) {
      if (!controller.signal.aborted) setReview({scope,problem:errorText(error)});
    }
  };

  const handleProposalError = (error:unknown) => {
    if (version === undefined) return false;
    if (staleGuide(error) || accessChanged(error)) {
      setReview({scope,problem:staleGuide(error) ?
        "The writing guide changed. Refresh and review it before choosing it again." :
        "Access changed. Refresh the writing guide to check whether you can still use it."});
      return true;
    }
    return false;
  };

  const control = available && <section aria-label={t("Optional writing guide")}>
    <button type="button" disabled={disabled || current?.loading} onClick={()=>void preview()}>
      {t(current ? "Refresh writing guide" : "Preview writing guide")}
    </button>
    {current?.loading && <p role="status">{t("Loading the writing guide…")}</p>}
    {current?.problem && <p role="alert"><GuideProblem message={current.problem}/></p>}
    {current?.guide && (current.guide.instructions.trim() && String(current.guide.version) !== "0" ? <>
      <p className="ps-muted">{t("Writing guide for {locale} · Version {version}", {locale: current.guide.locale, version: current.guide.version})}</p>
      <p className="ps-ai-text" lang={current.guide.locale}>{current.guide.instructions}</p>
      <p>{t("Select the guide to share these instructions with the local model when you request a proposal.")}</p>
      <label className="ps-checkbox"><input type="checkbox" disabled={disabled} checked={!!current.selected}
        onChange={event=>setReview({...current,selected:event.target.checked})} /> {t("Use this writing guide")}</label>
    </> : <p role="status">{t("There is no writing guide for {locale}.", {locale:current.guide.locale})}</p>)}
  </section>;
  return {control,version,handleProposalError};
}

function GuideProblem({message}: {message:string}) {
  const t = useMessages(writingGuideMessages);
  return Object.hasOwn(writingGuideMessages, message)
    ? t(message as keyof typeof writingGuideMessages) : <span lang="en">{message}</span>;
}

export function WritingGuides({onDirty,onBusy}:{onDirty:(dirty:boolean)=>void;onBusy:(busy:boolean)=>void;}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(writingGuideMessages);
  const siteLocales = useSiteLocales();
  const [locale,setLocale] = useState("");
  const [guide,setGuide] = useState<WritingGuide>();
  const [text,setText] = useState("");
  const [busy,setBusy] = useState(false);
  const [conflict,setConflict] = useState(false);
  const [compare,setCompare] = useState(false);
  const [denied,setDenied] = useState(false);
  const [problem,setProblem] = useState("");
  const [message,setMessage] = useState<"Writing guide saved." | "Writing guide cleared.">();
  const request = useRef<AbortController>(undefined);
  const dirty = !!guide && text !== guide.instructions;
  const tooLong = encoder.encode(text).length > limit;
  useEffect(() => onDirty(dirty),[dirty,onDirty]);
  useEffect(() => () => request.current?.abort(),[]);

  const change = async (action:"load" | "reload" | "save", overrideLocale?: string) => {
    if (request.current || denied) return;
    const selected = action === "load" ? (overrideLocale ?? locale).trim() : guide?.locale;
    if (!selected || (action === "save" && (!guide || !dirty || tooLong || conflict))) return;
    if (action === "load" && dirty && !window.confirm(t("Load a writing guide and discard your unsaved instructions?"))) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    if (action === "save") onBusy(true);
    setProblem("");
    setMessage(undefined);
    try {
      const signal = AbortSignal.any([controller.signal,AbortSignal.timeout(10_000)]);
      const next = await readGuide(selected,signal,action === "save" && guide ? {text,version:guide.version} : undefined);
      if (controller.signal.aborted) return;
      setGuide(next);
      if (action !== "reload") setText(next.instructions);
      if (action !== "save") setLocale(next.locale);
      setConflict(false);
      setCompare(action === "reload");
      if (action === "save") setMessage(next.instructions.trim() ? "Writing guide saved." : "Writing guide cleared.");
    } catch (error) {
      if (controller.signal.aborted) return;
      if (action === "save" && error instanceof APIError && error.status === 412) {
        setConflict(true);
        setProblem("The saved writing guide changed. Reload it to compare with your unsaved instructions.");
      } else {
        if (accessChanged(error)) setDenied(true);
        setProblem(errorText(error));
      }
    } finally {
      if (!controller.signal.aborted) {
        request.current = undefined;
        setBusy(false);
        if (action === "save") onBusy(false);
      }
    }
  };

  return <main className="ps-main ps-types" id="main" lang={deskLocale}>
    <div className="ps-page-heading"><h1>{t("Writing guides")}</h1></div>
    <form className="ps-panel ps-lookup-form" onSubmit={event=>{event.preventDefault();void change("load");}}>
      {siteLocales.length > 0 && <div className="ps-locale-pills" role="group" aria-label={t("Guide locale")}>
        {siteLocales.map(code => <button key={code} type="button" className={`rc-button${guide?.locale === code ? " ps-primary" : ""}`}
          disabled={busy || denied} onClick={() => { setLocale(code); void change("load", code); }}>{code}</button>)}
      </div>}
      <label className="ps-locale-field">{t("Guide locale")}<input required list="ps-writing-guide-locales" autoCapitalize="none" maxLength={35} aria-describedby="guide-locale-help" value={locale} disabled={busy || denied}
        onChange={event=>setLocale(event.target.value)} /></label>
      {siteLocales.length > 0 && <datalist id="ps-writing-guide-locales">{siteLocales.map(code => <option key={code} value={code}/>)}</datalist>}
      <button type="submit" disabled={busy || denied}>{t("Load writing guide")}</button>
      <p className="ps-control-note" id="guide-locale-help">{t("Enter an exact language tag such as uk or en-US.")}</p>
    </form>
    {problem && <p role="alert"><GuideProblem message={problem}/></p>}
    {message && <p role="status">{t(message)}</p>}
    {guide && <form className="ps-panel" onSubmit={event=>{event.preventDefault();void change("save");}}>
      <h2>{t("Writing guide for {locale}", {locale:guide.locale})}</h2>
      {conflict && <button type="button" disabled={busy || denied} onClick={()=>void change("reload")}>{t("Reload writing guide")}</button>}
      {compare && <section aria-label={t("Latest saved instructions")}>
        <h3>{t("Latest saved instructions")}</h3>
        {guide.instructions ? <p className="ps-ai-text" lang={guide.locale}>{guide.instructions}</p> : <p>{t("No instructions saved.")}</p>}
        <button type="button" disabled={busy || denied} onClick={()=>{setText(guide.instructions);setCompare(false);}}>{t("Use saved instructions")}</button>
      </section>}
      <label>{t("Writing guide instructions")}<textarea aria-label={t("Writing guide instructions")} lang={guide.locale} value={text}
        maxLength={limit} rows={8} disabled={busy || denied} onChange={event=>setText(event.target.value)} /></label>
      <p>{t("Editors can choose to send these instructions to the local model. Save an empty guide to clear it.")}</p>
      {tooLong && <p role="alert">{t("Use at most {limit} UTF-8 bytes in the writing guide.", {limit})}</p>}
      <button className="ps-primary" type="submit" disabled={busy || denied || !dirty || tooLong || conflict}>{t("Save writing guide")}</button>
    </form>}
  </main>;
}
