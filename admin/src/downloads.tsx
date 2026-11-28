import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {DownloadTermsEditor, downloadTermsMessages} from "./download-terms";
import {packageLimitMessages, packageLimits} from "./download-limits";

const endpoint = "/downloads/packages";
const dayMs = 86_400_000;
const counts = {
  grants_issued: "Grants issued",
  get_requests: "GET requests",
  head_requests: "HEAD requests",
  range_requests: "Range requests",
  full_responses: "Full responses",
  partial_responses: "Partial responses",
  not_modified: "Not modified",
  failed_responses: "Failed responses",
  unfinished_requests: "Unfinished requests",
  bytes_written: "Bytes written",
} as const;
type Count = number | {toString(): string};
type Statistics = Readonly<Record<keyof typeof counts, Count>> & {
  package_id: string; from: string; until: string;
};
interface Package {
  package_id: string;
  label: string;
  grant_quota: Count;
  download_limit?: Count;
  account_download_limit?: Count;
  grants_issued: Count;
  revoked: boolean;
  expires_at?: string;
}
interface Page {items: Package[]; next?: string}

function formatCount(value: Count) {
  // api retains unsafe JSON integers as exact decimal values.
  return BigInt(String(value)).toLocaleString();
}

const utc = new Intl.DateTimeFormat(undefined, {timeZone:"UTC", dateStyle:"medium", timeStyle:"medium"});
function Time({value}: {value: string}) {
  return <time dateTime={value}>{utc.format(new Date(value))}</time>;
}

function denied(error: unknown) {
  return error instanceof APIError && (error.status === 401 || error.status === 403);
}

export function DownloadsDesk({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(downloadTermsMessages);
  const limitText = useMessages(packageLimitMessages);
  const {locale} = useDeskLanguage();
  const limitCount = (value: Count | undefined) => !value || String(value) === "0"
    ? limitText("Unlimited") : BigInt(String(value)).toLocaleString(locale);
  const [page, setPage] = useState<Page>({items:[]});
  const [request, setRequest] = useState<{after?: string}>({});
  const [selected, setSelected] = useState<Package>();
  const [termsDirty, setTermsDirty] = useState(false);
  const [termsBusy, setTermsBusy] = useState(false);
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const catalogAbort = useRef<AbortController>(null);
  const markDirty = useCallback((dirty: boolean) => {setTermsDirty(dirty);onDirty(dirty);}, [onDirty]);
  const markBusy = useCallback((busy: boolean) => {setTermsBusy(busy);onBusy(busy);}, [onBusy]);

  const accessLost = useCallback((message: string) => {
    catalogAbort.current?.abort();
    setPending(false);
    setPage({items:[]});
    setSelected(undefined);
    setProblem(message);
  }, []);
  const termsDenied = useCallback(() => accessLost("Access to download packages is unavailable."), [accessLost]);
  const load = (after?: string) => {
    setPending(true);
    setProblem("");
    setRequest({after});
  };

  useEffect(() => {
    const abort = new AbortController();
    catalogAbort.current = abort;
    const signal = AbortSignal.any([abort.signal, AbortSignal.timeout(10_000)]);
    const params = new URLSearchParams({limit:"20"});
    if (request.after) params.set("after", request.after);
    api<Page>(`${endpoint}?${params}`, "GET", undefined, undefined, signal).then(result => {
      if (abort.signal.aborted) return;
      setPage(previous => ({...result, items:request.after ? [...previous.items, ...result.items] : result.items}));
    }, error => {
      if (abort.signal.aborted) return;
      if (denied(error)) accessLost(errorText(error));
      else setProblem(errorText(error));
    }).finally(() => {if (!abort.signal.aborted) setPending(false);});
    return () => abort.abort();
  }, [request, accessLost]);

  return <main className="ps-main ps-downloads" id="main">
    <div className="ps-page-heading"><h1>Downloads</h1></div>
    <section className="ps-panel" aria-labelledby="download-packages-heading">
      <div className="ps-section-heading">
        <h2 id="download-packages-heading">Download packages</h2>
        <button type="button" disabled={pending} onClick={() => load()}>Refresh packages</button>
      </div>
      {problem && <p className="ps-notice" role="alert">{problem}</p>}
      {pending && <p role="status">Loading download packages…</p>}
      {!pending && !problem && !page.items.length && <p role="status">No download packages.</p>}
      {!!page.items.length && <div className="ps-download-table" role="region" aria-label="Download package table" tabIndex={0}><table aria-labelledby="download-packages-heading">
        <thead><tr><th scope="col">Package</th><th scope="col">Grants issued</th>
          {Object.values(packageLimits).map(label => <th key={label} scope="col" lang={locale}>{limitText(label)}</th>)}
          <th scope="col">Status</th><th scope="col">Expires (UTC)</th></tr></thead>
        <tbody>{page.items.map(item => <tr key={item.package_id}>
          <th scope="row">
            <button type="button" aria-pressed={item.package_id === selected?.package_id} disabled={termsBusy}
              onClick={() => {
                if (item.package_id !== selected?.package_id && (!termsDirty || window.confirm(t("Leave without saving your changes?")))) {
                  setSelected(item);
                }
              }}>{item.label}</button>
            <div><code>{item.package_id}</code></div>
          </th>
          <td>{formatCount(item.grants_issued)}</td>
          {[item.grant_quota,item.download_limit,item.account_download_limit].map((limit,index)=>
            <td key={index} lang={locale}>{limitCount(limit)}</td>)}
          <td>{item.revoked ? "Revoked" : item.expires_at && Date.parse(item.expires_at) <= Date.now() ? "Expired" : "Active"}</td>
          <td>{item.expires_at ? <Time value={item.expires_at}/> : "No expiry"}</td>
        </tr>)}</tbody>
      </table></div>}
      {page.next && <button type="button" disabled={pending} onClick={() => load(page.next)}>Load more packages</button>}
    </section>
    {selected && <DownloadTermsEditor key={selected.package_id} packageID={selected.package_id} onDenied={termsDenied}
      onDirty={markDirty} onBusy={markBusy}/>}
    {selected && <TransferStatistics key={selected.package_id} item={selected} onDenied={accessLost}/>}
  </main>;
}

function utcDay(value: string): number {
  return /^\d{4}-\d{2}-\d{2}$/.test(value) ? Date.parse(value + "T00:00:00Z") : NaN;
}

function TransferStatistics({item, onDenied}: {item: Package; onDenied: (message: string) => void}) {
  const [from, setFrom] = useState("");
  const [through, setThrough] = useState("");
  const [request, setRequest] = useState({query:""});
  const [result, setResult] = useState<{request: typeof request; data?: Statistics; error?: string}>();
  const [validation, setValidation] = useState("");
  const current = result?.request === request ? result : undefined;
  const data = current?.data;
  const id = item.package_id;

  useEffect(() => {
    const abort = new AbortController();
    const signal = AbortSignal.any([abort.signal, AbortSignal.timeout(10_000)]);
    api<Statistics>(`${endpoint}/${encodeURIComponent(id)}/statistics${request.query}`, "GET", undefined, undefined, signal).then(data => {
      if (abort.signal.aborted) return;
      if (data.package_id === id) setResult({request, data});
      else setResult({request, error:"Transfer statistics are unavailable for this package."});
    }, error => {
      if (abort.signal.aborted) return;
      if (denied(error)) onDenied(errorText(error));
      else setResult({request, error:errorText(error)});
    });
    return () => abort.abort();
  }, [id, request, onDenied]);

  const showDates = (event: FormEvent) => {
    event.preventDefault();
    const start = utcDay(from);
    const end = utcDay(through);
    if (!Number.isFinite(start) || !Number.isFinite(end) || end < start || end - start >= 31 * dayMs) {
      setValidation("Choose both dates in order, covering at most 31 days.");
      return;
    }
    const params = new URLSearchParams({from:new Date(start).toISOString(), until:new Date(end + dayMs).toISOString()});
    setValidation("");
    setRequest({query:`?${params}`});
  };
  return <section className="ps-panel" aria-labelledby="transfer-statistics-heading">
    <h2 id="transfer-statistics-heading">Transfer statistics</h2>
    <p>{item.label}</p>
    <form className="ps-lookup-form" onSubmit={showDates}>
        <label>From date (UTC)<input type="date" name="from" required value={from} max="9999-12-30"
          onChange={event => {setFrom(event.target.value); setValidation("");}}/></label>
        <label>Through date (UTC)<input type="date" name="through" required min={from} max="9999-12-30" value={through}
          onChange={event => {setThrough(event.target.value); setValidation("");}}/></label>
      <div className="ps-actions">
        <button type="submit">Show date range</button>
        <button type="button" onClick={() => {
          setFrom(""); setThrough(""); setValidation(""); setRequest({query:""});
        }}>Last 7 days</button>
        <button type="button" disabled={!current} onClick={() => {
          setValidation(""); setRequest({query:request.query});
        }}>Refresh statistics</button>
      </div>
    </form>
    {validation && <p className="ps-notice" role="alert">{validation}</p>}
    {!current && <p role="status">Loading transfer statistics…</p>}
    {current?.error && <p className="ps-notice" role="alert">{current.error}</p>}
    {data && <>
      <p>From <Time value={data.from}/> to <Time value={data.until}/> (UTC, end exclusive)</p>
      <dl className="ps-form-row">{(Object.keys(counts) as (keyof typeof counts)[]).map(key => <div key={key}>
        <dt>{counts[key]}</dt><dd style={{margin:0}}>{formatCount(data[key])}</dd>
      </div>)}</dl>
    </>}
  </section>;
}
