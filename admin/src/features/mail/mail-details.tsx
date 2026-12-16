import {useEffect, useId, useState} from "react";
import {ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {actionLabel, attemptLabels, languageName, notificationTexts, stateLabels, stateTones} from "./labels";
import {mailDetail, reconcileMail, resendMail, templateSource} from "./mail-api";
import type {MailAttempt, MailDecision, MailDetail, Resolution} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {DateTime, StatusPill} from "./ui/parts";

type Message = Extract<keyof typeof mailMessages, string>;
type Feedback = {tone: "success" | "warning" | "error"; message: Message; detail?: string};

// One message: its status, the notification and template version that queued it, every
// attempt with its relay, operator decisions, and the review of an unknown delivery.
export function MailDetails({id, onBusy}: {id: string; onBusy: (busy: boolean) => void}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const ids = useId();
  const [revision, setRevision] = useState(0);
  const [loaded, setLoaded] = useState<{revision: number; detail?: MailDetail; failed?: string; missing?: boolean}>();
  const [pending, setPending] = useState(false);
  const [acceptDuplicate, setAcceptDuplicate] = useState(false);
  const [feedback, setFeedback] = useState<Feedback>();
  const current = loaded?.revision === revision ? loaded : undefined;
  const detail = current?.detail;

  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]);
    mailDetail(id, signal).then(
      value => { if (!controller.signal.aborted) setLoaded({revision, detail: value}); },
      error => { if (!controller.signal.aborted) setLoaded({revision, failed: errorText(error), missing: error instanceof APIError && error.status === 404}); });
    return () => controller.abort();
  }, [id, revision]);

  const reconcile = async (outcome: Resolution) => {
    if (!detail || detail.state !== "unknown" || pending || (outcome === "resend" && (!detail.resendable || !acceptDuplicate))) return;
    setPending(true);
    setFeedback(undefined);
    try {
      await reconcileMail(detail.mail_id, outcome, detail.attempts, outcome === "resend" && acceptDuplicate);
      setFeedback({tone: "success", message: outcome === "resend" ? "Queued for resend." : outcome === "accepted" ? "Recorded as sent." : "Recorded as failed."});
    } catch (error) {
      setFeedback(error instanceof APIError && error.status === 409
        ? {tone: "warning", message: "Mail status changed. Review the latest status before taking another action."}
        : {tone: "error", message: "Could not record the decision.", detail: errorText(error)});
    } finally {
      setPending(false);
      setAcceptDuplicate(false);
      setRevision(value => value + 1);
    }
  };

  const resend = async () => {
    if (!detail || detail.state !== "failed" || !detail.resendable || pending || !acceptDuplicate) return;
    setPending(true);
    setFeedback(undefined);
    try {
      await resendMail(detail.mail_id, detail.attempts);
      setFeedback({tone: "success", message: "Queued for resend."});
    } catch (error) {
      setFeedback(error instanceof APIError && error.status === 409
        ? {tone: "warning", message: "Mail status changed. Review the latest status before taking another action."}
        : {tone: "error", message: "Could not queue the message again.", detail: errorText(error)});
    } finally {
      setPending(false);
      setAcceptDuplicate(false);
      setRevision(value => value + 1);
    }
  };

  const back = <p className="ps-mail-back"><a href={deskHref("tools/mail")}>{t("Back to the mail log")}</a></p>;
  if (!current) return <>{back}<p role="status">{t("Loading delivery history…")}</p></>;
  if (!detail) return <>{back}<Notice tone="error">{current.missing ? t("This message is not in the log. Messages leave it 7 days after they were queued.") : <>
    {t("Could not load the delivery history.")} <span lang="en">{current.failed}</span>{" "}
    <button type="button" className="rc-button" onClick={() => setRevision(value => value + 1)}>{t("Retry")}</button>
  </>}</Notice></>;

  const label = actionLabel(detail.action);
  const source = templateSource(detail.template);
  const notification = notificationTexts[source.notification ?? detail.action];
  const templateText = source.kind === "site" ? t("Site template, version {version}", {version: source.version ?? 0})
    : source.kind === "built-in" ? t("Built-in text") : source.kind === "test" ? t("Test with sample values") : detail.template;
  return <>
    {back}
    {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>
      {t(feedback.message)}{feedback.detail && <> <span lang="en">{feedback.detail}</span></>}
    </Notice>}
    <div className="ps-mail-columns">
      <div className="ps-mail-main">
        <PostBox title={t("Delivery status")}>
          <dl className="ps-mail-facts">
            <dt>{t("Mail ID")}</dt><dd><code lang="en">{detail.mail_id}</code></dd>
            <dt>{t("Notification")}</dt><dd>{label ? t(label) : <code lang="en">{detail.action}</code>}</dd>
            <dt>{t("Template")}</dt><dd>{templateText}{source.kind === "test" && notification && <> · {t(notification.title)}</>}</dd>
            <dt>{t("Language")}</dt><dd>{languageName(detail.locale, locale)} <code lang="en">{detail.locale}</code></dd>
            <dt>{t("Status")}</dt><dd><StatusPill tone={stateTones[detail.state]}>{t(stateLabels[detail.state])}</StatusPill>
              {detail.outcome_code && <> <code lang="en">{detail.outcome_code}</code></>}</dd>
            <dt>{t("Attempts")}</dt><dd>{new Intl.NumberFormat(locale).format(detail.attempts)}</dd>
            <dt>{t("Queued")}</dt><dd><DateTime value={detail.created_at} locale={locale}/></dd>
            {detail.state === "queued" && <><dt>{t("Next attempt")}</dt><dd><DateTime value={detail.available_at} locale={locale}/></dd></>}
            <dt>{t("Kept until")}</dt><dd><DateTime value={detail.retain_until} locale={locale}/></dd>
          </dl>
        </PostBox>
        {detail.postmark_events?.length ? <PostBox title={t("Provider reports")}>
          <p>{t("Reports describe provider events and do not confirm inbox delivery.")}</p>
          <ul>{detail.postmark_events.map((event, index) => <li key={`${event.attempt}-${event.kind}-${event.occurred_at}-${index}`}>
            {t(event.kind === "delivery" ? "Receiving server accepted the message" : event.kind === "bounce" ? "Bounce reported" : "Spam complaint reported")}
            {" · "}<DateTime value={event.occurred_at} locale={locale}/>{" · "}{t("Attempt {number}", {number: event.attempt})}
          </li>)}</ul>
        </PostBox> : null}
        <ListTable<MailAttempt> label={t("Delivery attempts")} rows={detail.history} rowKey={row => String(row.number)} labels={labels.listTable}
          empty={t("No delivery attempts yet.")}
          columns={[
            {key: "number", header: t("Attempt"), primary: true, render: row => <span className="ps-mail-title">{t("Attempt {number}", {number: row.number})}</span>},
            {key: "outcome", header: t("Outcome"), render: row => <>{t(attemptLabels[row.outcome] ?? "Unknown")}{row.outcome_code && <> · <code lang="en">{row.outcome_code}</code></>}</>},
            {key: "connection", header: t("Connection"), render: row => row.connection_key ? <code lang="en">{row.connection_key}</code> : t("Individual SMTP settings")},
            {key: "started", header: t("Started"), render: row => <DateTime value={row.started_at} locale={locale}/>},
            {key: "finished", header: t("Finished"), render: row => row.finished_at ? <DateTime value={row.finished_at} locale={locale}/> : "—"},
          ]}/>
        {!!detail.decisions?.length && <ListTable<MailDecision> label={t("Operator decisions")} rows={detail.decisions}
          rowKey={row => row.decision_id ?? `${row.attempt}:${row.decided_at}`} labels={labels.listTable}
          columns={[
            {key: "decision", header: t("Decision"), primary: true, render: row => <span className="ps-mail-title">
              {t(row.resolution === "resend" ? "Queued for resend" : row.resolution === "accepted" ? "Marked sent" : "Marked failed")}</span>},
            {key: "attempt", header: t("Reviewed attempt"), render: row => new Intl.NumberFormat(locale).format(row.attempt)},
            {key: "decided", header: t("Decided"), render: row => <DateTime value={row.decided_at} locale={locale}/>},
            {key: "actor", header: t("By"), render: row => row.actor_id ? <code lang="en">{row.actor_id}</code> : t("Local operator")},
          ]}/>}
      </div>
      <aside className="ps-mail-aside">
        {detail.state === "unknown" ? <PostBox title={t("Resolve unknown delivery")}>
          <fieldset className="ps-mail-resolve" disabled={pending} aria-describedby={`${ids}-resolve`}>
            <legend className="visually-hidden">{t("Resolve unknown delivery")}</legend>
            <p id={`${ids}-resolve`}>{t("The relay may or may not have accepted this message. Check the relay's records before you record an outcome.")}</p>
            <div className="ps-mail-actions">
              <button type="button" className="rc-button" onClick={() => void reconcile("accepted")}>{t("Mark accepted")}</button>
              <button type="button" className="rc-button" onClick={() => void reconcile("failed")}>{t("Mark failed")}</button>
            </div>
            {detail.resendable ? <>
              <label className="ps-mail-check"><input type="checkbox" checked={acceptDuplicate} onChange={event => setAcceptDuplicate(event.target.checked)}/>
                {t("I accept that resending may deliver a duplicate.")}</label>
              <button type="button" className="rc-button" disabled={!acceptDuplicate} onClick={() => void reconcile("resend")}>{t("Queue resend")}</button>
            </> : <p className="ps-mail-note">{t("The message content has expired and cannot be resent.")}</p>}
          </fieldset>
        </PostBox> : detail.state === "failed" && detail.resendable ? <PostBox title={t("Send again")}>
          <fieldset className="ps-mail-resolve" disabled={pending} aria-describedby={`${ids}-resend`}>
            <legend className="visually-hidden">{t("Send again")}</legend>
            <p id={`${ids}-resend`}>{t("The relay refused this message. Its content is kept until {time} so you can send it again once the cause is fixed. A copy may still have reached the recipient another way.",
              {time: new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(new Date(detail.retain_until))})}</p>
            <label className="ps-mail-check"><input type="checkbox" checked={acceptDuplicate} onChange={event => setAcceptDuplicate(event.target.checked)}/>
              {t("I accept that the recipient may receive this message twice.")}</label>
            <button type="button" className="rc-button" disabled={!acceptDuplicate} onClick={() => void resend()}>{t("Send again")}</button>
          </fieldset>
        </PostBox> : <PostBox title={t("Retry")}>
          <p className="ps-mail-note">{detail.state === "failed"
            ? t("This message can no longer be sent again: its content was removed when its retention window ended. Trigger the notification again instead.")
            : detail.state === "accepted" ? t("The relay accepted this message. Its addresses and text were removed.")
            : t("The worker retries this message by itself; up to 5 attempts with growing pauses.")}</p>
        </PostBox>}
      </aside>
    </div>
  </>;
}
