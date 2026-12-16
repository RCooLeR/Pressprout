import {useEffect, useRef, useState} from "react";
import {NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {PublicationEventLink, publicationEventFromURL, PublicationEvents} from "./publication-events";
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
  "Sampling is off.",
  "No sampled requests on this instance yet.",
  "Request diagnostics",
  "Publication events from the site's database, and request traces sampled by this server instance.",
  "Request traces",
  "Refresh",
  "Live auto-refresh",
  "Requests",
  "Errors & Warnings",
  "Cache",
  "Publication events",
  "All requests",
  "Filter requests",
  "Slow (> 50 ms)",
  "N+1 SQL",
  "With errors/warnings",
  "Log level",
  "All levels",
  "Errors only",
  "Warnings only",
  "Search logs",
  "Search logs…",
  "Clear all instance logs",
  "Clear all instance logs? This also removes entries hidden by filters and older entries outside this view.",
  "No warnings or errors recorded on this instance.",
  "Anonymous HTML cache",
  "HTML caching is disabled on this instance.",
  "Hit ratio",
  "Hits",
  "Misses",
  "Bypasses",
  "Evictions",
  "Entries",
  "Purge site cache",
  "coalesced: {count}",
  "Site cache purged.",
]);


interface BlockRender {
  module: string; block: string; version: number; calls: number; failures: number;
  duration_us: number; max_duration_us: number;
}

interface ModuleHook {
  module: string; hook: string; kind: "action"; outcome: keyof typeof hookOutcomes; duration_us: number;
}

interface TraceSummary {
  id: string; started_at: string; duration_us: number; method: string;
  route_path?: string; status_code?: number; outcome: string; cache: string;
  sql_calls?: number; repeated_sql_count?: number; warnings?: number; errors?: number;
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

function TraceDetails({canOpenEvents, trace}: {canOpenEvents: boolean; trace: Trace}) {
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
      {canOpenEvents && trace.publication_event_id && <><div><dt>{t("Publication event")}</dt><dd><PublicationEventLink id={trace.publication_event_id}/></dd></div></>}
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

export function ArticleDiagnostic({canOpenEvents, id}: {canOpenEvents: boolean; id: string}) {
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
    <button type="button" className="rc-button" onClick={() => void traceArticle()} disabled={detail.status === "loading"}>{t("Trace live page")}</button>
    {detail.status === "loading" && <p role="status">{t("Tracing live page…")}</p>}
    {detail.status === "error" && <Notice tone="error" inline>{detail.message}</Notice>}
    {detail.status === "ready" && <>
      <p role="status">{t("Live page trace captured.")}</p>
      <details open>
        <summary>{t("Live page trace · {cache} · {duration}", {cache: detail.trace.cache, duration: duration(detail.trace.duration_us)})}</summary>
        <TraceDetails canOpenEvents={canOpenEvents} trace={detail.trace}/>
      </details>
    </>}
  </div>;
}

function TracePanel({canOpenEvents, sample, onAccessError}: {canOpenEvents: boolean; sample: TraceSummary; onAccessError: (message: string) => void}) {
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
    <summary>
      {new Date(sample.started_at).toLocaleTimeString(locale)} · {assistant?.action ?? module?.action ?? sample.method}
      {sample.route_path ? ` ${sample.route_path}` : ""}{sample.status_code ? ` [${sample.status_code}]` : ""} · {assistant?.outcome ?? module?.outcome ?? (sample.cache || sample.outcome)} · {duration(sample.duration_us)}
      {sample.sql_calls ? ` · ${sample.sql_calls} SQL` : ""}
      {sample.repeated_sql_count ? ` · N+1 ×${sample.repeated_sql_count}` : ""}
      {sample.errors ? ` · ${sample.errors} err` : sample.warnings ? ` · ${sample.warnings} warn` : ""}
    </summary>
    {detail.status === "loading" && <p role="status">{t("Loading trace…")}</p>}
    {detail.status === "unavailable" && <p role="status">{t("This trace is no longer available on this instance. Refresh to see current samples.")}</p>}
    {detail.status === "error" && <Notice tone="error" inline>
      <p>{detail.message}</p>
      <button type="button" className="rc-button" onClick={() => void load()}>{t("Retry trace")}</button>
    </Notice>}
    {detail.status === "ready" && <TraceDetails canOpenEvents={canOpenEvents} trace={detail.trace}/>}
  </details>;
}

function TraceSamples({canOpenEvents, filter, refreshKey}: {refreshKey: number; canOpenEvents: boolean; filter: "all" | "slow" | "n1" | "issues"}) {
  const t = useMessages(screenMessages);
  const [samples, setSamples] = useState<Samples>();
  const [error, setError] = useState("");
  useEffect(() => {
    const request = new AbortController();
    api<Samples>("/diagnostics?view=summary", "GET", undefined, undefined, request.signal).then(
      data => { if (!request.signal.aborted) { setSamples(data); setError(""); } },
      error => { if (!request.signal.aborted) setError(errorText(error)); },
    );
    return () => request.abort();
  }, [refreshKey]);

  function loseAccess(message: string) {
    setSamples(undefined);
    setError(message);
  }

  if (error) return <Notice tone="error">{error}</Notice>;
  if (!samples) return <p role="status">{t("Loading request traces…")}</p>;
  if (!samples.enabled && !samples.items.length) return <Notice tone="info">{t("Sampling is off.")}</Notice>;
  const items = samples.items.filter(s => {
    if (filter === "slow") return s.duration_us >= 50000;
    if (filter === "n1") return (s.repeated_sql_count ?? 0) > 0;
    if (filter === "issues") return (s.errors ?? 0) > 0 || (s.warnings ?? 0) > 0 || (s.status_code ?? 0) >= 500;
    return true;
  });
  if (items.length === 0) return <p className="ps-muted">{t("No sampled requests on this instance yet.")}</p>;
  return items.map(sample => <TracePanel canOpenEvents={canOpenEvents} key={sample.id} sample={sample} onAccessError={loseAccess}/>);
}

interface LogEntry {
  id: string; time: string; level: "warn" | "error"; message: string;
  source?: string; trace_id?: string; attrs?: Record<string, string>;
}
interface LogsPayload {
  enabled: boolean;
  counts: {warnings: number; errors: number; total_warnings: number; total_errors: number};
  items: LogEntry[];
}
interface CacheStatsPayload {
  enabled: boolean; hits: number; misses: number; coalesced: number;
  bypasses: number; evictions: number; entries: number; bytes: number; max_entries: number; max_bytes: number;
}

function LogsPanel({refreshKey, canManage}: {refreshKey: number; canManage: boolean}) {
  const t = useMessages(screenMessages);
  const [level, setLevel] = useState("all");
  const [query, setQuery] = useState("");
  const [data, setData] = useState<LogsPayload | null>(null);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const req = new AbortController();
    api<LogsPayload>(`/diagnostics/logs?level=${encodeURIComponent(level)}&q=${encodeURIComponent(query)}&limit=200`, "GET", undefined, undefined, req.signal).then(
      res => { if (!req.signal.aborted) { setData(res); setError(""); } },
      err => { if (!req.signal.aborted) setError(errorText(err)); },
    );
    return () => req.abort();
  }, [level, query, refreshKey, reload]);

  const clearLogs = async () => {
    if (!window.confirm(t("Clear all instance logs? This also removes entries hidden by filters and older entries outside this view."))) return;
    try {
      await api("/diagnostics/logs", "DELETE");
      setReload(n => n + 1);
    } catch (e) {
      setError(errorText(e));
    }
  };

  return <PostBox title={t("Errors & Warnings")}>
    <div style={{display: "flex", gap: "12px", flexWrap: "wrap", alignItems: "center", marginBottom: "12px"}}>
      <span className="ps-field-inline">
        <label htmlFor="ps-diag-log-level">{t("Log level")}</label>
        <select id="ps-diag-log-level" value={level} onChange={e => setLevel(e.target.value)}>
          <option value="all">{t("All levels")}</option>
          <option value="error">{t("Errors only")}</option>
          <option value="warn">{t("Warnings only")}</option>
        </select>
      </span>
      <span className="ps-field-inline">
        <label htmlFor="ps-diag-log-query">{t("Search logs")}</label>
        <input id="ps-diag-log-query" type="search" className="form-control" style={{maxWidth: "280px"}} value={query} onChange={e => setQuery(e.target.value)} placeholder={t("Search logs…")}/>
      </span>
      {canManage && <button type="button" className="rc-button" onClick={() => void clearLogs()}>{t("Clear all instance logs")}</button>}
    </div>
    {error && <Notice tone="error"><p>{error}</p></Notice>}
    {data && data.items.length === 0 && <p className="ps-muted">{t("No warnings or errors recorded on this instance.")}</p>}
    {data && data.items.length > 0 && <div className="table-responsive ps-table-scroll"><table className="widefat striped">
      <thead><tr><th>Time</th><th>Level</th><th>Message</th><th>Source</th><th>Trace / Attrs</th></tr></thead>
      <tbody>{data.items.map(entry => <tr key={entry.id}>
        <td><code>{new Date(entry.time).toLocaleTimeString()}</code></td>
        <td><strong>{entry.level.toUpperCase()}</strong></td>
        <td>{entry.message}</td>
        <td><code>{entry.source || "—"}</code></td>
        <td>
          {entry.trace_id && <div><code>trace:{entry.trace_id.slice(0, 8)}</code></div>}
          {entry.attrs && Object.entries(entry.attrs).map(([k, v]) => <code key={k} style={{marginRight: "4px"}}>{k}={v}</code>)}
        </td>
      </tr>)}</tbody>
    </table></div>}
  </PostBox>;
}

function CachePanel({refreshKey, canManage}: {refreshKey: number; canManage: boolean}) {
  const t = useMessages(screenMessages);
  const {locale} = useDeskLanguage();
  const kilobytes = (bytes: number) => new Intl.NumberFormat(locale, {style: "unit", unit: "kilobyte", unitDisplay: "short", maximumFractionDigits: 0}).format(bytes / 1024);
  const [stats, setStats] = useState<CacheStatsPayload | null>(null);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const req = new AbortController();
    api<CacheStatsPayload>("/cache/stats", "GET", undefined, undefined, req.signal).then(
      res => { if (!req.signal.aborted) setStats(res); },
      err => { if (!req.signal.aborted) setError(errorText(err)); },
    );
    return () => req.abort();
  }, [refreshKey, reload]);

  const purge = async () => {
    setError(""); setNotice("");
    try {
      await api("/cache/purge", "POST");
      setNotice(t("Site cache purged."));
      setReload(n => n + 1);
    } catch (e) {
      setError(errorText(e));
    }
  };

  const ratio = stats && (stats.hits + stats.misses) > 0
    ? new Intl.NumberFormat(locale, {style: "percent", maximumFractionDigits: 0}).format(stats.hits / (stats.hits + stats.misses)) : "—";
  return <PostBox title={t("Anonymous HTML cache")}>
    {notice && <Notice tone="success"><p>{notice}</p></Notice>}
    {error && <Notice tone="error"><p>{error}</p></Notice>}
    {stats && !stats.enabled && <p>{t("HTML caching is disabled on this instance.")}</p>}
    {stats?.enabled && <table className="widefat striped">
      <tbody>
        <tr><th>{t("Hit ratio")}</th><td><strong>{ratio}</strong></td></tr>
        <tr><th>{t("Hits")} / {t("Misses")}</th><td>{stats.hits} / {stats.misses} ({t("coalesced: {count}", {count: stats.coalesced})})</td></tr>
        <tr><th>{t("Bypasses")} / {t("Evictions")}</th><td>{stats.bypasses} / {stats.evictions}</td></tr>
        <tr><th>{t("Entries")}</th><td>{stats.entries} / {stats.max_entries} ({kilobytes(stats.bytes)} / {kilobytes(stats.max_bytes)})</td></tr>
      </tbody>
    </table>}
    {canManage && <p style={{marginTop: "12px"}}><button type="button" className="rc-button rc-button-primary" onClick={() => void purge()}>{t("Purge site cache")}</button></p>}
  </PostBox>;
}

const diagTabs = ["requests", "logs", "cache", "events"] as const;
type DiagTab = typeof diagTabs[number];

function initialDiagTab(): DiagTab {
  if (publicationEventFromURL()) return "events";
  const raw = window.location.hash.replace(/^#diag-/, "") as DiagTab;
  return diagTabs.includes(raw) ? raw : "requests";
}

export function Diagnostics({canManage}: {canManage: boolean}) {
  const t = useMessages(screenMessages);
  const [refresh, setRefresh] = useState(0);
  const [live, setLive] = useState(false);
  const [selected, setTab] = useState<DiagTab>(initialDiagTab);
  const tab = selected === "events" && !canManage ? "requests" : selected;
  const [reqFilter, setReqFilter] = useState<"all" | "slow" | "n1" | "issues">("all");
  const selectTab = (next: DiagTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#diag-${next}`);
  };

  useEffect(() => {
    if (!live) return;
    const id = window.setInterval(() => setRefresh(n => n + 1), 4000);
    return () => window.clearInterval(id);
  }, [live]);

  return <main id="main" className="ps-main ps-tools-screen ps-diagnostics">
    <ScreenHeader
      title={t("Request diagnostics")}
      actions={<div style={{display: "flex", gap: "8px", alignItems: "center"}}>
        <label className="ps-check"><input type="checkbox" checked={live} onChange={e => setLive(e.target.checked)}/><span>{t("Live auto-refresh")}</span></label>
        <button type="button" className="rc-button" onClick={() => setRefresh(n => n + 1)}>{t("Refresh")}</button>
      </div>}
    >
      {canManage && <p className="ps-screen-lead">{t("Publication events from the site's database, and request traces sampled by this server instance.")}</p>}
    </ScreenHeader>
    <NavTabs label={t("Request diagnostics")} items={[
      {key: "requests", label: t("Requests"), current: tab === "requests", onSelect: () => selectTab("requests")},
      {key: "logs", label: t("Errors & Warnings"), current: tab === "logs", onSelect: () => selectTab("logs")},
      {key: "cache", label: t("Cache"), current: tab === "cache", onSelect: () => selectTab("cache")},
      ...(canManage ? [{key: "events", label: t("Publication events"), current: tab === "events", onSelect: () => selectTab("events")}] : []),
    ]}/>
    {tab === "requests" && <PostBox title={t("Request traces")}>
      <div className="ps-field-inline" style={{marginBottom: "10px"}}>
        <label htmlFor="ps-diag-req-filter">{t("Filter requests")}</label>
        <select id="ps-diag-req-filter" value={reqFilter} onChange={e => setReqFilter(e.target.value as typeof reqFilter)}>
          <option value="all">{t("All requests")}</option>
          <option value="slow">{t("Slow (> 50 ms)")}</option>
          <option value="n1">{t("N+1 SQL")}</option>
          <option value="issues">{t("With errors/warnings")}</option>
        </select>
      </div>
      <TraceSamples canOpenEvents={canManage} refreshKey={refresh} filter={reqFilter}/>
    </PostBox>}
    {tab === "logs" && <LogsPanel canManage={canManage} refreshKey={refresh}/>}
    {tab === "cache" && <CachePanel canManage={canManage} refreshKey={refresh}/>}
    {tab === "events" && <PublicationEvents/>}
  </main>;
}
