import {useEffect, useRef, useState} from "react";
import {api, APIError, writeJSON} from "./api";
import type {JSONInteger} from "./api";
import {useMessages} from "./desk-language";

const messages = {
  "Module actions": "Дії модулів",
  "Published revision {revision}": "Опублікована редакція {revision}",
  "Loading module actions…": "Завантаження дій модулів…",
  "No module actions are available for this published revision.": "Для цієї опублікованої редакції немає доступних дій модулів.",
  "Could not load module actions.": "Не вдалося завантажити дії модулів.",
  "This published revision is no longer available for module actions.": "Ця опублікована редакція більше не доступна для дій модулів.",
  "This account cannot use module actions.": "Цей обліковий запис не може виконувати дії модулів.",
  "This action is no longer available for the requested revision.": "Ця дія більше не доступна для запитаної редакції.",
  "Could not complete the module action.": "Не вдалося виконати дію модуля.",
  "Running {action}…": "Виконується дія «{action}»…",
  "Module action completed.": "Дію модуля виконано.",
  "Refresh actions": "Оновити дії",
  "Reading time": "Час читання",
  "Result": "Результат",
  "Audit ID": "Ідентифікатор аудиту",
  "Action ID": "Ідентифікатор дії",
  "Content ID": "Ідентифікатор матеріалу",
} as const;

interface Action {id: string; module_id: string; label?: string;}
interface Catalog {revision: JSONInteger; actions: Action[];}
interface Receipt {audit_id: string; action: string; content_id: string; revision: JSONInteger; data: Record<string, unknown>;}
type Problem = keyof typeof messages;

export function ArticleModuleActions({contentID, revision}: {contentID: string; revision: JSONInteger}) {
  const t = useMessages(messages);
  const [actions, setActions] = useState<Action[]>();
  const [loading, setLoading] = useState(false);
  const [running, setRunning] = useState<Action>();
  const [catalogProblem, setCatalogProblem] = useState<Problem>();
  const [actionProblem, setActionProblem] = useState<Problem>();
  const [receipt, setReceipt] = useState<Receipt>();
  const request = useRef<AbortController | null>(null);
  const refresh = useRef<HTMLButtonElement>(null);
  const details = useRef<HTMLDetailsElement>(null);
  useEffect(() => () => { request.current?.abort(); }, []);

  const label = (action: Action) => action.label?.trim() ||
    (action.id === "library.resource-tools.reading-time" ? t("Reading time") : action.id);
  const denied = (error: unknown) => error instanceof APIError && [401, 403].includes(error.status);
  const unavailable = (error: unknown) => error instanceof APIError && [404, 409, 412].includes(error.status);
  const revisionLabel = (value: JSONInteger) => t("Published revision {revision}", {revision: String(value)});

  const load = async (signal: AbortSignal) => {
    setLoading(true);
    setCatalogProblem(undefined);
    try {
      const catalog = await api<Catalog>(
        `/content/${encodeURIComponent(contentID)}/module-actions?revision=${encodeURIComponent(String(revision))}`,
        "GET", undefined, undefined, signal);
      if (signal.aborted) return;
      if (String(catalog.revision) !== String(revision)) throw new APIError(409, "Published revision changed.");
      setActions(catalog.actions);
    } catch (error) {
      if (signal.aborted) return;
      setActions(undefined);
      setCatalogProblem(denied(error) ? "This account cannot use module actions." :
        unavailable(error) ? "This published revision is no longer available for module actions." : "Could not load module actions.");
    } finally {
      if (!signal.aborted) setLoading(false);
    }
  };

  // A synchronous guard also covers clicks dispatched before React rerenders.
  const perform = async (work: (signal: AbortSignal) => Promise<void>) => {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    try { await work(controller.signal); }
    finally { if (request.current === controller) request.current = null; }
  };

  const run = (action: Action, trigger: HTMLButtonElement) => perform(async signal => {
    setRunning(action);
    setReceipt(undefined);
    setActionProblem(undefined);
    try {
      const result = await api<Receipt>(`/modules/actions/${encodeURIComponent(action.id)}`, "POST",
        {content_id: contentID, revision}, undefined, signal);
      if (!signal.aborted) setReceipt(result);
    } catch (error) {
      if (signal.aborted) return;
      if (denied(error) || unavailable(error)) {
        if (details.current?.open && document.activeElement === trigger) refresh.current?.focus();
        setActions(undefined);
        if (denied(error)) {
          setCatalogProblem("This account cannot use module actions.");
        } else {
          setActionProblem("This action is no longer available for the requested revision.");
          await load(signal);
        }
      } else {
        setActionProblem("Could not complete the module action.");
      }
    } finally {
      if (!signal.aborted) setRunning(undefined);
    }
  });

  const busy = loading || !!running;
  const reload = () => void perform(signal => {
    setActionProblem(undefined);
    setReceipt(undefined);
    return load(signal);
  });

  return <details className="ps-module-actions" ref={details} onToggle={event => { if (event.currentTarget.open) reload(); }}>
    <summary>{t("Module actions")}</summary>
    <p>{revisionLabel(revision)}</p>
    <div className="ps-actions"><button type="button" ref={refresh} aria-disabled={busy} onClick={reload}>{t("Refresh actions")}</button></div>
    <p role="status">{loading ? t("Loading module actions…") : running ? t("Running {action}…", {action: label(running)}) :
      actions?.length === 0 ? t("No module actions are available for this published revision.") : receipt ? t("Module action completed.") : ""}</p>
    {(catalogProblem || actionProblem) && <div className="ps-notice" role="alert">
      {actionProblem && <p>{t(actionProblem)}</p>}
      {catalogProblem && <p>{t(catalogProblem)}</p>}
    </div>}
    {!!actions?.length && <ul>{actions.map(action => <li key={action.id}>
      <button type="button" aria-disabled={busy} onClick={event => void run(action, event.currentTarget)}>{label(action)}</button>
      <div><code>{action.module_id}</code>{label(action) !== action.id && <> · <code>{action.id}</code></>}</div>
    </li>)}</ul>}
    {receipt && <section aria-label={t("Result")}>
      <strong>{t("Result")}</strong>
      <pre className="ps-ai-text">{writeJSON(receipt.data, true)}</pre>
      <dl>
        <div><dt>{t("Audit ID")}</dt><dd>{receipt.audit_id}</dd></div>
        <div><dt>{t("Action ID")}</dt><dd>{receipt.action}</dd></div>
        <div><dt>{t("Content ID")}</dt><dd>{receipt.content_id}</dd></div>
      </dl>
      <p>{revisionLabel(receipt.revision)}</p>
    </section>}
  </details>;
}
