import {useEffect, useRef, useState} from "react";
import {ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {PublicationEventLink, PublicationEvents} from "./publication-events";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("diagnostics#screen", [
  "Module block render calls: {count}.",
  "Calls outside the group limit: {count}.",
  "Module block renders",
  "Module",
  "Block",
  "Version",
  "Calls",
  "Failures",
  "Total time",
  "Longest call",
  "Instrumented SQL calls: {count}.",
  "Timeline shows {length} of {sqlCalls} calls.",
  "Repeated SQL shapes",
  "Operation",
  "Fingerprint",
  "Storage operations",
  "Duration",
  "Route fingerprint",
  "Outcome",
  "Template",
  "Template candidates in lookup order",
  "Theme inheritance, child first",
  "Shared templates referenced by this entry",
  "Page locale",
  "Message catalog fallback order",
  "Template execution",
  "This request reused rendered HTML.",
  "Revision",
  "Module blocks omitted",
  "Publication generation",
  "Publication event",
  "Module projection generation",
  "Theme generation",
  "Navigation menu",
  "Navigation generation",
  "Render time",
  "Open trace JSON",
  "Trace live page",
  "Tracing live page…",
  "Live page trace captured.",
  "Live page trace · {cache} · {duration}",
  "Loading trace…",
  "This trace is no longer available on this instance. Refresh to see current samples.",
  "Retry trace",
  "Loading request traces…",
  "Sampling is disabled. Set {variable} when starting the server.",
  "No sampled requests on this instance yet.",
  "Request diagnostics",
  "Publication events from the site's database, and request traces sampled by this server instance.",
  "Request traces",
  "Refresh",
]);


interface BlockRender {
  module: string; block: string; version: number; calls: number; failures: number;
  duration_us: number; max_duration_us: number;
}

interface ModuleHook {
  module: string; hook: string; kind: "action"; outcome: keyof typeof hookOutcomes; duration_us: number;
}

interface TraceSummary {
  id: string; started_at: string; duration_us: number; method: string; outcome: string; cache: string;
  assistant_operation?: keyof typeof assistantOperations;
  module_hook?: ModuleHook;
}
interface Trace extends TraceSummary {
  route_fingerprint: string; revision?: number; publication_generation?: number;
  publication_event_id?: string;
  module_projection_generation?: number;
  alternate_generation?: number; theme_generation?: number; template?: string; template_source?: string; render_us?: number;
  template_lookup?: {candidates: string[]; packages?: string[]; dependencies?: string[]; locale?: string; catalogs?: string[]};
  navigation_key?: string; navigation_generation?: number;
  omitted_module_blocks?: number;
  block_render_calls?: number;
  ungrouped_block_render_calls?: number;
  block_renders?: BlockRender[];
  operations?: {name: string; fingerprint: string; duration_us: number}[];
  outbound_http?: {operation: keyof typeof providerOperations; method: string; status?: number;
    outcome: keyof typeof providerOutcomes; duration_us: number}[];
  sql_calls: number;
  ungrouped_sql_calls?: number;
  repeated_sql?: {name: string; fingerprint: string; calls: number; duration_us: number}[];
}
interface Samples {enabled: boolean; items: TraceSummary[]}
const duration = (microseconds: number) => microseconds < 1000 ?
  `${microseconds} µs` : `${(microseconds / 1000).toFixed(2)} ms`;

const assistantOperations = {
  compose: "Draft composition", suggest: "Text suggestions",
  propose_blocks: "Block suggestions", recommend_media: "Media recommendation",
} as const;
const assistantOutcomes = {
  proposed: "Proposal ready", provider_error: "Provider error",
  provider_validation_error: "Provider output failed validation",
  provider_timeout: "Provider timed out", provider_canceled: "Provider request canceled",
} as const;
const providerOperations = {
  ollama_model_inspection: "Ollama model inspection", ollama_inference: "Ollama inference",
} as const;
const providerOutcomes = {
  ok: "Completed", http_error: "HTTP error", transport_error: "Connection or read failure",
  invalid_response: "Invalid response", timeout: "Timed out", canceled: "Canceled",
} as const;
const hookOutcomes = {ok: "Completed", failed: "Failed", timeout: "Timed out", canceled: "Canceled"} as const;
const hookMessages = defineMessages("diagnostics", [
  "Module action",
  "Module",
  "Hook",
  "Module hook",
  "Completed",
  "Failed",
  "Timed out",
  "Canceled",
  "Outcome",
  "Duration",
]);

function useModuleTraceLabel(trace: TraceSummary) {
  const message = useMessages(hookMessages);
  return trace.module_hook && {
    action: message("Module action"),
    outcome: message(hookOutcomes[trace.outcome as keyof typeof hookOutcomes] ?? "Failed"),
    outcomeLabel: message("Outcome"),
  };
}

function ModuleHookDetails({hook}: {hook?: ModuleHook}) {
  const message = useMessages(hookMessages);
  if (!hook) return null;
  return <table><caption>{message("Module hook")}</caption>
    <thead><tr><th>{message("Module")}</th><th>{message("Hook")}</th>
      <th>{message("Outcome")}</th><th>{message("Duration")}</th></tr></thead>
    <tbody><tr><td><code>{hook.module}</code></td><td><code>{hook.hook}</code></td>
      <td>{message(hookOutcomes[hook.outcome])}</td><td>{duration(hook.duration_us)}</td></tr></tbody>
  </table>;
}
const providerMessages = defineMessages("diagnostics#providerMessages", [
  "Draft composition",
  "Text suggestions",
  "Block suggestions",
  "Media recommendation",
  "Proposal ready",
  "Provider error",
  "Provider output failed validation",
  "Provider timed out",
  "Provider request canceled",
  "Ollama model inspection",
  "Ollama inference",
  "Completed",
  "HTTP error",
  "Connection or read failure",
  "Invalid response",
  "Timed out",
  "Canceled",
  "Provider HTTP requests",
  "Operation",
  "Method",
  "HTTP status",
  "No HTTP response",
  "Outcome",
  "Duration",
]);

function ProviderHTTPDetails({trace}: {trace: Trace}) {
  const message = useMessages(providerMessages);
  if (!trace.outbound_http?.length) return null;
  return <table><caption>{message("Provider HTTP requests")}</caption>
    <thead><tr><th>{message("Operation")}</th><th>{message("Method")}</th><th>{message("HTTP status")}</th>
      <th>{message("Outcome")}</th><th>{message("Duration")}</th></tr></thead>
    <tbody>{trace.outbound_http.map((operation, index) => <tr key={index}>
      <td>{message(providerOperations[operation.operation])}</td><td>{operation.method}</td>
      <td>{operation.status ?? message("No HTTP response")}</td><td>{message(providerOutcomes[operation.outcome])}</td>
      <td>{duration(operation.duration_us)}</td>
    </tr>)}</tbody>
  </table>;
}

function useAssistantTraceLabel(trace: TraceSummary) {
  const message = useMessages(providerMessages);
  const outcome = assistantOutcomes[trace.outcome as keyof typeof assistantOutcomes];
  return trace.assistant_operation && outcome ? {
    action: message(assistantOperations[trace.assistant_operation]), outcome: message(outcome), outcomeLabel: message("Outcome"),
  } : undefined;
}

function BlockRenderDetails({trace}: {trace: Trace}) {
  const t = useMessages(screenMessages);
  const calls = trace.block_render_calls ?? 0;
  if (calls === 0) return null;

  // Stable sorting keeps the first occurrence order for equal durations.
  const renders = [...(trace.block_renders ?? [])].sort((a, b) => b.max_duration_us - a.max_duration_us);
  const ungroupedCalls = trace.ungrouped_block_render_calls ?? 0;
  return <>
    <p>{t("Module block render calls: {count}.", {count: calls})}
      {ungroupedCalls > 0 && <> {t("Calls outside the group limit: {count}.", {count: ungroupedCalls})}</>}
    </p>
    {renders.length > 0 && <table><caption>{t("Module block renders")}</caption>
      <thead><tr><th>{t("Module")}</th><th>{t("Block")}</th><th>{t("Version")}</th><th>{t("Calls")}</th><th>{t("Failures")}</th><th>{t("Total time")}</th>
        <th aria-sort="descending">{t("Longest call")}</th></tr></thead><tbody>
        {renders.map(render => <tr key={`${render.module}:${render.block}:${render.version}`}>
          <td><code>{render.module}</code></td><td><code>{render.block}</code></td><td>{render.version}</td>
          <td>{render.calls}</td><td>{render.failures}</td>
          <td>{duration(render.duration_us)}</td><td>{duration(render.max_duration_us)}</td>
        </tr>)}
      </tbody></table>}
  </>;
}

function SQLDetails({trace}: {trace: Trace}) {
  const t = useMessages(screenMessages);
  const operations = trace.operations ?? [];
  const sqlCalls = trace.sql_calls ?? operations.length;
  const omittedCalls = sqlCalls - operations.length;
  const ungroupedCalls = trace.ungrouped_sql_calls ?? 0;
  return <>
    {sqlCalls > 0 && <p>{t("Instrumented SQL calls: {count}.", {count: sqlCalls})}
      {omittedCalls > 0 && <> {t("Timeline shows {length} of {sqlCalls} calls.", {length: operations.length, sqlCalls})}</>}
      {ungroupedCalls > 0 && <> {t("Calls outside the group limit: {count}.", {count: ungroupedCalls})}</>}
    </p>}
    {!!trace.repeated_sql?.length && <table><caption>{t("Repeated SQL shapes")}</caption>
      <thead><tr><th>{t("Operation")}</th><th>{t("Fingerprint")}</th><th>{t("Calls")}</th><th>{t("Total time")}</th></tr></thead><tbody>
        {trace.repeated_sql.map(shape=><tr key={`${shape.name}:${shape.fingerprint}`}>
          <td>{shape.name}</td><td><code>{shape.fingerprint}</code></td><td>{shape.calls}</td><td>{duration(shape.duration_us)}</td>
        </tr>)}
      </tbody></table>}
    {!!operations.length && <table><caption>{t("Storage operations")}</caption>
      <thead><tr><th>{t("Operation")}</th><th>{t("Fingerprint")}</th><th>{t("Duration")}</th></tr></thead><tbody>
        {operations.map((op,index)=><tr key={index}><td>{op.name}</td><td><code>{op.fingerprint}</code></td><td>{duration(op.duration_us)}</td></tr>)}
      </tbody></table>}
  </>;
}

function TraceDetails({trace}: {trace: Trace}) {
  const t = useMessages(screenMessages);
  const assistant = useAssistantTraceLabel(trace);
  const module = useModuleTraceLabel(trace);
  return <>
    <dl><div><dt>{t("Route fingerprint")}</dt><dd><code>{trace.route_fingerprint}</code></dd></div>
      <div><dt>{assistant?.outcomeLabel ?? module?.outcomeLabel ?? t("Outcome")}</dt><dd>{assistant?.outcome ?? module?.outcome ?? trace.outcome}</dd></div>
      {trace.template && <><div><dt>{t("Template")}</dt><dd><code>{trace.template_source || trace.template}</code></dd></div></>}
      {trace.template_lookup && <>
        <div><dt>{t("Template candidates in lookup order")}</dt><dd><ol>{trace.template_lookup.candidates.map(name =>
          <li key={name}><code>{name}</code></li>)}</ol></dd></div>
        {!!trace.template_lookup.packages?.length && <><div><dt>{t("Theme inheritance, child first")}</dt>
          <dd><ol>{trace.template_lookup.packages.map(name => <li key={name}><code>{name}</code></li>)}</ol></dd></div></>}
        {!!trace.template_lookup.dependencies?.length && <><div><dt>{t("Shared templates referenced by this entry")}</dt>
          <dd><ul>{trace.template_lookup.dependencies.map(name => <li key={name}><code>{name}</code></li>)}</ul></dd></div></>}
        {trace.template_lookup.locale && <><div><dt>{t("Page locale")}</dt><dd>{trace.template_lookup.locale}</dd></div></>}
        {!!trace.template_lookup.catalogs?.length && <><div><dt>{t("Message catalog fallback order")}</dt>
          <dd><ol>{trace.template_lookup.catalogs.map(locale => <li key={locale}><code>{locale}</code></li>)}</ol></dd></div></>}
      </>}
      {trace.template && !trace.template_lookup && (trace.cache === "hit" || trace.cache === "coalesced") &&
        <><div><dt>{t("Template execution")}</dt><dd>{t("This request reused rendered HTML.")}</dd></div></>}
      {!!trace.revision && <><div><dt>{t("Revision")}</dt><dd>{trace.revision}</dd></div></>}
      {!!trace.omitted_module_blocks && <><div><dt>{t("Module blocks omitted")}</dt><dd>{trace.omitted_module_blocks}</dd></div></>}
      {!!trace.publication_generation && <><div><dt>{t("Publication generation")}</dt><dd>{trace.publication_generation}</dd></div></>}
      {trace.publication_event_id && <><div><dt>{t("Publication event")}</dt><dd><PublicationEventLink id={trace.publication_event_id}/></dd></div></>}
      {!!trace.module_projection_generation && <><div><dt>{t("Module projection generation")}</dt><dd>{String(trace.module_projection_generation)}</dd></div></>}
      {!!trace.theme_generation && <><div><dt>{t("Theme generation")}</dt><dd>{trace.theme_generation}</dd></div></>}
      {trace.navigation_key && trace.navigation_generation !== undefined && <>
        <div><dt>{t("Navigation menu")}</dt><dd><code>{trace.navigation_key}</code></dd></div>
        <div><dt>{t("Navigation generation")}</dt><dd>{String(trace.navigation_generation)}</dd></div>
      </>}
      {!!trace.render_us && <><div><dt>{t("Render time")}</dt><dd>{duration(trace.render_us)}</dd></div></>}
    </dl>
    <p><a href={`/api/v1/diagnostics/${encodeURIComponent(trace.id)}`}>{t("Open trace JSON")}</a></p>
    <ProviderHTTPDetails trace={trace}/>
    <ModuleHookDetails hook={trace.module_hook}/>
    <BlockRenderDetails trace={trace}/>
    <SQLDetails trace={trace}/>
  </>;
}

type DetailState = {status: "idle" | "loading" | "unavailable"} |
  {status: "ready"; trace: Trace} | {status: "error"; message: string};

export function ArticleDiagnostic({id}: {id: string}) {
  const t = useMessages(screenMessages);
  const [detail, setDetail] = useState<DetailState>({status: "idle"});
  const pending = useRef<AbortController>(null);
  useEffect(() => () => pending.current?.abort(), []);

  async function traceArticle() {
    if (pending.current) return;
    const request = new AbortController();
    pending.current = request;
    setDetail({status: "loading"});
    try {
      const trace = await api<Trace>(`/content/${encodeURIComponent(id)}/diagnostics`, "POST", undefined, undefined, request.signal);
      if (!request.signal.aborted) setDetail({status: "ready", trace});
    } catch (error) {
      if (!request.signal.aborted) setDetail({status: "error", message: errorText(error)});
    } finally {
      pending.current = null;
    }
  }

  return <div className="ps-trace">
    <button type="button" onClick={() => void traceArticle()} disabled={detail.status === "loading"}>{t("Trace live page")}</button>
    {detail.status === "loading" && <p role="status">{t("Tracing live page…")}</p>}
    {detail.status === "error" && <p role="alert" className="ps-notice">{detail.message}</p>}
    {detail.status === "ready" && <>
      <p role="status">{t("Live page trace captured.")}</p>
      <details open>
        <summary>{t("Live page trace · {cache} · {duration}", {cache: detail.trace.cache, duration: duration(detail.trace.duration_us)})}</summary>
        <TraceDetails trace={detail.trace}/>
      </details>
    </>}
  </div>;
}

function TracePanel({sample, onAccessError}: {sample: TraceSummary; onAccessError: (message: string) => void}) {
  const t = useMessages(screenMessages);
  const {locale} = useDeskLanguage();
  const assistant = useAssistantTraceLabel(sample);
  const module = useModuleTraceLabel(sample);
  const [detail, setDetail] = useState<DetailState>({status: "idle"});
  const pending = useRef<AbortController>(null);
  useEffect(() => () => pending.current?.abort(), []);

  async function load() {
    if (pending.current) return;
    const request = new AbortController();
    pending.current = request;
    setDetail({status: "loading"});
    try {
      const trace = await api<Trace>(`/diagnostics/${encodeURIComponent(sample.id)}`, "GET", undefined, undefined, request.signal);
      if (!request.signal.aborted) setDetail({status: "ready", trace});
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof APIError && (error.status === 401 || error.status === 403)) {
        onAccessError(errorText(error));
      } else if (error instanceof APIError && error.status === 404) {
        setDetail({status: "unavailable"});
      } else {
        setDetail({status: "error", message: errorText(error)});
      }
    } finally {
      pending.current = null;
    }
  }

  return <details className="ps-panel ps-trace" data-trace-id={sample.id} onToggle={event => {
    if (event.currentTarget.open && detail.status === "idle") void load();
  }}>
    <summary>{new Date(sample.started_at).toLocaleTimeString(locale)} · {assistant?.action ?? module?.action ?? sample.method} · {assistant?.outcome ?? module?.outcome ?? (sample.cache || sample.outcome)} · {duration(sample.duration_us)}</summary>
    {detail.status === "loading" && <p role="status">{t("Loading trace…")}</p>}
    {detail.status === "unavailable" && <p role="status">{t("This trace is no longer available on this instance. Refresh to see current samples.")}</p>}
    {detail.status === "error" && <>
      <p role="alert" className="ps-notice">{detail.message}</p>
      <button type="button" onClick={() => void load()}>{t("Retry trace")}</button>
    </>}
    {detail.status === "ready" && <TraceDetails trace={detail.trace}/>}
  </details>;
}

function TraceSamples() {
  const t = useMessages(screenMessages);
  const [samples, setSamples] = useState<Samples>();
  const [error, setError] = useState("");
  useEffect(() => {
    const request = new AbortController();
    api<Samples>("/diagnostics?view=summary", "GET", undefined, undefined, request.signal).then(
      data => { if (!request.signal.aborted) setSamples(data); },
      error => { if (!request.signal.aborted) setError(errorText(error)); },
    );
    return () => request.abort();
  }, []);

  function loseAccess(message: string) {
    setSamples(undefined);
    setError(message);
  }

  if (error) return <p role="alert" className="ps-notice">{error}</p>;
  if (!samples) return <p role="status">{t("Loading request traces…")}</p>;
  if (!samples.enabled) return <p>{t("Sampling is disabled. Set {variable} when starting the server.", {variable: "PRESSPROUT_TRACE_EVERY"})}</p>;
  if (samples.items.length === 0) return <p>{t("No sampled requests on this instance yet.")}</p>;
  return samples.items.map(sample => <TracePanel key={sample.id} sample={sample} onAccessError={loseAccess}/>);
}

export function Diagnostics() {
  const t = useMessages(screenMessages);
  const [refresh, setRefresh] = useState(0);
  return <main id="main" className="ps-main ps-tools-screen ps-diagnostics">
    <ScreenHeader title={t("Request diagnostics")}>
      <p className="ps-screen-lead">{t("Publication events from the site's database, and request traces sampled by this server instance.")}</p>
    </ScreenHeader>
    <PublicationEvents/>
    <section className="ps-panel" aria-labelledby="request-traces-heading">
      <div className="ps-context-heading"><h2 id="request-traces-heading">{t("Request traces")}</h2>
        <button type="button" onClick={() => setRefresh(n => n+1)}>{t("Refresh")}</button>
      </div>
      <TraceSamples key={refresh}/>
    </section>
  </main>;
}
