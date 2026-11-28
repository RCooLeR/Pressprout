import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText, writeJSON} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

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

const messages = defineMessages({
  "Contributions": "Внески читачів",
  "Loading contributions…": "Завантаження внесків…",
  "No contributions yet.": "Внесків ще немає.",
  "Choose a contribution to review its submitted fields.": "Виберіть внесок, щоб переглянути надіслані поля.",
  "Load more": "Завантажити ще",
  "Retry": "Спробувати ще раз",
  "Could not load contributions.": "Не вдалося завантажити внески.",
  "Loading contribution…": "Завантаження внеску…",
  "Could not load the contribution.": "Не вдалося завантажити внесок.",
  "Contribution details": "Деталі внеску",
  "Form": "Форма",
  "Receipt ID": "Ідентифікатор заявки",
  "Received": "Отримано",
  "Content language": "Мова вмісту",
  "Unspecified": "Не вказано",
  "Submitted fields": "Надіслані поля",
  "No fields were submitted.": "Поля не надіслано.",
  "Linked article": "Пов’язана стаття",
  "Open article": "Відкрити статтю",
  "Create a draft": "Створення чернетки",
  "Title": "Заголовок",
  "Slug": "Слаг",
  "Use a language tag such as en or uk.": "Укажіть мовний тег, наприклад en або uk.",
  "Create draft": "Створити чернетку",
  "Creating draft…": "Створення чернетки…",
  "Could not create the draft.": "Не вдалося створити чернетку.",
  "Only editors with access across languages can create a draft from a contribution with no language.": "Створити чернетку з внеску без зазначеної мови можуть лише редактори з доступом до всіх мов.",
}, {pl: {
  "Contributions": "Zgłoszenia czytelników",
  "Load more": "Wczytaj więcej",
  "Title": "Tytuł",
  "Slug": "Identyfikator w adresie",
  "Create draft": "Utwórz szkic",
  "Retry": "Spróbuj ponownie",
}});

function ReceiptTime({value}: {value: string}) {
  const {locale} = useDeskLanguage();
  const date = new Date(value);
  return <time dateTime={value}>{new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(date)}</time>;
}

function ReceiptDetail({path, canCreate, canSetLocale, onOpen}: {
  path: string; canCreate: boolean; canSetLocale: boolean; onOpen: (id: string) => void;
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
    <h1 ref={heading} tabIndex={-1}>{t("Contribution details")}</h1>
    <dl className="ps-contribution-meta">
      <div><dt>{t("Form")}</dt><dd><bdi>{detail.form_key}</bdi></dd></div>
      <div><dt>{t("Receipt ID")}</dt><dd><bdi>{detail.submission_id}</bdi></dd></div>
      <div><dt>{t("Received")}</dt><dd><ReceiptTime value={detail.created_at}/></dd></div>
      <div><dt>{t("Content language")}</dt><dd>{detail.locale || t("Unspecified")}</dd></div>
    </dl>
    <section aria-labelledby="contribution-fields">
      <h2 id="contribution-fields">{t("Submitted fields")}</h2>
      {detail.fields.length ? <dl className="ps-contribution-fields ps-facts" lang={detail.locale || undefined}>
        {detail.fields.map(({label, value}, index) => <div key={index}>
          <dt dir="auto">{label}</dt>
          <dd dir="auto">{typeof value === "string" ? value : writeJSON(value, true)}</dd>
        </div>)}
      </dl> : <p>{t("No fields were submitted.")}</p>}
    </section>
    {detail.content_id ? <section aria-labelledby="contribution-article">
      <h2 id="contribution-article">{t("Linked article")}</h2>
      <button type="button" onClick={() => onOpen(detail.content_id!)}>{t("Open article")}</button>
    </section> : canCreate && (detail.locale || canSetLocale ? <form aria-labelledby="contribution-draft" onSubmit={createDraft}>
      <h2 id="contribution-draft">{t("Create a draft")}</h2>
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

export function FormSubmissions({canCreate, canSetLocale, onOpen}: {
  canCreate: boolean; canSetLocale: boolean; onOpen: (id: string) => void;
}) {
  const t = useMessages(messages);
  const [items, setItems] = useState<Submission[]>([]);
  const [next, setNext] = useState("");
  const [selected, setSelected] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const listRequest = useRef<AbortController | null>(null);
  const load = useCallback(async (after = "") => {
    listRequest.current?.abort();
    const request = new AbortController();
    listRequest.current = request;
    setPending(true);
    setProblem("");
    const query = new URLSearchParams({limit: "30"});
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
  }, []);
  useEffect(() => {
    void load();
    return () => listRequest.current?.abort();
  }, [load]);

  return <div className="ps-workspace">
    <aside className="ps-sidebar" aria-labelledby="contributions-list">
      <h2 id="contributions-list">{t("Contributions")}</h2>
      <ul>{items.map(item => {
        const path = submissionPath(item);
        return <li key={path}>
          <button className="ps-list-item" type="button" aria-current={selected === path ? "true" : undefined} onClick={() => setSelected(path)}>
            <strong><bdi>{item.form_key}</bdi></strong>
            <span>{<ReceiptTime value={item.created_at}/>} · {item.locale || t("Unspecified")}</span>
            <span className="ps-contribution-id"><bdi>{item.submission_id}</bdi></span>
          </button>
        </li>;
      })}</ul>
      {pending && <p role="status">{t("Loading contributions…")}</p>}
      {problem ? <div className="ps-notice">
        <p role="alert">{t("Could not load contributions.")} <span lang="en">{problem}</span></p>
        <button type="button" onClick={() => void load(next)}>{t("Retry")}</button>
      </div> : !pending && !items.length && <p role="status">{t("No contributions yet.")}</p>}
      {next && !problem && <button type="button" disabled={pending} onClick={() => void load(next)}>{t("Load more")}</button>}
    </aside>
    <main className="ps-main" id="main">
      {selected ? <ReceiptDetail key={selected} path={selected} canCreate={canCreate} canSetLocale={canSetLocale} onOpen={onOpen}/> :
        <section className="ps-empty"><h1>{t("Contributions")}</h1><p>{t("Choose a contribution to review its submitted fields.")}</p></section>}
    </main>
  </div>;
}
