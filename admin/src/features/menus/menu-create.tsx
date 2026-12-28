import {useEffect, useId, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import type {ContentType} from "../../api";
import {APIError, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {locationLabel, menuLabel} from "./menus-addresses";
import {MenuSources} from "./menu-sources";
import {nameProblem, suggestMenuKey, validMenuKey} from "./menu-items";
import {saveMenu} from "./menus-api";
import type {MenuLocations, MenuSummary} from "./menus-api";
import {menusMessages} from "./menus-messages";

// The new-menu form in the editor's place: name, permanent key and display locations. The
// add-items column stays disabled until the menu exists, as in WordPress.

export function MenuCreate({garden = "", locale, menus, locations, types, preselected, cancelHref, onDirty, onBusy, onCreated}: {
  garden?: string;
  locale: string;
  menus: readonly MenuSummary[];
  locations: MenuLocations;
  types: readonly ContentType[];
  preselected: string;
  cancelHref: string;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  onCreated: (key: string, chosen: ReadonlySet<string>, message: string) => void;
}) {
  const t = useMessages(menusMessages);
  const id = useId();
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const [keyEdited, setKeyEdited] = useState(false);
  const [chosen, setChosen] = useState<ReadonlySet<string>>(() => new Set(locations.locations.some(row => row.location === preselected) ? [preselected] : []));
  const [busy, setBusy] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [problem, setProblem] = useState("");
  const effectiveKey = keyEdited ? key : suggestMenuKey(name);
  const dirty = name !== "" || keyEdited;
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => onBusy(busy), [busy, onBusy]);

  const nameError = !name.trim() ? t("Enter a menu name.") : nameProblem(name) ? t(nameProblem(name) as "Enter a plain-text name on one line.") : "";
  const keyError = !validMenuKey(effectiveKey) ? t("Use lowercase letters, digits and single hyphens, starting with a letter (at most 48).")
    : menus.some(menu => menu.key === effectiveKey) ? t("A menu with this key already exists in this language.") : "";
  const declared = locations.locations.filter(row => row.declared);

  const create = async () => {
    setSubmitted(true);
    setProblem("");
    if (nameError || keyError) {
      document.getElementById(nameError ? `${id}-name` : `${id}-key`)?.focus();
      return;
    }
    setBusy(true);
    try {
      await saveMenu(locale, effectiveKey, 0, [], name.trim(), garden);
      onDirty(false);
      onCreated(effectiveKey, chosen, t("Menu “{name}” created. Add items from the column on the left.", {name: name.trim()}));
    } catch (error) {
      setProblem(error instanceof APIError && error.status === 412 ? t("A menu with this key already exists in this language.") : errorText(error));
    } finally {
      setBusy(false);
    }
  };

  return <div className="ps-menus-columns">
    <MenuSources garden={garden} locale={locale} types={types} disabled capacity={0} onAdd={() => undefined}/>
    <form className="ps-menus-editor" aria-labelledby={`${id}-heading`} onSubmit={event => { event.preventDefault(); void create(); }}>
      <div className="ps-menus-editor-bar">
        <h2 id={`${id}-heading`} className="ps-menus-editor-title">{t("Create a new menu")}</h2>
      </div>
      <div className="ps-menus-editor-body ps-menus-create">
        {problem && <Notice tone="error" inline><p>{problem}</p></Notice>}
        <div className="ps-menus-field">
          <label htmlFor={`${id}-name`}>{t("Menu name")}</label>
          <input id={`${id}-name`} className="form-control" value={name} maxLength={200} autoFocus
            aria-invalid={submitted && !!nameError} aria-describedby={submitted && nameError ? `${id}-name-error` : undefined}
            onChange={event => setName(event.target.value)}/>
          {submitted && nameError && <p id={`${id}-name-error`} className="ps-menus-error">{nameError}</p>}
        </div>
        <div className="ps-menus-field">
          <label htmlFor={`${id}-key`}>{t("Menu key")}</label>
          <p id={`${id}-key-help`} className="ps-menus-help">{t("Lowercase letters, digits and hyphens. It cannot change later: themes and locations use it.")}</p>
          <input id={`${id}-key`} className="form-control ps-menus-key-input" value={effectiveKey} maxLength={48} spellCheck={false} autoCapitalize="off"
            aria-invalid={submitted && !!keyError} aria-describedby={`${id}-key-help${submitted && keyError ? ` ${id}-key-error` : ""}`}
            onChange={event => { setKey(event.target.value); setKeyEdited(true); }}/>
          {submitted && keyError && <p id={`${id}-key-error`} className="ps-menus-error">{keyError}</p>}
        </div>
        {declared.length > 0 && <fieldset className="ps-menus-field ps-menus-display">
          <legend>{t("Display location")}</legend>
          <p className="ps-menus-help">{t("Selected locations will change when you save this menu with items.")}</p>
          {declared.map(row => {
            const showing = row.menu_key || (menus.some(menu => menu.key === row.location) ? row.location : "");
            const current = menus.find(menu => menu.key === showing);
            return <label key={row.location} className="ps-menus-check">
              <input type="checkbox" className="form-check-input" checked={chosen.has(row.location)} onChange={event => setChosen(previous => {
                const next = new Set(previous);
                if (event.target.checked) next.add(row.location); else next.delete(row.location);
                return next;
              })}/>
              <span>{locationLabel(row, t("Primary menu")) ?? row.location}
                {locationLabel(row, t("Primary menu")) && <>{" "}<code className="ps-menus-location-code">{row.location}</code></>}
                {current && <span className="ps-menus-muted"> {t("(currently set to: {menu})", {menu: menuLabel(current)})}</span>}</span>
            </label>;
          })}
        </fieldset>}
      </div>
      <div className="ps-menus-editor-foot">
        {cancelHref ? <a href={cancelHref}>{t("Cancel")}</a> : <span/>}
        <button type="submit" className="rc-button rc-button-primary" disabled={busy}>{t("Create menu")}</button>
      </div>
    </form>
  </div>;
}
