import {useEffect, useRef, useState} from "react";
import {ListTable, Notice, ScreenHeader, ScreenOptions, useListSelection} from "@rcooler/react-admin";
import type {ListColumn, ListView} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {downloadState, formatCount, formatDownloadDate, isZero} from "./download-format";
import {accessLost, countDownloads, downloadStates, listDownloads, revokeDownload} from "./downloads-api";
import type {DownloadCounts, DownloadState, DownloadSummary} from "./downloads-api";
import {downloadsMessages, downloadsRevoked} from "./downloads-messages";
import {Badge} from "./ui/badge";

const perPageKey = "pressprout-downloads-per-page";
const columnsKey = "pressprout-downloads-hidden-columns";
const optionalColumns = ["versions", "downloads", "access", "date"] as const;

function storedPerPage() {
  try {
    const value = Number(localStorage.getItem(perPageKey));
    return Number.isInteger(value) && value >= 1 && value <= 100 ? value : 20;
  } catch { return 20; }
}
function storedHidden(): Set<string> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(columnsKey) ?? "[]");
    return new Set(Array.isArray(value) ? value.filter((key): key is string => typeof key === "string") : []);
  } catch { return new Set(); }
}

interface RevokeResult {revoked: number; failed: string}

// All downloads: state views with counts, a title search, the bulk Revoke and row actions, in the
// WordPress list layout. The API pages packages newest first by cursor, so the list keeps the
// cursor of every page it has seen.
export function DownloadsList({session, gardenID, location, onBusy, close}: {session: Session; gardenID?: string; location: DeskLocation; onBusy: (busy: boolean) => void; close: (message?: string) => void}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const rawStatus = location.query.get("status") ?? "";
  const status = (downloadStates as readonly string[]).includes(rawStatus) ? rawStatus as DownloadState : "";
  const search = (location.query.get("s") ?? "").slice(0, 255);
  const [draft, setDraft] = useState(search);
  const [perPage, setPerPage] = useState(storedPerPage);
  const [hidden, setHidden] = useState(storedHidden);
  const [items, setItems] = useState<DownloadSummary[]>([]);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(1);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [counts, setCounts] = useState<DownloadCounts>();
  const [result, setResult] = useState<RevokeResult>();
  const [revoking, setRevoking] = useState(false);
  const [revision, setRevision] = useState(0);
  const read = useRef<AbortController | null>(null);
  // Which garden a download belongs to matters only while the list shows several.
  const gardenName = (item: DownloadSummary) => !gardenID && (session.gardens?.length ?? 0) > 1
    ? session.gardens?.find(garden => garden.garden_id === item.garden_id)?.name : undefined;
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to downloads changed. Sign in again."));
    return true;
  };
  const selection = useListSelection(items.map(item => item.package_id));

  const load = async (target: number, known: string[]) => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setProblem("");
    try {
      const found = await listDownloads({status, s: search, after: known[target - 1] ?? "", limit: perPage, garden_id: gardenID}, request.signal);
      if (request.signal.aborted) return;
      setItems(found.items);
      setNext(found.next ?? "");
      setPage(target);
      if (found.next) setCursors(previous => [...previous.slice(0, target), found.next as string]);
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    setDraft(search);
    setCursors([""]);
    selection.clear();
    void load(1, [""]);
    return () => read.current?.abort();
  }, [status, search, perPage, revision, gardenID]);
  useEffect(() => {
    const request = new AbortController();
    countDownloads(gardenID, request.signal).then(found => { if (!request.signal.aborted) setCounts(found); })
      .catch(error => { if (!request.signal.aborted) deny(error); });
    return () => request.abort();
  }, [revision, gardenID]);
  useEffect(() => { onBusy(revoking); return () => onBusy(false); }, [revoking, onBusy]);

  const revoke = async (chosen: DownloadSummary[]) => {
    const open = chosen.filter(item => !item.revoked);
    if (revoking || !open.length) return;
    const question = open.length === 1 ? t("Revoke “{label}”? Its grants stop working at once. This cannot be undone.", {label: open[0].label})
      : t("Revoke {count} downloads? Their grants stop working at once. This cannot be undone.", {count: open.length});
    if (!window.confirm(question)) return;
    setRevoking(true);
    setResult(undefined);
    const outcome: RevokeResult = {revoked: 0, failed: ""};
    for (const item of open) {
      try {
        await revokeDownload(item.package_id);
        outcome.revoked++;
      } catch (error) {
        if (deny(error)) return;
        outcome.failed = errorText(error);
        break;
      }
    }
    setResult(outcome);
    setRevoking(false);
    setRevision(previous => previous + 1);
  };

  const stateLabel = (state: DownloadState) => state === "revoked" ? t("Revoked") : state === "expired" ? t("Expired") : t("Active");
  const columns: ListColumn<DownloadSummary>[] = [
    {key: "title", header: t("Title"), primary: true, render: item => {
      const state = downloadState(item);
      return <>
        <a className="ps-dl-title" href={deskHref("downloads/" + item.package_id)}><strong><bdi>{item.label}</bdi></strong></a>
        {state !== "active" && <span className="ps-dl-state"> — {stateLabel(state)}</span>}
        {gardenName(item) && <><br/><bdi className="ps-muted">{gardenName(item)}</bdi></>}
      </>;
    }},
    {key: "versions", header: t("Versions"), className: "ps-dl-number", render: item => formatCount(item.version_count, locale)},
    {key: "downloads", header: t("Downloads"), className: "ps-dl-number", render: item => formatCount(item.transfers, locale)},
    {key: "access", header: t("Access"), render: item => <AccessBadges item={item}/>},
    {key: "date", header: t("Date"), render: item => <>
      <span className="ps-dl-state">{stateLabel(downloadState(item))}</span><br/>
      {item.created_at ? <time dateTime={item.created_at}>{formatDownloadDate(item.created_at, locale, false)}</time> : <span className="ps-muted">{t("Unknown")}</span>}
    </>},
  ];
  const views: ListView[] = [
    // As in WordPress, a view starts a new list: it drops the search.
    {key: "all", label: t("All"), count: counts ? Number(counts.all) : undefined, current: !status, href: deskHref("downloads")},
    ...downloadStates.filter(state => state === "active" || state === status || (counts && !isZero(counts[state])))
      .map(state => ({key: state, label: stateLabel(state), count: counts ? Number(counts[state]) : undefined,
        current: status === state, href: deskHref("downloads", {status: state})})),
  ];
  const numbers = new Intl.NumberFormat(locale);
  const busy = revoking || pending;
  const everything = !status && !search;

  return <main className="ps-main ps-downloads" id="main">
    <ScreenHeader title={t("Downloads")} action={{label: t("Add new"), href: deskHref("downloads/new")}}
      meta={<ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
        columns={{legend: labels.columns, items: optionalColumns.map(key => ({key, label: String(columns.find(column => column.key === key)?.header), checked: !hidden.has(key)})),
          onToggle: (key, checked) => {
            const value = new Set(hidden);
            if (checked) value.delete(key); else value.add(key);
            setHidden(value);
            try { localStorage.setItem(columnsKey, JSON.stringify([...value])); } catch { /* This page keeps the choice. */ }
          }}}
        perPage={{label: labels.perPage, legend: labels.pagination, value: perPage, min: 1, max: 100, onApply: value => {
          setPerPage(value);
          try { localStorage.setItem(perPageKey, String(value)); } catch { /* This page keeps the choice. */ }
        }}}/>}>
      {search && <p className="ps-dl-lead">{t("Search results for “{search}”", {search})}</p>}
      {result && <Notice tone={result.failed ? "warning" : "success"} onDismiss={() => setResult(undefined)} dismissLabel={labels.dismiss}>
        <p>{deskPlural(locale, downloadsRevoked, result.revoked)}</p>
        {result.failed && <p>{t("Revoking stopped.")} <span lang="en">{result.failed}</span></p>}
      </Notice>}
    </ScreenHeader>
    <ListTable label={t("Downloads")} rows={items} rowKey={item => item.package_id} rowLabel={item => item.label} columns={columns}
      hiddenColumns={hidden} selection={selection} className="ps-dl-table"
      views={{label: t("Filter downloads by state"), views, formatCount: count => `(${numbers.format(count)})`}}
      search={{label: t("Search downloads"), buttonLabel: t("Search downloads"), value: draft, onChange: setDraft, disabled: revoking,
        onSubmit: value => navigate(deskHref("downloads", {status, s: value.trim()}))}}
      bulkActions={{label: labels.bulkActions, applyLabel: labels.apply, disabled: busy || !!problem,
        actions: [{value: "revoke", label: t("Revoke")}],
        onApply: () => void revoke(items.filter(item => selection.selected.has(item.package_id)))}}
      rowActions={item => [
        {key: "edit", label: t("Edit"), href: deskHref("downloads/" + item.package_id), ariaLabel: t("Edit “{label}”", {label: item.label})},
        {key: "statistics", label: t("Statistics"), href: deskHref("downloads/" + item.package_id, {box: "statistics"}),
          ariaLabel: t("Statistics of “{label}”", {label: item.label})},
        {key: "log", label: t("Log"), href: deskHref("downloads/logs", {package: item.package_id}), ariaLabel: t("Log of “{label}”", {label: item.label})},
        ...(item.revoked ? [] : [{key: "revoke", label: t("Revoke"), tone: "danger" as const, disabled: busy,
          ariaLabel: t("Revoke “{label}”", {label: item.label}), onSelect: () => void revoke([item])}]),
      ]}
      pagination={{page, hasNext: !!next, disabled: busy, labels: labels.paginationLabels, onPage: target => void load(target, cursors)}}
      loading={pending} labels={{...labels.listTable, loading: t("Loading downloads…")}}
      empty={everything ? <div className="ps-dl-empty">
        <p>{t("No downloads yet.")}</p>
        <p>{t("Choose Add new, or prepare one from a file’s details in the Media Library.")}</p>
      </div> : search ? t("No downloads match this search.") : t("No downloads in this view.")}
      problem={problem ? <Notice tone="error" inline>
        <p>{t("Could not load downloads.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button>
      </Notice> : undefined}/>
    <p className="ps-dl-note">{t("Downloads counts completed full and partial file responses over each download’s lifetime. The desk shows no reader identities.")}</p>
  </main>;
}

/** Public access requires an explicit selection, even on an unlimited package. */
export function AccessBadges({item}: {item: DownloadSummary}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const count = (value: DownloadSummary["grants_issued"]) => formatCount(value, locale);
  const badges = [
    item.public_version_id && !item.publication_unavailable && downloadState(item) === "active"
      ? <Badge key="access" tone="ok">{t("Public")}</Badge> : <Badge key="access" tone="off">{t("Private")}</Badge>,
    item.terms_required && <Badge key="terms">{t("Terms")}</Badge>,
    item.password_protected && <Badge key="password" tone="info">{t("Password")}</Badge>,
    !isZero(item.grant_quota) && <Badge key="quota" tone="off">{t("{issued} of {quota} grants", {issued: count(item.grants_issued), quota: count(item.grant_quota)})}</Badge>,
    !isZero(item.download_limit) && <Badge key="grant" tone="off">{t("{count} per grant", {count: count(item.download_limit ?? 0)})}</Badge>,
    !isZero(item.account_download_limit) && <Badge key="account" tone="off">{t("{count} per account", {count: count(item.account_download_limit ?? 0)})}</Badge>,
    item.expires_at && <Badge key="expiry" tone="warn">{t(downloadState(item) === "expired" ? "Expired {date}" : "Expires {date}",
      {date: formatDownloadDate(item.expires_at, locale, false)})}</Badge>,
    item.content_id && <Badge key="pinned" tone="info" title={item.content_id}>{t("Pinned to an article")}</Badge>,
  ].filter(Boolean);
  return <span className="ps-dl-badges">{badges}</span>;
}
