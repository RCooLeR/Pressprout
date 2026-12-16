import {useEffect, useMemo, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, NavTabs, Notice, PostBox} from "@rcooler/react-admin";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {workspaceMessages} from "../../workspace-messages";
import {deskHref} from "../../desk/router";
import {GateNotices, GateUnavailable, LoadProblem, SecurityScreen} from "./common";
import {useGate} from "./gate";
import type {Gate} from "./gate";
import type {GatePolicy, GateRevision, GateRuleInfo} from "./security-api";
import {securityMessages} from "./security-messages";
import {withMode, withProtection} from "./security-model";
import {ConfirmButton, RelativeTime, StatusPill, useNow} from "./ui/parts";

const panelTabs = ["overview", "rules", "exceptions", "history", "access", "rate", "brute", "traffic", "events"] as const;
const nativeTabs = [
  {id: "overview", label: "Overview"},
  {id: "rules", label: "Rules"},
  {id: "exceptions", label: "Exceptions"},
  {id: "history", label: "History"},
] as const;

type NativeTab = (typeof nativeTabs)[number]["id"];

/** Kept for compatibility with deep-link URLs and tests that inspect the legacy panel URL. */
export function gatePanelSource(siteID: string | undefined, tab: string | null): string {
  const params = new URLSearchParams();
  if (siteID) params.set("site", siteID);
  params.set("tab", tab && (panelTabs as readonly string[]).includes(tab) ? tab : "overview");
  return `/api/v1/security/aegrail-gate?${params}`;
}

function resolveTab(tab: string | null): NativeTab {
  if (tab === "rules" || tab === "exceptions" || tab === "history") return tab;
  return "overview";
}

// Security › Aegrail Gate: native React management UI over Gate's versioned JSON API
// (mode, paranoia level, traffic switches, rules catalog / disabled rules, exceptions,
// and revision history with one-click rollback). No iframe by default.
export function GatePanel({session, query, onDirty, onBusy}: {
  session: Session; query: URLSearchParams; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const workspace = useMessages(workspaceMessages);
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const tab = resolveTab(query.get("tab"));
  const [showLegacyFrame, setShowLegacyFrame] = useState(false);

  const [dirtyVersion, setDirtyVersion] = useState<number>();
  const [discarded, setDiscarded] = useState(false);
  const version = gate.data?.active.version;
  const dirty = dirtyVersion !== undefined;
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(gate.pending); }, [gate.pending, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  useEffect(() => {
    if (gate.outcome || tab !== "overview" || showLegacyFrame) setDiscarded(false);
    else if (dirty && dirtyVersion !== version) setDiscarded(true);
  }, [dirty, dirtyVersion, version, gate.outcome, tab, showLegacyFrame]);

  const refresh = () => {
    gate.clearOutcome();
    gate.reload();
  };
  const toggleRawPanel = () => {
    if (!dirty || window.confirm(workspace("Leave without saving your changes?"))) setShowLegacyFrame(value => !value);
  };

  if (!session.aegrail_gate) {
    return <SecurityScreen title={t("Aegrail Gate")} lead={t("The firewall's own panel: the rule catalog, exceptions, live traffic with client addresses, temporary lockouts and policy history.")}>
      <PostBox title={t("Aegrail Gate")}><GateUnavailable/></PostBox>
    </SecurityScreen>;
  }

  const site = gate.data;
  const policy = site?.active.policy;

  return <SecurityScreen title={t("Aegrail Gate")} className="ps-security-panel"
    lead={t("The firewall's own panel: the rule catalog, exceptions, live traffic with client addresses, temporary lockouts and policy history.")}
    notices={<>
      {gate.error !== undefined && <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={refresh}/>}
      <GateNotices gate={gate}/>
      {discarded && <Notice tone="warning" inline dismissLabel={labels.dismiss} onDismiss={() => setDiscarded(false)}>
        {t("The firewall policy changed elsewhere. This screen now shows the current policy; repeat your change.")}
      </Notice>}
    </>}>
    <NavTabs label={t("Aegrail Gate sections")} items={nativeTabs.map(item => ({
      key: item.id,
      label: t(item.label),
      href: deskHref("security/aegrail-gate", item.id === "overview" ? undefined : {tab: item.id}),
      current: tab === item.id,
    }))}/>
    <div className="ps-security-actions">
      <button type="button" className="rc-button" disabled={gate.loading || gate.pending} onClick={refresh}>{t("Refresh")}</button>
      <a className="rc-button" href={deskHref("security/traffic")}>{t("Live traffic")}</a>
      <button type="button" className="rc-button" disabled={gate.pending} onClick={toggleRawPanel}>
        {showLegacyFrame ? t("Hide raw Gate HTML panel") : t("Raw Gate HTML panel")}
      </button>
    </div>
    {!site && gate.loading && <p role="status">{t("Reading the firewall state…")}</p>}
    {site && policy && !showLegacyFrame && <>
      {tab === "overview" && <GateOverviewTab key={site.active.version} onEdit={setDirtyVersion} gate={gate} policy={policy} active={site.active} locale={locale} now={now}/>}
      {tab === "rules" && <GateRulesTab gate={gate} policy={policy} catalog={site.catalog} labels={labels}/>}
      {tab === "exceptions" && <GateExceptionsTab gate={gate} policy={policy} labels={labels}/>}
      {tab === "history" && <GateHistoryTab gate={gate} history={site.history} activeVersion={site.active.version} locale={locale} now={now} labels={labels}/>}
    </>}
    {showLegacyFrame && <iframe className="ps-security-frame" title={t("Aegrail Gate")} src={gatePanelSource(session.site_id, query.get("tab"))}/>}
  </SecurityScreen>;
}

function GateOverviewTab({gate, policy, active, locale, now, onEdit}: {
  onEdit: (version: number | undefined) => void;
  gate: Gate; policy: GatePolicy; active: GateRevision; locale: string; now: Date;
}) {
  const t = useMessages(securityMessages);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const [paranoia, setParanoia] = useState(String(policy.paranoia_level ?? 1));
  const [wpProbes, setWpProbes] = useState(policy.protection?.wordpress_probes ?? true);
  const [brute, setBrute] = useState(policy.protection?.brute_force ?? true);
  const [rate, setRate] = useState(policy.protection?.rate_enabled ?? true);
  const changed = Number(paranoia) !== (policy.paranoia_level ?? 1) ||
    wpProbes !== (policy.protection?.wordpress_probes ?? true) ||
    brute !== (policy.protection?.brute_force ?? true) ||
    rate !== (policy.protection?.rate_enabled ?? true);

  useEffect(() => {
    onEdit(changed ? active.version : undefined);
    return () => onEdit(undefined);
  }, [changed, active.version, onEdit]);

  const saveSettings = () => {
    const base: GatePolicy = {...policy, paranoia_level: Number(paranoia)};
    const next = withProtection(base, {
      wordpress_probes: wpProbes,
      brute_force: brute,
      rate_enabled: rate,
    }) ?? base;
    void gate.apply(next);
  };

  return <div className="ps-security-columns">
    <div className="ps-security-main">
      <PostBox title={t("Mode")}>
        <dl className="ps-security-facts">
          <dt>{t("Mode")}</dt>
          <dd><StatusPill tone={policy.mode === "enforce" ? "ok" : "warn"}>{policy.mode === "enforce" ? t("Enforcing") : t("Detect only")}</StatusPill>{" "}
            {policy.mode === "enforce" ? t("Requests that match a detector are refused.") : t("Matches are recorded, nothing is refused by a detector.")}</dd>
          <dt>{t("Policy")}</dt>
          <dd>{t("Revision {version}, activated", {version: number(active.version)})}{" "}<RelativeTime value={active.created_at} now={now} locale={locale}/></dd>
          <dt>{t("Disabled rules")}</dt>
          <dd>{number((policy.disabled_rules ?? []).length)}</dd>
          <dt>{t("Exceptions")}</dt>
          <dd>{number((policy.exceptions ?? []).length)}</dd>
        </dl>
        <div className="ps-security-actions">
          {policy.mode === "enforce"
            ? <ConfirmButton label={t("Switch to detect only")} question={t("Stop refusing requests that match a detector?")} confirmLabel={t("Switch to detect only")}
              cancelLabel={t("Cancel")} disabled={gate.pending || gate.loading || changed} onConfirm={() => void gate.apply(withMode(policy, "detect-only"))}/>
            : <ConfirmButton label={t("Switch to enforce")} question={t("Refuse requests that match a detector from now on?")} confirmLabel={t("Switch to enforce")}
              cancelLabel={t("Cancel")} disabled={gate.pending || gate.loading || changed} onConfirm={() => void gate.apply(withMode(policy, "enforce"))}/>}
        </div>
      </PostBox>
      <PostBox title={t("Firewall sensitivity & protections")}>
        <form onSubmit={event => { event.preventDefault(); saveSettings(); }}>
          <FormTable>
            <FormTableRow label={t("OWASP CRS paranoia level")} description={t("Level 1 fits most CMS sites with minimal false positives. Higher levels add stricter inspection rules.")}>
              {control => <select {...control} className="form-select" value={paranoia} disabled={gate.pending} onChange={event => setParanoia(event.target.value)}>
                <option value="1">{t("1 — Standard (recommended)")}</option>
                <option value="2">{t("2 — Balanced")}</option>
                <option value="3">{t("3 — Strict")}</option>
                <option value="4">{t("4 — Maximum")}</option>
              </select>}
            </FormTableRow>
            <FormTableRow label={t("Traffic controls")} group>
              {() => <div className="ps-security-checks">
                <label className="ps-security-choice"><input type="checkbox" className="form-check-input" checked={rate} disabled={gate.pending} onChange={e => setRate(e.target.checked)}/> {t("Rate limiting")}</label>
                <label className="ps-security-choice"><input type="checkbox" className="form-check-input" checked={brute} disabled={gate.pending} onChange={e => setBrute(e.target.checked)}/> {t("Login & recovery brute-force lockouts")}</label>
                <label className="ps-security-choice"><input type="checkbox" className="form-check-input" checked={wpProbes} disabled={gate.pending} onChange={e => setWpProbes(e.target.checked)}/> {t("Reject WordPress probes (wp-login.php, xmlrpc.php, wp-admin)")}</label>
              </div>}
            </FormTableRow>
          </FormTable>
          <FormActions>
            <button type="submit" className="ps-primary btn btn-primary" disabled={gate.pending || gate.loading || !changed}>{t("Save firewall settings")}</button>
          </FormActions>
        </form>
      </PostBox>
    </div>
    <aside className="ps-security-aside">
      <PostBox title={t("Related screens")}>
        <ul className="ps-security-list">
          <li><a href={deskHref("security/ip-lists")}>{t("IP lists")}</a></li>
          <li><a href={deskHref("security/rate-limits")}>{t("Rate limits")}</a></li>
          <li><a href={deskHref("security/login")}>{t("Review login security")}</a></li>
          <li><a href={deskHref("security/traffic")}>{t("Live traffic")}</a></li>
        </ul>
      </PostBox>
    </aside>
  </div>;
}

function GateRulesTab({gate, policy, catalog, labels}: {
  gate: Gate; policy: GatePolicy; catalog?: GateRuleInfo[]; labels: ReturnType<typeof useAdminPatternLabels>;
}) {
  const t = useMessages(securityMessages);
  const workspace = useMessages(workspaceMessages);
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("");
  const [newRuleID, setNewRuleID] = useState("");
  const disabledSet = useMemo(() => new Set(policy.disabled_rules ?? []), [policy.disabled_rules]);

  const toggleRule = (id: number) => {
    const next = new Set(disabledSet);
    if (next.has(id)) next.delete(id); else next.add(id);
    void gate.apply({...policy, disabled_rules: [...next].sort((a, b) => a - b)});
  };

  const addDisabledRule = () => {
    const id = Number(newRuleID.trim());
    if (!Number.isInteger(id) || id < 1 || disabledSet.has(id)) return;
    setNewRuleID("");
    void gate.apply({...policy, disabled_rules: [...disabledSet, id].sort((a, b) => a - b)});
  };

  const categories = useMemo(() => [...new Set((catalog ?? []).map(r => r.category))].sort(), [catalog]);
  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return (catalog ?? []).filter(r =>
      (!category || r.category === category) &&
      (!needle || `${r.id} ${r.category} ${r.description} ${r.source}`.toLowerCase().includes(needle)));
  }, [catalog, search, category]);

  return <>
    <PostBox title={t("Disabled rule IDs")}>
      <p className="ps-security-note">{t("Disable an OWASP CRS rule globally if it causes false positives across the site. Prefer a route-specific exception when possible.")}</p>
      {(policy.disabled_rules ?? []).length === 0
        ? <p className="ps-security-note">{t("No rules are globally disabled.")}</p>
        : <div className="ps-security-chips">
          {(policy.disabled_rules ?? []).map(id => <span key={id} className="ps-security-chip">
            <code lang="en">{id}</code>
            <button type="button" className="ps-security-link" disabled={gate.pending} onClick={() => toggleRule(id)}>{t("Re-enable")}</button>
          </span>)}
        </div>}
      <form className="ps-security-inline-form" onSubmit={e => { e.preventDefault(); addDisabledRule(); }}>
        <input className="form-control ps-security-number" type="text" inputMode="numeric" placeholder={t("Rule ID (e.g. 942100)")} value={newRuleID} disabled={gate.pending} onChange={e => setNewRuleID(e.target.value)}/>
        <button type="submit" className="rc-button" disabled={gate.pending || !/^[1-9][0-9]{0,8}$/.test(newRuleID.trim())}>{t("Disable rule")}</button>
      </form>
    </PostBox>
    {catalog && catalog.length > 0 && <ListTable<GateRuleInfo> label={t("Rule catalog")} rows={filtered.slice(0, 100)} rowKey={r => String(r.id)} labels={labels.listTable}
      empty={t("No rules match your search.")}
      filters={<div className="ps-security-filters">
        <label className="ps-security-filter">
          {workspace("Search")}
          <input className="form-control" type="search" placeholder={t("Search rule ID or description…")} value={search} onChange={e => setSearch(e.target.value)}/>
        </label>
        <label className="ps-security-filter">
          {t("Category")}
          <select className="form-select" value={category} onChange={e => setCategory(e.target.value)}>
            <option value="">{t("All categories")}</option>
            {categories.map(cat => <option key={cat} value={cat}>{cat}</option>)}
          </select>
        </label>
      </div>}
      columns={[
        {key: "id", header: t("Rule ID"), primary: true, render: r => <code lang="en">{r.id}</code>},
        {key: "level", header: t("Level"), render: r => r.level ? <span lang="en">PL{r.level}</span> : "—"},
        {key: "category", header: t("Category"), render: r => r.category},
        {key: "description", header: t("Description"), render: r => r.description},
        {key: "status", header: t("Status"), render: r => <StatusPill tone={disabledSet.has(r.id) ? "neutral" : r.status === "enabled" ? "ok" : "warn"}>{disabledSet.has(r.id) ? t("Disabled") : r.status}</StatusPill>},
        {key: "toggle", header: t("Action"), render: r => r.toggleable
          ? <button type="button" className="rc-button" disabled={gate.pending} onClick={() => toggleRule(r.id)}>{disabledSet.has(r.id) ? t("Enable") : t("Disable")}</button>
          : <span className="ps-muted">—</span>},
      ]}/>}
  </>;
}

function GateExceptionsTab({gate, policy, labels}: {
  gate: Gate; policy: GatePolicy; labels: ReturnType<typeof useAdminPatternLabels>;
}) {
  const t = useMessages(securityMessages);
  const [ruleID, setRuleID] = useState("");
  const [route, setRoute] = useState("/");
  const [method, setMethod] = useState("POST");
  const exceptions = policy.exceptions ?? [];
  const valid = /^[1-9][0-9]{0,8}$/.test(ruleID.trim()) && route.trim().startsWith("/");

  const add = () => {
    if (!valid) return;
    const next = [...exceptions, {rule_id: Number(ruleID.trim()), route: route.trim(), method}];
    setRuleID("");
    void gate.apply({...policy, exceptions: next});
  };
  const remove = (index: number) => {
    void gate.apply({...policy, exceptions: exceptions.filter((_, i) => i !== index)});
  };

  return <div className="ps-security-columns">
    <div className="ps-security-main">
      <ListTable label={t("Rule exceptions")} rows={exceptions.map((e, index) => ({...e, index}))} rowKey={e => `${e.rule_id}:${e.method}:${e.route}:${e.index}`}
        labels={labels.listTable} empty={t("No rule exceptions configured.")}
        columns={[
          {key: "rule", header: t("Rule ID"), primary: true, render: e => <code lang="en">{e.rule_id}</code>},
          {key: "method", header: t("Method"), render: e => <code lang="en">{e.method}</code>},
          {key: "route", header: t("Route"), render: e => <code lang="en">{e.route}</code>},
          {key: "remove", header: t("Actions"), render: e => <ConfirmButton label={t("Remove")} question={t("Remove exception for rule {rule} on {route}?", {rule: e.rule_id, route: e.route})}
            confirmLabel={t("Remove")} cancelLabel={t("Cancel")} disabled={gate.pending} onConfirm={() => remove(e.index)}/>},
        ]}/>
    </div>
    <aside className="ps-security-aside">
      <PostBox title={t("Add exception")}>
        <form onSubmit={e => { e.preventDefault(); add(); }}>
          <FormTable className="ps-security-stacked">
            <FormTableRow label={t("Rule ID")}>
              {control => <input {...control} className="form-control" inputMode="numeric" lang="en" placeholder="942100" value={ruleID} disabled={gate.pending} onChange={e => setRuleID(e.target.value)}/>}
            </FormTableRow>
            <FormTableRow label={t("HTTP method")}>
              {control => <select {...control} className="form-select" value={method} disabled={gate.pending} onChange={e => setMethod(e.target.value)}>
                {["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"].map(m => <option key={m} value={m}>{m}</option>)}
              </select>}
            </FormTableRow>
            <FormTableRow label={t("Exact route")} description={t("Must start with /")}>
              {control => <input {...control} className="form-control" lang="en" placeholder="/contact" value={route} disabled={gate.pending} onChange={e => setRoute(e.target.value)}/>}
            </FormTableRow>
          </FormTable>
          <FormActions>
            <button type="submit" className="ps-primary btn btn-primary" disabled={gate.pending || !valid}>{t("Add exception")}</button>
          </FormActions>
        </form>
      </PostBox>
    </aside>
  </div>;
}

function GateHistoryTab({gate, history, activeVersion, locale, now, labels}: {
  gate: Gate; history: GateRevision[]; activeVersion: number; locale: string; now: Date; labels: ReturnType<typeof useAdminPatternLabels>;
}) {
  const t = useMessages(securityMessages);
  return <ListTable<GateRevision> label={t("Policy history")} rows={history} rowKey={r => String(r.version)} labels={labels.listTable}
    empty={t("No policy revisions recorded.")}
    columns={[
      {key: "version", header: t("Revision"), primary: true, render: r => <>
        <code lang="en">v{r.version}</code>
        {r.version === activeVersion && <> <StatusPill tone="ok">{t("Active")}</StatusPill></>}
      </>},
      {key: "when", header: t("Activated"), render: r => <RelativeTime value={r.created_at} now={now} locale={locale}/>},
      {key: "op", header: t("Change"), render: r => r.operation || "apply"},
      {key: "mode", header: t("Mode"), render: r => <StatusPill tone={r.policy.mode === "enforce" ? "ok" : "warn"}>{r.policy.mode === "enforce" ? t("Enforcing") : t("Detect only")}</StatusPill>},
      {key: "summary", header: t("Summary"), render: r => t("PL{level} · {exceptions} exceptions · {disabled} disabled", {level: r.policy.paranoia_level ?? 1, exceptions: (r.policy.exceptions ?? []).length, disabled: (r.policy.disabled_rules ?? []).length})},
      {key: "rollback", header: t("Actions"), render: r => r.version !== activeVersion
        ? <ConfirmButton label={t("Restore")} question={t("Restore firewall policy from revision v{version}?", {version: r.version})}
          confirmLabel={t("Restore revision")} cancelLabel={t("Cancel")} disabled={gate.pending} onConfirm={() => void gate.apply(r.policy)}/>
        : <StatusPill tone="ok">{t("Current")}</StatusPill>},
    ]}/>;
}
