import {useEffect, useId, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {GardenSummary} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {assignLocations, loadLocations, loadMenus} from "./menus-api";
import type {MenuLocation, MenuLocations, MenuSummary} from "./menus-api";
import {menusMessages} from "./menus-messages";
import {locationLabel, menuLabel, menusPath} from "./menus-addresses";

// The Manage locations tab: the menu each theme location shows in one language. A location
// without a choice shows the menu whose key is the location (or inherits from its parent garden).

export function MenuLocationsScreen({garden = "", gardens = [], locale, onDirty, onBusy}: {
  garden?: string;
  gardens?: readonly GardenSummary[];
  locale: string;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(menusMessages);
  const labels = useAdminPatternLabels();
  const id = useId();
  const [menus, setMenus] = useState<MenuSummary[]>();
  const [locations, setLocations] = useState<MenuLocations>();
  const [choices, setChoices] = useState<ReadonlyMap<string, string>>(() => new Map());
  const [problem, setProblem] = useState("");
  const [saveProblem, setSaveProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);

  const ownChoice = (row: MenuLocation) => (row.inherited ? "" : row.menu_key);
  const show = (loaded: MenuLocations) => {
    setLocations(loaded);
    setChoices(new Map(loaded.locations.map(row => [row.location, ownChoice(row)])));
  };
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    Promise.all([loadMenus(locale, request.signal, garden), loadLocations(locale, request.signal, garden)]).then(([menus, loaded]) => {
      setMenus(menus);
      show(loaded);
    }, error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [locale, garden, attempt]);
  const changed = (locations?.locations ?? []).filter(row => (choices.get(row.location) ?? "") !== ownChoice(row));
  const dirty = changed.length > 0;
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => onBusy(busy), [busy, onBusy]);

  if (!menus || !locations) {
    return problem
      ? <Notice tone="error"><p>{t("Could not load the menu locations.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry")}</button></Notice>
      : <p role="status" className="ps-menus-loading">{labels.listTable.loading}</p>;
  }
  const gardenName = (gardenID?: string) => gardens.find(g => g.garden_id === gardenID)?.name ?? "Main";
  const save = async () => {
    setBusy(true);
    setSaveProblem("");
    setNotice("");
    try {
      show(await assignLocations(locale, changed.map(row => ({
        location: row.location,
        expected_menu_key: ownChoice(row),
        menu_key: choices.get(row.location) ?? "",
      })), garden));
      setNotice(t("Menu locations saved."));
    } catch (error) {
      setSaveProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const used = (row: MenuLocation) => row.templates.length ? t("Shown by {templates}", {templates: row.templates.join(", ")})
    : row.declared ? t("Shown by the built-in article, archive and search pages") : t("Not used by the active theme");
  const hrefFor = (values: Record<string, string>) => deskHref(menusPath, {locale, ...(garden ? {garden} : {}), ...values});

  return <form className="ps-menus-locations" onSubmit={event => { event.preventDefault(); void save(); }}>
    {notice && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setNotice("")}><p>{notice}</p></Notice>}
    {saveProblem && <Notice tone="error"><p>{saveProblem}</p></Notice>}
    {locations.theme_unavailable && <Notice tone="warning"><p>{t("The active theme could not be read, so only primary and the saved choices are listed.")}</p></Notice>}
    <p className="ps-menus-locations-intro">{t("Choose the menu each theme location shows in this language.")}</p>
    <p className="ps-menus-muted">{locations.theme
      ? <>{t("Active theme")} <code>{locations.theme.id} {locations.theme.version}</code>. {t("Each language keeps its own choices.")}</>
      : t("No theme is active, so the built-in templates show the primary location. Each language keeps its own choices.")}</p>
    <div className="ps-menus-locations-scroll">
      <table className="ps-menus-locations-table">
        <thead><tr><th scope="col">{t("Theme location")}</th><th scope="col">{t("Assigned menu")}</th></tr></thead>
        <tbody>{locations.locations.map(row => {
          const value = choices.get(row.location) ?? "";
          const showing = value || (menus.some(menu => menu.key === row.location) ? row.location : "");
          const select = `${id}-${row.location}`;
          const hint = `${select}-hint`;
          return <tr key={row.location} className={row.declared ? undefined : "is-stale"}>
            <td><label htmlFor={select} className="ps-menus-location-key">{locationLabel(row, t("Primary menu")) ?? row.location}</label>
              {locationLabel(row, t("Primary menu")) && <>{" "}<code className="ps-menus-location-code">{row.location}</code></>}
              <span className="ps-menus-location-use">{used(row)}</span></td>
            <td><div className="ps-menus-location-pick">
              <select id={select} value={value} disabled={busy} aria-describedby={hint}
                onChange={event => setChoices(previous => new Map(previous).set(row.location, event.target.value))}>
                <option value="">
                  {row.inherited && row.menu_key
                    ? t("Inherit ({menu})", {menu: row.menu_key})
                    : t("Default: the menu with the key “{key}”", {key: row.location})}
                </option>
                {menus.map(menu => <option key={menu.key} value={menu.key}>{menuLabel(menu)}</option>)}
              </select>
              {showing && <a href={hrefFor({menu: showing})}>{t("Edit")}</a>}
              <a href={hrefFor({action: "create", location: row.location})}>{t("Use new menu")}</a>
              <span id={hint} className="ps-menus-location-hint">
                {!value && row.inherited && row.menu_key
                  ? t("Inherited from {garden} ({menu})", {garden: gardenName(row.inherited_from_garden_id), menu: row.menu_key})
                  : !showing ? t("No menu in this language has the key “{key}”, so this location shows no menu.", {key: row.location}) : ""}
                {!row.declared ? ` ${t("Kept from an earlier theme. Clear it, or keep it for a theme that shows this location.")}` : ""}
              </span>
            </div></td>
          </tr>;
        })}</tbody>
      </table>
    </div>
    <div className="ps-menus-locations-actions">
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || !dirty}>{t("Save changes")}</button>
    </div>
  </form>;
}
