import {ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {Session} from "../../api";
import {GateNotices, GateUnavailable, gatePanelHref, LoadProblem, SecurityScreen} from "./common";
import {GeoIPPanel} from "./geoip-panel";
import {useGate} from "./gate";
import {eventsMessages} from "./events-messages";
import {authenticatorAdoption, ipLists, lockouts, securityEvents} from "./security-api";
import type {GateEvent} from "./security-api";
import {securityMessages} from "./security-messages";
import {addressLockouts, adoptionTotals, eventCounts, percent, withMode} from "./security-model";
import {ConfirmButton, RelativeTime, StatTiles, StatusPill, useNow, useResource} from "./ui/parts";
import type {StatTile} from "./ui/parts";

// Security › Status: the firewall's state, the site's own protections at a glance and the
// newest firewall events. Aegrail findings stay unconnected until the Hub offers site access.
export function SecurityStatus({session}: {session: Session}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const lists = useResource(ipLists);
  const locks = useResource(lockouts);
  const adoption = useResource(authenticatorAdoption);
  const refusals = useResource(recentRefusals);
  const te = useMessages(eventsMessages);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const site = gate.data;
  const mode = site?.active.policy.mode;
  const counts = site ? eventCounts(site.events) : {};
  const rules = lists.data?.rules ?? [];
  const blocked = rules.filter(rule => rule.action === "block").length;
  const totals = adoption.data ? adoptionTotals(adoption.data.roles) : undefined;
  const lockedAccounts = locks.data?.accounts.length ?? 0;
  const lockedAddresses = locks.data ? addressLockouts(locks.data.scopes) : 0;

  const tiles: StatTile[] = [
    {key: "firewall", label: t("Aegrail Gate"), href: session.aegrail_gate ? deskHref("security/aegrail-gate") : undefined,
      value: !session.aegrail_gate ? t("Not enabled") : !site ? "…" : mode === "enforce" ? t("Enforcing") : t("Detect only"),
      tone: !session.aegrail_gate ? "neutral" : mode === "enforce" ? "ok" : "warn"},
    ...(session.aegrail_gate ? [{key: "events", label: t("Blocked in 24 hours"), href: deskHref("security/traffic"),
      value: site ? number(counts.blocked ?? 0) : "…"}] : []),
    {key: "lists", label: t("Blocked networks"), href: deskHref("security/ip-lists"), value: lists.data ? number(blocked) : "…"},
    {key: "refused", label: te("Refused requests in 24 hours"), href: deskHref("security/traffic"),
      value: refusals.data ? number(Object.values(refusals.data.last_24h ?? {}).reduce((sum, value) => sum + (value ?? 0), 0)) : "…"},
    {key: "locks", label: t("Locked out now"), href: deskHref("security/login"), tone: lockedAccounts + lockedAddresses ? "warn" : undefined,
      value: locks.data ? number(lockedAccounts + lockedAddresses) : "…"},
    {key: "authenticators", label: t("Accounts with an authenticator"), href: deskHref("security/login"),
      value: totals ? `${percent(totals.authenticator, totals.users)}%` : "…"},
  ];

  return <SecurityScreen title={t("Security")} lead={t("The firewall's state and the site's own protections. Every figure links to its screen.")}
    notices={<>
      {adoption.data && adoption.data.operators_without_total > 0 && <Notice tone="warning">
        {t("{count} site operators have no authenticator.", {count: number(adoption.data.operators_without_total)})}{" "}
        <a href={deskHref("security/login")}>{t("Review login security")}</a>
      </Notice>}
      {lists.data?.forwarding_headers_ignored && <Notice tone="warning">
        <span lang="en">Reverse proxy detected ({lists.data.transport_peer ?? lists.data.client_address}), but forwarding headers are ignored. Start the server with <code>--trusted-proxy private</code> (or <code>PRESSPROUT_TRUSTED_PROXIES</code>) so real client IP addresses are detected.</span>
      </Notice>}
      {gate.error !== undefined && <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={gate.reload}/>}
    </>}>
    <StatTiles label={t("Security at a glance")} tiles={tiles}/>
    <div className="ps-security-columns">
      <div className="ps-security-main">
        <PostBox title={t("Aegrail Gate firewall")}>
          {!session.aegrail_gate && <GateUnavailable/>}
          {session.aegrail_gate && !site && !gate.error && <p role="status">{t("Reading the firewall state…")}</p>}
          {site && <>
            <GateNotices gate={gate}/>
            <dl className="ps-security-facts">
              <dt>{t("Mode")}</dt>
              <dd><StatusPill tone={mode === "enforce" ? "ok" : "warn"}>{mode === "enforce" ? t("Enforcing") : t("Detect only")}</StatusPill>{" "}
                {mode === "enforce" ? t("Requests that match a detector are refused.") : t("Matches are recorded, nothing is refused by a detector.")}</dd>
              <dt>{t("Policy")}</dt>
              <dd>{t("Revision {version}, activated", {version: number(site.active.version)})}{" "}<RelativeTime value={site.active.created_at} now={now} locale={locale}/></dd>
              <dt>{t("Rules")}</dt>
              <dd>{t("The OWASP Core Rule Set bundled with this server build. Gate downloads nothing at run time, so rules change only with a new build.")}</dd>
              <dt>{t("Rule events")}</dt>
              <dd>{t("{blocked} blocked, {detected} detected in the last 24 hours on this server process.", {blocked: number(counts.blocked ?? 0), detected: number(counts.detected ?? 0)})}</dd>
            </dl>
            <div className="ps-security-actions">
              {mode === "enforce"
                ? <ConfirmButton label={t("Switch to detect only")} question={t("Stop refusing requests that match a detector?")} confirmLabel={t("Switch to detect only")}
                  cancelLabel={t("Cancel")} disabled={gate.pending} onConfirm={() => void gate.apply(withMode(site.active.policy, "detect-only"))}/>
                : <ConfirmButton label={t("Switch to enforce")} question={t("Refuse requests that match a detector from now on?")} confirmLabel={t("Switch to enforce")}
                  cancelLabel={t("Cancel")} disabled={gate.pending} onConfirm={() => void gate.apply(withMode(site.active.policy, "enforce"))}/>}
              <a className="rc-button" href={gatePanelHref("overview")}>{t("Open the firewall panel")}</a>
            </div>
          </>}
        </PostBox>
        {site && <h2 className="ps-security-heading">{t("Newest firewall events")}</h2>}
        {site && <ListTable<GateEvent> label={t("Newest firewall events")} rows={site.events.slice(0, 8)} rowKey={event => event.request_id + event.rule_id + event.time}
          labels={labels.listTable} empty={t("No rule events in the last 24 hours.")}
          columns={[
            {key: "time", header: t("Time"), primary: true, render: event => <RelativeTime value={event.time} now={now} locale={locale}/>},
            {key: "action", header: t("Action"), render: event => <StatusPill tone={event.action === "blocked" ? "bad" : "warn"}>{event.action === "blocked" ? t("Blocked") : t("Detected")}</StatusPill>},
            {key: "rule", header: t("Rule"), render: event => <code lang="en">{event.rule_id}</code>},
            {key: "route", header: t("Route"), render: event => <span lang="en">{event.route}</span>},
          ]}/>}
      </div>
      <aside className="ps-security-aside">
        <PostBox title={t("Site protections")}>
          {lists.error !== undefined && <LoadProblem message={t("Could not load the IP lists.")} error={lists.error} retry={lists.reload}/>}
          <dl className="ps-security-facts">
            <dt>{t("IP lists")}</dt>
            <dd>{lists.data ? t("{blocked} blocked and {allowed} allowed networks", {blocked: number(blocked), allowed: number(rules.length - blocked)}) : "…"}{" "}
              <a href={deskHref("security/ip-lists")}>{t("Manage")}</a></dd>
            <dt>{t("Lockouts")}</dt>
            <dd>{locks.data ? t("{accounts} accounts and {addresses} addresses locked out", {accounts: number(lockedAccounts), addresses: number(lockedAddresses)}) : "…"}{" "}
              <a href={deskHref("security/login")}>{t("Review")}</a></dd>
            <dt>{t("Authenticators")}</dt>
            <dd>{totals ? t("{enrolled} of {users} accounts", {enrolled: number(totals.authenticator), users: number(totals.users)}) : "…"}</dd>
            <dt>{t("Rate limits")}</dt>
            <dd><a href={deskHref("security/rate-limits")}>{t("Sign-in and recovery limits")}</a></dd>
          </dl>
        </PostBox>
        <PostBox title={t("Aegrail findings")}>
          <p className="ps-security-note"><StatusPill tone="neutral">{t("Not connected")}</StatusPill>{" "}
            {t("This site is not linked to an Aegrail Hub. The Hub offers no site-scoped access for a CMS yet, so no findings are shown here.")}</p>
        </PostBox>
      </aside>
    </div>
    <GeoIPPanel/>
  </SecurityScreen>;
}

// The tile needs only the 24-hour totals that come with the first page.
const recentRefusals = (signal: AbortSignal) => securityEvents({}, signal);
