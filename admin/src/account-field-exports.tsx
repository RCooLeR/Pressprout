import {useEffect, useState} from "react";
import {api, APIError} from "./api";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const endpoint = "/session/export/fields";
const messages = defineMessages({
  "Export my profile fields":"Експортувати мої поля профілю",
  "Loading saved field groups…":"Завантаження збережених груп полів…",
  "No profile fields have been saved.":"Поля профілю ще не збережено.",
  "Could not load your saved field groups.":"Не вдалося завантажити збережені групи полів.",
  "Retry":"Спробувати ще раз",
  "More saved field groups":"Більше збережених груп полів",
  "Download {title} (JSON)":"Завантажити «{title}» (JSON)",
} as const, {pl: {
  "Export my profile fields": "Eksportuj pola mojego profilu",
  "Retry": "Spróbuj ponownie",
}});

type Page = {items:{key:string;title:string}[];next?:string};

export function AccountFieldExports() {
  const t = useMessages(messages);
  const [open,setOpen] = useState(false);
  const [request,setRequest] = useState<{after?:string}>({});
  const [page,setPage] = useState<Page>();
  const [busy,setBusy] = useState(false);
  const [problem,setProblem] = useState(false);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setBusy(true);
    setProblem(false);
    const query = new URLSearchParams({limit:"25"});
    if (request.after) query.set("after",request.after);
    void api<Page>(endpoint+"?"+query,"GET",undefined,undefined,controller.signal).then(result => {
      if (!controller.signal.aborted) {
        setPage(previous => request.after && previous ? {...result,items:[...previous.items,...result.items]} : result);
      }
    }).catch(error => {
      if (!controller.signal.aborted) {
        if (error instanceof APIError && (error.status === 401 || error.status === 403)) setPage(undefined);
        setProblem(true);
      }
    }).finally(() => {if (!controller.signal.aborted) setBusy(false);});
    return () => controller.abort();
  },[open,request]);

  return <details onToggle={event => {
    const visible = event.currentTarget.open;
    if (!visible) {setPage(undefined);setRequest({});setProblem(false);}
    else setBusy(true);
    setOpen(visible);
  }}>
    <summary>{t("Export my profile fields")}</summary>
    {open && <>
      {busy && <p role="status">{t("Loading saved field groups…")}</p>}
      {problem && <p role="alert">{t("Could not load your saved field groups.")}{" "}
        <button type="button" onClick={() => setRequest({...request})}>{t("Retry")}</button>
      </p>}
      {!busy && !problem && page?.items.length === 0 && <p>{t("No profile fields have been saved.")}</p>}
      {!!page?.items.length && <ul>{page.items.map(item => <li key={item.key}>
        <a href={`/api/v1${endpoint}/${encodeURIComponent(item.key)}`} download>{t("Download {title} (JSON)",{title:item.title})}</a>
      </li>)}</ul>}
      {page?.next && !problem && <button type="button" disabled={busy}
        onClick={() => setRequest({after:page.next})}>{t("More saved field groups")}</button>}
    </>}
  </details>;
}
