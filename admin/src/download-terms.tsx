import {useEffect, useState} from "react";
import {api, APIError} from "./api";
import type {JSONInteger} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

export const downloadTermsMessages = defineMessages({
  "Download terms": "Умови завантаження",
  "Download terms (optional)": "Умови завантаження (необов’язково)",
  "Leave blank to allow downloads without accepting terms.": "Залиште поле порожнім, щоб дозволити завантаження без прийняття умов.",
  "Terms must be at most 16 KiB in UTF-8.": "Розмір умов у кодуванні UTF-8 має бути не більшим за 16 КіБ.",
  "Current terms": "Поточні умови",
  "Refresh terms": "Оновити умови",
  "Loading download terms…": "Завантаження умов…",
  "Could not load download terms.": "Не вдалося завантажити умови.",
  "Retry loading terms": "Спробувати завантажити умови ще раз",
  "Acceptance is required before downloading.": "Перед завантаженням потрібно прийняти умови.",
  "Downloads do not require acceptance.": "Для завантаження не потрібно приймати умови.",
  "Version {version}": "Версія {version}",
  "Acceptances": "Прийняття умов",
  "Save terms": "Зберегти умови",
  "Download terms saved.": "Умови завантаження збережено.",
  "Could not save download terms.": "Не вдалося зберегти умови завантаження.",
  "Someone else saved terms. Your edits are still here.": "Хтось інший зберіг умови. Ваші правки залишилися.",
  "Review latest saved terms": "Переглянути останні збережені умови",
  "Latest saved terms": "Останні збережені умови",
  "Keep my edits": "Залишити мої правки",
  "Use saved terms": "Використати збережені умови",
  "Terms history": "Історія умов",
  "Version number": "Номер версії",
  "View version": "Переглянути версію",
  "Previous version": "Попередня версія",
  "Next version": "Наступна версія",
  "Could not load this version.": "Не вдалося завантажити цю версію.",
  "Choose a version earlier than the current one.": "Виберіть версію, що передує поточній.",
  "Leave without saving your changes?": "Вийти без збереження змін?",
} as const, {pl: {
  "Leave without saving your changes?": "Opuścić stronę bez zapisywania zmian?",
  "Keep my edits": "Zachowaj moje zmiany",
}});

const utf8 = new TextEncoder();
export const termsWithinLimit = (text: string) => utf8.encode(text).length <= 16 * 1024;

type Terms = {version: JSONInteger; text: string; acceptances: JSONInteger};

export function DownloadTermsEditor({packageID, onDenied, onDirty, onBusy}: {
  packageID: string; onDenied: () => void; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(downloadTermsMessages);
  const {locale} = useDeskLanguage();
  const path = `/downloads/packages/${encodeURIComponent(packageID)}/terms`;
  const [load, setLoad] = useState(0);
  const [saved, setSaved] = useState<Terms>();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [latest, setLatest] = useState<Terms>();
  const [notice, setNotice] = useState<"Download terms saved." | "Could not load download terms." | "Could not save download terms.">();
  const [historyVersion, setHistoryVersion] = useState("");
  const [history, setHistory] = useState<Terms>();
  const [historyBusy, setHistoryBusy] = useState(false);
  const [historyProblem, setHistoryProblem] = useState<"Could not load this version." | "Choose a version earlier than the current one.">();
  const dirty = !!saved && draft !== saved.text;
  const tooLong = !termsWithinLimit(draft);

  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);
  useEffect(() => { onBusy(busy || historyBusy); return () => onBusy(false); }, [busy, historyBusy, onBusy]);

  useEffect(() => {
    const abort = new AbortController();
    const signal = AbortSignal.any([abort.signal, AbortSignal.timeout(10_000)]);
    api<Terms>(path, "GET", undefined, undefined, signal).then(terms => {
      if (abort.signal.aborted) return;
      setSaved(terms);
      setDraft(terms.text);
    }, error => {
      if (abort.signal.aborted) return;
      if (error instanceof APIError && (error.status === 401 || error.status === 403)) onDenied();
      else setNotice("Could not load download terms.");
    });
    return () => abort.abort();
  }, [path, load, onDenied]);

  function handleDenied(error: unknown) {
    if (error instanceof APIError && (error.status === 401 || error.status === 403)) {
      onDenied();
      return true;
    }
    return false;
  }

  async function save() {
    if (!saved || !dirty || tooLong || busy || conflict) return;
    setBusy(true);
    setNotice(undefined);
    try {
      const terms = await api<Terms>(path, "PUT", {text:draft}, saved.version, AbortSignal.timeout(10_000));
      setSaved(terms);
      setDraft(terms.text);
      setNotice("Download terms saved.");
    } catch (error) {
      if (error instanceof APIError && error.status === 412) setConflict(true);
      else if (!handleDenied(error)) setNotice("Could not save download terms.");
    } finally {setBusy(false);}
  }

  async function reviewLatest(review: boolean) {
    setBusy(true);
    setNotice(undefined);
    try {
      const current = await api<Terms>(path, "GET", undefined, undefined, AbortSignal.timeout(10_000));
      if (review || (dirty && String(current.version) !== String(saved?.version))) {
        setLatest(current);
        setConflict(true);
      } else {
        setSaved(current);
        if (!dirty) setDraft(current.text);
      }
    }
    catch (error) {if (!handleDenied(error)) setNotice("Could not load download terms.");}
    finally {setBusy(false);}
  }

  function reconcile(keep: boolean) {
    if (!latest) return;
    setSaved(latest);
    if (!keep) setDraft(latest.text);
    setConflict(false);
    setLatest(undefined);
  }

  async function showVersion(version: string) {
    if (!saved || historyBusy) return;
    if (!/^(0|[1-9]\d{0,18})$/.test(version) || BigInt(version) >= BigInt(String(saved.version))) {
      setHistoryProblem("Choose a version earlier than the current one.");
      return;
    }
    setHistoryVersion(version);
    setHistoryBusy(true);
    setHistoryProblem(undefined);
    try {setHistory(await api<Terms>(`${path}?version=${version}`, "GET", undefined, undefined, AbortSignal.timeout(10_000)));}
    catch (error) {if (!handleDenied(error)) setHistoryProblem("Could not load this version.");}
    finally {setHistoryBusy(false);}
  }

  function versionSummary(terms: Terms) {
    return <dl>
      <div><dt>{t("Version {version}", {version:BigInt(String(terms.version)).toLocaleString(locale)})}</dt>
        <dd>{t(terms.text ? "Acceptance is required before downloading." : "Downloads do not require acceptance.")}</dd></div>
      <div><dt>{t("Acceptances")}</dt><dd>{BigInt(String(terms.acceptances)).toLocaleString(locale)}</dd></div>
    </dl>;
  }

  const currentVersion = saved ? BigInt(String(saved.version)) : 0n;
  const viewedVersion = history ? BigInt(String(history.version)) : currentVersion;
  return <section className="ps-panel" lang={locale} aria-labelledby="download-terms-heading">
    <h2 id="download-terms-heading">{t("Download terms")}</h2>
    {!saved && !notice && <p role="status">{t("Loading download terms…")}</p>}
    {notice && <p role={notice === "Download terms saved." ? "status" : "alert"}>{t(notice)}</p>}
    {!saved && notice && <button type="button" onClick={() => {setNotice(undefined);setLoad(previous => previous+1);}}>{t("Retry loading terms")}</button>}
    {saved && <>
      <h3>{t("Current terms")}</h3>
      {versionSummary(saved)}
      <form onSubmit={event => {event.preventDefault();void save();}}>
        <label>{t("Download terms")}
          <textarea rows={6} value={draft} disabled={busy} onChange={event => setDraft(event.target.value)}/>
        </label>
        <p className="ps-muted">{t("Leave blank to allow downloads without accepting terms.")}</p>
        {tooLong && <p role="alert">{t("Terms must be at most 16 KiB in UTF-8.")}</p>}
        <div className="ps-actions">
          <button type="submit" disabled={!dirty || busy || conflict || tooLong}>{t("Save terms")}</button>
          <button type="button" disabled={busy || conflict} onClick={() => void reviewLatest(false)}>{t("Refresh terms")}</button>
        </div>
      </form>
      {conflict && <div>
        <p role="alert">{t("Someone else saved terms. Your edits are still here.")}</p>
        {!latest ? <button type="button" disabled={busy} onClick={() => void reviewLatest(true)}>{t("Review latest saved terms")}</button> : <>
          <h3>{t("Latest saved terms")}</h3>
          {versionSummary(latest)}
          {latest.text && <p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{latest.text}</p>}
          <div className="ps-actions">
            <button type="button" onClick={() => reconcile(true)}>{t("Keep my edits")}</button>
            <button type="button" onClick={() => reconcile(false)}>{t("Use saved terms")}</button>
          </div>
        </>}
      </div>}
      {currentVersion > 0n && <details>
        <summary>{t("Terms history")}</summary>
        <form onSubmit={event => {event.preventDefault();void showVersion(historyVersion);}}>
          <label>{t("Version number")}<input inputMode="numeric" value={historyVersion} maxLength={19} onChange={event => setHistoryVersion(event.target.value)}/></label>
          <div className="ps-actions">
            <button type="submit" disabled={historyBusy}>{t("View version")}</button>
            <button type="button" disabled={historyBusy || viewedVersion <= 0n}
              onClick={() => void showVersion(String(viewedVersion-1n))}>{t("Previous version")}</button>
            {history && <button type="button" disabled={historyBusy || viewedVersion+1n >= currentVersion}
              onClick={() => void showVersion(String(viewedVersion+1n))}>{t("Next version")}</button>}
          </div>
        </form>
        {historyProblem && <p role="alert">{t(historyProblem)}</p>}
        {history && <>
          {versionSummary(history)}
          {history.text && <p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{history.text}</p>}
        </>}
      </details>}
    </>}
  </section>;
}
