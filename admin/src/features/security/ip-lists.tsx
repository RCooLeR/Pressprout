import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {GateNotices, LoadProblem, SecurityScreen} from "./common";
import type {SecurityMessage} from "./common";
import {useGate} from "./gate";
import type {Gate} from "./gate";
import {eventsMessages} from "./events-messages";
import {addIPRule, blockDurations, ipLists, problemCode, removeIPRule} from "./security-api";
import type {BlockDuration, IPAction, IPRule} from "./security-api";
import {securityMessages} from "./security-messages";
import {lines, withProtection} from "./security-model";
import {ConfirmButton, RelativeTime, useNow, useResource} from "./ui/parts";

const addProblems: Record<string, SecurityMessage> = {
  "network": "Enter an IP address or a CIDR network such as 203.0.113.0/24.",
  "network-too-broad": "Use an IPv4 network of /8 or narrower, or an IPv6 network of /16 or narrower.",
  "duplicate-network": "This network is already in a list. Remove it there first.",
  "list-full": "The list is full. Remove entries or use a wider network.",
  "note": "Keep the note to 200 characters on one line.",
};

// Security › IP lists: the site's own allow and block lists, which Pressprout enforces in every
// build, and Aegrail Gate's lists when the server runs Gate.
export function SecurityIPLists({session, onDirty, onBusy}: {session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const lists = useResource(ipLists);
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const [network, setNetwork] = useState("");
  const [action, setAction] = useState<IPAction>("block");
  const [note, setNote] = useState("");
  const [duration, setDuration] = useState<BlockDuration>("");
  const te = useMessages(eventsMessages);
  const durationLabels = {"": te("Permanent"), "1h": te("1 hour"), "24h": te("24 hours"), "7d": te("7 days")} as const;
  const [pending, setPending] = useState(false);
  const [gateDirty, setGateDirty] = useState(false);
  const [problem, setProblem] = useState<{code: string; message: string}>();
  const [ownNetwork, setOwnNetwork] = useState(false);
  const [saved, setSaved] = useState<string>();
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const dirty = network.trim() !== "" || note.trim() !== "" || gateDirty;
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => onBusy(pending || gate.pending), [pending, gate.pending, onBusy]);

  const add = async (confirmOwnNetwork = false) => {
    setPending(true);
    setProblem(undefined);
    setSaved(undefined);
    try {
      const rule = await addIPRule({network: network.trim(), action, note: note.trim(), confirm_own_network: confirmOwnNetwork || undefined,
        duration: action === "block" && duration ? duration : undefined});
      setNetwork("");
      setNote("");
      setDuration("");
      setOwnNetwork(false);
      setSaved(rule.network);
      lists.reload();
    } catch (error) {
      const code = problemCode(error);
      if (code === "own-network") setOwnNetwork(true);
      else setProblem({code, message: errorText(error)});
    } finally {
      setPending(false);
    }
  };
  const remove = async (rule: IPRule) => {
    setPending(true);
    setProblem(undefined);
    setSaved(undefined);
    try {
      await removeIPRule(rule.id);
    } catch (error) {
      setProblem({code: problemCode(error), message: errorText(error)});
    } finally {
      setPending(false);
      lists.reload();
    }
  };
  const rules = lists.data?.rules ?? [];
  const columns = (block: boolean) => [
    {key: "network", header: t("Network"), primary: true, render: (rule: IPRule) => <code lang="en">{rule.network}</code>},
    {key: "note", header: t("Note"), render: (rule: IPRule) => rule.note || "—"},
    ...(block ? [{key: "refusals", header: t("Refusals"), render: (rule: IPRule) => rule.hits
      ? <>{number(rule.hits.count)} · <RelativeTime value={rule.hits.last} now={now} locale={locale}/></> : "0"}] : []),
    ...(block ? [{key: "expires", header: te("Expires"), render: (rule: IPRule) => rule.expires_at
      ? <RelativeTime value={rule.expires_at} now={now} locale={locale}/> : te("Never")}] : []),
    {key: "added", header: t("Added"), render: (rule: IPRule) => <>
      <RelativeTime value={rule.created_at} now={now} locale={locale}/>{rule.created_by_name && <> · {rule.created_by_name}</>}
    </>},
    {key: "remove", header: <span className="visually-hidden">{t("Actions")}</span>, label: t("Actions"), render: (rule: IPRule) =>
      <ConfirmButton label={t("Remove")} ariaLabel={t("Remove {network}", {network: rule.network})} question={t("Remove {network} from this list?", {network: rule.network})}
        confirmLabel={t("Remove")} cancelLabel={t("Cancel")} disabled={pending} onConfirm={() => void remove(rule)}/>},
  ];

  return <SecurityScreen title={t("IP lists")} lead={t("Networks the site refuses or always lets through. Pressprout applies these lists in every build.")}
    notices={<>
      {saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setSaved(undefined)}>{t("{network} was added.", {network: saved})}</Notice>}
      {problem && <Notice tone="error">{addProblems[problem.code] ? t(addProblems[problem.code]) : <>{t("The change was not saved.")} <span lang="en">{problem.message}</span></>}</Notice>}
      {lists.data && !lists.data.enforced && <Notice tone="warning">{t("This server does not apply the lists.")}</Notice>}
      {lists.data?.forwarding_headers_ignored && <Notice tone="warning">
        <span lang="en">Reverse proxy detected ({lists.data.transport_peer ?? lists.data.client_address}), but forwarding headers are ignored. Configure trusted proxies in <a href={deskHref("settings/operations")}>Settings › Operations</a> so real client IP addresses are detected.</span>
      </Notice>}
    </>}>
    {lists.error !== undefined && <LoadProblem message={t("Could not load the IP lists.")} error={lists.error} retry={lists.reload}/>}
    <div className="ps-security-columns">
      <div className="ps-security-main">
        <h2 className="ps-security-heading">{t("Blocked networks")}</h2>
        <ListTable<IPRule> label={t("Blocked networks")} rows={rules.filter(rule => rule.action === "block")} rowKey={rule => rule.id}
          labels={labels.listTable} loading={lists.loading && !lists.data} empty={t("No network is blocked.")} columns={columns(true)}/>
        <h2 className="ps-security-heading">{t("Allowed networks")}</h2>
        <ListTable<IPRule> label={t("Allowed networks")} rows={rules.filter(rule => rule.action === "allow")} rowKey={rule => rule.id}
          labels={labels.listTable} loading={lists.loading && !lists.data} empty={t("No network is allowed.")} columns={columns(false)}/>
        {session.aegrail_gate && <GateLists gate={gate} onDirty={setGateDirty}/>}
      </div>
      <aside className="ps-security-aside">
        <PostBox title={t("Add a network")}>
          <form onSubmit={event => { event.preventDefault(); if (network.trim()) void add(); }}>
            <FormTable className="ps-security-stacked">
              <FormTableRow label={t("IP address or network")} description={lists.data?.client_address
                ? <>{t("Your address: {address}", {address: lists.data.client_address})}{" "}
                  <button type="button" className="ps-security-link" onClick={() => setNetwork(lists.data?.client_address ?? "")}>{t("Use my address")}</button></>
                : t("For example 203.0.113.7 or 203.0.113.0/24.")}>
                {control => <input {...control} className="form-control" lang="en" spellCheck={false} autoComplete="off" value={network} maxLength={64}
                  disabled={pending} onChange={event => { setNetwork(event.target.value); setOwnNetwork(false); }}/>}
              </FormTableRow>
              <FormTableRow label={t("List")} group>
                {() => <>{(["block", "allow"] as const).map(value => <label key={value} className="ps-security-choice">
                  <input type="radio" name="ip-list" value={value} checked={action === value} disabled={pending} onChange={() => { setAction(value); setOwnNetwork(false); }}/>{" "}
                  {value === "block" ? t("Block: refuse the public site, sign-in and password recovery") : t("Allow: exempt from blocks and the per-address sign-in limit")}
                </label>)}</>}
              </FormTableRow>
              {action === "block" && <FormTableRow label={te("Duration")} description={te("A temporary block ends by itself; the worker removes the entry.")}>
                {control => <select {...control} className="form-select" value={duration} disabled={pending}
                  onChange={event => setDuration(event.target.value as BlockDuration)}>
                  {blockDurations.map(value => <option key={value} value={value}>{durationLabels[value]}</option>)}
                </select>}
              </FormTableRow>}
              <FormTableRow label={t("Note")} description={t("Why the entry exists, for other operators. Optional.")}>
                {control => <input {...control} className="form-control" value={note} maxLength={200} disabled={pending} onChange={event => setNote(event.target.value)}/>}
              </FormTableRow>
            </FormTable>
            {ownNetwork && <Notice tone="warning" inline>
              <p>{t("This network includes your own address. You keep your current session, but you cannot sign in again from this network until the entry is removed.")}</p>
              <button type="button" className="rc-button ps-security-danger" disabled={pending} onClick={() => void add(true)}>{t("Block anyway")}</button>
            </Notice>}
            <FormActions>
              <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !network.trim()}>{action === "block" ? t("Add to block list") : t("Add to allow list")}</button>
            </FormActions>
          </form>
        </PostBox>
        <PostBox title={t("How the lists apply")}>
          <ul className="ps-security-list">
            <li>{t("A blocked network gets 403 on the public site, on sign-in and on password recovery. Signed-in operators keep the desk, so a mistaken entry can be removed.")}</li>
            <li>{t("An allowed network is exempt from every block entry and from the per-address sign-in limit. Account limits still apply.")}</li>
            {lists.data && <li>{t("Changes apply at once on this server and within {seconds} seconds on other servers of the site.", {seconds: number(lists.data.refresh_seconds)})}</li>}
            {lists.data && <li>{t("Each list holds up to {count} entries.", {count: number(lists.data.limit_per_list)})}</li>}
          </ul>
        </PostBox>
      </aside>
    </div>
  </SecurityScreen>;
}

// Aegrail Gate's own allow and block lists, part of its versioned policy.
function GateLists({gate, onDirty}: {gate: Gate; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(securityMessages);
  const protection = gate.data?.active.policy.protection;
  const version = gate.data?.active.version;
  const [allow, setAllow] = useState("");
  const [block, setBlock] = useState("");
  useEffect(() => {
    if (!protection) return;
    setAllow(protection.allow_ips.join("\n"));
    setBlock(protection.block_ips.join("\n"));
  }, [version, protection]);
  const dirty = Boolean(protection && (allow !== protection.allow_ips.join("\n") || block !== protection.block_ips.join("\n")));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  return <PostBox title={t("Aegrail Gate lists")}>
    <p className="ps-security-note">{t("Gate checks its own lists before Pressprout. An allowed address still passes the firewall rules; up to 128 entries per list.")}</p>
    {gate.error !== undefined && <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={gate.reload}/>}
    <GateNotices gate={gate}/>
    {gate.data && !protection && <p className="ps-security-note">{t("This firewall policy predates traffic controls. Open the firewall panel to upgrade it.")}</p>}
    {protection && <form onSubmit={event => {
      event.preventDefault();
      if (gate.data) void gate.apply(withProtection(gate.data.active.policy, {allow_ips: lines(allow), block_ips: lines(block)}));
    }}>
      <FormTable className="ps-security-stacked">
        <FormTableRow label={t("Gate block list")} description={t("One address or CIDR network per line.")}>
          {control => <textarea {...control} className="form-control" lang="en" rows={5} spellCheck={false} value={block} disabled={gate.pending} onChange={event => setBlock(event.target.value)}/>}
        </FormTableRow>
        <FormTableRow label={t("Gate allow list")} description={t("One address or CIDR network per line.")}>
          {control => <textarea {...control} className="form-control" lang="en" rows={5} spellCheck={false} value={allow} disabled={gate.pending} onChange={event => setAllow(event.target.value)}/>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={gate.pending}>{t("Save Gate lists")}</button>
      </FormActions>
    </form>}
  </PostBox>;
}
