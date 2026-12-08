import {useEffect, useState} from "react";
import {ListTable, Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {eventsMessages} from "./events-messages";
import {addIPRule, securityEventKinds, securityEvents} from "./security-api";
import type {SecurityEvent, SecurityEventKind, SecurityEventPage} from "./security-api";
import {RelativeTime, StatusPill, useNow} from "./ui/parts";
import type {StatusTone} from "./ui/parts";
import {IPWithGeo, UserAgentCell} from "./ui/geo-badge";

type Message = Extract<keyof typeof eventsMessages, string>;

export const eventKindLabels: Record<SecurityEventKind, Message> = {ip_blocked: "Block list", rate_limited: "Rate limit", locked_out: "Lockout"};
const eventKindTones: Record<SecurityEventKind, StatusTone> = {ip_blocked: "bad", rate_limited: "warn", locked_out: "warn"};
const scopeLabels: Record<string, Message> = {
  "source": "Sign-in limit per address", "account": "Sign-in limit per account",
  "password-reset-source": "Password reset limit per address", "password-reset-account": "Password reset limit per account",
  "password-reset-confirm": "Reset link limit per address", "recovery-address-account": "Recovery address limit per account",
  "oidc-source": "Organization sign-in limit per address",
};

/** What refused the requests of an event, as a catalog key and its values. */
export function eventScope(event: Pick<SecurityEvent, "kind" | "scope">): {message: Message; values?: Record<string, string>} {
  if (event.kind === "ip_blocked") return {message: "Block entry {network}", values: {network: event.scope}};
  const known = scopeLabels[event.scope];
  return known ? {message: known} : {message: "Limit {scope}", values: {scope: event.scope}};
}

/** The kind and address filters of the events table, read from the address. */
export function readEventFilter(query: URLSearchParams): {kind: SecurityEventKind | ""; address: string} {
  const kind = query.get("kind") ?? "";
  return {kind: (securityEventKinds as readonly string[]).includes(kind) ? kind as SecurityEventKind : "", address: (query.get("address") ?? "").trim()};
}

const eventsHref = (kind: string, address: string) => deskHref("security/traffic", {kind: kind || undefined, address: address || undefined});

// Persisted refusals with full client addresses (block list, rate limits, lockouts), newest first.
// The kind and address filters live in the address; "Block for 24 hours" adds a temporary block.
export function SecurityEvents({query}: {query: URLSearchParams}) {
  const t = useMessages(eventsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const {kind, address} = readEventFilter(query);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [attempt, setAttempt] = useState(0);
  const [search, setSearch] = useState(address);
  const [loaded, setLoaded] = useState<{key: string; page?: SecurityEventPage; failed?: string}>();
  const [feedback, setFeedback] = useState<{tone: "success" | "error"; text: string}>();
  const [pending, setPending] = useState(false);
  const before = cursors[cursors.length - 1];
  const key = JSON.stringify([kind, address, before, attempt]);
  const current = loaded?.key === key ? loaded : undefined;
  const page = current?.page;
  useEffect(() => { setCursors([""]); setSearch(address); }, [kind, address]);
  useEffect(() => {
    const controller = new AbortController();
    securityEvents({kind, address, before, locale}, controller.signal).then(
      value => { if (!controller.signal.aborted) setLoaded({key, page: value}); },
      error => { if (!controller.signal.aborted) setLoaded({key, failed: errorText(error)}); });
    return () => controller.abort();
  }, [key, kind, address, before]);

  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const block = async (event: SecurityEvent) => {
    setPending(true);
    setFeedback(undefined);
    try {
      await addIPRule({network: event.address, action: "block", note: t(eventKindLabels[event.kind]), duration: "24h"});
      setFeedback({tone: "success", text: t("{address} is blocked for 24 hours.", {address: event.address})});
    } catch (error) {
      setFeedback({tone: "error", text: `${t("Could not block the address.")} ${errorText(error)}`});
    } finally {
      setPending(false);
    }
  };
  const days = page?.retention_days ?? 14;
  const rows = Array.isArray(page?.events) ? page.events : [];
  const totals = page?.last_24h;
  return <section className="ps-security-events" aria-labelledby="ps-security-events-title">
    <h2 className="ps-security-heading" id="ps-security-events-title">{t("Refused requests")}</h2>
    <p className="ps-security-note">{t("Requests the site refused, with the full client address: its block list, the per-address sign-in and recovery limits, and account lockouts. Kept for {days} days.", {days: number(days)})}</p>
    {page && !page.recording && <Notice tone="warning" inline>{t("This server does not record refused requests.")}</Notice>}
    {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>{feedback.text}</Notice>}
    <ListTable<SecurityEvent> label={t("Refused requests")} rows={rows} rowKey={event => event.id} labels={labels.listTable}
      loading={!current}
      problem={current?.failed && <Notice tone="error" inline>{t("Could not load the refused requests.")} <span lang="en">{current.failed}</span></Notice>}
      empty={address ? t("No refused requests from {address}.", {address}) : kind ? t("No refused requests of this kind.") : t("No refused requests in the last {days} days.", {days: number(days)})}
      views={{label: t("Filter refused requests by kind"), views: [
        {key: "all", label: t("All"), current: kind === "", href: eventsHref("", address)},
        ...securityEventKinds.map(value => ({key: value, label: t(eventKindLabels[value]), current: kind === value, href: eventsHref(value, address)})),
      ]}}
      search={{label: t("Search by IP address"), value: search, onChange: setSearch, buttonLabel: t("Show requests"),
        onSubmit: value => navigate(eventsHref(kind, value.trim()))}}
      pagination={{page: cursors.length, hasNext: Boolean(page?.next), labels: labels.paginationLabels, disabled: !current,
        onPage: target => setCursors(previous => target > previous.length && page?.next ? [...previous, page.next] : previous.slice(0, Math.max(1, target)))}}
      rowActions={event => [
        {key: "address", label: t("Only this address"), href: eventsHref(kind, event.address)},
        {key: "block", label: t("Block for 24 hours"), ariaLabel: t("Block {address} for 24 hours", {address: event.address}), disabled: pending, onSelect: () => void block(event)},
      ]}
      columns={[
        {key: "address", header: t("Address"), primary: true, render: event => <IPWithGeo ip={event.address} geo={event.geo}/>},
        {key: "kind", header: t("Kind"), render: event => <StatusPill tone={eventKindTones[event.kind]}>{t(eventKindLabels[event.kind])}</StatusPill>},
        {key: "request", header: <span lang="en">Path</span>, render: event => event.sample_path || event.sample_method
          ? <span lang="en" title={event.sample_path}>{event.sample_method && <code>{event.sample_method}</code>}{" "}{event.sample_path}</span>
          : <span className="ps-muted">—</span>},
        {key: "ua", header: <span lang="en">User-Agent</span>, render: event => <UserAgentCell ua={event.sample_user_agent}/>},
        {key: "last", header: t("Last refusal"), render: event => <RelativeTime value={event.last_at} now={now} locale={locale}/>},
        {key: "scope", header: t("Refused by"), render: event => { const scope = eventScope(event); return t(scope.message, scope.values); }},
        {key: "attempts", header: t("Attempts"), render: event => number(event.attempts)},
        {key: "first", header: t("First refusal"), render: event => <RelativeTime value={event.first_at} now={now} locale={locale}/>},
      ]}/>
    {totals && <p className="ps-security-note">{t("{blocked} by the block list, {limited} by rate limits, {locked} by lockouts in the last 24 hours.",
      {blocked: number(totals.ip_blocked ?? 0), limited: number(totals.rate_limited ?? 0), locked: number(totals.locked_out ?? 0)})}</p>}
    <p className="ps-security-note">{t("Each server process collects repeated refusals from one address into one row for ten minutes and writes them every few seconds.")}
      {page && !page.geoip_configured && <>{" "}<span lang="en">Set <code>--geoip-city-db</code> (<code>PRESSPROUT_GEOIP_CITY_DB</code>) with a local MaxMind GeoLite2-City.mmdb file to display country and city geolocation.</span></>}</p>
  </section>;
}
