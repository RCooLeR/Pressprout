import {useCallback, useEffect, useState} from "react";
import {NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref} from "../../desk/router";
import {MenuEditScreen} from "./menu-edit-screen";
import {MenuLocationsScreen} from "./menu-locations";
import {loadSiteLanguages} from "./menus-api";
import type {SiteLanguages} from "./menus-api";
import {canonicalLocale, languageName, locationsPath, menusPath} from "./menus-addresses";
import {menusMessages} from "./menus-messages";

// Appearance → Menus: /admin/menus edits one menu of the language in ?locale= (the site's
// default otherwise), /admin/menus/locations chooses the menu each theme location shows.

function useSiteLanguages(garden: string) {
  const [languages, setLanguages] = useState<SiteLanguages>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    loadSiteLanguages(request.signal, garden).then(setLanguages, error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [attempt, garden]);
  const retry = useCallback(() => setAttempt(previous => previous + 1), []);
  return {languages, problem, retry};
}

export function MenusScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(menusMessages);
  const labels = useAdminPatternLabels();
  const {location, rest, types, session, activeGarden, setDirty, setBusy} = context;
  const garden = activeGarden && !activeGarden.main ? activeGarden.key : "";
  const {languages, problem, retry} = useSiteLanguages(garden);
  const tab = rest === "" ? "edit" : rest === "locations" ? "locations" : "";
  const requested = canonicalLocale(location.query.get("locale"));
  const locale = requested ?? languages?.defaultLocale ?? "";
  const siteLocales = languages?.locales ?? [];
  const locales = locale && !siteLocales.includes(locale) ? [...siteLocales, locale] : siteLocales;
  const hrefFor = (path: string, values: Record<string, string> = {}) => deskHref(path, {locale, ...(garden ? {garden} : {}), ...values});

  return <main className="ps-main ps-menus" id="main" aria-busy={!languages && !problem}>
    <ScreenHeader title={t("Menus")}>
      {activeGarden && !activeGarden.main && <Notice tone="info"><p>{t("Viewing menus for garden: {name}", {name: activeGarden.name})}</p></Notice>}
      {tab && <NavTabs className="ps-menus-tabs" label={t("Menu screens")} items={[
        {key: "edit", label: t("Edit menus"), href: hrefFor(menusPath), current: tab === "edit"},
        {key: "locations", label: t("Manage locations"), href: hrefFor(locationsPath), current: tab === "locations"},
      ]}/>}
      {locales.length > 1 && tab && <nav className="ps-menus-languages" aria-label={t("Menu language")}>
        <span className="ps-menus-languages-label" aria-hidden="true">{t("Language")}</span>
        <ul>{locales.map(code => <li key={code}>
          <a href={hrefFor(tab === "edit" ? menusPath : locationsPath, {locale: code})} aria-current={code === locale ? "page" : undefined}>
            <span lang={code}>{languageName(code)}</span> <bdi className="ps-menus-locale-code">{code}</bdi>
          </a>
        </li>)}</ul>
      </nav>}
    </ScreenHeader>
    {!languages && (problem
      ? <Notice tone="error">
        <p>{t("Could not load the site languages.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={retry}>{t("Retry")}</button>
      </Notice>
      : <p role="status" className="ps-menus-loading">{labels.listTable.loading}</p>)}
    {languages && tab === "edit" && <MenuEditScreen key={`${garden}:${locale}`} garden={garden} locale={locale} location={location} types={types}
      onDirty={setDirty} onBusy={setBusy}/>}
    {languages && tab === "locations" && <MenuLocationsScreen key={`${garden}:${locale}`} garden={garden} gardens={session.gardens} locale={locale} onDirty={setDirty} onBusy={setBusy}/>}
    {!tab && <Notice tone="error">
      <p>{t("This address names no menu screen.")} <a href={hrefFor(menusPath)}>{t("Edit menus")}</a> · <a href={hrefFor(locationsPath)}>{t("Manage locations")}</a></p>
    </Notice>}
  </main>;
}
