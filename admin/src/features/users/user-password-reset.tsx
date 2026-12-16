import {useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {useRecoveryEnabled} from "../../account-recovery";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {problemType, sendPasswordReset} from "./api";
import type {ManagedUser} from "./api";
import {usersMessages} from "./users-messages";

type State = "" | "sending" | "sent" | "pending" | "no-address" | "unavailable" | "failed";

// Send password reset: mails another account the link it could request from the sign-in screen,
// in the operator's desk language. Shown only when the server sends account recovery mail.
export function UserPasswordReset({user, disabled, deny, onSent}: {
  user: ManagedUser; disabled: boolean; deny: (error: unknown) => boolean; onSent: () => void;
}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const available = useRecoveryEnabled(true);
  const [state, setState] = useState<State>("");
  const [failure, setFailure] = useState("");
  if (!available) return null;
  const send = async () => {
    setState("sending");
    setFailure("");
    try {
      await sendPasswordReset(user.user_id, locale);
      setState("sent");
      onSent();
    } catch (error) {
      if (deny(error)) return;
      const type = problemType(error);
      if (type === "reset-pending") setState("pending");
      else if (type === "no-recovery-address") setState("no-address");
      else if (type === "recovery-disabled") setState("unavailable");
      else {
        setState("failed");
        setFailure(errorText(error));
      }
    }
  };
  return <section className="ps-users-section" aria-labelledby="ps-users-password-heading">
    <h2 id="ps-users-password-heading">{t("Password")}</h2>
    <p className="ps-muted">{t("Mail a password reset link to this account's recovery address. The link works once, for 30 minutes.")}</p>
    {state === "sent" && <Notice tone="success" inline><p>{t("Reset link sent.")}</p></Notice>}
    {state === "pending" && <Notice tone="info" inline><p>{t("An invitation or password reset link still works. Ask them to check their mail.")}</p></Notice>}
    {state === "no-address" && <Notice tone="error" inline><p>{t("This account has no recovery address. Ask its holder to add one on their profile.")}</p></Notice>}
    {state === "unavailable" && <Notice tone="error" inline><p>{t("This server does not send account mail. Set a new password with pressprout user recover.")}</p></Notice>}
    {state === "failed" && <Notice tone="error" inline><p>{t("Could not send the reset link.")} <span lang="en">{failure}</span></p></Notice>}
    <button type="button" className="rc-button" disabled={disabled || state === "sending"} onClick={() => void send()}>
      {t(state === "sending" ? "Sending…" : "Send password reset link")}
    </button>
  </section>;
}
