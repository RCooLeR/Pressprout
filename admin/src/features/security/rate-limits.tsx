import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, PostBox} from "@rcooler/react-admin";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {GateNotices, GateUnavailable, LoadProblem, SecurityScreen, useScopeLabel} from "./common";
import type {SecurityMessage} from "./common";
import {useGate} from "./gate";
import type {Gate} from "./gate";
import {signInLimits} from "./security-api";
import type {FixedLimit, GateProtection} from "./security-api";
import {securityMessages} from "./security-messages";
import {gateRateFields, lines, whole, withProtection} from "./security-model";
import {useResource} from "./ui/parts";

// Security › Rate limits: the built-in attempt limits of sign-in, password recovery, linked sign-in
// and protected articles and downloads, and Aegrail Gate's request rates.
export function SecurityRateLimits({session, onDirty, onBusy}: {session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const scopeLabel = useScopeLabel();
  const limits = useResource(signInLimits);
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  return <SecurityScreen title={t("Rate limits")} lead={t("How many attempts the site accepts before it refuses more for a while.")}>
    {limits.error !== undefined && <LoadProblem message={t("Could not load the sign-in limits.")} error={limits.error} retry={limits.reload}/>}
    {!limits.data && limits.error === undefined && <p role="status">{t("Loading the sign-in limits…")}</p>}
    {limits.data && <ListTable<FixedLimit> label={t("Fixed limits")} rows={limits.data.limits} rowKey={limit => limit.scope} labels={labels.listTable}
      columns={[
        {key: "scope", header: t("Limit"), primary: true, render: limit => scopeLabel(limit.scope)},
        {key: "attempts", header: t("Attempts"), render: limit => number(limit.attempts)},
        {key: "window", header: t("Window"), render: limit => t("{minutes} minutes", {minutes: number(limit.window_minutes)})},
      ]}/>}
    <p className="ps-security-note">{t("Fixed limits are built into Pressprout. Visitor comment limits are in")} <a href={deskHref("settings/discussion")}>{t("Discussion settings")}</a>.</p>
    <PostBox title={t("Aegrail Gate request rates")}>
      {session.aegrail_gate ? <GateRates gate={gate} onDirty={onDirty} onBusy={onBusy}/> : <GateUnavailable/>}
    </PostBox>
  </SecurityScreen>;
}

type RateKey = (typeof gateRateFields)[number]["key"];
const rateText: Record<RateKey, SecurityMessage> = {
  requests_per_minute: "Requests per minute per address",
  not_found_per_minute: "Missing pages per minute per address",
  crawler_requests_per_minute: "Requests per minute per crawler",
  crawler_not_found_per_minute: "Missing pages per minute per crawler",
};

// Gate's per-address request rates, part of its versioned policy.
function GateRates({gate, onDirty, onBusy}: {gate: Gate; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const protection = gate.data?.active.policy.protection;
  const [draft, setDraft] = useState<{enabled: boolean; values: Record<RateKey, string>; ignore: string}>();
  useEffect(() => {
    if (protection) setDraft({enabled: protection.rate_enabled, ignore: protection.ignore_404.join("\n"),
      values: Object.fromEntries(gateRateFields.map(field => [field.key, String(protection[field.key])])) as Record<RateKey, string>});
  }, [protection]);
  const dirty = Boolean(protection && draft && (
    draft.enabled !== protection.rate_enabled ||
    draft.ignore !== protection.ignore_404.join("\n") ||
    gateRateFields.some(field => draft.values[field.key] !== String(protection[field.key]))
  ));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(gate.pending); }, [gate.pending, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  if (gate.error !== undefined) return <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={gate.reload}/>;
  if (!gate.data) return <p role="status">{t("Reading the firewall state…")}</p>;
  if (!protection || !draft) return <p className="ps-security-note">{t("This firewall policy predates traffic controls. Open the firewall panel to upgrade it.")}</p>;
  const numbers = gateRateFields.map(field => whole(draft.values[field.key], field.min, field.max));
  const valid = numbers.every(value => !Number.isNaN(value));
  const format = new Intl.NumberFormat(locale);
  return <form onSubmit={event => {
    event.preventDefault();
    if (!valid) return;
    const patch: Partial<GateProtection> = {rate_enabled: draft.enabled, ignore_404: lines(draft.ignore)};
    gateRateFields.forEach((field, index) => { patch[field.key] = numbers[index]; });
    void gate.apply(withProtection(gate.data!.active.policy, patch));
  }}>
    <GateNotices gate={gate}/>
    <FormTable>
      <FormTableRow label={t("Rate limiting")}>
        {control => <label className="ps-security-choice"><input {...control} type="checkbox" checked={draft.enabled} disabled={gate.pending}
          onChange={event => setDraft({...draft, enabled: event.target.checked})}/> {t("Refuse addresses that exceed these rates")}</label>}
      </FormTableRow>
      {gateRateFields.map((field, index) => <FormTableRow key={field.key} label={t(rateText[field.key])}
        error={Number.isNaN(numbers[index]) ? <span role="status">{t("Enter a whole number from {min} to {max}.", {min: format.format(field.min), max: format.format(field.max)})}</span> : undefined}>
        {control => <input {...control} className="form-control ps-security-number" type="text" inputMode="numeric" value={draft.values[field.key]} disabled={gate.pending}
          onChange={event => setDraft({...draft, values: {...draft.values, [field.key]: event.target.value.trim()}})}/>}
      </FormTableRow>)}
      <FormTableRow label={t("Paths not counted as missing")} description={t("One exact path per line, such as /favicon.ico.")}>
        {control => <textarea {...control} className="form-control" lang="en" rows={3} spellCheck={false} value={draft.ignore} disabled={gate.pending}
          onChange={event => setDraft({...draft, ignore: event.target.value})}/>}
      </FormTableRow>
    </FormTable>
    <FormActions>
      <button type="submit" className="ps-primary btn btn-primary" disabled={gate.pending || !valid}>{t("Save request rates")}</button>
    </FormActions>
  </form>;
}
