import {useEffect, useState} from "react";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {stateLabels, stateTones} from "./labels";
import {mailDetail, settledStates} from "./mail-api";
import type {MailDetail} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {StatusPill} from "./ui/parts";

const pollEvery = 2_000;
const followFor = 60_000;

/** Follows a queued message until it settles or a minute passes. */
export function useDeliveryFollow(id: string | undefined) {
  const [state, setState] = useState<{id: string; detail?: MailDetail; failed?: string; waited?: boolean}>();
  useEffect(() => {
    if (!id) return;
    const controller = new AbortController();
    const started = Date.now();
    let timer = 0;
    const poll = () => {
      mailDetail(id, controller.signal).then(detail => {
        if (controller.signal.aborted) return;
        const settled = settledStates.includes(detail.state);
        const waited = !settled && Date.now() - started >= followFor;
        setState({id, detail, waited});
        if (!settled && !waited) timer = window.setTimeout(poll, pollEvery);
      }, error => { if (!controller.signal.aborted) setState({id, failed: errorText(error)}); });
    };
    poll();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [id]);
  return state?.id === id ? state : undefined;
}

// The live state of a test message, with a link to its log entry.
export function DeliveryStatus({id}: {id: string}) {
  const t = useMessages(mailMessages);
  const follow = useDeliveryFollow(id);
  const detail = follow?.detail;
  const last = detail?.history[0];
  const link = <a href={deskHref(`tools/mail/${id}`)}>{t("View in log")}</a>;
  if (follow?.failed) return <p className="ps-mail-delivery" role="status"><span>{t("Could not follow the message.")}</span> {link}</p>;
  if (!detail) return <p className="ps-mail-delivery" role="status">{t("Queued. Waiting for the worker…")}</p>;
  return <p className="ps-mail-delivery" role="status">
    <StatusPill tone={stateTones[detail.state]}>{t(stateLabels[detail.state])}</StatusPill>{" "}
    <span>{detail.state === "accepted" ? (last?.connection_key ? t("Accepted by {connection}.", {connection: last.connection_key}) : t("Accepted by the relay."))
      : detail.state === "failed" ? t("The relay refused the message ({code}).", {code: detail.outcome_code || "—"})
      : detail.state === "unknown" ? t("The relay's answer was lost; check the relay before you resend.")
      : follow?.waited ? t("Still waiting after a minute. Check that a worker with a mail transport is running.")
      : t("Queued. Waiting for the worker…")}</span>{" "}
    {link}
  </p>;
}
