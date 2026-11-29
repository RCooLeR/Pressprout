import {NavTabs, ScreenHeader} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {MailDetails} from "./mail-details";
import {MailLog} from "./mail-log";
import {mailMessages} from "./mail-messages";
import {MailTransport} from "./mail-transport";
import {NotificationSettings} from "./notification-settings";
import {TemplateEditor} from "./template-editor";
import {TemplateList} from "./template-list";

type View = "log" | "detail" | "templates" | "editor" | "notifications" | "transport" | "missing";

const mailID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Which part of Tools › Mail an address below tools/mail opens. Notification keys contain dots,
 * which desk paths cannot, so the editor takes its notification from the query.
 */
export function mailView(rest: string, query: URLSearchParams): {view: View; id?: string; notification?: string} {
  if (rest === "") return {view: "log"};
  if (rest === "templates") {
    const notification = query.get("notification") ?? "";
    return /^[a-z0-9_.]{1,64}$/.test(notification) ? {view: "editor", notification} : {view: "templates"};
  }
  if (rest === "transport") return {view: "transport"};
  if (rest === "notifications") return {view: "notifications"};
  if (mailID.test(rest)) return {view: "detail", id: rest.toLowerCase()};
  return {view: "missing"};
}

// Tools › Mail: the delivery log, the notification templates, the notification settings and the transport, as tabs of one
// screen with their own addresses (tools/mail, tools/mail/templates, tools/mail/notifications, tools/mail/transport).
export function MailScreen({rest, query, onDirty, onBusy}: {
  rest: string; query: URLSearchParams; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const {view, id, notification} = mailView(rest, query);
  const tab = view === "detail" || view === "log" ? "log" : view === "editor" ? "templates" : view;
  const leads: Record<View, string> = {
    log: t("Messages the site queued in the last 7 days. Addresses, subjects and message text are never shown here; each attempt keeps only its outcome and relay."),
    detail: t("Delivery attempts and operator decisions for one message."),
    templates: t("The texts of every message the site sends, per language. Without a saved text, the built-in one is used."),
    editor: t("Edit the subject and message for one language. The preview uses sample values."),
    notifications: t("Who sends the site's notifications and who receives each one."),
    transport: t("How this site delivers mail. Each delivery worker reports its configuration here; secrets are shown only as set or not set."),
    missing: t("This address does not lead to a mail screen."),
  };
  return <main id="main" className="ps-main ps-mail-screen" lang={locale}>
    <ScreenHeader title={t("Mail")}>
      <p className="ps-mail-lead">{leads[view]}</p>
    </ScreenHeader>
    <NavTabs label={t("Mail sections")} items={[
      {key: "log", label: t("Log"), href: deskHref("tools/mail"), current: tab === "log"},
      {key: "templates", label: t("Templates"), href: deskHref("tools/mail/templates"), current: tab === "templates"},
      {key: "notifications", label: t("Notifications"), href: deskHref("tools/mail/notifications"), current: tab === "notifications"},
      {key: "transport", label: t("Transport"), href: deskHref("tools/mail/transport"), current: tab === "transport"},
    ]}/>
    {view === "log" && <MailLog query={query}/>}
    {view === "detail" && id && <MailDetails key={id} id={id} onBusy={onBusy}/>}
    {view === "templates" && <TemplateList/>}
    {view === "editor" && notification && <TemplateEditor key={`${notification}:${query.get("locale") ?? ""}`} notification={notification}
      locale={query.get("locale") ?? ""} fallbackLocale={locale} onDirty={onDirty} onBusy={onBusy}/>}
    {view === "notifications" && <NotificationSettings onDirty={onDirty} onBusy={onBusy}/>}
    {view === "transport" && <MailTransport onDirty={onDirty} onBusy={onBusy}/>}
    {view === "missing" && <p><a href={deskHref("tools/mail")}>{t("Back to the mail log")}</a></p>}
  </main>;
}
