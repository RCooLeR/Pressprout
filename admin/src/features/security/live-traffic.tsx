import {useId, useState} from "react";
import {ListTable} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {usePagedRows} from "../../desk/paged-rows";
import {GateNotices} from "./common";
import type {SecurityMessage} from "./common";
import type {Gate} from "./gate";
import type {GateHit} from "./security-api";
import {securityMessages} from "./security-messages";
import {filterHits, withProtection} from "./security-model";
import {ConfirmButton, RelativeTime, StatusPill, useNow, useRefreshEvery} from "./ui/parts";
import type {StatusTone} from "./ui/parts";
import {IPWithGeo, UserAgentCell} from "./ui/geo-badge";

const hitActions: Record<string, {label: SecurityMessage; tone: StatusTone}> = {
  allowed: {label: "Allowed", tone: "neutral"},
  detected: {label: "Detected", tone: "warn"},
  blocked: {label: "Blocked", tone: "bad"},
  rejected: {label: "Rejected", tone: "bad"},
  aborted: {label: "Aborted", tone: "neutral"},
};

/** How often the table asks Gate for new requests while it is open and not paused. */
const refreshMs = 5000;

// Gate's live traffic: every completed request of the last 24 hours in this server process (at
// most 512), with the client address, method, route label, status and Gate's decision. Refreshes
// every five seconds while the screen is visible; a row's address can be blocked in Gate's list.
export function LiveTraffic({gate}: {gate: Gate}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow(refreshMs);
  const id = useId();
  const [live, setLive] = useState(true);
  const [action, setAction] = useState("");
  const [search, setSearch] = useState("");
  useRefreshEvery(gate.reload, refreshMs, live && !gate.pending);
  const site = gate.data;
  const hits = site?.traffic ?? [];
  const rows = filterHits(hits, action, search);
  const paged = usePagedRows(rows, 50, `${action}\n${search}`);
  const policy = site?.active.policy;
  const blocked = new Set(policy?.protection?.block_ips ?? []);
  const block = (ip: string) => {
    if (policy?.protection) void gate.apply(withProtection(policy, {block_ips: [...policy.protection.block_ips, ip]}));
  };

  return <section className="ps-security-live" aria-labelledby={`${id}-heading`}>
    <h2 className="ps-security-heading" id={`${id}-heading`}>{t("Live traffic")}</h2>
    <GateNotices gate={gate}/>
    <ListTable<GateHit> label={t("Live traffic")} rows={paged.rows} rowKey={hit => hit.request_id} labels={labels.listTable}
      pagination={paged.pageCount > 1 ? {page: paged.page, pageCount: paged.pageCount, total: paged.total, labels: labels.paginationLabels, onPage: paged.setPage} : undefined}
      empty={hits.length ? t("No requests match these filters.") : t("No requests in the last 24 hours.")}
      filters={<div className="ps-security-filters">
        <div className="ps-security-filter">
          <label htmlFor={`${id}-action`}>{t("Gate action")}</label>
          <select id={`${id}-action`} className="form-select" value={action} onChange={event => setAction(event.target.value)}>
            <option value="">{t("Any action")}</option>
            {Object.entries(hitActions).map(([value, entry]) => <option key={value} value={value}>{t(entry.label)}</option>)}
          </select>
        </div>
        <div className="ps-security-filter">
          <label htmlFor={`${id}-search`}>{t("Search address, route or request ID")}</label>
          <input id={`${id}-search`} className="form-control" type="search" lang="en" value={search} onChange={event => setSearch(event.target.value)}/>
        </div>
        <button type="button" className="rc-button" aria-pressed={!live} onClick={() => setLive(value => !value)}>{live ? t("Pause") : t("Resume")}</button>
      </div>}
      columns={[
        {key: "time", header: t("Time"), primary: true, render: hit => <RelativeTime value={hit.time} now={now} locale={locale}/>},
        {key: "address", header: t("Address"), render: hit => <IPWithGeo ip={hit.ip} geo={hit.geo}/>},
        {key: "request", header: t("Request"), render: hit => <div className="ps-security-req-cell">
          <code lang="en">{hit.method}</code>{" "}
          <span lang="en" title={hit.target || hit.route}>{hit.target || hit.route}</span>
        </div>},
        {key: "client", header: <span lang="en">User-Agent</span>, render: hit => <UserAgentCell ua={hit.user_agent} fallback={hit.class === "crawler" ? t("Crawler") : "—"}/>},
        {key: "status", header: t("HTTP status"), render: hit => <code lang="en">{hit.status}</code>},
        {key: "action", header: t("Gate action"), render: hit => <>
          <StatusPill tone={hitActions[hit.action]?.tone ?? "neutral"}>{hitActions[hit.action] ? t(hitActions[hit.action].label) : hit.action}</StatusPill>
          {hit.rule_id ? <> <code lang="en">{hit.rule_id}</code></> : null}
          {hit.class === "crawler" && <> · {t("Crawler")}</>}
        </>},
        {key: "id", header: t("Request ID"), render: hit => <code className="ps-security-id" lang="en">{hit.request_id}</code>},
        {key: "block", header: <span className="visually-hidden">{t("Actions")}</span>, label: t("Actions"), render: hit =>
          hit.ip && policy?.protection && !blocked.has(hit.ip)
            ? <ConfirmButton label={t("Block")} ariaLabel={t("Block {address} in Aegrail Gate", {address: hit.ip})}
              question={t("Block {address} in Aegrail Gate?", {address: hit.ip})} confirmLabel={t("Block")} cancelLabel={t("Cancel")}
              disabled={gate.pending} onConfirm={() => block(hit.ip!)}/>
            : null},
      ]}/>
    <p className="ps-security-note">{live ? t("Refreshes every five seconds while this screen is open.") : t("Paused. Resume to see new requests.")}{" "}
      {t("Gate keeps up to 512 requests for 24 hours in this server process; a restart clears them.")}
      {site && !site.geoip_configured && <>{" "}<span lang="en">Set <code>--geoip-city-db</code> (<code>PRESSPROUT_GEOIP_CITY_DB</code>) with a local MaxMind GeoLite2-City.mmdb file to display country and city geolocation.</span></>}</p>
  </section>;
}
