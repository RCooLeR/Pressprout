import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {audienceLabels, languageName, notificationTexts} from "./labels";
import {isStale, mailSettings, problemCode, saveMailSettings, templateCatalog} from "./mail-api";
import type {MailSettings, NotificationSummary, TemplateCatalog} from "./mail-api";
import {mailMessages} from "./mail-messages";

type Message = Extract<keyof typeof mailMessages, string>;

// Tools › Mail › Notifications: who sends the site's notifications and who receives each one.
// New notifications go out only once the site has a sender. Site notifications go to the
// administration address of General settings; each account chooses its own on the profile.
export function NotificationSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{attempt: number; settings?: MailSettings; catalog?: TemplateCatalog; failed?: string}>();
  const [sender, setSender] = useState("");
  const [language, setLanguage] = useState("");
  const [pending, setPending] = useState(false);
  const [feedback, setFeedback] = useState<{tone: "success" | "warning" | "error"; message: Message; detail?: string}>();
  const current = loaded?.attempt === attempt ? loaded : undefined;
  const settings = current?.settings;

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([mailSettings(controller.signal), templateCatalog(controller.signal)]).then(
      ([value, catalog]) => {
        if (controller.signal.aborted) return;
        setLoaded({attempt, settings: value, catalog});
        setSender(value.notification_sender);
        setLanguage(value.version ? value.locale : locale);
      },
      error => { if (!controller.signal.aborted) setLoaded({attempt, failed: errorText(error)}); });
    return () => controller.abort();
  }, [attempt, locale]);
  const dirty = Boolean(settings && (sender.trim() !== settings.notification_sender || (settings.version > 0 && language !== settings.locale)));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);

  if (!current) return <p role="status">{t("Loading the notification settings…")}</p>;
  if (!settings || !current.catalog) return <Notice tone="error">{t("Could not load the notification settings.")} <span lang="en">{current.failed}</span>{" "}
    <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>;

  const save = async () => {
    setPending(true);
    setFeedback(undefined);
    try {
      const saved = await saveMailSettings(settings.version, sender.trim(), language);
      setLoaded(previous => previous && {...previous, settings: saved});
      setSender(saved.notification_sender);
      setLanguage(saved.locale);
      setFeedback({tone: "success", message: saved.notification_sender ? "Notification settings saved." : "Notification settings saved. The site sends no notifications until it has a sender."});
    } catch (error) {
      if (isStale(error)) setFeedback({tone: "warning", message: "Someone else changed the notification settings. Reload them and try again."});
      else if (problemCode(error) === "notification-sender") setFeedback({tone: "error", message: "Enter one plain address such as notifications@example.org, or leave it empty to send no notifications."});
      else setFeedback({tone: "error", message: "Could not save the notification settings.", detail: errorText(error)});
    } finally {
      setPending(false);
    }
  };
  const locales = [...new Set([language, ...current.catalog.locales, locale].filter(Boolean))].sort();
  const notifications = current.catalog.notifications.filter(n => n.audience !== "form");
  const moved = settings.desk_origin && settings.desk_origin !== settings.current_desk_origin;
  return <div className="ps-mail-notifications">
    {!settings.notification_sender && <Notice tone="warning">{t("The site sends no notifications yet: enter the address they come from and save.")}</Notice>}
    {moved && <Notice tone="warning">{t("Links in notifications open {origin}, but this desk runs at {current}. Save to use this desk.", {origin: settings.desk_origin, current: settings.current_desk_origin})}</Notice>}
    {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>
      {t(feedback.message)}{feedback.detail && <> <span lang="en">{feedback.detail}</span></>}
      {feedback.tone === "warning" && <> <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Reload")}</button></>}
    </Notice>}
    <div className="ps-mail-columns">
      <div className="ps-mail-main">
        <ListTable<NotificationSummary> label={t("Notifications")} rows={notifications} rowKey={n => n.key} labels={labels.listTable}
          rowActions={n => [{key: "edit", label: t("Edit texts"), href: deskHref("tools/mail/templates", {notification: n.key, locale: language || locale})}]}
          columns={[
            {key: "notification", header: t("Notification"), primary: true, render: n => {
              const text = notificationTexts[n.key];
              return <>
                <a className="ps-mail-title" href={deskHref("tools/mail/templates", {notification: n.key, locale: language || locale})}>{text ? t(text.title) : <code lang="en">{n.key}</code>}</a>
                {text && <span className="ps-mail-id">{t(text.description)}</span>}
              </>;
            }},
            {key: "audience", header: t("Who receives it"), render: n => t(audienceLabels[n.audience] ?? "Other")},
            {key: "switch", header: t("Accounts can turn it off"), render: n => n.optional ? t("Yes, on their profile") : t("No")},
          ]}/>
      </div>
      <aside className="ps-mail-aside">
        <PostBox title={t("Sending")}>
          <form onSubmit={event => { event.preventDefault(); if (dirty || moved || settings.version === 0) void save(); }}>
            <FormTable className="ps-mail-form">
              <FormTableRow label={t("Sender address")} description={t("Notifications come from this address. The mail routes must accept it. Empty sends no notifications.")}>
                {control => <input {...control} className="form-control" type="email" lang="en" autoComplete="off" maxLength={254} value={sender}
                  disabled={pending} onChange={event => setSender(event.target.value)}/>}
              </FormTableRow>
              <FormTableRow label={t("Language of site notifications")} description={t("Notifications to the administration address use this language. Accounts receive theirs in the language they chose.")}>
                {control => <select {...control} className="form-select" value={language} disabled={pending} onChange={event => setLanguage(event.target.value)}>
                  {locales.map(code => <option key={code} value={code}>{languageName(code, locale)} ({code})</option>)}
                </select>}
              </FormTableRow>
            </FormTable>
            <FormActions>
              <button type="submit" className="ps-primary btn btn-primary" disabled={pending || (!dirty && !moved && settings.version > 0)}>{t("Save notification settings")}</button>
            </FormActions>
          </form>
        </PostBox>
        <PostBox title={t("Recipients")}>
          <dl className="ps-mail-facts">
            <dt>{t("Administration address")}</dt>
            <dd>{settings.admin_email ? <code lang="en">{settings.admin_email}</code> : t("Not set")}{" "}
              <a href={deskHref("settings/general")}>{t("Change in General settings")}</a></dd>
            <dt>{t("Accounts")}</dt>
            <dd>{t("Each account's notification address, or its recovery address. Accounts change it on their profile.")}</dd>
            <dt>{t("Links open")}</dt>
            <dd><code lang="en">{settings.desk_origin || settings.current_desk_origin}</code></dd>
          </dl>
        </PostBox>
      </aside>
    </div>
  </div>;
}
