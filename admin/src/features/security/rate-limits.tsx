import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {GateNotices, GateUnavailable, LoadProblem, SecurityScreen, useScopeLabel} from "./common";
import type {SecurityMessage} from "./common";
import {useGate} from "./gate";
import type {Gate} from "./gate";
import {isConflict, saveSignInLimits, signInLimits} from "./security-api";
import type {FixedLimit, GateProtection, SignInPolicy, SignInPolicyValues} from "./security-api";
import {securityMessages} from "./security-messages";
import {gateRateFields, lines, signInFields, whole, withProtection} from "./security-model";
import {useResource} from "./ui/parts";

type SignInKey = (typeof signInFields)[number]["key"];
type Draft = Record<SignInKey, string>;

const fieldText: Record<SignInKey, {label: SecurityMessage; help: SecurityMessage}> = {
  window_minutes: {label: "Counting window (minutes)", help: "Every limit below counts attempts in this window from the first attempt. It is also the longest lockout. 1 to 1440."},
  account_attempts: {label: "Sign-in attempts per account", help: "Attempts for one account name, from any address. 3 to 100."},
  source_attempts: {label: "Sign-in attempts per address", help: "Attempts from one client address, for any account. Allowed networks skip this limit. 5 to 1000."},
  reset_account_attempts: {label: "Password reset requests per account", help: "Reset emails requested for one account name. 1 to 100."},
  reset_source_attempts: {label: "Password reset requests per address", help: "Reset requests from one client address. 5 to 1000."},
  reset_confirm_attempts: {label: "New passwords per address", help: "New-password submissions from one client address. 5 to 1000."},
};

const toDraft = (policy: SignInPolicy): Draft => Object.fromEntries(signInFields.map(field => [field.key, String(policy[field.key])])) as Draft;

// Security › Rate limits: the attempt limits of password sign-in and account recovery, the fixed
// limits of linked sign-in and protected articles and downloads, and Aegrail Gate's request rates.
export function SecurityRateLimits({session, onDirty, onBusy}: {session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const scopeLabel = useScopeLabel();
  const limits = useResource(signInLimits);
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const [draft, setDraft] = useState<Draft>();
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<{saved: boolean; conflict?: boolean; message?: string}>();
  const policy = limits.data?.policy;
  useEffect(() => { if (policy) setDraft(toDraft(policy)); }, [policy]);
  const values = draft ? signInFields.map(field => whole(draft[field.key], field.min, field.max)) : [];
  const valid = values.length > 0 && values.every(value => !Number.isNaN(value));
  const dirty = Boolean(draft && policy && signInFields.some(field => draft[field.key] !== String(policy[field.key])));
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => onBusy(pending), [pending, onBusy]);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);

  const save = async () => {
    if (!policy || !valid || !draft) return;
    setPending(true);
    setOutcome(undefined);
    try {
      const body = Object.fromEntries(signInFields.map((field, index) => [field.key, values[index]])) as unknown as SignInPolicyValues;
      limits.replace(await saveSignInLimits(body, policy.version));
      setOutcome({saved: true});
    } catch (error) {
      setOutcome({saved: false, conflict: isConflict(error), message: errorText(error)});
    } finally {
      setPending(false);
    }
  };

  return <SecurityScreen title={t("Rate limits")} lead={t("How many attempts the site accepts before it refuses more for a while.")}
    notices={<>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setOutcome(undefined)}>{t("Sign-in limits saved.")}</Notice>}
      {outcome && !outcome.saved && outcome.conflict && <Notice tone="warning">
        <p>{t("Sign-in limits changed elsewhere. Your edits are still here.")}</p>
        <button type="button" className="rc-button" onClick={() => { setOutcome(undefined); limits.reload(); }}>{t("Load the saved limits")}</button>
      </Notice>}
      {outcome && !outcome.saved && !outcome.conflict && <Notice tone="error">{t("Could not save the sign-in limits.")} <span lang="en">{outcome.message}</span></Notice>}
    </>}>
    {limits.error !== undefined && <LoadProblem message={t("Could not load the sign-in limits.")} error={limits.error} retry={limits.reload}/>}
    {!draft && limits.error === undefined && <p role="status">{t("Loading the sign-in limits…")}</p>}
    {draft && limits.data && <PostBox title={t("Sign-in and password recovery")}>
      <form onSubmit={event => { event.preventDefault(); if (dirty) void save(); }}>
        <FormTable>
          {signInFields.map((field, index) => <FormTableRow key={field.key} label={t(fieldText[field.key].label)} description={t(fieldText[field.key].help)}
            error={Number.isNaN(values[index]) ? <span role="status">{t("Enter a whole number from {min} to {max}.", {min: number(field.min), max: number(field.max)})}</span> : undefined}>
            {control => <input {...control} className="form-control ps-security-number" type="text" inputMode="numeric" value={draft[field.key]} disabled={pending}
              onChange={event => setDraft(previous => previous && {...previous, [field.key]: event.target.value.trim()})}/>}
          </FormTableRow>)}
        </FormTable>
        <p className="ps-security-note">{t("Counted attempts stay when you save, so a change never grants a fresh allowance. A lower limit applies from the next attempt.")}</p>
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty || !valid}>{t("Save changes")}</button>
          <button type="button" className="rc-button" disabled={pending} onClick={() => setDraft(toDraft(limits.data!.defaults))}>{t("Use the defaults")}</button>
        </FormActions>
      </form>
    </PostBox>}
    {limits.data && <h2 className="ps-security-heading">{t("Fixed limits")}</h2>}
    {limits.data && <ListTable<FixedLimit> label={t("Fixed limits")} rows={limits.data.fixed} rowKey={limit => limit.scope} labels={labels.listTable}
      columns={[
        {key: "scope", header: t("Limit"), primary: true, render: limit => scopeLabel(limit.scope)},
        {key: "attempts", header: t("Attempts"), render: limit => number(limit.attempts)},
        {key: "window", header: t("Window"), render: limit => t("{minutes} minutes", {minutes: number(limit.window_minutes)})},
      ]}/>}
    <p className="ps-security-note">{t("Fixed limits are built into Pressprout. Visitor comment limits are in")} <a href={deskHref("settings/discussion")}>{t("Discussion settings")}</a>.</p>
    <PostBox title={t("Aegrail Gate request rates")}>
      {session.aegrail_gate ? <GateRates gate={gate}/> : <GateUnavailable/>}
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
function GateRates({gate}: {gate: Gate}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const protection = gate.data?.active.policy.protection;
  const [draft, setDraft] = useState<{enabled: boolean; values: Record<RateKey, string>; ignore: string}>();
  useEffect(() => {
    if (protection) setDraft({enabled: protection.rate_enabled, ignore: protection.ignore_404.join("\n"),
      values: Object.fromEntries(gateRateFields.map(field => [field.key, String(protection[field.key])])) as Record<RateKey, string>});
  }, [protection]);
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
