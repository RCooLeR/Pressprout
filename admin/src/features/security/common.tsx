import {Notice, ScreenHeader} from "@rcooler/react-admin";
import type {ReactNode} from "react";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {Gate} from "./gate";
import {securityMessages} from "./security-messages";

export type SecurityMessage = Extract<keyof typeof securityMessages, string>;

/** The frame of every Security screen: title, lead and the screen's notices. */
export function SecurityScreen({title, lead, notices, className, children}: {
  title: string; lead: string; notices?: ReactNode; className?: string; children: ReactNode;
}) {
  const {locale} = useDeskLanguage();
  return <main id="main" className={`ps-main ps-security-screen${className ? ` ${className}` : ""}`} lang={locale}>
    <ScreenHeader title={title}>
      <p className="ps-security-lead">{lead}</p>
      {notices}
    </ScreenHeader>
    {children}
  </main>;
}

/** A load failure with the server's reason and a retry button. */
export function LoadProblem({message, error, retry}: {message: string; error: unknown; retry: () => void}) {
  const t = useMessages(securityMessages);
  return <Notice tone="error" inline>
    <p>{message} <span lang="en">{errorText(error)}</span></p>
    <button type="button" className="rc-button" onClick={retry}>{t("Retry")}</button>
  </Notice>;
}

/** What happened to the last firewall change. Gate's own messages are English. */
export function GateNotices({gate}: {gate: Gate}) {
  const t = useMessages(securityMessages);
  const labels = useAdminPatternLabels();
  const outcome = gate.outcome;
  if (!outcome) return null;
  if (outcome.saved) return <Notice tone="success" inline dismissLabel={labels.dismiss} onDismiss={gate.clearOutcome}>
    {outcome.released ? t("The temporary block of {address} was released.", {address: outcome.released}) : t("Firewall policy saved.")}
  </Notice>;
  if (outcome.stale) return <Notice tone="warning" inline>{t("The firewall policy changed elsewhere. This screen now shows the current policy; repeat your change.")}</Notice>;
  return <Notice tone="error" inline>{t("The firewall refused the change.")} {outcome.message && <span lang="en">{outcome.message}</span>}</Notice>;
}

/** Why Gate screens are empty on this server. */
export function GateUnavailable() {
  const t = useMessages(securityMessages);
  return <p className="ps-security-note">{t("Aegrail Gate is not filtering requests on this server: its module is off, or the server was started without --aegrail-gate-state. Until both are set, every request passes the firewall. Pressprout's own IP lists and sign-in limits always apply.")}</p>;
}

/** A link to one tab of the embedded Aegrail Gate panel. */
export const gatePanelHref = (tab: string) => deskHref("security/aegrail-gate", {tab});

const scopeLabels: Record<string, SecurityMessage> = {
  "account": "Sign-in, per account",
  "source": "Sign-in, per address",
  "password-reset-account": "Password reset requests, per account",
  "password-reset-source": "Password reset requests, per address",
  "password-reset-confirm": "New passwords, per address",
  "oidc-source": "Linked sign-in, per address",
  "article-password-source": "Article passwords, per address",
  "article-password-edition": "Article passwords, per article",
  "download-password-source": "Download passwords, per address",
  "download-password-package": "Download passwords, per download",
};

/** The reader's name for an attempt limit's scope; unknown scopes show as stored. */
export function useScopeLabel() {
  const t = useMessages(securityMessages);
  return (scope: string) => scopeLabels[scope] ? t(scopeLabels[scope]) : scope;
}

const roleLabels: Record<string, SecurityMessage> = {admin: "Administrator", editor: "Editor", publisher: "Publisher", translator: "Translator"};

export function useRoleLabel() {
  const t = useMessages(securityMessages);
  return (role: string) => roleLabels[role] ? t(roleLabels[role]) : role.replace(/^custom:/, "");
}
