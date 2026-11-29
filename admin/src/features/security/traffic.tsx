import {ListTable, PostBox} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {Session} from "../../api";
import {GateUnavailable, gatePanelHref, LoadProblem, SecurityScreen} from "./common";
import {useGate} from "./gate";
import {LiveTraffic} from "./live-traffic";
import {SecurityEvents} from "./security-events";
import {ipLists} from "./security-api";
import type {GateEvent, IPRule} from "./security-api";
import {securityMessages} from "./security-messages";
import {eventCounts, filterEvents} from "./security-model";
import {RelativeTime, StatusPill, useNow, useResource} from "./ui/parts";

const actions = ["blocked", "detected"] as const;

// Security › Traffic: Gate's live traffic (private operator data in Gate's memory), the requests the
// firewall flagged or refused (sanitized rule events: a fixed route label, never the address, URL or
// query) and the refusals of the site's own block list. Visit counts belong to Analytics.
export function SecurityTraffic({session, query}: {session: Session; query: URLSearchParams}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const lists = useResource(ipLists);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const action = actions.find(value => value === query.get("action")) ?? "";
  const events = gate.data?.events ?? [];
  const counts = eventCounts(events);
  const refused = (lists.data?.rules ?? []).filter(rule => rule.action === "block" && rule.hits);
  // A Gate build that exposes live traffic in its JSON state; older builds keep it in the panel.
  const liveTraffic = Boolean(gate.data?.traffic);

  return <SecurityScreen title={t("Traffic")} lead={t("Requests passing the firewall now, the ones it flagged or refused, and refusals by the site's own block list. Visit statistics are in Analytics.")}>
    {session.aegrail_gate ? <>
      {gate.error !== undefined && <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={gate.reload}/>}
      {liveTraffic && <LiveTraffic gate={gate}/>}
      <h2 className="ps-security-heading">{t("Firewall rule events")}</h2>
      <ListTable<GateEvent> label={t("Firewall rule events")} rows={filterEvents(events, action)} rowKey={event => event.request_id + event.rule_id + event.time}
        labels={labels.listTable} loading={gate.loading && !gate.data}
        empty={action ? t("No events of this kind in the last 24 hours.") : t("No rule events in the last 24 hours.")}
        views={{label: t("Filter events by action"), views: [
          {key: "all", label: t("All"), count: events.length, current: action === "", href: deskHref("security/traffic")},
          {key: "blocked", label: t("Blocked"), count: counts.blocked ?? 0, current: action === "blocked", href: deskHref("security/traffic", {action: "blocked"})},
          {key: "detected", label: t("Detected"), count: counts.detected ?? 0, current: action === "detected", href: deskHref("security/traffic", {action: "detected"})},
        ]}}
        filters={<button type="button" className="rc-button" disabled={gate.loading} onClick={gate.reload}>{t("Refresh")}</button>}
        columns={[
          {key: "time", header: t("Time"), primary: true, render: event => <RelativeTime value={event.time} now={now} locale={locale}/>},
          {key: "action", header: t("Action"), render: event => <StatusPill tone={event.action === "blocked" ? "bad" : "warn"}>{event.action === "blocked" ? t("Blocked") : t("Detected")}</StatusPill>},
          {key: "rule", header: t("Rule"), render: event => <code lang="en">{event.rule_id}</code>},
          {key: "route", header: t("Route"), render: event => <span lang="en">{event.route}</span>},
          {key: "request", header: t("Request ID"), render: event => <code className="ps-security-id" lang="en">{event.request_id}</code>},
        ]}/>
      <p className="ps-security-note">{t("Gate keeps up to 256 events for 24 hours in this server process; a restart clears them.")}</p>
    </> : <PostBox title={t("Firewall rule events")}><GateUnavailable/></PostBox>}
    <SecurityEvents query={query}/>
    <div className="ps-security-columns">
      <div className="ps-security-main">
        {lists.error !== undefined && <LoadProblem message={t("Could not load the IP lists.")} error={lists.error} retry={lists.reload}/>}
        <h2 className="ps-security-heading">{t("Refused by the site's block list")}</h2>
        <ListTable<IPRule> label={t("Refused by the site's block list")} rows={refused} rowKey={rule => rule.id} labels={labels.listTable}
          loading={lists.loading && !lists.data}
          empty={lists.data?.counting_since ? <>{t("No request was refused since this server process started")}{" "}
            <RelativeTime value={lists.data.counting_since} now={now} locale={locale}/>.</> : t("No request was refused.")}
          columns={[
            {key: "network", header: t("Network"), primary: true, render: rule => <code lang="en">{rule.network}</code>},
            {key: "refusals", header: t("Refusals"), render: rule => number(rule.hits?.count ?? 0)},
            {key: "last", header: t("Last refusal"), render: rule => rule.hits ? <RelativeTime value={rule.hits.last} now={now} locale={locale}/> : "—"},
            {key: "note", header: t("Note"), render: rule => rule.note || "—"},
          ]}/>
        <p className="ps-security-note">{t("Counts belong to this server process and start again when it restarts. Nothing about a refused request is stored.")}</p>
      </div>
      <aside className="ps-security-aside">
        {liveTraffic ? <PostBox title={t("Firewall panel")}>
          <p className="ps-security-note">{t("The rule catalog, exceptions and policy history are in the firewall panel.")}</p>
          <a className="rc-button" href={gatePanelHref("events")}>{t("Open the firewall panel")}</a>
        </PostBox> : <PostBox title={t("Live traffic")}>
          {session.aegrail_gate
            ? <>
              <p className="ps-security-note">{t("Every request with its client address, method, status and Gate action is in the firewall panel, which refreshes every five seconds while it is open.")}</p>
              <a className="rc-button" href={gatePanelHref("traffic")}>{t("Open live traffic")}</a>
            </>
            : <p className="ps-security-note">{t("Without Aegrail Gate, Pressprout records no per-request traffic.")}</p>}
        </PostBox>}
      </aside>
    </div>
  </SecurityScreen>;
}
