import type {MailState} from "./mail-api";
import type {mailMessages} from "./mail-messages";
import type {StatusTone} from "./ui/parts";

type Message = Extract<keyof typeof mailMessages, string>;

// Words for the delivery states, notifications, variables and template problems, as keys of
// the mail catalog. Screens translate them with useMessages(mailMessages).

export const stateLabels: Record<MailState, Message> = {
  queued: "Queued", leased: "In progress", accepted: "Sent", failed: "Failed", unknown: "Unknown",
};
export const stateTones: Record<MailState, StatusTone> = {
  queued: "neutral", leased: "neutral", accepted: "ok", failed: "bad", unknown: "warn",
};
export const attemptLabels: Record<string, Message> = {
  started: "Started", transient: "Retryable failure", accepted: "Sent", failed: "Failed", unknown: "Unknown",
};

export interface NotificationText {title: Message; description: Message;}
export const notificationTexts: Record<string, NotificationText> = {
  "account.invitation": {title: "Account invitation",
    description: "Sent when an administrator invites someone to set a password and activate a new account."},
  "account.password_reset": {title: "Password reset link",
    description: "Sent when someone asks to reset a forgotten password. The link works for a limited time and only once."},
  "account.password_changed": {title: "Password changed",
    description: "Sent after a password reset, when the account's earlier sessions were signed out."},
  "account.authenticator_reset": {title: "Authenticator turned off",
    description: "Sent to the account's recovery address when an administrator turns off its authenticator app."},
  "account.recovery_email_confirm": {title: "Confirm a recovery address",
    description: "Sent to a new recovery address with the single-use link that confirms it."},
  "account.recovery_email_changed": {title: "Recovery address changed",
    description: "Sent to the previous recovery address when an account replaces or removes it."},
  "account.new_device_sign_in": {title: "Sign-in from a new browser",
    description: "Sent when an account signs in from a browser it had not used before, with the time, address and browser."},
  "review.requested": {title: "Review requested",
    description: "Sent to the chosen reviewer, or to every account that may publish the draft, when someone asks for a review."},
  "review.decided": {title: "Review decision",
    description: "Sent to the person who requested a review when the reviewer approves the revision or requests changes."},
  "content.published": {title: "Article published",
    description: "Sent to an article's owner when someone else publishes it, and when a scheduled publication goes live."},
  "site.user_created": {title: "New account",
    description: "Sent to the administration address when an account is added."},
  "site.role_changed": {title: "Role changed",
    description: "Sent to the administration address when an account's role changes."},
  "site.authenticator_reset": {title: "Authenticator reset",
    description: "Sent to the administration address when someone turns off another account's authenticator."},
  "form.submit": {title: "Form submission",
    description: "Sent to a form's notification address when a visitor submits it. A subject set on the form's own notification replaces this subject."},
};
/** Who receives each kind of notification. */
export const audienceLabels: Record<string, Message> = {
  "recovery": "The account's recovery address", "pending-address": "The new recovery address",
  "previous-address": "The previous recovery address", "account": "The account's notification address",
  "site": "The administration address", "form": "The form's notification address",
};
/** Initiating actions the log can filter by, in menu order. */
export const logActions: {action: string; label: Message}[] = [
  {action: "account.invitation", label: "Account invitation"},
  {action: "account.password_reset", label: "Password reset link"},
  {action: "account.password_changed", label: "Password changed"},
  {action: "account.authenticator_reset", label: "Authenticator turned off"},
  {action: "account.recovery_email_confirm", label: "Confirm a recovery address"},
  {action: "account.recovery_email_changed", label: "Recovery address changed"},
  {action: "account.new_device_sign_in", label: "Sign-in from a new browser"},
  {action: "review.requested", label: "Review requested"},
  {action: "review.decided", label: "Review decision"},
  {action: "content.published", label: "Article published"},
  {action: "site.user_created", label: "New account"},
  {action: "site.role_changed", label: "Role changed"},
  {action: "site.authenticator_reset", label: "Authenticator reset"},
  {action: "form.submit", label: "Form submission"},
  {action: "mail.test", label: "Test message"},
  {action: "operator", label: "Operator message"},
];
export function actionLabel(action: string): Message | undefined {
  return logActions.find(entry => entry.action === action)?.label;
}

export const variableTexts: Record<string, Message> = {
  reset_link: "Link that opens the reset form",
  expires_minutes: "Minutes the link stays valid",
  form_title: "Title of the form",
  receipt_id: "Receipt number of the submission",
  username: "Username of the account",
  confirm_link: "Link that confirms the address",
  expires_hours: "Hours the link stays valid",
  signed_in_at: "Time of the sign-in, in the site's time zone",
  ip_address: "Address the sign-in came from",
  browser: "Browser and system of the sign-in",
  requester: "Who asked for the review",
  title: "Title of the article",
  locale: "Language of the article",
  revision: "Reviewed revision number",
  review_link: "Link to the draft in the desk",
  publisher: "Who published the article",
  path: "Address of the published article",
  article_link: "Link to the article in the desk",
  role: "Role of the account",
  previous_role: "Role before the change",
  actor: "Who made the change",
};

/** The message for one template problem; {variable} and {example} are filled by the caller. */
export function problemMessage(field: "subject" | "body", code: string): Message {
  switch (code) {
  case "required": return field === "subject" ? "Enter a subject." : "Enter a message.";
  case "too-long": return field === "subject" ? "The subject is longer than 200 characters." : "The message is longer than 10,000 characters.";
  case "multiple-lines": return "The subject must be one line.";
  case "invalid-text": return "Remove control characters from the text.";
  case "invalid-mjml": return "Check the MJML layout. Fill in each block and use a web address or a complete link variable for buttons.";
  case "malformed-placeholder": return "A placeholder is incomplete. Write it as {example} with a listed variable.";
  case "unknown-variable": return "{variable} is not a variable of this notification.";
  case "variable-not-allowed": return "{variable} can be used only in the message, not in the subject.";
  case "missing-variable": return "The message must contain {variable}.";
  default: return "The template cannot be used.";
  }
}

/** A placeholder as the operator types it. */
export const placeholder = (name: string) => `{{${name}}}`;

/** The name of a language in the reader's language, or its code. */
export function languageName(code: string, locale: string): string {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(code);
    return name && name !== code ? name.charAt(0).toLocaleUpperCase(locale) + name.slice(1) : code;
  } catch {
    return code;
  }
}

export {canonicalLocale} from "../../canonical-locale";
