import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {moduleOn} from "../../desk/modules";
import {GateNotices, GateUnavailable, gatePanelHref, LoadProblem, SecurityScreen, useRoleLabel, useScopeLabel} from "./common";
import type {SecurityMessage} from "./common";
import {useGate} from "./gate";
import type {Gate} from "./gate";
import {authenticatorAdoption, clearLockout, lockouts, readTOTPPolicy, saveTOTPPolicy} from "./security-api";
import type {AccountRef, GateBlock, GateProtection, LockedAccount, RoleAdoption} from "./security-api";
import {builtInRoles} from "../users/roles-model";
import {securityMessages} from "./security-messages";
import {addressLockouts, adoptionTotals, gateLoginFields, lines, percent, whole, withProtection} from "./security-model";
import {ConfirmButton, RelativeTime, StatTiles, StatusPill, useNow, useResource} from "./ui/parts";

interface FederationInfo {
  enabled: boolean;
  direct_provider?: string;
  social_providers?: string[];
  callback_url?: string;
}

const readFederationInfo = (signal?: AbortSignal) => api<FederationInfo>("/federation", "GET", undefined, undefined, signal);

const blockReasons: Record<string, SecurityMessage> = {
  "rate-limit": "Too many requests",
  "not-found": "Too many missing pages",
  "login-failures": "Failed sign-ins",
  "password-reset": "Password recovery attempts",
};

// Security › Login security: accounts and addresses locked out now, second-factor adoption per
// role and Aegrail Gate's brute-force settings. Per-account actions (an authenticator reset,
// roles) live on the account's Users screen.
export function SecurityLogin({session, onBusy}: {session: Session; onBusy: (busy: boolean) => void}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const scopeLabel = useScopeLabel();
  const roleLabel = useRoleLabel();
  const locks = useResource(lockouts);
  const adoption = useResource(authenticatorAdoption);
  const gate = useGate(Boolean(session.aegrail_gate), session.site_id);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<{cleared?: string; problem?: string}>();
  useEffect(() => onBusy(pending), [pending, onBusy]);
  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const totals = adoption.data ? adoptionTotals(adoption.data.roles) : undefined;
  const otherScopes = Object.entries(locks.data?.scopes ?? {}).filter(([scope]) => scope !== "account" && scope !== "password-reset-account");
  const unmatched = locks.data ? (locks.data.scopes["account"] ?? 0) + (locks.data.scopes["password-reset-account"] ?? 0) - locks.data.accounts.length : 0;

  const clear = async (account: LockedAccount) => {
    setPending(true);
    setOutcome(undefined);
    try {
      await clearLockout(account.user_id);
      setOutcome({cleared: account.username});
    } catch (error) {
      setOutcome({problem: errorText(error)});
    } finally {
      setPending(false);
      locks.reload();
    }
  };

  return <SecurityScreen title={t("Login security")} lead={t("Who is locked out of sign-in now, and how many accounts use an authenticator.")}
    notices={<>
      {outcome?.cleared && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setOutcome(undefined)}>{t("Attempts of {account} were cleared.", {account: outcome.cleared})}</Notice>}
      {outcome?.problem && <Notice tone="error">{t("Could not clear the lockout.")} <span lang="en">{outcome.problem}</span></Notice>}
      {adoption.data && !adoption.data.enrollment_available && <Notice tone="warning">{t("This server has no authenticator key, so nobody can set up an authenticator. Start it with --authenticator-key-file.")}</Notice>}
      <GateNotices gate={gate}/>
    </>}>
    <StatTiles label={t("Login security at a glance")} tiles={[
      {key: "accounts", label: t("Accounts locked out"), value: locks.data ? number(locks.data.accounts.length) : "…", tone: locks.data?.accounts.length ? "warn" : undefined},
      {key: "addresses", label: t("Addresses locked out"), value: locks.data ? number(addressLockouts(locks.data.scopes)) : "…"},
      {key: "authenticators", label: t("Accounts with an authenticator"), value: totals ? `${number(totals.authenticator)} / ${number(totals.users)}` : "…"},
      {key: "operators", label: t("Operators without an authenticator"), value: adoption.data ? number(adoption.data.operators_without_total) : "…",
        tone: adoption.data?.operators_without_total ? "bad" : adoption.data ? "ok" : undefined},
    ]}/>
    <div className="ps-security-columns">
      <div className="ps-security-main">
        {locks.error !== undefined && <LoadProblem message={t("Could not load the lockouts.")} error={locks.error} retry={locks.reload}/>}
        <h2 className="ps-security-heading">{t("Locked accounts")}</h2>
        <ListTable<LockedAccount> label={t("Locked accounts")} rows={locks.data?.accounts ?? []} rowKey={account => account.user_id + account.scope}
          labels={labels.listTable} loading={locks.loading && !locks.data} empty={t("No account is locked out.")}
          filters={<button type="button" className="rc-button" disabled={locks.loading} onClick={locks.reload}>{t("Refresh")}</button>}
          columns={[
            {key: "account", header: t("Account"), primary: true, render: account => <a href={deskHref(`users/${account.user_id}`)}>{account.username}</a>},
            {key: "limit", header: t("Limit"), render: account => account.scope === "account" ? t("Sign-in") : t("Password reset")},
            {key: "attempts", header: t("Attempts"), render: account => `${number(account.attempts)} / ${number(account.limit)}`},
            {key: "until", header: t("Locked until"), render: account => <RelativeTime value={account.until} now={now} locale={locale}/>},
            {key: "clear", header: <span className="visually-hidden">{t("Actions")}</span>, label: t("Actions"), render: account =>
              <ConfirmButton label={t("Clear")} ariaLabel={t("Clear the attempts of {account}", {account: account.username})}
                question={t("Let {account} try again now?", {account: account.username})} confirmLabel={t("Clear")} cancelLabel={t("Cancel")}
                disabled={pending} onConfirm={() => void clear(account)}/>},
          ]}/>
        {locks.data && <PostBox title={t("Other lockouts")}>
          {otherScopes.length === 0 && unmatched <= 0 && <p className="ps-security-note">{t("No address or other limit is exhausted.")}</p>}
          {(otherScopes.length > 0 || unmatched > 0) && <dl className="ps-security-facts">
            {otherScopes.map(([scope, count]) => <div key={scope} className="ps-security-fact"><dt>{scopeLabel(scope)}</dt><dd>{number(count)}</dd></div>)}
            {unmatched > 0 && <div className="ps-security-fact"><dt>{t("Names that match no account")}</dt><dd>{number(unmatched)}</dd></div>}
          </dl>}
          <p className="ps-security-note">{t("Client addresses are stored only as one-way digests, so they are counted, never listed. Each lockout ends with its counting window.")}</p>
          {locks.data.unscoped > 0 && <p className="ps-security-note">{t("{count} older lockouts are not classified yet.", {count: number(locks.data.unscoped)})}</p>}
        </PostBox>}
        {gate.data?.blocks && <>
          <h2 className="ps-security-heading">{t("Addresses Gate locked out")}</h2>
          <ListTable<GateBlock> label={t("Addresses Gate locked out")} rows={gate.data.blocks} rowKey={block => block.ip} labels={labels.listTable}
            empty={t("No address is locked out by Gate.")}
            filters={<button type="button" className="rc-button" disabled={gate.loading} onClick={gate.reload}>{t("Refresh")}</button>}
            columns={[
              {key: "address", header: t("Address"), primary: true, render: block => <code lang="en">{block.ip}</code>},
              {key: "reason", header: t("Reason"), render: block => blockReasons[block.reason] ? t(blockReasons[block.reason]) : block.reason},
              {key: "until", header: t("Locked until"), render: block => <RelativeTime value={block.until} now={now} locale={locale}/>},
              {key: "release", header: <span className="visually-hidden">{t("Actions")}</span>, label: t("Actions"), render: block =>
                <ConfirmButton label={t("Release")} ariaLabel={t("Release {address}", {address: block.ip})}
                  question={t("Let {address} send requests again now?", {address: block.ip})} confirmLabel={t("Release")} cancelLabel={t("Cancel")}
                  disabled={gate.pending} onConfirm={() => void gate.release(block.ip)}/>},
            ]}/>
          <p className="ps-security-note">{t("Gate keeps these locks in this server process; they end on their own and with a restart.")}</p>
        </>}
        {adoption.error !== undefined && <LoadProblem message={t("Could not load authenticator adoption.")} error={adoption.error} retry={adoption.reload}/>}
        <h2 className="ps-security-heading">{t("Authenticators by role")}</h2>
        <ListTable<RoleAdoption> label={t("Authenticators by role")} rows={adoption.data?.roles ?? []} rowKey={role => role.role} labels={labels.listTable}
          loading={adoption.loading && !adoption.data} empty={t("No accounts.")}
          columns={[
            {key: "role", header: t("Role"), primary: true, render: role => <a href={deskHref("users", {role: role.role})}>{roleLabel(role.role)}</a>},
            {key: "users", header: t("Accounts"), render: role => number(role.users)},
            {key: "authenticator", header: t("With an authenticator"), render: role => `${number(role.authenticator)} (${percent(role.authenticator, role.users)}%)`},
            {key: "linked", header: t("With linked sign-in"), render: role => number(role.linked_sign_in)},
          ]}/>
        {adoption.data && adoption.data.operators_without.length > 0 && <h2 className="ps-security-heading">{t("Operators without an authenticator")}</h2>}
        {adoption.data && adoption.data.operators_without.length > 0 && <ListTable<AccountRef> label={t("Operators without an authenticator")}
          rows={adoption.data.operators_without} rowKey={account => account.user_id} labels={labels.listTable}
          columns={[{key: "account", header: t("Account"), primary: true, render: account => <a href={deskHref(`users/${account.user_id}`)}>{account.username}</a>}]}/>}
        {adoption.data && adoption.data.operators_without_total > adoption.data.operators_without.length && <p className="ps-security-note">
          {t("The first {shown} of {total} are listed.", {shown: number(adoption.data.operators_without.length), total: number(adoption.data.operators_without_total)})}</p>}
        <p className="ps-security-note">{t("Each person sets up an authenticator from their own profile. Linked provider sign-in may use the provider's own second factor.")}</p>
      </div>
      <aside className="ps-security-aside">
        <PostBox title={t("Two-factor requirement")}>
          <TOTPPolicyCard roles={adoption.data?.roles.map(role => role.role) ?? []} roleLabel={roleLabel}/>
        </PostBox>
        <PostBox title={t("Google & OpenID Connect sign-in")}>
          {moduleOn(session, "sso") ? <SignInProvidersCard/> : <p>
            {t("Single sign-on is off.")} <a href={deskHref("settings/modules")}>{t("Settings › Modules")}</a>
          </p>}
        </PostBox>
        <PostBox title={t("Attempt limits")}>
          <p className="ps-security-note">{t("Sign-in and password recovery limits decide when accounts and addresses are locked out.")}</p>
          <a className="rc-button" href={deskHref("security/rate-limits")}>{t("Rate limits")}</a>
        </PostBox>
        <PostBox title={t("Aegrail Gate brute-force protection")}>
          {session.aegrail_gate ? <GateBruteForce gate={gate}/> : <GateUnavailable/>}
        </PostBox>
      </aside>
    </div>
  </SecurityScreen>;
}

type LoginKey = (typeof gateLoginFields)[number]["key"];
const loginText: Record<LoginKey, SecurityMessage> = {
  login_failures: "Failed sign-ins before a lockout",
  reset_attempts: "Recovery attempts before a lockout",
  window_minutes: "Counting window (minutes)",
  lockout_minutes: "Lockout (minutes)",
};

// Gate's per-address lockout after failed sign-ins, part of its versioned policy.
function GateBruteForce({gate}: {gate: Gate}) {
  const t = useMessages(securityMessages);
  const {locale} = useDeskLanguage();
  const protection = gate.data?.active.policy.protection;
  const [draft, setDraft] = useState<{brute: boolean; probes: boolean; values: Record<LoginKey, string>; login: string; reset: string}>();
  useEffect(() => {
    if (protection) setDraft({brute: protection.brute_force, probes: protection.wordpress_probes, login: protection.login_paths.join("\n"), reset: protection.reset_paths.join("\n"),
      values: Object.fromEntries(gateLoginFields.map(field => [field.key, String(protection[field.key])])) as Record<LoginKey, string>});
  }, [protection]);
  if (gate.error !== undefined) return <LoadProblem message={t("Could not read the firewall state.")} error={gate.error} retry={gate.reload}/>;
  if (!gate.data) return <p role="status">{t("Reading the firewall state…")}</p>;
  if (!protection || !draft) return <p className="ps-security-note">{t("This firewall policy predates traffic controls. Open the firewall panel to upgrade it.")}</p>;
  const numbers = gateLoginFields.map(field => whole(draft.values[field.key], field.min, field.max));
  const valid = numbers.every(value => !Number.isNaN(value));
  const format = new Intl.NumberFormat(locale);
  return <form onSubmit={event => {
    event.preventDefault();
    if (!valid) return;
    const patch: Partial<GateProtection> = {brute_force: draft.brute, wordpress_probes: draft.probes, login_paths: lines(draft.login), reset_paths: lines(draft.reset)};
    gateLoginFields.forEach((field, index) => { patch[field.key] = numbers[index]; });
    void gate.apply(withProtection(gate.data!.active.policy, patch));
  }}>
    <FormTable className="ps-security-stacked">
      <FormTableRow label={t("Lockouts")} group>
        {() => <>
          <label className="ps-security-choice"><input type="checkbox" checked={draft.brute} disabled={gate.pending}
            onChange={event => setDraft({...draft, brute: event.target.checked})}/> {t("Lock out addresses after failed sign-ins")}</label>
          <label className="ps-security-choice"><input type="checkbox" checked={draft.probes} disabled={gate.pending}
            onChange={event => setDraft({...draft, probes: event.target.checked})}/> {t("Refuse WordPress login and probe requests")}</label>
        </>}
      </FormTableRow>
      {gateLoginFields.map((field, index) => <FormTableRow key={field.key} label={t(loginText[field.key])}
        error={Number.isNaN(numbers[index]) ? <span role="status">{t("Enter a whole number from {min} to {max}.", {min: format.format(field.min), max: format.format(field.max)})}</span> : undefined}>
        {control => <input {...control} className="form-control ps-security-number" type="text" inputMode="numeric" value={draft.values[field.key]} disabled={gate.pending}
          onChange={event => setDraft({...draft, values: {...draft.values, [field.key]: event.target.value.trim()}})}/>}
      </FormTableRow>)}
      <FormTableRow label={t("Sign-in paths")} description={t("One exact path per line.")}>
        {control => <textarea {...control} className="form-control" lang="en" rows={3} spellCheck={false} value={draft.login} disabled={gate.pending}
          onChange={event => setDraft({...draft, login: event.target.value})}/>}
      </FormTableRow>
      <FormTableRow label={t("Recovery paths")} description={t("One exact path per line.")}>
        {control => <textarea {...control} className="form-control" lang="en" rows={3} spellCheck={false} value={draft.reset} disabled={gate.pending}
          onChange={event => setDraft({...draft, reset: event.target.value})}/>}
      </FormTableRow>
    </FormTable>
    <FormActions>
      <button type="submit" className="ps-primary btn btn-primary" disabled={gate.pending || !valid}>{t("Save brute-force settings")}</button>
    </FormActions>
      {!gate.data.blocks && <p className="ps-security-note">{t("Addresses Gate has locked out right now are in the firewall panel, where you can release them.")}{" "}
      <a href={gatePanelHref("brute")}>{t("Open brute-force protection")}</a></p>}
  </form>;
}

function SignInProvidersCard() {
  const t = useMessages(securityMessages);
  const [copied, setCopied] = useState(false);
  const {data: info, loading, error, reload} = useResource(readFederationInfo);
  if (loading) return <p role="status">{t("Checking sign-in providers…")}</p>;
  if (error !== undefined || !info) return <LoadProblem message={t("Could not check sign-in providers.")} error={error} retry={reload}/>;
  const callbackURL = info.callback_url || `${window.location.origin}/api/v1/federation/callback`;
  const providers = info.social_providers ?? [];
  const label = !info.enabled ? t("Not configured")
    : info.direct_provider === "google" ? t("Google sign-in active")
      : providers.length ? `OIDC + ${providers.join(", ")}`
        : t("OpenID Connect active");

  const copyCallback = () => {
    void navigator.clipboard?.writeText(callbackURL).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
  };

  return <div className="ps-security-screen">
    <p><StatusPill tone={info.enabled ? "ok" : "neutral"}>{label}</StatusPill></p>
    <p className="ps-security-note">
      {info.enabled
        ? t("Users can link their Google or organization account from their own Edit Profile page.")
        : t("Configure Google OAuth2 or any OpenID Connect provider so editors can sign in and link their accounts from Edit Profile.")}
    </p>
    <dl className="ps-security-facts">
      <div className="ps-security-fact">
        <dt>{t("Redirect URI")}</dt>
        <dd><code className="ps-security-uri" lang="en">{callbackURL}</code></dd>
      </div>
    </dl>
    <div className="ps-security-actions">
      <button type="button" className="rc-button" onClick={copyCallback}>{copied ? t("Copied!") : t("Copy Redirect URI")}</button>
      {info.enabled && <a className="rc-button" href={deskHref("profile")}>{t("Link your account in Edit Profile")}</a>}
    </div>
    {!info.enabled && <details>
      <summary className="ps-security-note">{t("Google OAuth2 setup snippet")}</summary>
      <p className="ps-security-note">{t("1. Create a Web OAuth 2.0 Client in Google Cloud Console with the Redirect URI above.")}<br/>
        {t("2. Save your client secret to a 0600 file and pass --oidc-config-file=/path/to/oidc.json (or PRESSPROUT_OIDC_CONFIG_FILE):")}</p>
      <pre className="ps-mail-command">{JSON.stringify({
        issuer: "https://accounts.google.com",
        client_id: "YOUR_GOOGLE_CLIENT_ID.apps.googleusercontent.com",
        client_secret_file: "/run/secrets/google-oidc-secret",
      }, null, 2)}</pre>
    </details>}
  </div>;
}

function TOTPPolicyCard({roles, roleLabel}: {roles: readonly string[]; roleLabel: (id: string) => string}) {
  const t = useMessages(securityMessages);
  const labels = useAdminPatternLabels();
  const policy = useResource(readTOTPPolicy);
  const [selected, setSelected] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [savedNotice, setSavedNotice] = useState(false);
  const [saveError, setSaveError] = useState("");
  useEffect(() => {
    if (policy.data) setSelected(policy.data.required_roles ?? []);
  }, [policy.data]);
  if (policy.loading && !policy.data) return <p role="status">{t("Loading two-factor policy…")}</p>;
  if (policy.error !== undefined && !policy.data) return <LoadProblem message={t("Could not load the two-factor policy.")} error={policy.error} retry={policy.reload}/>;
  if (!policy.data) return null;
  const knownRoles = [...new Set([...builtInRoles, ...roles, ...(policy.data.required_roles ?? [])])];
  const savedSet = new Set(policy.data.required_roles ?? []);
  const selectedSet = new Set(selected);
  const dirty = savedSet.size !== selectedSet.size || [...savedSet].some(role => !selectedSet.has(role));
  const toggle = (role: string, checked: boolean) => {
    setSavedNotice(false);
    setSaveError("");
    setSelected(previous => checked ? [...new Set([...previous, role])] : previous.filter(item => item !== role));
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!policy.data || saving || !dirty) return;
    setSaving(true);
    setSavedNotice(false);
    setSaveError("");
    try {
      await saveTOTPPolicy({expected_version: policy.data.version, required_roles: selected});
      setSavedNotice(true);
      policy.reload();
    } catch (error) {
      setSaveError(errorText(error));
    } finally {
      setSaving(false);
    }
  };
  return <form onSubmit={event => void submit(event)}>
    <p className="ps-security-note">{t("Require accounts with these roles to enroll an authenticator app.")}</p>
    {savedNotice && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setSavedNotice(false)}>{t("Two-factor policy saved.")}</Notice>}
    {saveError && <Notice tone="error">{t("Could not save the two-factor policy.")} <span lang="en">{saveError}</span></Notice>}
    <div className="ps-types-checks">
      {knownRoles.map(role => <label key={role} className="ps-security-choice">
        <input type="checkbox" checked={selectedSet.has(role)} disabled={saving}
          onChange={event => toggle(role, event.target.checked)}/> {roleLabel(role)}
      </label>)}
    </div>
    <FormActions>
      <button type="submit" className="ps-primary btn btn-primary" disabled={saving || !dirty}>{t("Save two-factor policy")}</button>
    </FormActions>
  </form>;
}
