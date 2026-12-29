import {NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref} from "../../desk/router";
import {usableGardens} from "../../desk/garden-switcher";
import {languageChoices} from "../settings/permalinks";
import {MenuEditScreen} from "./menu-edit-screen";
import {MenuLocationsScreen} from "./menu-locations";
import {canonicalLocale, languageName, locationsPath, menusPath} from "./menus-addresses";
import {menusMessages} from "./menus-messages";

// Appearance → Menus: /admin/menus edits one menu of the language in ?locale= (the site's
// default otherwise), /admin/menus/locations chooses the menu each theme location shows.

export function MenusScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(menusMessages);
  const {location, rest, types, session, setDirty, setBusy} = context;
  // Menus belong to one garden: without a choice the main one, or the first that the account may use.
  const gardens = usableGardens(session);
  const activeGarden = context.activeGarden ?? (gardens.some(item => item.main) ? undefined : gardens[0]);
  const garden = activeGarden && !activeGarden.main ? activeGarden.key : "";
  const siteLocales = languageChoices(session, activeGarden?.garden_id);
  const tab = rest === "" ? "edit" : rest === "locations" ? "locations" : "";
  const requested = canonicalLocale(location.query.get("locale"));
  const locale = requested ?? siteLocales[0] ?? "";
  const locales = locale && !siteLocales.includes(locale) ? [...siteLocales, locale] : siteLocales;
  const hrefFor = (path: string, values: Record<string, string> = {}) => deskHref(path, {locale, ...(garden ? {garden} : {}), ...values});

  return <main className="ps-main ps-menus" id="main">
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
    {tab === "edit" && <MenuEditScreen key={`${garden}:${locale}`} garden={garden} locale={locale} location={location} types={types}
      maxItems={session.limits?.max_menu_items} maxDepth={session.limits?.max_menu_depth}
      onDirty={setDirty} onBusy={setBusy}/>}
    {tab === "locations" && <MenuLocationsScreen key={`${garden}:${locale}`} garden={garden} gardens={session.gardens} locale={locale} onDirty={setDirty} onBusy={setBusy}/>}
    {!tab && <Notice tone="error">
      <p>{t("This address names no menu screen.")} <a href={hrefFor(menusPath)}>{t("Edit menus")}</a> · <a href={hrefFor(locationsPath)}>{t("Manage locations")}</a></p>
    </Notice>}
  </main>;
}
