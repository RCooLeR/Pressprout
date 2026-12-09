import {useEffect, useState} from "react";
import {ListTable, Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {languageName, notificationTexts, placeholder} from "./labels";
import {templateCatalog} from "./mail-api";
import type {NotificationSummary, TemplateCatalog} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {StatusPill} from "./ui/parts";

export const templateHref = (notification: string, locale: string) => deskHref("tools/mail/templates", {notification, locale});

/** How a notification reads in one language: the site's text, a built-in one, or another language's. */
export function languageState(summary: NotificationSummary, locale: string): "site" | "built-in" | "fallback" {
  if (summary.saved.some(saved => saved.locale === locale)) return "site";
  return summary.built_in_locales.includes(locale) ? "built-in" : "fallback";
}

// Tools › Mail › Templates: every notification the system sends by mail, with the state of its
// text in each language and the variables it supports.
export function TemplateList() {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [attempt, setAttempt] = useState(0);
  const [selectedLocale, setSelectedLocale] = useState<string>("");
  const [loaded, setLoaded] = useState<{attempt: number; catalog?: TemplateCatalog; failed?: string}>();
  const current = loaded?.attempt === attempt ? loaded : undefined;

  useEffect(() => {
    const controller = new AbortController();
    templateCatalog(controller.signal).then(
      value => { if (!controller.signal.aborted) setLoaded({attempt, catalog: value}); },
      error => { if (!controller.signal.aborted) setLoaded({attempt, failed: errorText(error)}); });
    return () => controller.abort();
  }, [attempt]);

  const locales = current?.catalog?.locales ?? [];
  const activeLocale = selectedLocale || (locales.includes(locale) ? locale : locales[0] ?? "en");
  const showAll = selectedLocale === "__all__";
  const stateText = {site: t("Customized"), "built-in": t("Built-in"), fallback: t("Not translated")};
  return <div className="ps-mail-templates">
    <ListTable<NotificationSummary> label={t("Notifications")} rows={current?.catalog?.notifications ?? []} rowKey={row => row.key}
      labels={labels.listTable} loading={!current}
      filters={locales.length > 0 ? <div className="ps-mail-filter">
        <label htmlFor="ps-mail-template-lang" className="rc-visually-hidden">{t("Language")}</label>
        <select id="ps-mail-template-lang" className="form-select" value={showAll ? "__all__" : activeLocale} onChange={event => setSelectedLocale(event.target.value)}>
          <option value="__all__">{t("All languages")}</option>
          {locales.map(code => <option key={code} value={code}>{languageName(code, locale)} ({code})</option>)}
        </select>
      </div> : undefined}
      problem={current?.failed && <Notice tone="error" inline>
        {t("Could not load the templates.")} <span lang="en">{current.failed}</span>{" "}
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
      rowActions={row => [{key: "edit", label: t("Edit"), href: templateHref(row.key, showAll ? (locales.includes(locale) ? locale : "en") : activeLocale)}]}
      columns={[
        {key: "notification", header: t("Notification"), primary: true, render: row => {
          const text = notificationTexts[row.key];
          return <>
            <a className="ps-mail-title" href={templateHref(row.key, showAll ? (locales.includes(locale) ? locale : "en") : activeLocale)}>{text ? t(text.title) : row.key}</a>
            {text && <span className="ps-mail-description">{t(text.description)}</span>}
          </>;
        }},
        {key: "languages", header: t("Languages"), render: row => {
          if (showAll) {
            return <ul className="ps-mail-languages" aria-label={t("Languages")}>
              {locales.map(code => {
                const state = languageState(row, code);
                return <li key={code}><a href={templateHref(row.key, code)}>
                  {languageName(code, locale)} <StatusPill tone={state === "site" ? "ok" : state === "fallback" ? "warn" : "neutral"}>{stateText[state]}</StatusPill>
                </a></li>;
              })}
            </ul>;
          }
          const state = languageState(row, activeLocale);
          const customCount = row.saved.length;
          return <div className="ps-mail-lang-summary">
            <a href={templateHref(row.key, activeLocale)}>
              {languageName(activeLocale, locale)} <StatusPill tone={state === "site" ? "ok" : state === "fallback" ? "warn" : "neutral"}>{stateText[state]}</StatusPill>
            </a>
            {customCount > 0 && <span className="ps-muted"> · {t("Customized")}: {customCount}</span>}
          </div>;
        }},
        {key: "variables", header: t("Variables"), render: row => row.variables.length
          ? <span className="ps-mail-variable-list" lang="en">{row.variables.map(variable => <code key={variable.name}>{placeholder(variable.name)}</code>)}</span>
          : t("None")},
      ]}/>
    <p className="ps-mail-note">{t("A language without its own text uses its base language, then English. Placeholders insert values as plain text; there is no other template syntax.")}</p>
  </div>;
}
