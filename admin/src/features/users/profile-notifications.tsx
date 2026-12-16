import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskLocales} from "../../desk-language-packs";
import {accessLost, problemType, readNotifications, saveNotifications} from "./api";
import type {AccountNotifications, NotificationSwitch} from "./api";
import {notificationMessages} from "./notification-messages";
import {PasswordField} from "./ui/password-field";
import {usersMessages} from "./users-messages";

type Message = Extract<keyof typeof notificationMessages, string>;
type Problem = "" | "check" | "email" | "stale" | "rate";

/** The notifications an account can turn off, with their names and descriptions. */
export const switchTexts: Record<string, {title: Message; description: Message}> = {
  "account.new_device_sign_in": {title: "Sign-in from a new browser", description: "When your account signs in from a browser it had not used before."},
  "review.requested": {title: "Review requests", description: "When someone asks you, or everyone who may publish, to review a draft."},
  "review.decided": {title: "Review decisions", description: "When a reviewer approves your revision or requests changes."},
  "content.published": {title: "Publications", description: "When someone else publishes an article you own or follow, or it goes live on schedule."},
};

/** Whether saving needs the password: a new, different address does; clearing it does not. */
export function needsPassword(saved: string | undefined, next: string): boolean {
  const address = next.trim();
  return address !== "" && address.toLowerCase() !== (saved ?? "").toLowerCase();
}

function languageName(code: string, locale: string): string {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(code);
    return name && name !== code ? name.charAt(0).toLocaleUpperCase(locale) + name.slice(1) : code;
  } catch {
    return code;
  }
}

// Notifications: where the account's notifications go, in which language, and which optional
// ones it receives. A new address takes the current password, like the recovery address.
export function ProfileNotifications({onDirty, onBusy, close}: {
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(notificationMessages);
  const tu = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const id = useId();
  const [status, setStatus] = useState<AccountNotifications>();
  const [readProblem, setReadProblem] = useState(false);
  const [email, setEmail] = useState("");
  const [language, setLanguage] = useState("");
  const [switches, setSwitches] = useState<NotificationSwitch[]>([]);
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState<Problem>("");
  const [failure, setFailure] = useState("");
  const [saved, setSaved] = useState(false);
  const [saving, setSaving] = useState(false);
  const show = (value: AccountNotifications) => {
    setStatus(value);
    setEmail(value.email ?? "");
    setLanguage(value.locale ?? "en");
    setSwitches(value.notifications);
  };
  useEffect(() => {
    const request = new AbortController();
    readNotifications(request.signal).then(value => { if (!request.signal.aborted) show(value); })
      .catch(error => { if (!request.signal.aborted && !accessLost(error)) setReadProblem(true); });
    return () => request.abort();
    // The language follows the desk only until the account saved its own.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const dirty = Boolean(status && (email.trim() !== (status.email ?? "") || language !== (status.locale ?? "en") ||
    JSON.stringify(switches) !== JSON.stringify(status.notifications) || password));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);
  const passwordNeeded = status ? needsPassword(status.email, email) : false;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!status || saving || (passwordNeeded && !password)) return;
    setSaving(true);
    setProblem("");
    setFailure("");
    setSaved(false);
    try {
      show(await saveNotifications({expected_version: status.version, email: email.trim(), locale: language, notifications: switches,
        password: passwordNeeded ? password : undefined}));
      setSaved(true);
    } catch (error) {
      if (accessLost(error)) { close(tu("Your session ended. Sign in again.")); return; }
      const type = problemType(error);
      if (type === "password-check") setProblem("check");
      else if (type === "email" || type === "invalid") setProblem("email");
      else if (type === "stale") setProblem("stale");
      else if (error instanceof APIError && error.status === 429) setProblem("rate");
      else setFailure(errorText(error));
    } finally {
      setPassword("");
      setSaving(false);
    }
  };

  const locales = [...new Set([language, ...deskLocales].filter(Boolean))];
  return <section className="ps-users-section" aria-labelledby="ps-profile-notifications">
    <h2 id="ps-profile-notifications">{t("Notifications")}</h2>
    {saved && <Notice tone="success"><p>{t("Notifications saved.")}</p></Notice>}
    {problem === "check" && <Notice tone="error" inline><p>{t("Check your current password and try again.")}</p></Notice>}
    {problem === "email" && <Notice tone="error" inline><p>{t("Enter one email address such as name@example.org.")}</p></Notice>}
    {problem === "stale" && <Notice tone="warning" inline><p>{t("Your notifications changed in another window. Reload the page.")}</p></Notice>}
    {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
    {failure && <Notice tone="error" inline><p>{t("Could not save your notifications.")} <span lang="en">{failure}</span></p></Notice>}
    {!status && !readProblem && <p role="status">{t("Checking your notifications…")}</p>}
    {readProblem && <p>{t("Could not load your notifications.")}</p>}
    {status && <form onSubmit={event => void submit(event)} noValidate>
      {!status.available && <p className="ps-muted">{t("The site sends no notifications yet. An administrator sets the sender under Tools › Mail.")}</p>}
      <FormTable>
        <FormTableRow label={t("Notification address")} description={email.trim() ? undefined : status.recovery_address
          ? t("Empty: notifications go to your recovery address.") : t("Empty, and you have no recovery address: you receive no notifications.")}>
          {control => <input {...control} className="form-control ps-users-short" type="email" autoComplete="email" inputMode="email" maxLength={254}
            value={email} disabled={saving} onChange={event => setEmail(event.target.value)}/>}
        </FormTableRow>
        {passwordNeeded && <FormTableRow label={t("Current password")} description={t("Needed to use a new address.")}>
          {control => <PasswordField id={control.id ?? id + "-password"} autoComplete="current-password" value={password} disabled={saving}
            labels={{show: tu("Show"), hide: tu("Hide")}} onChange={setPassword}/>}
        </FormTableRow>}
        <FormTableRow label={t("Language")} description={t("Notifications come in this language.")}>
          {control => <select {...control} className="form-select ps-users-short" value={language} disabled={saving} onChange={event => setLanguage(event.target.value)}>
            {locales.map(code => <option key={code} value={code}>{languageName(code, locale)}</option>)}
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Send me")} group>
          {() => <div className="ps-users-stack">
            {switches.map(item => { const text = switchTexts[item.key]; return <label key={item.key} className="ps-users-check">
              <input type="checkbox" checked={item.enabled} disabled={saving}
                onChange={event => setSwitches(previous => previous.map(s => s.key === item.key ? {...s, enabled: event.target.checked} : s))}/>{" "}
              <span><strong>{text ? t(text.title) : <code lang="en">{item.key}</code>}</strong>{text && <> <span className="ps-muted">{t(text.description)}</span></>}</span>
            </label>; })}
            <p className="ps-muted">{t("Security notices about your recovery address and authenticator always go to your recovery address.")}</p>
          </div>}
        </FormTableRow>
      </FormTable>
      <div><button type="submit" className="ps-primary btn btn-primary" disabled={saving || !dirty || (passwordNeeded && !password)}>{t("Save notifications")}</button></div>
    </form>}
  </section>;
}
