import {useState} from "react";
import {api, APIError, errorText, parseJSON} from "./api";
import {TransferMappingFields} from "./transfer-mappings";
import type {TransferDependency, TransferMappings} from "./transfer-mappings";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("syndication#screen", [
  "Signed syndication",
  "No signed subscription.",
  "Source site",
  "Source edition",
  "Trusted fingerprint",
  "Subscription",
  "Accepted generation",
  "Latest proposal",
  "The proposal changed. Review generation {generation} before continuing.",
  "Preview proposal",
  "Decline proposal",
  "Accept revocation",
  "Detach signed subscription",
  "Receive a proposal",
  "Connect a trusted source",
  "Signed proposal",
  "Site {source_site_id} · Edition {source_content_id} · {source_locale} · {kind} · Generation {generation}",
  "Receive signed proposal",
  "Trusted source fingerprint",
  "Preview subscription",
  "Draft changes",
  "Choice for {path}",
  "Use preview rules",
  "Keep local",
  "Accept source",
  "Accept into draft",
  "Connect signed edition",
  "The signed proposal is too large.",
  "Choose a version 1 Pressprout signed proposal.",
  "Draft revision {revision} is ready for local review.",
  "Signed proposal received.",
  "Source revocation accepted. The local edition is retained.",
  "Edition detached. The local edition is retained.",
  "Detach this edition? Reconnecting requires a newer signed update from the same source and renewed consent.",
  "Local excerpt",
  "Incoming excerpt",
  "Renew subscription",
  "Source changed",
  "Local changed",
  "Active",
  "Detached",
  "Revoked",
  "Pending",
  "Accepted",
  "Declined",
  "Superseded",
  "Update",
  "Revocation",
  "Unchanged",
  "Same content",
  "Conflict",
]);


interface SignedUpdate {
  format: string; version: number; key_id: string; source_site_id: string; source_content_id: string;
  source_locale: string; kind: string; generation: number;
}
interface Subscription {
  key_id: string; source_site_id: string; source_content_id: string; source_locale: string;
  version: number; state: string; accepted_generation: number; latest_generation: number;
  proposal_kind: string; proposal_revision?: number; proposal_state: string;
}
interface Change {path: string; source_changed: boolean; local_changed: boolean; local_excerpt?: string; incoming_excerpt?: string; resolution: string;}
interface Plan {fingerprint: string; entries: {conflicts?: string[]; changes?: Change[]; action?: string; dependencies?: TransferDependency[]}[];}
interface Result {subscription?: Subscription; plan?: Plan; draft?: {revision: number};}

const updateLimit = (16 << 20) + (1 << 20);
const syndicationLabels = {
  active: "Active", detached: "Detached", revoked: "Revoked", pending: "Pending",
  accepted: "Accepted", declined: "Declined", superseded: "Superseded",
  update: "Update", revocation: "Revocation", unchanged: "Unchanged",
  local: "Keep local", source: "Accept source", same: "Same content", conflict: "Conflict",
} as const;

export function ArticleSyndication({id, locale, disabled, canEdit, onChanged}: {
  id: string; locale: string; disabled: boolean; canEdit: boolean; onChanged: () => Promise<void>;
}) {
  const t = useMessages(screenMessages);
  const displayState = (value: string) => Object.hasOwn(syndicationLabels, value)
    ? t(syndicationLabels[value as keyof typeof syndicationLabels]) : value;
  const [subscription, setSubscription] = useState<Subscription | null>();
  const [update, setUpdate] = useState<SignedUpdate>();
  const [key, setKey] = useState("");
  const [plan, setPlan] = useState<Plan>();
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [mappings, setMappings] = useState<TransferMappings>();
  const [problem, setProblem] = useState("");
  type Feedback = Parameters<typeof t>;
  const [validation, setValidation] = useState<Feedback>();
  const [notice, setNotice] = useState<Feedback>();
  const [busy, setBusy] = useState(false);
  const endpoint = `/content/${id}/syndication`;

  const connecting = subscription === null || subscription?.state === "detached";
  const pending = subscription?.proposal_state === "pending";
  const revocation = subscription?.proposal_kind === "revocation";
  const resetReview = () => {
    setPlan(undefined); setChoices({}); setMappings(undefined);
  };
  const run = async (work: () => Promise<unknown>) => {
    setProblem(""); setNotice(undefined); setValidation(undefined); setBusy(true);
    try { await work(); }
    catch (error) {
      if (error instanceof APIError && error.status === 412) {
        resetReview();
        try {
          const latest = await load();
          if (latest?.proposal_state === "pending") {
            setNotice(["The proposal changed. Review generation {generation} before continuing.", {generation:String(latest.latest_generation)}]);
            return;
          }
        } catch (refreshError) {
          setProblem(errorText(refreshError));
          return;
        }
      }
      setProblem(errorText(error));
    } finally { setBusy(false); }
  };
  const load = async () => {
    let next: Subscription | null = null;
    try { next = (await api<Result>(endpoint)).subscription ?? null; }
    catch (error) {
      if (!(error instanceof APIError && error.status === 404)) throw error;
    }
    if (subscription?.version !== next?.version) {
      resetReview();
      setUpdate(undefined);
      setKey("");
    }
    setSubscription(next);
    return next;
  };
  const open = async (file?: File) => {
    setUpdate(undefined); resetReview();
    if (!file) return;
    if (file.size > updateLimit) return setValidation(["The signed proposal is too large."]);
    const value = parseJSON(await file.text()) as SignedUpdate | null;
    if (value?.format !== "pressprout.syndication" || value.version !== 1 ||
      typeof value.key_id !== "string" || typeof value.source_site_id !== "string" ||
      typeof value.source_content_id !== "string" || typeof value.source_locale !== "string" ||
      !["update", "revocation"].includes(value.kind)) {
      return setValidation(["Choose a version 1 Pressprout signed proposal."]);
    }
    setUpdate(value);
  };
  const act = async (operation: string) => {
    const reviewingConsent = operation === "preview-consent" || operation === "consent";
    const receiving = operation === "receive";
    const expected = (operation === "accept" && !revocation) || operation === "consent" ? plan?.fingerprint : undefined;
    const result = await api<Result>(endpoint, "POST", {
      operation, update: reviewingConsent || receiving ? update : undefined, trusted_key_id: reviewingConsent ? key.trim() : undefined,
      expected_version: subscription?.version, expected_plan: expected,
      choices: reviewingConsent || operation === "preview" || expected ? choices : undefined,
      mappings: reviewingConsent || operation === "preview" || (operation === "accept" && expected) ? mappings : undefined,
    });
    if (result.subscription) setSubscription(result.subscription);
    if (!operation.startsWith("preview")) {
      resetReview();
      setUpdate(undefined);
      setKey("");
    }
    if (result.draft) {
      await onChanged();
      setNotice(["Draft revision {revision} is ready for local review.", {revision: result.draft.revision}]);
    } else if (operation === "receive") setNotice(["Signed proposal received."]);
    else if (operation === "accept") setNotice(["Source revocation accepted. The local edition is retained."]);
    else if (operation === "detach") setNotice(["Edition detached. The local edition is retained."]);
    setPlan(operation.startsWith("preview") ? result.plan : undefined);
  };
  const blocked = disabled || busy || !canEdit;
  const review = (connecting ? update?.kind === "update" : pending && subscription?.proposal_kind === "update") ? plan?.entries[0] : undefined;

  return <details onToggle={event => { if (event.currentTarget.open) void run(load); }}>
    <summary>{t("Signed syndication")}</summary>
    {problem && <p role="alert" lang="en">{problem}</p>}
    {validation && <p role="alert">{t(...validation)}</p>}
    {notice && <p role="status">{t(...notice)}</p>}
    {subscription === null && <p>{t("No signed subscription.")}</p>}
    {subscription && <>
      <dl>
        <dt>{t("Source site")}</dt><dd><code>{subscription.source_site_id}</code></dd>
        <dt>{t("Source edition")}</dt><dd><code>{subscription.source_content_id}</code> · <bdi>{subscription.source_locale}</bdi></dd>
        <dt>{t("Trusted fingerprint")}</dt><dd><code>{subscription.key_id}</code></dd>
        <dt>{t("Subscription")}</dt><dd>{displayState(subscription.state)}</dd>
        <dt>{t("Accepted generation")}</dt><dd>{String(subscription.accepted_generation)}</dd>
        <dt>{t("Latest proposal")}</dt><dd>{displayState(subscription.proposal_kind)} · {String(subscription.latest_generation)} · {displayState(subscription.proposal_state)}</dd>
      </dl>
      {subscription.state !== "detached" && canEdit && <div className="ps-actions">
        {pending && !revocation && <button type="button" disabled={blocked} onClick={() => void run(() => act("preview"))}>{t("Preview proposal")}</button>}
        {pending && <button type="button" disabled={blocked} onClick={() => void run(() => act("decline"))}>{t("Decline proposal")}</button>}
        {pending && revocation && <button type="button" disabled={blocked} onClick={() => void run(() => act("accept"))}>{t("Accept revocation")}</button>}
        <button type="button" disabled={blocked} onClick={() => {
          if (window.confirm(t("Detach this edition? Reconnecting requires a newer signed update from the same source and renewed consent."))) void run(() => act("detach"));
        }}>{t("Detach signed subscription")}</button>
      </div>}
    </>}
    {canEdit && subscription !== undefined && <fieldset key={subscription?.version} disabled={blocked}>
      <legend>{!connecting ? t("Receive a proposal") : t("Connect a trusted source")}</legend>
      <label>{t("Signed proposal")}<input type="file" accept=".json,application/json" onChange={event => {
        const file = event.target.files?.[0]; void run(() => open(file));
      }}/></label>
      {update && <p>{t("Site {source_site_id} · Edition {source_content_id} · {source_locale} · {kind} · Generation {generation}", {source_site_id: update.source_site_id, source_content_id: update.source_content_id, source_locale: update.source_locale, kind: displayState(update.kind), generation: String(update.generation)})}</p>}
      {!connecting ? <>
        <button type="button" disabled={!update} onClick={() => void run(() => act("receive"))}>{t("Receive signed proposal")}</button>
      </> : <>
        <label>{t("Trusted source fingerprint")}<input value={key} maxLength={64} onChange={event => {
          setKey(event.target.value); setPlan(undefined);
        }}/></label>
        <button type="button" disabled={!update || update.kind !== "update" || !/^[a-f0-9]{64}$/.test(key.trim())}
          onClick={() => void run(() => act("preview-consent"))}>{t("Preview subscription")}</button>
      </>}
    </fieldset>}
    {review && <fieldset disabled={blocked}>
      <legend>{t("Draft changes")}</legend>
      {review.action && <p>{displayState(review.action)}</p>}
      <TransferMappingFields dependencies={review.dependencies} mappings={mappings} scope={id} locale={locale} disabled={blocked} onChange={next => {
        setMappings(next);
        setPlan({...plan!, fingerprint: ""});
      }}/>
      {review.conflicts?.map(conflict => <p key={conflict} role="alert"><code>{conflict}</code></p>)}
      {review.changes?.map(change => <div key={change.path}>
        <p><code>{change.path}</code> · {[change.source_changed && t("Source changed"), change.local_changed && t("Local changed"), displayState(change.resolution)].filter(Boolean).join(" · ")}</p>
        {change.local_excerpt && change.incoming_excerpt && <dl>
          <dt>{t("Local excerpt")}</dt><dd><bdi>{change.local_excerpt}</bdi></dd>
          <dt>{t("Incoming excerpt")}</dt><dd><bdi>{change.incoming_excerpt}</bdi></dd>
        </dl>}
        {change.source_changed && <label>{t("Choice for {path}", {path: change.path})}<select value={choices[change.path] ?? ""} onChange={event => {
          const next = {...choices};
          if (event.target.value) next[change.path] = event.target.value;
          else delete next[change.path];
          setChoices(next);
          setPlan({...plan!, fingerprint: ""});
        }}>
          <option value="">{t("Use preview rules")}</option><option value="local">{t("Keep local")}</option><option value="source">{t("Accept source")}</option>
        </select></label>}
      </div>)}
      <button type="button" disabled={!plan?.fingerprint || !!review.conflicts?.length} onClick={() =>
        void run(() => act(connecting ? "consent" : "accept"))}>{!connecting ? t("Accept into draft") : subscription ? t("Renew subscription") : t("Connect signed edition")}</button>
    </fieldset>}
  </details>;
}
