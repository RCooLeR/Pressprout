import {useEffect, useId, useState} from "react";
import {ListTable, Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {actionLabel, logActions, stateLabels, stateTones} from "./labels";
import {listMail, mailHealth, mailStates, searchMail} from "./mail-api";
import type {MailHealth, MailLogItem, MailLogPage, MailState} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {DateTime, StatusPill} from "./ui/parts";

interface Filter {state: MailState | ""; action: string; q: string;}

function readFilter(query: URLSearchParams): Filter {
  const state = query.get("state") ?? "";
  return {state: (mailStates as readonly string[]).includes(state) ? state as MailState : "", action: query.get("action") ?? "", q: query.get("q") ?? ""};
}
const logHref = (filter: Partial<Filter>) => deskHref("tools/mail", {state: filter.state, action: filter.action, q: filter.q});

// The mail log in the list table pattern: views by delivery state with counts, a notification
// filter and a search by mail ID or outcome code. The filter lives in the address.
export function MailLog({query}: {query: URLSearchParams}) {
  const filter = readFilter(query);
  const [health, setHealth] = useState<MailHealth>();
  useEffect(() => {
    const controller = new AbortController();
    mailHealth(controller.signal).then(value => { if (!controller.signal.aborted) setHealth(value); }, () => undefined);
    return () => controller.abort();
  }, [query]); // counts follow every navigation
  // The address of a search stays in the page, never in the URL or the browser history.
  const [recipient, setRecipient] = useState("");
  // A new filter starts at the first page.
  return <>
    <AddressSearch available={health?.address_search} recipient={recipient} onSearch={setRecipient}/>
    <MailLogTable key={JSON.stringify([filter, recipient])} filter={filter} recipient={recipient} health={health}/>
  </>;
}

// Search by recipient address: the server compares a keyed digest of the address it keeps for the
// queue's retention window. The address itself is never stored after delivery, nor shown.
function AddressSearch({available, recipient, onSearch}: {available?: boolean; recipient: string; onSearch: (address: string) => void}) {
  const t = useMessages(mailMessages);
  const id = useId();
  const [address, setAddress] = useState(recipient);
  if (available === false) return <p className="ps-mail-note ps-mail-address-search">{t("Search by recipient address needs a mail search key on the server (--mail-search-key-file).")}</p>;
  return <form className="ps-mail-address-search" role="search" aria-labelledby={`${id}-address-label`}
    onSubmit={event => { event.preventDefault(); onSearch(address.trim()); }}>
    <label id={`${id}-address-label`} htmlFor={`${id}-address`}>{t("Find mail sent to an address")}</label>
    <input id={`${id}-address`} className="form-control" type="email" lang="en" autoComplete="off" maxLength={254} value={address}
      disabled={available === undefined} onChange={event => setAddress(event.target.value)}/>
    <button type="submit" className="rc-button" disabled={!address.trim()}>{t("Find mail")}</button>
    {recipient && <button type="button" className="rc-button" onClick={() => { setAddress(""); onSearch(""); }}>{t("Show all mail")}</button>}
  </form>;
}

function MailLogTable({filter, recipient, health}: {filter: Filter; recipient: string; health?: MailHealth}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const ids = useId();
  const [search, setSearch] = useState(filter.q);
  const [action, setAction] = useState(filter.action);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{key: string; page?: MailLogPage; failed?: string}>();
  const after = cursors[cursors.length - 1];
  const key = JSON.stringify([after, attempt]);
  const current = loaded?.key === key ? loaded : undefined;
  const page = current?.page;

  useEffect(() => {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]);
    (recipient ? searchMail(recipient, {state: filter.state, action: filter.action, after}, signal)
      : listMail({state: filter.state, action: filter.action, q: filter.q, after}, signal)).then(
      value => { if (!controller.signal.aborted) setLoaded({key, page: value}); },
      error => { if (!controller.signal.aborted) setLoaded({key, failed: errorText(error)}); });
    return () => controller.abort();
  }, [key, after, filter.state, filter.action, filter.q, recipient]);

  const counts = health?.counts;
  const total = counts ? mailStates.reduce((sum, state) => sum + (counts[state] ?? 0), 0) : undefined;
  const notification = (row: MailLogItem) => {
    const label = actionLabel(row.action);
    return label ? t(label) : row.action;
  };
  return <div className="ps-mail-log">
    <ListTable<MailLogItem> label={t("Mail messages")} rows={page?.items ?? []} rowKey={row => row.mail_id} labels={labels.listTable}
      rowLabel={row => `${notification(row)} ${row.mail_id}`}
      loading={!current}
      problem={current?.failed && <Notice tone="error" inline>
        {t("Could not load the mail log.")} <span lang="en">{current.failed}</span>{" "}
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
      empty={recipient ? t("No mail to this address in the last 7 days.") : filter.q ? t("No mail matches “{search}”.", {search: filter.q}) : t("No mail in this view.")}
      views={{label: t("Filter by delivery state"), formatCount: count => `(${new Intl.NumberFormat(locale).format(count)})`, views: [
        {key: "all", label: t("All"), count: total, current: filter.state === "", href: logHref({action: filter.action, q: filter.q})},
        ...mailStates.map(state => ({key: state, label: t(stateLabels[state]), count: counts?.[state], current: filter.state === state,
          href: logHref({...filter, state})})),
      ]}}
      search={{label: t("Search by mail ID or outcome code"), value: search, onChange: setSearch, buttonLabel: t("Search mail"),
        onSubmit: value => navigate(logHref({...filter, q: value.trim()}))}}
      filters={<form className="ps-mail-filter" onSubmit={event => { event.preventDefault(); navigate(logHref({...filter, action})); }}>
        <label className="visually-hidden" htmlFor={`${ids}-action`}>{t("Notification")}</label>
        <select id={`${ids}-action`} className="form-select" value={action} onChange={event => setAction(event.target.value)}>
          <option value="">{t("All notifications")}</option>
          {logActions.map(entry => <option key={entry.action} value={entry.action}>{t(entry.label)}</option>)}
        </select>
        <button type="submit" className="rc-button">{t("Filter")}</button>
        <button type="button" className="rc-button" disabled={!current} onClick={() => { setCursors([""]); setAttempt(value => value + 1); }}>{t("Refresh")}</button>
      </form>}
      pagination={{page: cursors.length, hasNext: Boolean(page?.next), labels: labels.paginationLabels, disabled: !current,
        onPage: target => setCursors(previous => target > previous.length && page?.next ? [...previous, page.next] : previous.slice(0, Math.max(1, target)))}}
      rowActions={row => [
        {key: "details", label: t("View details"), href: deskHref(`tools/mail/${row.mail_id}`)},
        ...row.state === "unknown" ? [{key: "resolve", label: t("Resolve"), href: deskHref(`tools/mail/${row.mail_id}`)}] : [],
      ]}
      columns={[
        {key: "notification", header: t("Notification"), primary: true, render: row => <>
          <a className="ps-mail-title" href={deskHref(`tools/mail/${row.mail_id}`)}>{notification(row)}</a>
          <code className="ps-mail-id" lang="en">{row.mail_id}</code>
        </>},
        {key: "state", header: t("Status"), render: row => <StatusPill tone={stateTones[row.state]}>{t(stateLabels[row.state])}</StatusPill>},
        {key: "locale", header: t("Language"), render: row => <span lang="en">{row.locale}</span>},
        {key: "attempts", header: t("Attempts"), render: row => new Intl.NumberFormat(locale).format(row.attempts)},
        {key: "outcome", header: t("Last outcome"), render: row => row.outcome_code ? <code lang="en">{row.outcome_code}</code> : "—"},
        {key: "queued", header: t("Queued"), render: row => <DateTime value={row.created_at} locale={locale} style="short"/>},
      ]}/>
  </div>;
}
