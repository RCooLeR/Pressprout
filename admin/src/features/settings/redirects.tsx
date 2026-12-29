import {useEffect, useId, useState} from "react";
import {ListTable, NavTabs, Notice, Pagination, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import type {GardenSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {DestinationSearch} from "./destination-search";
import {gardensMessages} from "./gardens-messages";
import {isStale, listExternalRedirects, listPrefixRedirects, listRedirects, redirectStatuses, removeArticleRedirect, removeExternalRedirect, removePrefixRedirect,
  saveArticleRedirect, saveExternalRedirect, savePrefixRedirect, statusLabels} from "./redirects-api";
import type {Destination, ExternalRedirect, ExternalRedirectPage, PrefixRedirect, PrefixRedirectPage, SiteRedirect, SiteRedirectPage} from "./redirects-api";
import {toolsMessages} from "./tools-messages";

type Message = keyof typeof toolsMessages;
type Feedback = {tone: "success" | "error" | "warning"; message: Message; detail?: string};
type View = "article" | "prefix" | "external";

// SEO › Redirects: article redirects, same-language prefix redirects, and external/custom/cross-garden redirects.
export function RedirectsScreen({view, garden, gardens = [], onOpenArticle, onBusy}: {
  view: View; garden?: GardenSummary; gardens?: readonly GardenSummary[];
  onOpenArticle: (id: string) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(toolsMessages);
  const tg = useMessages(gardensMessages);
  const {locale} = useDeskLanguage();
  const subGarden = garden && !garden.main ? garden : undefined;
  const gardenKey = subGarden?.key ?? "";
  return <main id="main" className="ps-main ps-tools-screen ps-redirects-tool" lang={locale}>
    <ScreenHeader title={t("Redirects")}>
      <p className="ps-screen-lead">{t("Every redirect on this site. An article redirect sends one old path to an article and follows it when the article moves; a prefix redirect moves a whole section.")}</p>
      {subGarden && <Notice tone="info"><p>{tg("Viewing redirects for garden: {name}", {name: subGarden.name})}</p></Notice>}
    </ScreenHeader>
    <NavTabs label={t("Redirect kinds")} items={[
      {key: "article", label: t("Article redirects"), href: deskHref("tools/redirects"), current: view === "article"},
      {key: "prefix", label: t("Prefix redirects"), href: deskHref("tools/redirects", {view: "prefix"}), current: view === "prefix"},
      {key: "external", label: t("External & custom redirects"), href: deskHref("tools/redirects", {view: "external"}), current: view === "external"},
    ]}/>
    {view === "article" ? <ArticleRedirects key={`a:${gardenKey}`} gardenKey={gardenKey} onOpenArticle={onOpenArticle} onBusy={onBusy}/>
      : view === "prefix" ? <PrefixRedirects key={`p:${gardenKey}`} gardenKey={gardenKey} onBusy={onBusy}/>
      : <ExternalRedirects key={`e:${gardenKey}`} gardenKey={gardenKey} gardens={gardens} onBusy={onBusy}/>}
  </main>;
}

function StatusSelect({value, onChange, id, disabled}: {value: number; onChange: (status: number) => void; id?: string; disabled?: boolean}) {
  const t = useMessages(toolsMessages);
  return <select id={id} className="form-select" value={value} disabled={disabled} onChange={event => onChange(Number(event.target.value))}>
    {redirectStatuses.map(status => <option key={status} value={status}>{t(statusLabels[status])}</option>)}
  </select>;
}

function FeedbackNotice({feedback, onDismiss}: {feedback?: Feedback; onDismiss: () => void}) {
  const t = useMessages(toolsMessages);
  const labels = useAdminPatternLabels();
  if (!feedback) return null;
  return <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={onDismiss}>
    {t(feedback.message)}{feedback.detail && <> <span lang="en">{feedback.detail}</span></>}
  </Notice>;
}

function ArticleRedirects({gardenKey, onOpenArticle, onBusy}: {gardenKey: string; onOpenArticle: (id: string) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(toolsMessages);
  const labels = useAdminPatternLabels();
  const ids = useId();
  const [search, setSearch] = useState("");
  const [applied, setApplied] = useState("");
  const [cursors, setCursors] = useState<string[]>([""]);
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{key: string; page?: SiteRedirectPage; failed?: string}>();
  const [feedback, setFeedback] = useState<Feedback>();
  const [pending, setPending] = useState(false);
  const [path, setPath] = useState("");
  const [destination, setDestination] = useState<Destination>();
  const [choosing, setChoosing] = useState(false);
  const [status, setStatus] = useState(301);
  const [editing, setEditing] = useState<{path: string; status: number}>();
  const after = cursors[cursors.length - 1];
  const key = JSON.stringify([applied, after, attempt]);
  const current = loaded?.key === key ? loaded : undefined;
  const page = current?.page;

  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    listRedirects(after, applied, controller.signal, gardenKey).then(
      value => { if (!controller.signal.aborted) setLoaded({key, page: value}); },
      error => { if (!controller.signal.aborted) setLoaded({key, failed: errorText(error)}); });
    return () => controller.abort();
  }, [key, after, applied]);

  const reload = () => { setCursors([""]); setAttempt(value => value + 1); };
  async function mutate(action: () => Promise<unknown>, success: Message) {
    setPending(true);
    setFeedback(undefined);
    try {
      await action();
      setFeedback({tone: "success", message: success});
      return true;
    } catch (error) {
      setFeedback(error instanceof APIError && error.status === 409
        ? {tone:"warning", message: (error.payload as {type?: string})?.type === "urn:pressprout:problem:redirect-exists"
          ? "This redirect already exists. Use Change status to edit it."
          : "This address is already in use. Choose a different source path."}
        : isStale(error) ? {tone: "warning", message: "This changed elsewhere. The list is up to date again; try once more."}
        : {tone: "error", message: "Could not save the redirect.", detail: errorText(error)});
      return false;
    } finally {
      setPending(false);
      reload();
    }
  }
  async function add() {
    if (!destination || !path.trim()) return;
    if (await mutate(() => saveArticleRedirect(destination.content_id, path.trim(), status), "Redirect added.")) {
      setPath("");
      setDestination(undefined);
      setStatus(301);
    }
  }

  return <>
    <FeedbackNotice feedback={feedback} onDismiss={() => setFeedback(undefined)}/>
    <form className="ps-redirect-form" aria-label={t("Add redirect")} onSubmit={event => { event.preventDefault(); void add(); }}>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-path`}>{t("From path")}</label>
        <input id={`${ids}-path`} className="form-control" value={path} maxLength={1536} required placeholder="/old-guide" disabled={pending}
          onChange={event => setPath(event.target.value)}/>
      </div>
      <div className="ps-redirect-field ps-redirect-destination">
        <span id={`${ids}-to`}>{t("To article")}</span>
        {destination && !choosing ? <div className="ps-inline-controls" aria-labelledby={`${ids}-to`} role="group">
          <span><bdi>{destination.title}</bdi> {destination.path && <code lang="en">{destination.path}</code>}</span>
          <button type="button" className="rc-button" disabled={pending} onClick={() => setChoosing(true)}>{t("Change article")}</button>
        </div> : <DestinationSearch label={t("Redirect destination")} autoFocus={choosing}
          onCancel={destination ? () => setChoosing(false) : undefined}
          onSelect={choice => { setDestination(choice); setChoosing(false); }}/>}
      </div>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-status`}>{t("Status")}</label>
        <StatusSelect id={`${ids}-status`} value={status} onChange={setStatus} disabled={pending}/>
      </div>
      <div className="ps-redirect-submit">
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !destination || !path.trim()}>{t("Add redirect")}</button>
      </div>
    </form>
    <ListTable<SiteRedirect> label={t("Article redirects")} rows={page?.items ?? []} rowKey={row => row.path} labels={labels.listTable}
      loading={!current} problem={current?.failed && <Notice tone="error" inline>
        {t("Could not load the redirects.")} <span lang="en">{current.failed}</span>{" "}
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
      empty={applied ? t("No redirects match “{search}”.", {search: applied}) : t("No redirects yet.")}
      search={{label: t("Search paths"), value: search, onChange: setSearch, onSubmit: value => { setApplied(value.trim()); setCursors([""]); }}}
      pagination={{page: cursors.length, hasNext: !!page?.next, labels: labels.paginationLabels, disabled: !current,
        onPage: target => setCursors(previous => target > previous.length && page?.next ? [...previous, page.next] : previous.slice(0, Math.max(1, target)))}}
      rowActions={row => [
        {key: "status", label: t("Change status"), ariaLabel: t("Change status of {path}", {path: row.path}), disabled: pending,
          onSelect: () => setEditing({path: row.path, status: row.status})},
        {key: "open", label: t("Open article"), ariaLabel: t("Open the article of {path}", {path: row.path}), onSelect: () => onOpenArticle(row.content_id)},
        {key: "remove", label: t("Remove"), tone: "danger", ariaLabel: t("Remove redirect {path}", {path: row.path}), disabled: pending,
          onSelect: () => {
            if (window.confirm(t("Remove the redirect from {path}?", {path: row.path}))) {
              void mutate(() => removeArticleRedirect(row.content_id, row.path, row.version), "Redirect removed.");
            }
          }},
      ]}
      columns={[
        {key: "from", header: t("From"), primary: true, render: row => <code lang="en">{row.path}</code>},
        {key: "to", header: t("To"), render: row => <span className="ps-redirect-target"><bdi lang={row.locale}>{row.title}</bdi>
          {row.public && row.target_path ? <code lang="en">{row.target_path}</code> : <span className="ps-badge is-pending">{t("Not public")}</span>}</span>},
        {key: "status", header: t("Status"), render: row => editing?.path === row.path
          ? <form className="ps-inline-controls" onSubmit={event => {
              event.preventDefault();
              const chosen = editing.status;
              setEditing(undefined);
              void mutate(() => saveArticleRedirect(row.content_id, row.path, chosen, row.version), "Redirect saved.");
            }}>
              <StatusSelect value={editing.status} onChange={value => setEditing({path: row.path, status: value})} disabled={pending}/>
              <button type="submit" className="rc-button" disabled={pending}>{t("Save status")}</button>
              <button type="button" className="rc-button" onClick={() => setEditing(undefined)}>{t("Cancel")}</button>
            </form>
          : row.status},
        {key: "language", header: t("Language"), render: row => row.locale},
      ]}/>
    <p className="ps-settings-note">{t("Moving an article to a new address keeps the old one as a 308 redirect. Withdrawing an article removes its redirects.")}</p>
  </>;
}

function PrefixRedirects({gardenKey, onBusy}: {gardenKey: string; onBusy: (busy: boolean) => void}) {
  const t = useMessages(toolsMessages);
  const labels = useAdminPatternLabels();
  const ids = useId();
  const [cursors, setCursors] = useState<string[]>([""]);
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{key: string; page?: PrefixRedirectPage; failed?: string}>();
  const [feedback, setFeedback] = useState<Feedback>();
  const [pending, setPending] = useState(false);
  const [draft, setDraft] = useState({source: "", target: "", status: 301, version: 0});
  const after = cursors[cursors.length - 1];
  const key = JSON.stringify([after, attempt]);
  const current = loaded?.key === key ? loaded : undefined;
  const page = current?.page;

  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    listPrefixRedirects(after, controller.signal, gardenKey).then(
      value => { if (!controller.signal.aborted) setLoaded({key, page: value}); },
      error => { if (!controller.signal.aborted) setLoaded({key, failed: errorText(error)}); });
    return () => controller.abort();
  }, [key, after]);

  async function mutate(action: () => Promise<unknown>, success: Message) {
    setPending(true);
    setFeedback(undefined);
    try {
      await action();
      setFeedback({tone: "success", message: success});
      setDraft({source: "", target: "", status: 301, version: 0});
    } catch (error) {
      setFeedback(isStale(error) ? {tone: "warning", message: "This rule changed elsewhere. Choose Edit in the refreshed list, review the latest values and reapply your changes."}
        : {tone: "error", message: "Could not save the redirect.", detail: errorText(error)});
    } finally {
      setPending(false);
      setCursors([""]);
      setAttempt(value => value + 1);
    }
  }

  return <>
    <FeedbackNotice feedback={feedback} onDismiss={() => setFeedback(undefined)}/>
    <form className="ps-redirect-form" aria-label={t("Save prefix redirect")} onSubmit={event => {
      event.preventDefault();
      void mutate(() => savePrefixRedirect({source: draft.source.trim(), target: draft.target.trim(), status: draft.status}, draft.version, gardenKey), "Prefix redirect saved.");
    }}>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-source`}>{t("Source prefix")}</label>
        <input id={`${ids}-source`} className="form-control" value={draft.source} required placeholder="/en/old/*" readOnly={draft.version > 0} disabled={pending}
          aria-describedby={`${ids}-help`} onChange={event => setDraft({...draft, source: event.target.value})}/>
      </div>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-target`}>{t("Target prefix")}</label>
        <input id={`${ids}-target`} className="form-control" value={draft.target} required placeholder="/en/new/*" disabled={pending}
          aria-describedby={`${ids}-help`} onChange={event => setDraft({...draft, target: event.target.value})}/>
      </div>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-status`}>{t("Status")}</label>
        <StatusSelect id={`${ids}-status`} value={draft.status} onChange={value => setDraft({...draft, status: value})} disabled={pending}/>
      </div>
      <div className="ps-redirect-submit">
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !draft.source.trim() || !draft.target.trim()}>{t("Save prefix redirect")}</button>
        {draft.version > 0 && <button type="button" className="rc-button" onClick={() => setDraft({source: "", target: "", status: 301, version: 0})}>{t("Cancel")}</button>}
      </div>
      <p id={`${ids}-help`} className="rc-form-description ps-redirect-help">{t("Two prefixes in the same language, each ending in /*, such as /en/old/* and /en/new/*. Exact routes and article redirects win.")}</p>
    </form>
    <ListTable<PrefixRedirect> label={t("Prefix redirects")} rows={page?.items ?? []} rowKey={row => row.source} labels={labels.listTable}
      loading={!current} empty={t("No prefix redirects.")}
      problem={current?.failed && <Notice tone="error" inline>{t("Could not load the redirects.")} <span lang="en">{current.failed}</span></Notice>}
      pagination={{page: cursors.length, hasNext: !!page?.next, labels: labels.paginationLabels, disabled: !current,
        onPage: target => setCursors(previous => target > previous.length && page?.next ? [...previous, page.next] : previous.slice(0, Math.max(1, target)))}}
      rowActions={row => [
        {key: "edit", label: t("Edit"), ariaLabel: t("Edit {source}", {source: row.source}), disabled: pending,
          onSelect: () => setDraft({source: row.source, target: row.target, status: row.status, version: row.version})},
        {key: "remove", label: t("Remove"), tone: "danger", ariaLabel: t("Remove {source}", {source: row.source}), disabled: pending,
          onSelect: () => {
            if (window.confirm(t("Remove the prefix redirect {source}?", {source: row.source}))) {
              void mutate(() => removePrefixRedirect(row.source, row.version, gardenKey), "Prefix redirect removed.");
            }
          }},
      ]}
      columns={[
        {key: "source", header: t("Source"), primary: true, render: row => <code lang="en">{row.source}</code>},
        {key: "target", header: t("Target"), render: row => <code lang="en">{row.target}</code>},
        {key: "status", header: t("Status"), render: row => row.status},
      ]}/>
  </>;
}

function ExternalRedirects({gardenKey, gardens, onBusy}: {gardenKey: string; gardens: readonly GardenSummary[]; onBusy: (busy: boolean) => void}) {
  const t = useMessages(toolsMessages);
  const labels = useAdminPatternLabels();
  const ids = useId();
  const [cursors, setCursors] = useState<string[]>([""]);
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{key: string; page?: ExternalRedirectPage; failed?: string}>();
  const [feedback, setFeedback] = useState<Feedback>();
  const [pending, setPending] = useState(false);
  const [draft, setDraft] = useState({source: "", target: "", targetGardenID: "", status: 301, version: 0});
  const after = cursors[cursors.length - 1];
  const key = JSON.stringify([gardenKey, after, attempt]);
  const current = loaded?.key === key ? loaded : undefined;
  const page = current?.page;

  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    listExternalRedirects(after, controller.signal, gardenKey).then(
      value => { if (!controller.signal.aborted) setLoaded({key, page: value}); },
      error => { if (!controller.signal.aborted) setLoaded({key, failed: errorText(error)}); });
    return () => controller.abort();
  }, [key, after, gardenKey]);

  async function mutate(action: () => Promise<unknown>, success: Message) {
    setPending(true);
    setFeedback(undefined);
    try {
      await action();
      setFeedback({tone: "success", message: success});
      setDraft({source: "", target: "", targetGardenID: "", status: 301, version: 0});
    } catch (error) {
      setFeedback(isStale(error) ? {tone: "warning", message: "This rule changed elsewhere. Choose Edit in the refreshed list, review the latest values and reapply your changes."}
        : {tone: "error", message: "Could not save the redirect.", detail: errorText(error)});
    } finally {
      setPending(false);
      setCursors([""]);
      setAttempt(value => value + 1);
    }
  }

  const gardenName = (id?: string) => gardens.find(g => g.garden_id === id)?.name;

  return <>
    <FeedbackNotice feedback={feedback} onDismiss={() => setFeedback(undefined)}/>
    <form className="ps-redirect-form" aria-label={t("Save external redirect")} onSubmit={event => {
      event.preventDefault();
      void mutate(() => saveExternalRedirect({
        source: draft.source.trim(),
        target: draft.target.trim(),
        target_garden_id: draft.targetGardenID || undefined,
        status: draft.status,
      }, draft.version, gardenKey), "External redirect saved.");
    }}>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-ext-source`}>{t("Source path")}</label>
        <input id={`${ids}-ext-source`} className="form-control" value={draft.source} required placeholder="/promo or /legacy/*"
          readOnly={draft.version > 0} disabled={pending} aria-describedby={`${ids}-ext-help`}
          onChange={event => setDraft({...draft, source: event.target.value})}/>
      </div>
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-ext-target`}>{t("Target URL or path")}</label>
        <input id={`${ids}-ext-target`} className="form-control" value={draft.target} required placeholder="https://example.com/offer or /guide#faq"
          disabled={pending} aria-describedby={`${ids}-ext-help`}
          onChange={event => setDraft({...draft, target: event.target.value})}/>
      </div>
      {gardens.length > 1 && <div className="ps-redirect-field">
        <label htmlFor={`${ids}-ext-garden`}>{t("Target garden (optional)")}</label>
        <select id={`${ids}-ext-garden`} className="form-select" value={draft.targetGardenID} disabled={pending}
          onChange={event => setDraft({...draft, targetGardenID: event.target.value})}>
          <option value="">{t("Current garden or external URL")}</option>
          {gardens.map(g => <option key={g.garden_id} value={g.garden_id}>{g.name} ({g.full_address})</option>)}
        </select>
      </div>}
      <div className="ps-redirect-field">
        <label htmlFor={`${ids}-ext-status`}>{t("Status")}</label>
        <StatusSelect id={`${ids}-ext-status`} value={draft.status} onChange={value => setDraft({...draft, status: value})} disabled={pending}/>
      </div>
      <div className="ps-redirect-submit">
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !draft.source.trim() || !draft.target.trim()}>{t("Save external redirect")}</button>
        {draft.version > 0 && <button type="button" className="rc-button" onClick={() => setDraft({source: "", target: "", targetGardenID: "", status: 301, version: 0})}>{t("Cancel")}</button>}
      </div>
      <p id={`${ids}-ext-help`} className="rc-form-description ps-redirect-help">{t("Supports exact paths (/old), wildcard prefixes (/old/*), #fragments, external https:// URLs, and cross-garden targets.")}</p>
    </form>
    <ListTable<ExternalRedirect> label={t("External & custom redirects")} rows={page?.items ?? []} rowKey={row => row.source} labels={labels.listTable}
      loading={!current} empty={t("No external or custom redirects.")}
      problem={current?.failed && <Notice tone="error" inline>{t("Could not load the redirects.")} <span lang="en">{current.failed}</span></Notice>}
      pagination={{page: cursors.length, hasNext: !!page?.next, labels: labels.paginationLabels, disabled: !current,
        onPage: target => setCursors(previous => target > previous.length && page?.next ? [...previous, page.next] : previous.slice(0, Math.max(1, target)))}}
      rowActions={row => [
        {key: "edit", label: t("Edit"), ariaLabel: t("Edit {source}", {source: row.source}), disabled: pending,
          onSelect: () => setDraft({source: row.source, target: row.target, targetGardenID: row.target_garden_id ?? "", status: row.status, version: row.version})},
        {key: "remove", label: t("Remove"), tone: "danger", ariaLabel: t("Remove {source}", {source: row.source}), disabled: pending,
          onSelect: () => {
            if (window.confirm(t("Remove the external redirect {source}?", {source: row.source}))) {
              void mutate(() => removeExternalRedirect(row.source, row.version, gardenKey), "External redirect removed.");
            }
          }},
      ]}
      columns={[
        {key: "source", header: t("Source"), primary: true, render: row => <code lang="en">{row.source}</code>},
        {key: "target", header: t("Target"), render: row => <>
          <code lang="en">{row.target}</code>
          {row.target_garden_id && gardenName(row.target_garden_id) && <span className="ps-badge" style={{marginLeft: "0.4rem"}}>{gardenName(row.target_garden_id)}</span>}
        </>},
        {key: "status", header: t("Status"), render: row => row.status},
      ]}/>
  </>;
}
