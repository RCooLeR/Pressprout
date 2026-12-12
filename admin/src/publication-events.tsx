import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {formatDeskDateTime} from "./desk-time";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("publication-events#screen", [
  "Publication event not found.",
  "Publication events",
  "Publication event ID",
  "Look up event",
  "Loading publication event…",
  "Event ID",
  "Event",
  "Article ID",
  "Revision",
  "Publication generation",
  "Occurred at",
  "Refresh event",
  "Permalink",
  "No worker deliveries recorded.",
  "Worker deliveries",
  "Consumer",
  "State",
  "Attempts",
  "Delivery time",
  "Failure reason",
  "Recorded time",
  "Load more deliveries",
  "View publication event",
  "Enter a publication event UUID.",
  "Next eligible attempt",
  "Lease expires",
  "Completion recorded",
  "Failure recorded",
  "Ready",
  "Leased",
  "Completed",
  "Failed",
]);


interface Delivery {
  consumer: string;
  state: string;
  attempts: number;
  available_at: string;
  failure_reason?: string;
}

interface PublicationEvent {
  event_id: string;
  event_name: string;
  content_id: string;
  revision: number;
  publication_generation: number;
  occurred_at: string;
  deliveries: Delivery[];
  next_after?: string;
}

function eventURL(id: string) {
  return `/admin/tools/diagnostics?publication_event=${encodeURIComponent(id)}`;
}

export function PublicationEventLink({id, label}: {id: string; label?: string}) {
  const t = useMessages(screenMessages);
  return <a href={eventURL(id)}>{label ?? t("View publication event")}</a>;
}

export function publicationEventFromURL() {
  return new URLSearchParams(window.location.search).get("publication_event") ?? "";
}

export function replacePublicationEventInURL(id?: string) {
  const url = new URL(window.location.href);
  if (id) {
    if (url.searchParams.get("publication_event") === id) return;
    url.searchParams.set("publication_event", id);
  } else {
    if (!url.searchParams.has("publication_event")) return;
    url.searchParams.delete("publication_event");
  }
  window.history.replaceState(window.history.state, "", url);
}

function Timestamp({value}: {value: string}) {
  const {locale} = useDeskLanguage();
  return <time dateTime={value}>{formatDeskDateTime(value, locale)}</time>;
}

const deliveryTimestampLabels = {
  ready: "Next eligible attempt",
  leased: "Lease expires",
  completed: "Completion recorded",
  failed: "Failure recorded",
} as const;
const deliveryStateLabels = {ready: "Ready", leased: "Leased", completed: "Completed", failed: "Failed"} as const;

export function PublicationEvents() {
  const t = useMessages(screenMessages);
  const [initialID] = useState(publicationEventFromURL);
  const [input, setInput] = useState(initialID);
  const [event, setEvent] = useState<PublicationEvent>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(!!initialID);
  const pending = useRef<AbortController>(null);

  async function load(id: string, after?: string, refresh = false) {
    pending.current?.abort();
    if (!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id)) {
      pending.current = null;
      setEvent(undefined);
      setBusy(false);
      setProblem(t("Enter a publication event UUID."));
      return;
    }
    const request = new AbortController();
    pending.current = request;
    setProblem("");
    setBusy(true);
    if (!after && !refresh) setEvent(undefined);
    try {
      const page = await api<PublicationEvent>(
        `/diagnostics/events/${encodeURIComponent(id)}${after ? `?after=${encodeURIComponent(after)}` : ""}`,
        "GET", undefined, undefined, request.signal,
      );
      if (request.signal.aborted) return;
      if (!after) replacePublicationEventInURL(page.event_id);
      setEvent(previous => after && previous ?
        {...page, deliveries: [...previous.deliveries, ...page.deliveries]} : page);
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof APIError && [401, 403, 404].includes(error.status)) setEvent(undefined);
      setProblem(error instanceof APIError && error.status === 404 ? t("Publication event not found.") : errorText(error));
    } finally {
      if (!request.signal.aborted) {
        pending.current = null;
        setBusy(false);
      }
    }
  }

  useEffect(() => {
    if (initialID) void load(initialID);
    return () => pending.current?.abort();
  }, [initialID]);

  return <section className="ps-panel ps-publication-events" aria-labelledby="publication-events">
    <h2 id="publication-events">{t("Publication events")}</h2>
    <form className="ps-lookup-form" onSubmit={submission => { submission.preventDefault(); void load(input.trim()); }}>
      <label>{t("Publication event ID")}<input type="text" required value={input}
        autoCapitalize="none" spellCheck={false} onChange={change => setInput(change.target.value)}/></label>
      <button type="submit">{t("Look up event")}</button>
    </form>
    {busy && <p role="status">{t("Loading publication event…")}</p>}
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {event && <>
      <dl>
        <div><dt>{t("Event ID")}</dt><dd><code>{event.event_id}</code></dd></div>
        <div><dt>{t("Event")}</dt><dd><code>{event.event_name}</code></dd></div>
        <div><dt>{t("Article ID")}</dt><dd><code>{event.content_id}</code></dd></div>
        <div><dt>{t("Revision")}</dt><dd>{String(event.revision)}</dd></div>
        <div><dt>{t("Publication generation")}</dt><dd>{String(event.publication_generation)}</dd></div>
        <div><dt>{t("Occurred at")}</dt><dd><Timestamp value={event.occurred_at}/></dd></div>
      </dl>
      <div className="ps-actions">
        <button type="button" disabled={busy} onClick={() => void load(event.event_id, undefined, true)}>{t("Refresh event")}</button>
        <a href={eventURL(event.event_id)}>{t("Permalink")}</a>
      </div>
      {event.deliveries.length === 0 ? <p>{t("No worker deliveries recorded.")}</p> :
        <div className="ps-publication-deliveries" role="region" aria-label={t("Worker deliveries")} tabIndex={0}><table><caption>{t("Worker deliveries")}</caption>
          <thead><tr><th>{t("Consumer")}</th><th>{t("State")}</th><th>{t("Attempts")}</th><th>{t("Delivery time")}</th><th>{t("Failure reason")}</th></tr></thead>
          <tbody>{event.deliveries.map(delivery => <tr key={delivery.consumer}>
            <td><code>{delivery.consumer}</code></td><td>{Object.hasOwn(deliveryStateLabels, delivery.state)
              ? t(deliveryStateLabels[delivery.state as keyof typeof deliveryStateLabels]) : <code>{delivery.state}</code>}</td><td>{delivery.attempts}</td>
            <td>{Object.hasOwn(deliveryTimestampLabels, delivery.state)
              ? t(deliveryTimestampLabels[delivery.state as keyof typeof deliveryTimestampLabels]) : t("Recorded time")} <Timestamp value={delivery.available_at}/></td>
            <td>{delivery.failure_reason ? <code>{delivery.failure_reason}</code> : "—"}</td>
          </tr>)}</tbody>
        </table></div>}
      {event.next_after && <button type="button" disabled={busy}
        onClick={() => void load(event.event_id, event.next_after)}>{t("Load more deliveries")}</button>}
    </>}
  </section>;
}
