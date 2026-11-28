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
  "account.password_reset": {title: "Password reset link",
    description: "Sent when someone asks to reset a forgotten password. The link works for a limited time and only once."},
  "account.password_changed": {title: "Password changed",
    description: "Sent after a password reset, when the account's earlier sessions were signed out."},
  "form.submit": {title: "Form submission",
    description: "Sent to a form's notification address when a visitor submits it. A subject set on the form's own notification replaces this subject."},
};
/** Initiating actions the log can filter by, in menu order. */
export const logActions: {action: string; label: Message}[] = [
  {action: "account.password_reset", label: "Password reset link"},
  {action: "account.password_changed", label: "Password changed"},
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
};

/** The message for one template problem; {variable} and {example} are filled by the caller. */
export function problemMessage(field: "subject" | "body", code: string): Message {
  switch (code) {
  case "required": return field === "subject" ? "Enter a subject." : "Enter a message.";
  case "too-long": return field === "subject" ? "The subject is longer than 200 characters." : "The message is longer than 10,000 characters.";
  case "multiple-lines": return "The subject must be one line.";
  case "invalid-text": return "Remove control characters from the text.";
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

/** A BCP 47 tag in canonical form, or "" when the text is not one. */
export function canonicalLocale(value: string): string {
  const trimmed = value.trim();
  if (!trimmed || trimmed.length > 35 || !/^[A-Za-z0-9-]+$/.test(trimmed)) return "";
  try {
    return Intl.getCanonicalLocales(trimmed)[0] ?? "";
  } catch {
    return "";
  }
}
