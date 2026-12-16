import {useEffect, useState} from "react";
import {ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import type {NotFoundReport as Report} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {usePagedRows} from "../../desk/paged-rows";
import {deskHref} from "../../desk/router";
import {isBotProbePath} from "./bot-probes";
import {DestinationSearch} from "./destination-search";
import {toolsMessages} from "./tools-messages";

type Miss = Report["items"][number];

// Tools › 404 report: the most requested missing paths on this host. "Create redirect" picks a
// public article and opens its Redirects box with the path filled in, ready to save.
export function NotFoundReport({canRedirect, onChoose}: {canRedirect: boolean; onChoose: (id: string, path: string) => void}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{attempt: number; report?: Report; error?: string}>();
  const [offset, setOffset] = useState(0);
  function showPaths(value: number) {
    setSource("");
    setOffset(value);
    setAttempt(n => n + 1);
  }
  const [source, setSource] = useState("");
  // Scanner noise is hidden at first, so the list starts with broken links that matter.
  const [hideBots, setHideBots] = useState(true);
  const current = result?.attempt === attempt ? result : undefined;
  const report = current?.report;
  const visibleItems = report ? (hideBots ? report.items.filter(item => !isBotProbePath(item.path)) : report.items) : [];
  const hiddenBotCount = report ? report.items.filter(item => isBotProbePath(item.path)).length : 0;
  const paged = usePagedRows(visibleItems, 50, String(hideBots) + offset);
  const number = new Intl.NumberFormat(locale);
  const date = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"});

  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(10_000)]);
    api<Report>("/reports/not-found" + (offset ? "?offset=" + offset : ""), "GET", undefined, undefined, signal).then(value => {
      if (!request.signal.aborted) setResult({attempt, report: value});
    }, error => {
      if (!request.signal.aborted) setResult({attempt, error: errorText(error)});
    });
    return () => request.abort();
  }, [attempt, offset]);

  return <main id="main" className="ps-main ps-tools-screen ps-not-found" lang={locale}>
    <ScreenHeader title={t("404 report")} actions={<>
      <button type="button" className="rc-button" disabled={!current} onClick={() => setAttempt(value => value + 1)}>{t("Refresh report")}</button>
      <a className="rc-button" href="/api/v1/reports/not-found.csv">{t("Download CSV")}</a>
    </>}>
      <p className="ps-screen-lead">{t("Up to 100 of the most requested missing paths on this public host over the last 30 days in the site time zone. The CSV includes all retained paths. The monitor records paths, counts and timestamps and keeps up to 2,048 distinct paths per day. Query strings and visitor details are excluded.")}</p>
      {current?.error && <Notice tone="error"><span lang="en">{current.error}</span></Notice>}
      {report && !report.enabled && <Notice tone="info">{t("The 404 monitor is off, so no new missing pages are counted.")} <a href={deskHref("analytics/settings")}>{t("Turn it on in Analytics settings")}</a></Notice>}
    </ScreenHeader>
    {source && <section className="ps-tool-box ps-not-found-redirect" aria-label={t("Redirect {path} to an article", {path: source})}>
      <h2>{t("Redirect {path} to an article", {path: source})}</h2>
      <div className="ps-tool-box-body">
        <p className="ps-settings-note">{t("Choosing an article opens its Redirects box with this path filled in, ready to save.")}</p>
        <DestinationSearch key={source} label={t("Redirect destination")} autoFocus onCancel={() => setSource("")}
          onSelect={choice => onChoose(choice.content_id, source)}/>
      </div>
    </section>}
    {!current && <p role="status">{t("Loading missing paths…")}</p>}
    {report && <ListTable<Miss> label={t("Missing paths")} rows={paged.rows} rowKey={item => item.path} labels={labels.listTable}
      pagination={paged.pageCount > 1 ? {page: paged.page, pageCount: paged.pageCount, total: paged.total, labels: labels.paginationLabels, onPage: paged.setPage} : undefined}
      filters={hiddenBotCount > 0 ? <label style={{display: "inline-flex", alignItems: "center", gap: "0.45rem", fontWeight: 500}}>
        <input type="checkbox" className="form-check-input" checked={hideBots} onChange={event => setHideBots(event.target.checked)}/>
        <span>{hideBots ? t("Hide common bot probes ({count} hidden)", {count: hiddenBotCount}) : t("Hide common bot probes")}</span>
      </label> : undefined}
      empty={<span role="status">{report.items.length ? t("All listed paths are hidden by the bot filter.") : t("No missing paths recorded in this period.")}</span>}
      rowActions={item => canRedirect ? [{key: "redirect", label: t("Create redirect"), ariaLabel: t("Create redirect for {path}", {path: item.path}),
        onSelect: () => setSource(source === item.path ? "" : item.path)}] : []}
      rowClassName={item => item.path === source ? "is-selected" : undefined}
      columns={[
        {key: "path", header: t("Path"), primary: true, render: item => <code lang="en">{item.path}</code>},
        {key: "hits", header: t("Hits"), render: item => number.format(Number(item.hits))},
        {key: "seen", header: t("Last seen"), render: item => <time dateTime={item.last_seen}>{date.format(new Date(item.last_seen))}</time>},
      ]}/>}
    {offset > 0 && <button type="button" className="rc-button" disabled={!current} onClick={() => showPaths(offset - 100)}>{t("Previous 100 paths")}</button>}
    {report?.items.length === 100 && <button type="button" className="rc-button" onClick={() => showPaths(offset + 100)}>{t("Next 100 paths")}</button>}
  </main>;
}
