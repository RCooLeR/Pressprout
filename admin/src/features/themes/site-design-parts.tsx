// Shared site parts of the visual design: header and footer copy per edition language and the
// managed menu with its placement. Menu keys come from the saved menus of the chosen language.
import {useEffect, useId, useState} from "react";
import {api} from "../../api";
import {useMessages} from "../../desk-language";
import {languageName} from "../../desk-language-packs";
import {themesMessages} from "./themes-messages";

/** A BCP 47 tag of one of the site's languages. */
export type PartLocale = string;
type PartCopy = Partial<Record<PartLocale, string>>;
export type VisualParts = {
  header_copy?: PartCopy;
  footer_copy?: PartCopy;
  menu?: {key: string; placement: "header" | "footer"};
};

const copyFields = [["header_copy", "Header message"], ["footer_copy", "Footer note"]] as const;
const defaultMenu = {key: "primary", placement: "header"} as const;
/** The languages copy can be written in: English (the default copy), the site's languages and any already used. */
export function partLocales(siteLanguages: readonly string[] = [], parts?: VisualParts): PartLocale[] {
  const used = copyFields.flatMap(([field]) => Object.keys(parts?.[field] ?? {}));
  return [...new Set(["en", ...siteLanguages, ...used])];
}
const validCopy = (copy: string) => Array.from(copy).length <= 200 && !/[\p{Cc}\p{Cs}\u{2028}\u{2029}]/u.test(copy);

export function visualPartsValid(parts?: VisualParts) {
  return copyFields.every(([field]) => Object.values(parts?.[field] ?? {}).every(copy => validCopy(copy ?? "")));
}

export function visualPartsPayload(parts?: VisualParts): VisualParts | undefined {
  const result: VisualParts = {};
  for (const [field] of copyFields) {
    const copy: PartCopy = {};
    for (const locale of Object.keys(parts?.[field] ?? {})) {
      const text = parts?.[field]?.[locale]?.trim();
      if (text) copy[locale] = text;
    }
    if (Object.keys(copy).length) result[field] = copy;
  }
  if (parts?.menu && (parts.menu.key !== "primary" || parts.menu.placement !== "header")) result.menu = parts.menu;
  return Object.keys(result).length ? result : undefined;
}

export function VisualPartsEditor({parts, locale, setLocale, change, languages, gardenKey}: {
  parts?: VisualParts;
  locale: PartLocale;
  setLocale: (locale: PartLocale) => void;
  change: (parts: VisualParts) => void;
  /** The site's languages (Reading settings). */
  languages?: readonly string[];
  gardenKey?: string;
}) {
  const t = useMessages(themesMessages);
  const id = useId();
  const [open, setOpen] = useState(false);
  const [menus, setMenus] = useState<{locale: PartLocale; keys: string[]; next?: string}>();
  const [request, setRequest] = useState({after: ""});
  const [loading, setLoading] = useState(false);
  const [problem, setProblem] = useState(false);
  const menu = parts?.menu ?? defaultMenu;
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const query = new URLSearchParams({limit: "25"});
    if (request.after) query.set("after", request.after);
    if (gardenKey && gardenKey !== "all") query.set("garden", gardenKey);
    setLoading(true);
    setProblem(false);
    void api<{items: {key: string}[] | null; next?: string}>(`/themes/design/menus/${locale}?${query}`, "GET", undefined, undefined, controller.signal)
      .then(data => {
        if (controller.signal.aborted) return;
        const keys = (data.items ?? []).map(item => item.key);
        setMenus(previous => ({locale, keys: request.after && previous?.locale === locale ? [...new Set([...previous.keys, ...keys])] : keys, next: data.next}));
      })
      .catch(() => { if (!controller.signal.aborted) setProblem(true); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [locale, open, request, gardenKey]);

  const loaded = menus?.locale === locale ? menus : undefined;
  const keys = [...new Set(["primary", ...loaded?.keys ?? [], menu.key])];
  return <details className="ps-site-design-section" onToggle={event => {
    const visible = event.currentTarget.open;
    setOpen(visible);
    if (visible) setRequest({after: ""});
  }}>
    <summary>{t("Shared site parts")}</summary>
    <div className="ps-site-design-fields">
      <label className="ps-site-design-field">{t("Part language")}
        <select aria-label={t("Part language")} value={locale} onChange={event => { setRequest({after: ""}); setLocale(event.target.value); }}>
          {partLocales(languages, parts).map(tag => <option key={tag} value={tag} lang={tag}>{languageName(tag)}</option>)}
        </select>
      </label>
      {copyFields.map(([key, label]) => {
        const value = parts?.[key]?.[locale] ?? "";
        const problemID = `${id}-${key}`;
        return <div key={key} className="ps-site-design-field">
          <label htmlFor={`${id}-${key}-input`}>{t(label)}</label>
          <input id={`${id}-${key}-input`} type="text" lang={locale} value={value} aria-invalid={!validCopy(value)}
            aria-describedby={validCopy(value) ? undefined : problemID}
            onChange={event => change({...parts, [key]: {...parts?.[key], [locale]: event.target.value}})}/>
          {!validCopy(value) && <p id={problemID} role="status" className="ps-site-design-problem">{t("Use one line of up to 200 characters.")}</p>}
        </div>;
      })}
      <label className="ps-site-design-field">{t("Managed menu")}
        <select aria-label={t("Managed menu")} value={menu.key} onChange={event => change({...parts, menu: {...menu, key: event.target.value}})}>
          {keys.map(key => <option key={key} value={key}>{key === "primary" ? t("Primary menu (default)") : key}</option>)}
        </select>
      </label>
      <p className="ps-theme-muted">{t("The menu key is shared. Each edition uses the menu saved in its own language.")}</p>
      {loading && <p role="status">{t("Loading saved menus…")}</p>}
      {problem && <p role="alert">{t("Could not load saved menus.")}{" "}
        <button type="button" className="rc-button" onClick={() => setRequest({...request})}>{t("Retry loading menus")}</button></p>}
      {loaded?.next && !problem && <button type="button" className="rc-button" disabled={loading}
        onClick={() => setRequest({after: loaded.next!})}>{t("More menus")}</button>}
      <label className="ps-site-design-field">{t("Menu placement")}
        <select aria-label={t("Menu placement")} value={menu.placement} onChange={event => change({...parts, menu: {...menu, placement: event.target.value === "footer" ? "footer" : "header"}})}>
          <option value="header">{t("Site header")}</option>
          <option value="footer">{t("Site footer")}</option>
        </select>
      </label>
    </div>
  </details>;
}
