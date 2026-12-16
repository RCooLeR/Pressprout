// Library alt text and caption for one content language. Editors start from them when they
// insert the image; every placement in an article keeps its own copy, so a change here never
// rewrites a saved article. Languages come from Reading settings; the field accepts any
// language tag when those settings cannot be read.
import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {readTexts, saveTexts} from "./media-api";
import type {MediaTexts} from "./media-api";
import {mediaMessages} from "./media-messages";

const encoder = new TextEncoder();
const altLimit = 2048;
const captionLimit = 8192;
let siteLanguages: Promise<{default_locale: string; locales: {locale: string}[]}> | undefined;

function languageName(tag: string, locale: string) {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(tag);
    return name && name !== tag ? `${name} (${tag})` : tag;
  } catch {
    return tag;
  }
}

export function MediaTextsEditor({versionID, image, onDirty}: {onDirty: (value: boolean) => void; versionID: string; image: boolean}) {
  const t = useMessages(mediaMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const id = useId();
  const [languages, setLanguages] = useState<string[]>();
  const [language, setLanguage] = useState("");
  const [saved, setSaved] = useState<MediaTexts>();
  const [alt, setAlt] = useState("");
  const [caption, setCaption] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [stale, setStale] = useState(false);
  const [message, setMessage] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    siteLanguages ??= api<{default_locale: string; locales: {locale: string}[]}>("/site/reading");
    let current = true;
    siteLanguages.then(settings => {
      if (!current) return;
      const tags = [...new Set([settings.default_locale, ...settings.locales.map(entry => entry.locale)].filter(Boolean))];
      setLanguages(tags);
      setLanguage(previous => previous || settings.default_locale || tags[0] || "en");
    }, () => {
      siteLanguages = undefined;
      if (!current) return;
      setLanguages([]);
      setLanguage(previous => previous || deskLocale);
    });
    return () => { current = false; };
  }, [deskLocale]);

  useEffect(() => {
    if (!language) return;
    const request = new AbortController();
    setBusy(true); setProblem(""); setMessage(""); setStale(false); setSaved(undefined);
    readTexts(versionID, language, request.signal).then(texts => {
      if (request.signal.aborted) return;
      setSaved(texts); setAlt(texts.alt); setCaption(texts.caption);
    }, error => {
      if (!request.signal.aborted) setProblem(errorText(error));
    }).finally(() => {
      if (!request.signal.aborted) setBusy(false);
    });
    return () => request.abort();
  }, [versionID, language, attempt]);

  const altTooLong = encoder.encode(alt.trim()).length > altLimit;
  const captionTooLong = encoder.encode(caption.trim()).length > captionLimit;
  const unchanged = !!saved && alt.trim() === saved.alt && caption.trim() === saved.caption;

  const dirty = !!saved && !unchanged;
  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);

  function changeLanguage(next: string) {
    if (next !== language && (!dirty || window.confirm(t("Leave without saving your changes?")))) {
      setSaved(undefined);
      setLanguage(next);
    }
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!saved || busy || stale || altTooLong || captionTooLong || unchanged) return;
    setBusy(true); setProblem(""); setMessage("");
    try {
      const result = await saveTexts(versionID, saved.locale, saved.revision, alt.trim(), caption.trim());
      setSaved(result); setAlt(result.alt); setCaption(result.caption);
      setMessage(t("Saved for {language}.", {language: languageName(result.locale, deskLocale)}));
    } catch (error) {
      if (error instanceof APIError && error.status === 412) {
        setStale(true);
        setProblem(t("Someone else changed this alt text or caption. Reload them, then repeat your edit."));
      } else {
        setProblem(errorText(error));
      }
    } finally {
      setBusy(false);
    }
  }

  const options = languages && language && !languages.includes(language) ? [language, ...languages] : languages ?? [];
  return <form className="ps-media-texts" onSubmit={event => void save(event)} aria-labelledby={id + "-title"}>
    <div className="ps-media-texts-head">
      <h3 id={id + "-title"}>{t("Alt text and caption")}</h3>
      <label htmlFor={id + "-language"}>{t("Language")}</label>
      {languages?.length ? <select id={id + "-language"} value={language} disabled={busy} onChange={event => changeLanguage(event.target.value)}>
        {options.map(tag => <option key={tag} value={tag}>{languageName(tag, deskLocale)}</option>)}
      </select> : <input id={id + "-language"} value={language} disabled={busy || !languages} maxLength={35} spellCheck={false}
        onChange={event => changeLanguage(event.target.value.trim())}/>}
    </div>
    <p className="ps-muted">{t("Editors start from these texts when they insert this file. Each article keeps its own copy.")}</p>
    {busy && !saved && <p role="status">{t("Loading alt text and caption…")}</p>}
    {saved && <>
      {image && <div className="ps-media-field">
        <label htmlFor={id + "-alt"}>{t("Alternative text")}</label>
        <textarea id={id + "-alt"} rows={2} value={alt} disabled={busy} aria-describedby={id + "-alt-help"}
          onChange={event => {setAlt(event.target.value); setMessage("");}}/>
        <small id={id + "-alt-help"}>{t("Describe the purpose of the image. Leave it empty if the image is decorative.")}</small>
        {altTooLong && <p role="alert">{t("Use at most {limit} UTF-8 bytes in the alternative text.", {limit: altLimit})}</p>}
      </div>}
      <div className="ps-media-field">
        <label htmlFor={id + "-caption"}>{t("Caption")}</label>
        <textarea id={id + "-caption"} rows={2} value={caption} disabled={busy} onChange={event => {setCaption(event.target.value); setMessage("");}}/>
        {captionTooLong && <p role="alert">{t("Use at most {limit} UTF-8 bytes in the caption.", {limit: captionLimit})}</p>}
      </div>
      <div className="ps-media-row">
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || stale || unchanged || altTooLong || captionTooLong}>
          {image ? t("Save alt text and caption") : t("Save caption")}
        </button>
        {message && <span role="status">{message}</span>}
      </div>
    </>}
    {problem && <p role="alert">{stale ? problem : <span lang="en">{problem}</span>}</p>}
    {(stale || (!busy && !saved && problem)) && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>
      {t("Reload alt text and caption")}
    </button>}
  </form>;
}
