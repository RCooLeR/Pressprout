import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {NavTabs, Notice, PostBox} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskLocales} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {DeliveryStatus} from "./delivery-status";
import {canonicalLocale, languageName, notificationTexts, placeholder, problemMessage, variableTexts} from "./labels";
import {isStale, previewTemplate, problemCode, resetTemplate, saveTemplate, sendTemplateTest, templateCatalog, templateProblems, templateView} from "./mail-api";
import type {TemplateCatalog, TemplatePreview, TemplateProblem, TemplateText, TemplateView} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {designFromText, mjmlPrefix} from "./mail-design";
import {MailDesigner} from "./mail-designer";
import type {DesignerHandle} from "./mail-designer";
import {templateHref} from "./template-list";
import {ConfirmButton, DateTime, HtmlPreview} from "./ui/parts";

type Message = Extract<keyof typeof mailMessages, string>;
type Feedback = {tone: "success" | "warning" | "error" | "info"; message: Message; detail?: string};
type Field = "subject" | "body";

/** The problem code of a refused test message, as a message. */
function testProblem(error: unknown): Message {
  switch (problemCode(error)) {
  case "mail-sender": return "Test messages need a sender: start the server with --mail-from (PRESSPROUT_MAIL_FROM).";
  case "operator-mailbox": return "Your account has no recovery email address to receive the test. An operator enrolls one with pressprout user recovery-email.";
  default: return "Could not queue the test message.";
  }
}

// Edit one notification's subject and message in one language. The preview renders the draft
// with sample values on the server using the worker's two alternatives.
export function TemplateEditor({notification, locale: requested, fallbackLocale, onDirty, onBusy}: {
  notification: string; locale: string; fallbackLocale: string; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(mailMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const ids = useId();
  const locale = canonicalLocale(requested) || (deskLocales.includes(fallbackLocale) ? fallbackLocale : "en");
  const [catalog, setCatalog] = useState<TemplateCatalog>();
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{attempt: number; view?: TemplateView; failed?: string; missing?: boolean}>();
  const [draft, setDraft] = useState<TemplateText>();
  const [problems, setProblems] = useState<TemplateProblem[]>([]);
  const [feedback, setFeedback] = useState<Feedback>();
  const [conflict, setConflict] = useState(false);
  const [pending, setPending] = useState(false);
  const [preview, setPreview] = useState<TemplatePreview>();
  const [part, setPart] = useState<"html" | "text">("html");
  const [phone, setPhone] = useState(false);
  const [editorKey, setEditorKey] = useState(0);
  const [testID, setTestID] = useState<string>();
  const [newLocale, setNewLocale] = useState("");
  const subjectRef = useRef<HTMLInputElement>(null);
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const designer = useRef<DesignerHandle>(null);
  const focused = useRef<Field>("body");
  const current = loaded?.attempt === attempt ? loaded : undefined;
  const view = current?.view;
  const dirty = Boolean(view && draft && (draft.subject !== view.subject || draft.body !== view.body));

  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    templateCatalog(controller.signal).then(value => { if (!controller.signal.aborted) setCatalog(value); }, () => undefined);
    return () => controller.abort();
  }, [attempt]);
  useEffect(() => {
    const controller = new AbortController();
    templateView(notification, locale, controller.signal).then(value => {
      if (controller.signal.aborted) return;
      setLoaded({attempt, view: value});
      setDraft({subject: value.subject, body: value.body});
    }, error => {
      if (!controller.signal.aborted) setLoaded({attempt, failed: errorText(error), missing: error instanceof APIError && error.status === 404});
    });
    return () => controller.abort();
  }, [notification, locale, attempt]);
  // The preview follows the draft after a short pause.
  useEffect(() => {
    if (!draft) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      previewTemplate(notification, locale, draft, controller.signal).then(
        value => { if (!controller.signal.aborted) setPreview(value); }, () => undefined);
    }, 350);
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [notification, locale, draft]);

  const text = notificationTexts[notification];
  const summary = catalog?.notifications.find(item => item.key === notification);
  const tabs = [...new Set([...(catalog?.locales ?? deskLocales), locale])];
  const back = <p className="ps-mail-back"><a href={deskHref("tools/mail/templates")}>{t("Back to templates")}</a></p>;
  if (!current) return <>{back}<p role="status">{t("Loading the template…")}</p></>;
  if (!view || !draft) return <>{back}<Notice tone="error">{current.missing ? t("This notification or language does not exist.") : <>
    {t("Could not load the template.")} <span lang="en">{current.failed}</span>{" "}
    <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
  </>}</Notice></>;

  const designed = draft.body.startsWith(mjmlPrefix);
  const shown = [...problems, ...(preview?.problems ?? [])].filter((problem, index, all) =>
    all.findIndex(other => other.field === problem.field && other.code === problem.code && other.variable === problem.variable) === index);
  const problemText = (problem: TemplateProblem) => t(problemMessage(problem.field, problem.code),
    {variable: placeholder(problem.variable ?? ""), example: placeholder("name")});
  const fieldProblems = (field: Field) => shown.filter(problem => problem.field === field);
  const change = (field: Field, value: string) => {
    setDraft(previous => previous && {...previous, [field]: value});
    setProblems([]);
  };
  const insert = (name: string) => {
    const variable = view.variables.find(item => item.name === name);
    const field: Field = variable?.body_only ? "body" : focused.current;
    if (designed && field === "body") {
      designer.current?.insert(name);
      return;
    }
    const element = field === "subject" ? subjectRef.current : bodyRef.current;
    const value = draft[field];
    const start = element?.selectionStart ?? value.length, end = element?.selectionEnd ?? value.length;
    const token = placeholder(name);
    change(field, value.slice(0, start) + token + value.slice(end));
    requestAnimationFrame(() => {
      element?.focus();
      element?.setSelectionRange(start + token.length, start + token.length);
    });
  };
  const run = async (action: () => Promise<void>) => {
    setPending(true);
    setFeedback(undefined);
    try { await action(); } finally { setPending(false); }
  };
  const refreshConflict = async () => {
    try {
      const latest = await templateView(notification, locale);
      setLoaded({attempt, view: latest});
      setConflict(true);
    } catch (error) {
      setFeedback({tone: "error", message: "Could not load the template.", detail: errorText(error)});
    }
  };
  const discard = () => {
    setEditorKey(value => value + 1);
    setDraft({subject: view.subject, body: view.body});
    setProblems([]);
    setConflict(false);
  };
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (conflict) return;
    void run(async () => {
      try {
        const saved = await saveTemplate(notification, locale, draft, view.version);
        setLoaded({attempt, view: saved});
        setDraft({subject: saved.subject, body: saved.body});
        setFeedback({tone: "success", message: "Template saved. New messages use it right away."});
      } catch (error) {
        const refused = templateProblems(error);
        if (refused.length) {
          setProblems(refused);
          setFeedback({tone: "error", message: "The template cannot be saved. Correct the marked problems."});
        } else if (isStale(error)) {
          await refreshConflict();
        } else {
          setFeedback({tone: "error", message: "Could not save the template.", detail: errorText(error)});
        }
      }
    });
  };
  const reset = () => void run(async () => {
    try {
      const restored = await resetTemplate(notification, locale, view.version);
      setLoaded({attempt, view: restored});
      setDraft({subject: restored.subject, body: restored.body});
      setProblems([]);
      setFeedback({tone: "success", message: "The built-in text applies again."});
    } catch (error) {
      if (isStale(error)) {
        await refreshConflict();
      } else setFeedback({tone: "error", message: "Could not reset the template.", detail: errorText(error)});
    }
  });
  const test = () => void run(async () => {
    setTestID(undefined);
    try {
      const queued = await sendTemplateTest(notification, locale, draft);
      setTestID(queued.mail_id);
    } catch (error) {
      const refused = templateProblems(error);
      if (refused.length) {
        setProblems(refused);
        setFeedback({tone: "error", message: "The template cannot be used. Correct the marked problems."});
      } else setFeedback({tone: "error", message: testProblem(error), detail: problemCode(error) ? undefined : errorText(error)});
    }
  });
  const addLanguage = (event: FormEvent) => {
    event.preventDefault();
    const code = canonicalLocale(newLocale);
    if (code) navigate(templateHref(notification, code));
  };

  const sourceText = view.source === "site" ? t("Customized, version {version}", {version: view.version})
    : view.source === "built-in" ? t("Built-in text") : t("No text in this language yet; {language} is used.", {language: languageName(view.default_locale, deskLocale)});
  const actions = <div className="ps-mail-actions">
    <button type="submit" className="rc-button rc-button-primary" disabled={pending || conflict || !dirty}>{t("Save template")}</button>
    {dirty && !conflict && <button type="button" className="rc-button" disabled={pending} onClick={discard}>{t("Discard changes")}</button>}
  </div>;
  const variableButton = (name: string) => <button type="button" key={name} className="ps-mail-variable" lang="en" disabled={pending} onClick={() => insert(name)}
    aria-label={t("Insert {variable}", {variable: placeholder(name)})}>{placeholder(name)}</button>;
  return <>
    {back}
    <h2 className="ps-mail-editor-title">{text ? t(text.title) : notification}</h2>
    {text && <p className="ps-mail-note">{t(text.description)}</p>}
    <NavTabs label={t("Template language")} items={tabs.map(code => ({key: code, current: code === locale, href: templateHref(notification, code),
      label: languageName(code, deskLocale) + (summary?.saved.some(saved => saved.locale === code) ? ` · ${t("Customized")}` : "")}))}/>
    <form className="ps-mail-add-language" onSubmit={addLanguage}>
      <label htmlFor={`${ids}-language`}>{t("Another language")}</label>
      <input id={`${ids}-language`} className="form-control" value={newLocale} maxLength={35} placeholder="de" lang="en" autoComplete="off"
        onChange={event => setNewLocale(event.target.value)}/>
      <button type="submit" className="rc-button" disabled={!canonicalLocale(newLocale)}>{t("Open language")}</button>
    </form>
    {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>
      {t(feedback.message)}{feedback.detail && <> <span lang="en">{feedback.detail}</span></>}
    </Notice>}
    {conflict && <Notice tone="warning">
      <p>{t("This template changed elsewhere. Compare your draft with the saved text below.")}</p>
      <strong lang={locale}>{view.subject}</strong>
      <pre className="ps-mail-preview-text" lang={locale}>{view.body}</pre>
      <div className="ps-mail-actions">
        <button type="button" className="rc-button" disabled={pending} onClick={() => setConflict(false)}>{t("Reapply draft")}</button>
        <button type="button" className="rc-button" disabled={pending} onClick={discard}>{t("Discard changes")}</button>
      </div>
    </Notice>}
    <form className={designed ? "ps-mail-columns is-designed" : "ps-mail-columns"} onSubmit={save} aria-label={t("Template")}>
      <div className="ps-mail-main">
        <PostBox title={t("Content")}>
          <div className="ps-mail-field">
            <label htmlFor={`${ids}-subject`}>{t("Subject")}</label>
            <input id={`${ids}-subject`} ref={subjectRef} className="form-control" value={draft.subject} maxLength={200} lang={locale} disabled={pending}
              aria-invalid={fieldProblems("subject").length > 0} aria-describedby={`${ids}-subject-help ${ids}-subject-problems`}
              onFocus={() => { focused.current = "subject"; }} onChange={event => change("subject", event.target.value)}/>
            <p id={`${ids}-subject-help`} className="ps-mail-note">{t("One line. Values are inserted as plain text.")}</p>
            <FieldProblems id={`${ids}-subject-problems`} items={fieldProblems("subject").map(problemText)}/>
          </div>
          <div className="ps-mail-field">
            {designed ? <MailDesigner key={editorKey} ref={designer} disabled={pending} locale={locale} source={draft.body.slice(mjmlPrefix.length)}
              save={actions} variables={view.variables.length > 0 && <div className="ps-mail-actions">
                <strong>{t("Variables")}</strong>{view.variables.map(item => variableButton(item.name))}
              </div>}
              links={view.variables.filter(item => item.name.endsWith("_link")).map(item => placeholder(item.name))}
              onChange={source => change("body", mjmlPrefix + source)} onPlain={body => change("body", body)}
              onFocus={() => { focused.current = "body"; }}/> : <>
              <div className="ps-mail-design-head">
                <label htmlFor={`${ids}-body`}>{t("Message")}</label>
                <button type="button" className="rc-button" disabled={pending} onClick={() => {
                  focused.current = "body";
                  change("body", mjmlPrefix + designFromText(draft.body, draft.subject));
                }}>{t("Design with MJML")}</button>
              </div>
              <textarea id={`${ids}-body`} ref={bodyRef} className="form-control ps-mail-body" value={draft.body} rows={12} lang={locale} disabled={pending}
                aria-invalid={fieldProblems("body").length > 0} aria-describedby={`${ids}-body-help ${ids}-body-problems`}
                onFocus={() => { focused.current = "body"; }} onChange={event => change("body", event.target.value)}/>
              <p id={`${ids}-body-help`} className="ps-mail-note">{t("Plain text. A blank line starts a new paragraph; web addresses become links in the HTML version.")}</p>
            </>}
            <FieldProblems id={`${ids}-body-problems`} items={fieldProblems("body").map(problemText)}/>
          </div>
        </PostBox>
        <PostBox title={t("Preview")}>
          <div className="ps-mail-preview-head">
            <span className="ps-mail-pill is-neutral">{t("Sample values")}</span>
            {designed && part === "html" && <div className="ps-mail-segmented" role="group" aria-label={t("Preview")}>
              <button type="button" aria-pressed={!phone} onClick={() => setPhone(false)}>{t("Desktop preview")}</button>
              <button type="button" aria-pressed={phone} onClick={() => setPhone(true)}>{t("Phone preview")}</button>
            </div>}
            <div className="ps-mail-segmented" role="group" aria-label={t("Preview part")}>
              <button type="button" aria-pressed={part === "html"} onClick={() => setPart("html")}>{t("HTML")}</button>
              <button type="button" aria-pressed={part === "text"} onClick={() => setPart("text")}>{t("Plain text")}</button>
            </div>
          </div>
          {preview ? <div className={`ps-mail-preview${designed && part === "html" && phone ? " is-phone" : ""}`} aria-live="polite">
            <p className="ps-mail-preview-subject"><strong>{t("Subject:")}</strong> <span lang={locale}>{preview.subject}</span></p>
            {part === "html" ? <HtmlPreview html={preview.html} label={t("HTML preview")} lang={locale}/>
              : <pre className="ps-mail-preview-text" lang={locale}>{preview.text}</pre>}
          </div> : <p role="status">{t("Rendering the preview…")}</p>}
          <p className="ps-mail-note">{t("The preview uses sample values. A reset link in it does not work.")}</p>
        </PostBox>
      </div>
      <aside className="ps-mail-aside">
        <PostBox title={t("Template")}>
          <dl className="ps-mail-facts">
            <dt>{t("Status")}</dt><dd>{sourceText}</dd>
            {view.updated_at && <><dt>{t("Changed")}</dt><dd><DateTime value={view.updated_at} locale={deskLocale} style="short"/></dd></>}
          </dl>
          {!designed && actions}
          {view.source === "site" && !conflict && <ConfirmButton label={t("Reset to built-in default")} disabled={pending}
            question={t("Remove the site's text for {language}? New messages use the built-in text again.", {language: languageName(locale, deskLocale)})}
            confirmLabel={t("Reset")} cancelLabel={t("Cancel")} onConfirm={reset}/>}
        </PostBox>
        <PostBox title={t("Send a test")}>
          <p className="ps-mail-note">{t("Sends this draft with sample values to your own recovery address, through the mail queue and the worker. The subject is marked as a test.")}</p>
          <button type="button" className="rc-button" disabled={pending} onClick={test}>{t("Send test")}</button>
          {testID && <DeliveryStatus id={testID}/>}
        </PostBox>
        <PostBox title={t("Variables")}>
          {view.variables.length ? <ul className="ps-mail-variables">
            {view.variables.map(variable => <li key={variable.name}>
              {designed ? <code lang="en">{placeholder(variable.name)}</code> : variableButton(variable.name)}
              <span>{variableTexts[variable.name] ? t(variableTexts[variable.name]) : variable.name}
                {variable.required && <strong className="ps-mail-required"> {t("Required")}</strong>}
                {variable.body_only && <> · {t("Message only")}</>}</span>
            </li>)}
          </ul> : <p className="ps-mail-note">{t("This notification has no variables.")}</p>}
          {view.variables.length > 0 && <p className="ps-mail-note">{t("Select a variable to insert it at the cursor. Unknown variables cannot be saved.")}</p>}
        </PostBox>
      </aside>
    </form>
  </>;
}

function FieldProblems({id, items}: {id: string; items: string[]}) {
  return <ul id={id} className="ps-mail-problems" aria-live="polite">{items.map(item => <li key={item}>{item}</li>)}</ul>;
}
