import {useEffect, useState} from "react";
import {api} from "./api";
import {useMessages} from "./desk-language";

const messages = {
  "Shared site parts":"Спільні частини сайту",
  "Part language":"Мова частин сайту",
  "English":"Англійська",
  "Ukrainian":"Українська",
  "Header message":"Текст шапки",
  "Footer note":"Текст підвалу",
  "Use one line of up to 200 characters.":"Використайте один рядок довжиною до 200 символів.",
  "Managed menu":"Кероване меню",
  "Primary menu (default)":"Основне меню (типове)",
  "Menu placement":"Розміщення меню",
  "Site header":"Шапка сайту",
  "Site footer":"Підвал сайту",
  "The menu key is shared. Each edition uses the menu saved in its own language.":"Ключ меню спільний. Кожна мовна версія використовує меню, збережене для її мови.",
  "Loading saved menus…":"Завантаження збережених меню…",
  "Could not load saved menus.":"Не вдалося завантажити збережені меню.",
  "More menus":"Показати більше меню",
  "Retry loading menus":"Повторити завантаження меню",
} as const;

export type PartLocale = "en" | "uk";
type PartCopy = Partial<Record<PartLocale,string>>;
export type VisualParts = {
  header_copy?:PartCopy;
  footer_copy?:PartCopy;
  menu?:{key:string;placement:"header" | "footer"};
};

const copyFields = [["header_copy","Header message"],["footer_copy","Footer note"]] as const;
const defaultMenu = {key:"primary",placement:"header"} as const;
const partLocales:PartLocale[] = ["en","uk"];
const validCopy = (copy:string) => Array.from(copy).length <= 200 && !/[\p{Cc}\p{Cs}\u2028\u2029]/u.test(copy);
export function visualPartsValid(parts?:VisualParts) {
  return copyFields.every(([field])=>partLocales.every(locale=>validCopy(parts?.[field]?.[locale] ?? "")));
}

export function visualPartsPayload(parts?:VisualParts):VisualParts | undefined {
  const result:VisualParts = {};
  for (const [field] of copyFields) {
    const copy:PartCopy = {};
    for (const locale of partLocales) {
      const text = parts?.[field]?.[locale]?.trim();
      if (text) copy[locale] = text;
    }
    if (Object.keys(copy).length) result[field] = copy;
  }
  if (parts?.menu && (parts.menu.key !== "primary" || parts.menu.placement !== "header")) result.menu = parts.menu;
  return Object.keys(result).length ? result : undefined;
}

export function VisualPartsEditor({parts,locale,setLocale,change}:{
  parts?:VisualParts;
  locale:PartLocale;
  setLocale:(locale:PartLocale)=>void;
  change:(parts:VisualParts)=>void;
}) {
  const t = useMessages(messages);
  const [open,setOpen] = useState(false);
  const [menus,setMenus] = useState<{locale:PartLocale;keys:string[];next?:string}>();
  const [request,setRequest] = useState({after:""});
  const [loading,setLoading] = useState(false);
  const [problem,setProblem] = useState(false);
  const menu = parts?.menu ?? defaultMenu;
  useEffect(()=>{
    if (!open) return;
    const controller = new AbortController();
    const query = new URLSearchParams({limit:"25"});
    if (request.after) query.set("after",request.after);
    setLoading(true);
    setProblem(false);
    void api<{items:{key:string}[] | null;next?:string}>(`/themes/design/menus/${locale}?${query}`,"GET",undefined,undefined,controller.signal)
      .then(data=>{
        if (controller.signal.aborted) return;
        const keys = (data.items ?? []).map(menu=>menu.key);
        setMenus(previous=>({locale,keys:request.after && previous?.locale === locale ?
          [...new Set([...previous.keys,...keys])] : keys,next:data.next}));
      })
      .catch(()=>{if (!controller.signal.aborted) setProblem(true);})
      .finally(()=>{if (!controller.signal.aborted) setLoading(false);});
    return ()=>controller.abort();
  },[locale,open,request]);

  const loaded = menus?.locale === locale ? menus : undefined;
  const keys = [...new Set(["primary",...loaded?.keys ?? [],menu.key])];
  return <details onToggle={event=>{
    const visible = event.currentTarget.open;
    setOpen(visible);
    if (visible) setRequest({after:""});
  }}>
    <summary>{t("Shared site parts")}</summary>
    <label>{t("Part language")}
      <select aria-label={t("Part language")} value={locale} onChange={event=>{
        setRequest({after:""});
        setLocale(event.target.value === "uk" ? "uk" : "en");
      }}>
        <option value="en">{t("English")}</option>
        <option value="uk">{t("Ukrainian")}</option>
      </select>
    </label>
    {copyFields.map(([key,label])=>{
      const value = parts?.[key]?.[locale] ?? "";
      return <div key={key}>
        <label>{t(label)}
          <input type="text" lang={locale} value={value} aria-invalid={!validCopy(value)}
            onChange={event=>change({...parts,[key]:{...parts?.[key],[locale]:event.target.value}})}/>
        </label>
        {!validCopy(value) && <p role="status">{t("Use one line of up to 200 characters.")}</p>}
      </div>;
    })}
    <label>{t("Managed menu")}
      <select aria-label={t("Managed menu")} value={menu.key} onChange={event=>change({...parts,menu:{...menu,key:event.target.value}})}>
        {keys.map(key=><option key={key} value={key}>{key === "primary" ? t("Primary menu (default)") : key}</option>)}
      </select>
    </label>
    <p>{t("The menu key is shared. Each edition uses the menu saved in its own language.")}</p>
    {loading && <p role="status">{t("Loading saved menus…")}</p>}
    {problem && <>
      <p role="alert">{t("Could not load saved menus.")}</p>
      <button type="button" onClick={()=>setRequest({...request})}>{t("Retry loading menus")}</button>
    </>}
    {loaded?.next && !problem && <button type="button" disabled={loading}
      onClick={()=>setRequest({after:loaded.next!})}>{t("More menus")}</button>}
    <label>{t("Menu placement")}
      <select aria-label={t("Menu placement")} value={menu.placement}
        onChange={event=>change({...parts,menu:{...menu,placement:event.target.value === "footer" ? "footer" : "header"}})}>
        <option value="header">{t("Site header")}</option>
        <option value="footer">{t("Site footer")}</option>
      </select>
    </label>
  </details>;
}
