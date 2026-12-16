import {useDeskLanguage, useMessages} from "./desk-language";
import {aiImageMessages, isAIImageMessage, type AIImageMessage} from "./ai-image-messages";
// Creation keys survive ambiguous transport outcomes; private briefs stay in memory.
import {useEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import {api, APIError, errorText} from "./api";
import type {Session} from "./api";
import {newID} from "./blocks";
import {recoveryAccount} from "./draft-recovery-store";
import {MediaPreview} from "./media-preview";

const endpoint = "/media/image-generations";
const states = ["queued", "submitting", "running", "cancel_requested", "completed", "failed", "cancelled", "uncertain"] as const;
type GenerationState = typeof states[number];
interface GenerationJob {
  id:string; state:GenerationState; model:string; created_at:string; updated_at:string; version_id?:string; code?:string; provider_mismatch?:boolean;
}
interface GenerationAttempt {id:string; brief?:string;}
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const active = (job?:GenerationJob) => !!job && ["queued", "submitting", "running", "cancel_requested"].includes(job.state);
const labels:Record<GenerationState,AIImageMessage> = {queued:"Queued", submitting:"Submitting", running:"Running", cancel_requested:"Cancellation requested",
  completed:"Completed", failed:"Failed", cancelled:"Cancelled", uncertain:"Outcome uncertain"};

function readJob(value:unknown): GenerationJob {
  const job = value as Partial<GenerationJob> | null;
  if (!job || typeof job.id !== "string" || !uuid.test(job.id) || !states.includes(job.state as GenerationState) ||
    typeof job.model !== "string" || typeof job.created_at !== "string" || typeof job.updated_at !== "string" ||
    (job.state === "completed" && (typeof job.version_id !== "string" || !uuid.test(job.version_id))) ||
    (job.state !== "completed" && job.version_id != null) || (job.code != null && typeof job.code !== "string")) {
    throw new Error("The server returned an invalid image-generation receipt. Check the request status before submitting again.");
  }
  return job as GenerationJob;
}

async function imagePage(signal:AbortSignal, before?:string) {
  const result = await api<{items:unknown[];next?:string}>(`${endpoint}?limit=20${before ? "&before="+before : ""}`,"GET",undefined,undefined,signal);
  if (!Array.isArray(result?.items) || result.items.length > 20 ||
      (result.next !== undefined && (typeof result.next !== "string" || !uuid.test(result.next) || result.next === before))) {
    throw new Error("Could not read recent image requests.");
  }
  return {items:result.items.map(readJob),next:result.next};
}

function rejectedCreation(error:unknown): error is APIError {
  if (!(error instanceof APIError)) return false;
  const problem=error.payload as {type?:unknown} | null;
  return [400,422,429].includes(error.status) ||
    (error.status === 503 && problem?.type === "urn:pressprout:problem:image_generation_disabled");
}

interface ImageGenerationsProps {
  session:Session;
  onCompleted?:(versionID:string)=>void;
  articleWorkflow?: {
    articleID:string;
    locale?:string;
    approvedRequestID?:string;
    onRequest:(requestID:string)=>void;
    renderCompleted:(requestID:string,versionID:string,refreshing:boolean)=>ReactNode;
    requestOptions?:ReactNode;
    canRequest:()=>boolean;
  };
}

export function ImageGenerations({session, onCompleted, articleWorkflow}: ImageGenerationsProps) {
  const t = useMessages(aiImageMessages);
  const {locale} = useDeskLanguage();
  const approved = !!articleWorkflow?.approvedRequestID;
  const [opened, setOpened] = useState(approved);
  const [visited, setVisited] = useState(approved);
  return <section className="ps-panel" lang={locale} aria-label={t(approved ? "Approved artwork image generation" : "AI image generation")}><details open={opened} onToggle={event => {
    const open = event.currentTarget.open;
    setOpened(open);
    if (open) setVisited(true);
  }}>
    <summary>{t(approved ? "Review approved artwork image" : "Generate a private image with AI")}</summary>
    {(articleWorkflow ? visited : opened) && <GenerationDesk
      key={JSON.stringify([recoveryAccount(session),session.role,session.locale,articleWorkflow?.articleID])}
      session={session} onCompleted={onCompleted} articleWorkflow={articleWorkflow}/>}
  </details></section>;
}

function GenerationDesk({session, onCompleted, articleWorkflow}: ImageGenerationsProps) {
  const t = useMessages(aiImageMessages);
  const [brief, setBrief] = useState("");
  const [attempt, setAttempt] = useState<GenerationAttempt>();
  const [jobs, setJobs] = useState<GenerationJob[]>([]);
  const [cursor, setCursor] = useState<string>();
  const [paging, setPaging] = useState(false);
  const [pageFailed, setPageFailed] = useState(false);
  const pageRequest = useRef<AbortController | undefined>(undefined);
  const [job, setJob] = useState<GenerationJob>();
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [forbidden, setForbidden] = useState(false);
  const [missing, setMissing] = useState(false);
  const [stopped, setStopped] = useState(false);
  const [pollCycle, setPollCycle] = useState(0);
  const [problem, setProblem] = useState<string | {creationDetail:string}>("");
  const [notice, setNotice] = useState<AIImageMessage | "">("");
  const [preview, setPreview] = useState(false);
  const [storageUnavailable, setStorageUnavailable] = useState(false);
  const account = recoveryAccount(session);
  const approvedRequestID = articleWorkflow?.approvedRequestID;
  const storageKey = articleWorkflow
    ? `pressprout:article-image-generation:${JSON.stringify([account,articleWorkflow.articleID])}`
    : `pressprout:image-generation:${account}`;
  const io = useRef<{controller:AbortController; sequence:number} | undefined>(undefined);
  const sequence = useRef(0);
  const pending = useRef(false);
  const seenCompleted = useRef(new Set<string>());
  const completed = useRef(onCompleted); completed.current = onCompleted;
  const currentJob = useRef(job); currentJob.current = job;
  const uncertain = jobs.some(item=>item.state === "uncertain");
  const blockedCreation = !job && !attempt && !!articleWorkflow && !articleWorkflow.canRequest();
  const remember = (id?:string) => {
    if (!account) {
      setStorageUnavailable(true);
      return;
    }
    try {
      if (id) sessionStorage.setItem(storageKey,id);
      else sessionStorage.removeItem(storageKey);
    }
    catch {setStorageUnavailable(true);}
  };
  const begin = () => {
    io.current?.controller.abort();
    const controller = new AbortController();
    const operation = {controller, sequence:++sequence.current};
    io.current = operation;
    return operation;
  };
  const fresh = (operation:ReturnType<typeof begin>) => sequence.current === operation.sequence && !operation.controller.signal.aborted;
  const signal = (operation:ReturnType<typeof begin>) => AbortSignal.any([operation.controller.signal,AbortSignal.timeout(10_000)]);
  const receive = (next:GenerationJob) => {
    setJobs(previous => previous.some(item => item.id === next.id)
      ? previous.map(item => item.id === next.id ? next : item) : [next,...previous]);
    currentJob.current = next;
    setJob(next);
    setMissing(false);
    setProblem("");
    if (!approvedRequestID) {
      if (articleWorkflow) remember(next.id);
      else if (next.id === attempt?.id) remember();
      if (next.id === attempt?.id && attempt.brief) setBrief("");
    }
    if (next.state === "completed" && next.version_id && !seenCompleted.current.has(next.version_id)) {
      seenCompleted.current.add(next.version_id);
      completed.current?.(next.version_id);
    }
  };
  const failure = (error:unknown) => {
    setStopped(true);
    if (error instanceof APIError && [401,403].includes(error.status)) {
      setForbidden(true);
      setPreview(false);
      setProblem("Your account can no longer manage image generation. Sign in again with operator access.");
    } else if (error instanceof APIError && error.status === 429) {
      setProblem("The image-generation budget or capacity limit was reached. Review the configured limit before retrying this same request.");
    } else setProblem(errorText(error));
  };
  useEffect(() => {
    const operation = begin();
    let recovered = approvedRequestID ?? "";
    if (!approvedRequestID) {
      try {
        const id = account ? sessionStorage.getItem(storageKey) : null;
        if (id && uuid.test(id)) recovered=id;
      }
      catch {setStorageUnavailable(true);}
    }
    if (recovered) setAttempt({id:recovered});
    void (async () => {
      try {
        let recent:GenerationJob[] = [];
        if (!approvedRequestID) {
          const result = await imagePage(signal(operation));
          if (!fresh(operation)) return;
          recent = result.items;
          setJobs(recent);
          setCursor(result.next);
        }
        if (recovered) {
          const known = recent.find(item => item.id === recovered);
          if (known) {
            receive(known);
            if (!articleWorkflow) remember();
          }
          else {
            try {
              const known = readJob(await api<unknown>(`${endpoint}/${recovered}`,"GET",undefined,undefined,signal(operation)));
              if (known.id !== recovered) throw new Error("The image request receipt does not match the recovered request.");
              if (fresh(operation)) {
                receive(known);
                if (!articleWorkflow) remember();
              }
            } catch (error) {
              if (!fresh(operation)) return;
              if (error instanceof APIError && error.status === 404) {
                setMissing(true);
                setNotice(approvedRequestID ? "The approved request is unavailable. Refresh its status or review the external proposal." :
                  "This request was not found. Its private brief was not retained. Re-enter the original brief to use the same request ID, or explicitly start a new request.");
              } else throw error;
            }
          }
        }
      } catch (error) {if (fresh(operation)) failure(error);}
      finally {if (fresh(operation)) setLoading(false);}
    })();
    return () => {
      pageRequest.current?.abort();
      sequence.current++;
      io.current?.controller.abort();
    };
  }, []);

  useEffect(() => {
    if (!job || !active(job) || stopped || forbidden) return;
    let disposed = false, polls = 0;
    let timer:ReturnType<typeof setTimeout>;
    let pollingOperation:ReturnType<typeof begin> | undefined;
    const id = job.id;
    const poll = async () => {
      if (disposed || currentJob.current?.id !== id) return;
      if (pending.current) {
        timer=setTimeout(poll,2000);
        return;
      }
      if (polls++ >= 60) {
        setStopped(true);
        setNotice("Automatic status checks paused after two minutes. Refresh this request when you are ready.");
        return;
      }
      const operation=begin();
      pollingOperation=operation;
      try {
        const next=readJob(await api<unknown>(`${endpoint}/${id}`,"GET",undefined,undefined,signal(operation)));
        if (!fresh(operation) || disposed) return;
        if (next.id !== id) throw new Error("The image status receipt does not match this request.");
        receive(next);
        if (active(next)) timer=setTimeout(poll,2000);
      } catch (error) {if (fresh(operation) && !disposed) failure(error);}
    };
    timer=setTimeout(poll,2000);
    return () => {
      disposed=true;
      clearTimeout(timer);
      pollingOperation?.controller.abort();
    };
  }, [job?.id, active(job), stopped, forbidden, pollCycle]);
  useEffect(() => setPreview(false),[job?.id,job?.version_id]);

  const loadOlder = async () => {
    if (!cursor || forbidden || pageRequest.current) return;
    const controller = new AbortController();
    pageRequest.current = controller;
    setPaging(true);
    setPageFailed(false);
    try {
      const result = await imagePage(AbortSignal.any([controller.signal,AbortSignal.timeout(10_000)]),cursor);
      if (controller.signal.aborted) return;
      setJobs(previous => {
        const known = new Set(previous.map(item=>item.id));
        return [...previous,...result.items.filter(item=>!known.has(item.id))];
      });
      setCursor(result.next);
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && [401,403].includes(error.status)) failure(error);
      else setPageFailed(true);
    } finally {
      pageRequest.current = undefined;
      if (!controller.signal.aborted) setPaging(false);
    }
  };
  const create = async () => {
    const text=attempt?.brief ?? brief.trim();
    if (pending.current || loading || forbidden || job || blockedCreation || !text || new TextEncoder().encode(text).length > 4096 || (attempt && !missing)) return;
    const nextAttempt={id:attempt?.id ?? newID(),brief:text};
    setAttempt(nextAttempt);
    remember(nextAttempt.id);
    setMissing(false);
    setNotice("");
    setProblem("");
    pending.current=true;
    setBusy(true);
    const operation=begin();
    try {
      if (!attempt) articleWorkflow?.onRequest(nextAttempt.id);
      const next=readJob(await api<unknown>(endpoint,"POST",{request_id:nextAttempt.id,brief:text},undefined,signal(operation)));
      if (!fresh(operation)) return;
      if (next.id !== nextAttempt.id) throw new Error("The image receipt does not match this request. Check its status before retrying.");
      setBrief("");
      if (!articleWorkflow) remember();
      setStopped(false);
      setPollCycle(value=>value+1);
      receive(next);
    } catch (error) {
      if (fresh(operation)) {
        if (rejectedCreation(error)) {
          // These responses guarantee that no job was accepted for this key.
          remember();
          setAttempt(undefined);
          setBrief(text);
          setMissing(false);
          setStopped(false);
          setProblem(error.status === 429 ? "The site has used its daily image-generation budget. It resets at midnight UTC. No image request was created." :
            {creationDetail:errorText(error)});
        } else {
          failure(error);
          if (error instanceof APIError && error.status === 409) {
            setNotice("This request ID conflicts with an existing request. Refresh its status before retrying or starting another.");
          } else if (!(error instanceof APIError && [401,403].includes(error.status))) {
            setNotice("Do not submit a different request while this outcome is unknown. Check this request's status first.");
          }
        }
      }
    } finally {
      if (fresh(operation)) {
        pending.current=false;
        setBusy(false);
      }
    }
  };
  const refresh = async () => {
    const id=job?.id ?? attempt?.id;
    if (!id || pending.current || loading || forbidden) return;
    pending.current=true;
    setBusy(true);
    setProblem("");
    const operation=begin();
    try {
      const next=readJob(await api<unknown>(`${endpoint}/${id}`,"GET",undefined,undefined,signal(operation)));
      if (!fresh(operation)) return;
      if (next.id !== id) throw new Error("The image status receipt does not match this request.");
      if (!articleWorkflow) remember();
      setNotice("");
      setStopped(false);
      setPollCycle(value=>value+1);
      receive(next);
    } catch (error) {
      if (fresh(operation)) {
        if (error instanceof APIError && error.status === 404 && !job) {
          setMissing(true);
          setNotice(approvedRequestID ? "The approved request is unavailable. Review the external proposal." :
            "This request was not found. You can retry using the same request ID and original brief.");
        }
        else failure(error);
      }
    } finally {
      if (fresh(operation)) {
        pending.current=false;
        setBusy(false);
      }
    }
  };
  const cancel = async () => {
    if (!job || pending.current || forbidden) return;
    const id=job.id;
    pending.current=true;
    setBusy(true);
    setProblem("");
    const operation=begin();
    try {
      const next=readJob(await api<unknown>(`${endpoint}/${id}/cancel`,"POST",{},undefined,signal(operation)));
      if (!fresh(operation)) return;
      if (next.id !== id) throw new Error("The cancellation receipt does not match this request. Refresh its status.");
      setNotice("");
      setStopped(false);
      setPollCycle(value=>value+1);
      receive(next);
    } catch (error) {if (fresh(operation)) failure(error);}
    finally {
      if (fresh(operation)) {
        pending.current=false;
        setBusy(false);
      }
    }
  };
  const tooLong=new TextEncoder().encode(brief.trim()).length > 4096;
  return <div>
    <p>{t(approvedRequestID ? "Review the private image before preparing a rendition and adding it to the draft." : "The local image provider receives only your brief. Each request asks for one 512 × 512 private image. Review rights and choose any editorial sharing or public image preparation separately.")}</p>
    {storageUnavailable && <p role="status">{t("Request recovery storage is unavailable. Keep this page open while the request outcome is unknown.")}</p>}
    {loading && <p role="status">{t(approvedRequestID ? "Loading approved image request…" : "Loading recent image requests…")}</p>}
    {problem && <p role="alert">{typeof problem === "string" ? (isAIImageMessage(problem) ? t(problem) : <span lang="en">{problem}</span>) :
      <><span lang="en">{problem.creationDetail}</span> {t("No image request was created. You can edit the brief.")}</>}</p>}
    {notice && <p role="status">{t(notice)}</p>}
    {uncertain && job?.state !== "uncertain" && <p role="status">{t("Some image requests have uncertain outcomes. Check their status before repeating a brief.")}</p>}
    {!approvedRequestID && <><label>{t("Image brief")}<textarea aria-label={t("Image brief")} lang={articleWorkflow?.locale} value={job ? (attempt?.id === job.id ? attempt.brief ?? "" : "") : attempt?.brief ?? brief} maxLength={4096} disabled={busy || forbidden || !!job || attempt?.brief !== undefined}
      onChange={event=>setBrief(event.target.value)}/></label>
    {tooLong && <p role="alert">{t("Use at most 4096 UTF-8 bytes in the image brief.")}</p>}
    {!job && !attempt && !forbidden && articleWorkflow?.requestOptions}
    {!job && <button type="button" disabled={busy || loading || forbidden || blockedCreation || tooLong || !(attempt?.brief ?? brief.trim()) || (!!attempt && !missing)}
      onClick={()=>void create()}>{t(attempt ? "Retry same image request" : "Generate private image")}</button>}</>}
    {attempt && <p>{t("Request ID")} <code>{attempt.id}</code></p>}
    {(job || attempt) && <div className="ps-actions">
      <button type="button" disabled={busy || loading || forbidden} onClick={()=>void refresh()}>{t("Refresh image request")}</button>
      {!approvedRequestID && <button type="button" disabled={busy || loading || forbidden || (!job && !!attempt && !missing)} onClick={()=> {
        begin();
        remember();
        setAttempt(undefined);
        currentJob.current=undefined;
        setJob(undefined);
        setPreview(false);
        setMissing(false);
        setStopped(false);
        setProblem("");
        setNotice("");
      }}>{t("Start a new image request")}</button>}
    </div>}
    {job && <section aria-label={t("Selected image request")}>
      <h3>{t(labels[job.state])}</h3>
      <p>{t("Model:")} {job.model} · {t("Request")} <code>{job.id}</code></p>
      {job.provider_mismatch && <p role="status">{t("This worker uses a different provider or recipe. Keep a worker with the original configuration running until its jobs finish or cancellation is confirmed.")}</p>}
      {job.code && <p>{t("Result code:")} <code>{job.code}</code></p>}
      {job.state === "uncertain" && <p role="status">{t("Provider completion is unknown. Check this request before repeating the brief. Abandonment does not prove that the provider stopped or that no cost was incurred.")}</p>}
      {(active(job) || job.state === "uncertain") && <button type="button" disabled={busy || forbidden || job.state === "cancel_requested"}
        onClick={()=>void cancel()}>{t(job.state === "uncertain" ? "Abandon uncertain request" : "Cancel image request")}</button>}
      {job.state === "completed" && job.version_id && <>
        <p>{t("The generated version is private.")}{!articleWorkflow && <> {t("Use the Media library for rights, editorial sharing and featured or inline image preparation.")}</>}</p>
        <button type="button" disabled={forbidden} aria-expanded={preview} onClick={()=>setPreview(value=>!value)}>{t(preview ? "Hide generated image preview" : "Preview generated image")}</button>
        {preview && <MediaPreview key={job.version_id} version={{version_id:job.version_id,name:t("Generated image {id}", {id:job.id})}}/>}
        {!forbidden && articleWorkflow?.renderCompleted(job.id,job.version_id,busy)}
      </>}
    </section>}
    {!approvedRequestID && <section aria-label={t("Recent image requests")}><h3>{t("Recent image requests")}</h3>
      {!loading && !jobs.length && <p>{t("No recent image requests.")}</p>}
      <ul>{jobs.map(item=><li key={item.id}>{t(labels[item.state])} · {item.model} · <time dateTime={item.created_at}>{item.created_at}</time>
        <button type="button" disabled={busy || forbidden || loading || (!!attempt && !job && !missing)} aria-label={t("Inspect image request {id}", {id:item.id})} onClick={()=> {
          begin();
          setAttempt(previous => previous?.id === item.id ? previous : {id:item.id});
          setStopped(false);
          setPollCycle(value=>value+1);
          setNotice("");
          receive(item);
        }}>{t("Inspect request")}</button>
      </li>)}</ul>
      {pageFailed && <p role="alert">{t("Could not read recent image requests.")}</p>}
      {cursor && <button type="button" disabled={paging || forbidden} onClick={()=>void loadOlder()}>{t("Load older image requests")}</button>}
    </section>}
  </div>;
}
