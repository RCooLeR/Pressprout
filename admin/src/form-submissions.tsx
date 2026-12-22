import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {ScreenHeader} from "@rcooler/react-admin";
import {api, errorText, writeJSON} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {formatDeskDateTime} from "./desk-time";

interface Submission {
  form_key: string;
  submission_id: string;
  locale?: string;
  created_at: string;
  content_id?: string;
}

interface SubmissionDetail extends Submission {
  fields: {label: string; value: unknown}[];
}

interface SubmissionPage {
  items: Submission[];
  next_cursor?: string;
}

const endpoint = "/form-submissions";
const submissionPath = ({form_key, submission_id}: Submission) =>
  endpoint + "/" + encodeURIComponent(form_key) + "/" + encodeURIComponent(submission_id);

const messages = defineMessages("form-submissions", [
  "Contributions",
  "All forms",
  "From",
  "Through",
  "Clear filters",
  "Export CSV",
  "No contributions match these filters.",
  "Loading contributions…",
  "No contributions yet.",
  "Choose a contribution to review its submitted fields.",
  "Load more",
  "Retry",
  "Could not load contributions.",
  "Loading contribution…",
  "Could not load the contribution.",
  "Contribution details",
  "Form",
  "Receipt ID",
  "Received",
  "Content language",
  "Unspecified",
  "Submitted fields",
  "No fields were submitted.",
  "Linked article",
  "Open article",
  "Create a draft",
  "Title",
  "Slug",
  "Use a language tag such as en or uk.",
  "Create draft",
  "Creating draft…",
  "Could not create the draft.",
  "Only editors with access across languages can create a draft from a contribution with no language.",
]);

function ReceiptTime({value}: {value: string}) {
  const {locale} = useDeskLanguage();
  return <time dateTime={value}>{formatDeskDateTime(value, locale)}</time>;
}

function ReceiptDetail({path, formTitle, canCreate, canSetLocale, onOpen}: {
  path: string; formTitle: string; canCreate: boolean; canSetLocale: boolean; onOpen: (id: string) => void;
}) {
  const t = useMessages(messages);
  const heading = useRef<HTMLHeadingElement>(null);
  const [detail, setDetail] = useState<SubmissionDetail>();
  const [attempt, setAttempt] = useState(0);
  const [loadProblem, setLoadProblem] = useState("");
  const [saveProblem, setSaveProblem] = useState("");
  const saveRequest = useRef<AbortController | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const request = new AbortController();
    api<SubmissionDetail>(path, "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) setDetail(result);
    }, error => {
      if (!request.signal.aborted) setLoadProblem(errorText(error));
    });
    return () => request.abort();
  }, [path, attempt]);
  useEffect(() => () => saveRequest.current?.abort(), []);
  useEffect(() => {heading.current?.focus();}, [detail]);

  const createDraft = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!detail || saveRequest.current) return;
    const form = new FormData(event.currentTarget);
    const title = String(form.get("title") ?? "").trim();
    const slug = String(form.get("slug") ?? "").trim();
    const locale = detail.locale ? undefined : String(form.get("locale") ?? "").trim();
    const request = new AbortController();
    saveRequest.current = request;
    setSaving(true);
    setSaveProblem("");
    try {
      const result = await api<{content_id: string}>(path + "/draft", "POST", {title, slug, locale}, undefined, request.signal);
      if (!request.signal.aborted) onOpen(result.content_id);
    } catch (error) {
      if (!request.signal.aborted) setSaveProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) {
        saveRequest.current = null;
        setSaving(false);
      }
    }
  };

  if (loadProblem) return <div className="ps-notice">
    <p role="alert">{t("Could not load the contribution.")} <span lang="en">{loadProblem}</span></p>
    <button type="button" onClick={() => {setLoadProblem(""); setAttempt(previous => previous + 1);}}>{t("Retry")}</button>
  </div>;
  if (!detail) return <p role="status">{t("Loading contribution…")}</p>;

  return <article className="ps-panel ps-contribution">
    <h2 ref={heading} tabIndex={-1}>{t("Contribution details")}</h2>
    <dl className="ps-contribution-meta">
      <div><dt>{t("Form")}</dt><dd><bdi>{formTitle}</bdi></dd></div>
      <div><dt>{t("Receipt ID")}</dt><dd><bdi>{detail.submission_id}</bdi></dd></div>
      <div><dt>{t("Received")}</dt><dd><ReceiptTime value={detail.created_at}/></dd></div>
      <div><dt>{t("Content language")}</dt><dd>{detail.locale || t("Unspecified")}</dd></div>
    </dl>
    <section aria-labelledby="contribution-fields">
      <h3 id="contribution-fields">{t("Submitted fields")}</h3>
      {detail.fields.length ? <dl className="ps-contribution-fields ps-facts" lang={detail.locale || undefined}>
        {detail.fields.map(({label, value}, index) => <div key={index}>
          <dt dir="auto">{label}</dt>
          <dd dir="auto">{typeof value === "string" ? value : writeJSON(value, true)}</dd>
        </div>)}
      </dl> : <p>{t("No fields were submitted.")}</p>}
    </section>
    {detail.content_id ? <section aria-labelledby="contribution-article">
      <h3 id="contribution-article">{t("Linked article")}</h3>
      <button type="button" onClick={() => onOpen(detail.content_id!)}>{t("Open article")}</button>
    </section> : canCreate && (detail.locale || canSetLocale ? <form aria-labelledby="contribution-draft" onSubmit={createDraft}>
      <h3 id="contribution-draft">{t("Create a draft")}</h3>
      <div className="ps-form-row">
        <label>{t("Title")}<input name="title" required disabled={saving} lang={detail.locale || undefined}/></label>
        <label>{t("Slug")}<input name="slug" required disabled={saving} maxLength={512} lang={detail.locale || undefined}/></label>
        {!detail.locale && <label>{t("Content language")}
          <input name="locale" required disabled={saving} aria-describedby="contribution-language-hint"/>
        </label>}
      </div>
      {!detail.locale && <p id="contribution-language-hint">{t("Use a language tag such as en or uk.")}</p>}
      {saveProblem && <p className="ps-notice" role="alert">{t("Could not create the draft.")} <span lang="en">{saveProblem}</span></p>}
      {saving && <p role="status">{t("Creating draft…")}</p>}
      <div className="ps-actions"><button type="submit" className="ps-primary" disabled={saving}>{t("Create draft")}</button></div>
    </form> : <p>{t("Only editors with access across languages can create a draft from a contribution with no language.")}</p>)}
  </article>;
}

/** Every form's title by key. The list sends up to 200 forms at a time. */
async function formTitles(signal: AbortSignal) {
  const titles = new Map<string, string>();
  for (let after = ""; ;) {
    const page = await api<{items: {key: string; title: string}[]; next_cursor?: string}>(
      after ? "/forms?after=" + encodeURIComponent(after) : "/forms", "GET", undefined, undefined, signal);
    for (const form of page.items) titles.set(form.key, form.title);
    if (!page.next_cursor) return titles;
    after = page.next_cursor;
  }
}

/** The filters as the list and the export read them: site dates, with an end that is not included. */
function submissionFilters({form, from, through}: {form: string; from: string; through: string}) {
  const params = new URLSearchParams();
  if (form) params.set("form_key", form);
  if (from) params.set("start", from);
  if (through) {
    const end = Date.parse(through + "T00:00:00Z") + 86_400_000;
    // Some browsers accept a six-digit year. The server refuses it with a clear message.
    params.set("end", Number.isNaN(end) ? through : new Date(end).toISOString().slice(0, 10));
  }
  return params.toString();
}

const noFilter = {form: "", from: "", through: ""};

export function FormSubmissions({canCreate, canSetLocale, onOpen}: {
  canCreate: boolean; canSetLocale: boolean; onOpen: (id: string) => void;
}) {
  const t = useMessages(messages);
  const [titles, setTitles] = useState<ReadonlyMap<string, string>>(new Map());
  const [filter, setFilter] = useState(noFilter);
  const [items, setItems] = useState<Submission[]>([]);
  const [next, setNext] = useState("");
  const [selected, setSelected] = useState<Submission>();
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const listRequest = useRef<AbortController | null>(null);
  const filters = submissionFilters(filter);
  const load = useCallback(async (after = "") => {
    listRequest.current?.abort();
    const request = new AbortController();
    listRequest.current = request;
    setPending(true);
    setProblem("");
    if (!after) {
      setItems([]);
      setNext("");
    }
    const query = new URLSearchParams(filters);
    query.set("limit", "30");
    if (after) query.set("after", after);
    try {
      const page = await api<SubmissionPage>(endpoint + "?" + query, "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      setItems(previous => after ? [...previous, ...page.items] : page.items);
      setNext(page.next_cursor ?? "");
    } catch (error) {
      if (!request.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }, [filters]);
  useEffect(() => {
    void load();
    return () => listRequest.current?.abort();
  }, [load]);
  useEffect(() => {
    const request = new AbortController();
    // Without the titles the list still works and shows each form's key.
    formTitles(request.signal).then(setTitles, () => undefined);
    return () => request.abort();
  }, []);

  const selectedPath = selected && submissionPath(selected);
  return <main className="ps-main ps-contributions" id="main">
    <ScreenHeader title={t("Contributions")} actions={items.length > 0 &&
      <a className="rc-button" href={"/api/v1" + endpoint + ".csv" + (filters && "?" + filters)} download>{t("Export CSV")}</a>}/>
    <div className="ps-contributions-filters">
      <label>{t("Form")}
        <select value={filter.form} onChange={event => setFilter({...filter, form: event.target.value})}>
          <option value="">{t("All forms")}</option>
          {[...titles].map(([key, title]) => <option key={key} value={key}>{title}</option>)}
        </select>
      </label>
      <label>{t("From")}
        <input type="date" value={filter.from} max={filter.through || "9999-12-30"} onChange={event => setFilter({...filter, from: event.target.value})}/>
      </label>
      <label>{t("Through")}
        <input type="date" value={filter.through} min={filter.from} max="9999-12-30" onChange={event => setFilter({...filter, through: event.target.value})}/>
      </label>
      {filters && <button type="button" className="rc-button-link" onClick={() => setFilter(noFilter)}>{t("Clear filters")}</button>}
    </div>
    <div className="ps-contributions-panes">
      <section className="ps-contributions-list" aria-label={t("Contributions")}>
        <ul>{items.map(item => {
          const path = submissionPath(item);
          return <li key={path}>
            <button className="ps-list-item" type="button" aria-current={selectedPath === path ? "true" : undefined} onClick={() => setSelected(item)}>
              <strong><bdi>{titles.get(item.form_key) ?? item.form_key}</bdi></strong>
              <span><ReceiptTime value={item.created_at}/> · {item.locale || t("Unspecified")}</span>
              <span className="ps-contribution-id"><bdi>{item.submission_id}</bdi></span>
            </button>
          </li>;
        })}</ul>
        {pending && <p role="status">{t("Loading contributions…")}</p>}
        {problem ? <div className="ps-notice">
          <p role="alert">{t("Could not load contributions.")} <span lang="en">{problem}</span></p>
          <button type="button" onClick={() => void load(next)}>{t("Retry")}</button>
        </div> : !pending && !items.length && <p role="status">{filters ? t("No contributions match these filters.") : t("No contributions yet.")}</p>}
        {next && !problem && <button type="button" disabled={pending} onClick={() => void load(next)}>{t("Load more")}</button>}
      </section>
      <div className="ps-contributions-detail">
        {selected && selectedPath ? <ReceiptDetail key={selectedPath} path={selectedPath} formTitle={titles.get(selected.form_key) ?? selected.form_key}
          canCreate={canCreate} canSetLocale={canSetLocale} onOpen={onOpen}/> :
          <p className="ps-contributions-hint">{t("Choose a contribution to review its submitted fields.")}</p>}
      </div>
    </div>
  </main>;
}
