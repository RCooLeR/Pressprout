import {useState} from "react";
import {api, APIError, errorText, parseJSON} from "./api";
import {TransferMappingFields} from "./transfer-mappings";
import type {TransferDependency, TransferMappings} from "./transfer-mappings";

interface SignedUpdate {
  format: string; version: number; key_id: string; source_site_id: string; source_content_id: string;
  source_locale: string; kind: string; generation: number;
}
interface Subscription {
  key_id: string; source_site_id: string; source_content_id: string; source_locale: string;
  version: number; state: string; accepted_generation: number; latest_generation: number;
  proposal_kind: string; proposal_revision?: number; proposal_state: string;
}
interface Change {path: string; source_changed: boolean; local_changed: boolean; resolution: string;}
interface Plan {fingerprint: string; entries: {conflicts?: string[]; changes?: Change[]; action?: string; dependencies?: TransferDependency[]}[];}
interface Result {subscription?: Subscription; plan?: Plan; draft?: {revision: number};}

const updateLimit = (16 << 20) + (1 << 20);

export function ArticleSyndication({id, locale, disabled, canEdit, onChanged}: {
  id: string; locale: string; disabled: boolean; canEdit: boolean; onChanged: () => Promise<void>;
}) {
  const [subscription, setSubscription] = useState<Subscription | null>();
  const [update, setUpdate] = useState<SignedUpdate>();
  const [key, setKey] = useState("");
  const [plan, setPlan] = useState<Plan>();
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [mappings, setMappings] = useState<TransferMappings>();
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const endpoint = `/content/${id}/syndication`;

  const run = async (work: () => Promise<void>) => {
    setProblem(""); setNotice(""); setBusy(true);
    try { await work(); }
    catch (error) {
      if (error instanceof APIError && error.status === 412) setPlan(undefined);
      setProblem(errorText(error));
    } finally { setBusy(false); }
  };
  const load = async () => {
    try { setSubscription((await api<Result>(endpoint)).subscription ?? null); }
    catch (error) {
      if (error instanceof APIError && error.status === 404) setSubscription(null);
      else throw error;
    }
  };
  const open = async (file?: File) => {
    setUpdate(undefined); setPlan(undefined); setChoices({});
    setMappings(undefined);
    if (!file) return;
    if (file.size > updateLimit) throw new Error("The signed proposal is too large.");
    const value = parseJSON(await file.text()) as SignedUpdate | null;
    if (value?.format !== "pressprout.syndication" || value.version !== 1 ||
      typeof value.key_id !== "string" || typeof value.source_site_id !== "string" ||
      typeof value.source_content_id !== "string" || typeof value.source_locale !== "string" ||
      !["update", "revocation"].includes(value.kind)) {
      throw new Error("Choose a version 1 Pressprout signed proposal.");
    }
    setUpdate(value);
  };
  const act = async (operation: string) => {
    const reviewingConsent = operation === "preview-consent" || operation === "consent";
    const receiving = operation === "receive";
    const expected = operation === "accept" || operation === "consent" ? plan?.fingerprint : undefined;
    const result = await api<Result>(endpoint, "POST", {
      operation, update: reviewingConsent || receiving ? update : undefined, trusted_key_id: reviewingConsent ? key.trim() : undefined,
      expected_version: subscription?.version, expected_plan: expected,
      choices: receiving ? undefined : choices,
      mappings: reviewingConsent || operation === "preview" || (operation === "accept" && expected) ? mappings : undefined,
    });
    if (result.subscription) setSubscription(result.subscription);
    if (receiving || operation === "consent") {
      setUpdate(undefined);
      setChoices({});
      setMappings(undefined);
    }
    if (result.draft) {
      setChoices({});
      setMappings(undefined);
      await onChanged();
      setNotice(`Draft revision ${result.draft.revision} is ready for local review.`);
    } else if (operation === "receive") setNotice("Signed proposal received.");
    else if (operation === "accept") setNotice("Source revocation accepted. The local edition is retained.");
    else if (operation === "detach") setNotice("Edition detached. The local edition is retained.");
    setPlan(operation.startsWith("preview") ? result.plan : undefined);
  };
  const pending = subscription?.proposal_state === "pending";
  const revocation = subscription?.proposal_kind === "revocation";
  const blocked = disabled || busy || !canEdit;
  const review = plan?.entries[0];

  return <details onToggle={event => { if (event.currentTarget.open) void run(load); }}>
    <summary>Signed syndication</summary>
    {problem && <p role="alert">{problem}</p>}
    {notice && <p role="status">{notice}</p>}
    {subscription === null && <p>No signed subscription.</p>}
    {subscription && <>
      <dl>
        <dt>Source site</dt><dd>{subscription.source_site_id}</dd>
        <dt>Source edition</dt><dd>{subscription.source_content_id} · {subscription.source_locale}</dd>
        <dt>Trusted fingerprint</dt><dd>{subscription.key_id}</dd>
        <dt>Subscription</dt><dd>{subscription.state}</dd>
        <dt>Accepted generation</dt><dd>{String(subscription.accepted_generation)}</dd>
        <dt>Latest proposal</dt><dd>{subscription.proposal_kind} · {String(subscription.latest_generation)} · {subscription.proposal_state}</dd>
      </dl>
      {subscription.state !== "detached" && canEdit && <div className="ps-actions">
        {pending && !revocation && <button type="button" disabled={blocked} onClick={() => void run(() => act("preview"))}>Preview proposal</button>}
        {pending && <button type="button" disabled={blocked} onClick={() => void run(() => act("decline"))}>Decline proposal</button>}
        {pending && revocation && <button type="button" disabled={blocked} onClick={() => void run(() => act("accept"))}>Accept revocation</button>}
        <button type="button" disabled={blocked} onClick={() => {
          if (window.confirm("Detach this edition from future signed proposals?")) void run(() => act("detach"));
        }}>Detach signed subscription</button>
      </div>}
    </>}
    {canEdit && subscription !== undefined && subscription?.state !== "detached" && <fieldset disabled={blocked}>
      <legend>{subscription ? "Receive a proposal" : "Connect a trusted source"}</legend>
      <label>Signed proposal<input type="file" accept=".json,application/json" onChange={event => {
        const file = event.target.files?.[0]; void run(() => open(file));
      }}/></label>
      {update && <p>Site {update.source_site_id} · Edition {update.source_content_id} · {update.source_locale} · {update.kind} · Generation {String(update.generation)}</p>}
      {subscription ? <>
        <button type="button" disabled={!update} onClick={() => void run(() => act("receive"))}>Receive signed proposal</button>
      </> : <>
        <label>Trusted source fingerprint<input value={key} maxLength={64} onChange={event => {
          setKey(event.target.value); setPlan(undefined);
        }}/></label>
        <button type="button" disabled={!update || update.kind !== "update" || !/^[a-f0-9]{64}$/.test(key.trim())}
          onClick={() => void run(() => act("preview-consent"))}>Preview subscription</button>
      </>}
    </fieldset>}
    {review && <fieldset disabled={blocked}>
      <legend>Draft changes</legend>
      {review.action && <p>{review.action}</p>}
      <TransferMappingFields dependencies={review.dependencies} mappings={mappings} scope={id} locale={locale} disabled={blocked} onChange={next => {
        setMappings(next);
        setPlan({...plan!, fingerprint: ""});
      }}/>
      {review.conflicts?.map(conflict => <p key={conflict} role="alert">{conflict}</p>)}
      {review.changes?.map(change => <div key={change.path}>
        <p>{change.path} · {[change.source_changed && "Source changed", change.local_changed && "Local changed", change.resolution].filter(Boolean).join(" · ")}</p>
        {change.source_changed && <label>Choice for {change.path}<select value={choices[change.path] ?? ""} onChange={event => {
          const next = {...choices};
          if (event.target.value) next[change.path] = event.target.value;
          else delete next[change.path];
          setChoices(next);
          setPlan({...plan!, fingerprint: ""});
        }}>
          <option value="">Use preview rules</option><option value="local">Keep local</option><option value="source">Accept source</option>
        </select></label>}
      </div>)}
      <button type="button" disabled={!plan?.fingerprint || !!review.conflicts?.length} onClick={() =>
        void run(() => act(subscription ? "accept" : "consent"))}>{subscription ? "Accept into draft" : "Connect signed edition"}</button>
    </fieldset>}
  </details>;
}
