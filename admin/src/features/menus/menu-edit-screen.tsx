import {useCallback, useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import type {ContentType} from "../../api";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {MenuCreate} from "./menu-create";
import {MenuEditor} from "./menu-editor";
import {validMenuKey} from "./menu-items";
import {loadLocations, loadMenus} from "./menus-api";
import type {MenuLocations, MenuSummary} from "./menus-api";
import {menusMessages} from "./menus-messages";
import {menuLabel, menusPath} from "./menus-addresses";

// The Edit menus tab: the menu selector, then either the chosen menu or the new-menu form.
// ?menu=<key> picks the menu; ?action=create (with ?location=<key> to preselect a display
// location) opens the form. Without either, the first saved menu opens, as in WordPress.

function useLocaleMenus(locale: string, garden: string) {
  const [menus, setMenus] = useState<MenuSummary[]>();
  const [locations, setLocations] = useState<MenuLocations>();
  const [problem, setProblem] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    Promise.all([loadMenus(locale, request.signal, garden), loadLocations(locale, request.signal, garden)]).then(([menus, locations]) => {
      setMenus(menus);
      setLocations(locations);
    }, error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [locale, garden, revision]);
  const reload = useCallback(() => setRevision(previous => previous + 1), []);
  return {menus, locations, setLocations, problem, reload};
}

export function MenuEditScreen({garden = "", locale, location, types, maxItems, maxDepth, onDirty, onBusy}: {
  garden?: string;
  locale: string;
  location: DeskLocation;
  types: readonly ContentType[];
  maxItems?: number;
  maxDepth?: number;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(menusMessages);
  const labels = useAdminPatternLabels();
  const {menus, locations, setLocations, problem, reload} = useLocaleMenus(locale, garden);
  const requested = location.query.get("menu") ?? "";
  const creating = location.query.get("action") === "create";
  const [choice, setChoice] = useState(requested);
  const [notice, setNotice] = useState("");
  const [created, setCreated] = useState<{key: string; chosen: ReadonlySet<string>}>();
  useEffect(() => { if (created && requested !== created.key) setCreated(undefined); }, [created, requested]);
  useEffect(() => setChoice(requested), [requested]);

  if (!menus || !locations) {
    return problem
      ? <Notice tone="error"><p>{t("Could not load the menus of this language.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={reload}>{t("Retry")}</button></Notice>
      : <p role="status" className="ps-menus-loading">{labels.listTable.loading}</p>;
  }
  const current = creating ? "" : validMenuKey(requested) ? requested : menus[0]?.key ?? "";
  const showForm = creating || !current;
  const hrefFor = (values: Record<string, string>) => deskHref(menusPath, {locale, ...(garden ? {garden} : {}), ...values});

  return <>
    {notice && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setNotice("")}><p>{notice}</p></Notice>}
    <form className="ps-menus-manage" onSubmit={event => {
      event.preventDefault();
      if (choice) navigate(hrefFor({menu: choice}));
    }}>
      {menus.length > 0 ? <>
        <label htmlFor="ps-menus-select">{t("Select a menu to edit:")}</label>
        <select id="ps-menus-select" value={choice || current} onChange={event => setChoice(event.target.value)}>
          {menus.map(menu => <option key={menu.key} value={menu.key}>{menuLabel(menu)}</option>)}
          {current && !menus.some(menu => menu.key === current) && <option value={current}>{current}</option>}
        </select>
        <button type="submit" className="rc-button">{t("Select")}</button>
        <span className="ps-menus-manage-hint">{t("or")} <a href={hrefFor({action: "create"})}>{t("create a new menu")}</a>. {t("Changes apply when you save the menu.")}</span>
      </> : <span className="ps-menus-manage-hint">{t("This language has no menus yet. Create the first one below.")}</span>}
    </form>
    {showForm
      ? <MenuCreate garden={garden} locale={locale} menus={menus} locations={locations} types={types} preselected={location.query.get("location") ?? ""}
        cancelHref={menus.length ? hrefFor({menu: current || menus[0].key}) : ""} onDirty={onDirty} onBusy={onBusy}
        onCreated={(key, chosen, message) => { setCreated({key, chosen}); setNotice(message); reload(); navigate(hrefFor({menu: key}), {replace: true, force: true}); }}/>
      : <MenuEditor key={`${garden}/${locale}/${current}`} garden={garden} locale={locale} menuKey={current} locations={locations} types={types}
        maxItems={maxItems} maxDepth={maxDepth}
        onDirty={onDirty} onBusy={onBusy}
        initialLocations={created?.key === current ? created.chosen : undefined} onAssigned={setLocations}
        onSaved={message => { setNotice(message); reload(); }}
        onDeleted={message => { setNotice(message); reload(); navigate(hrefFor({}), {replace: true, force: true}); }}/>}
  </>;
}
