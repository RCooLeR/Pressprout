import {useEffect, useId, useRef, useState} from "react";
import type {ReactNode} from "react";
import {api} from "./api";
import type {ThemeRelease} from "./api";
import {useMessages} from "./desk-language";
import {ThemeReleaseIdentity} from "./theme-release-browser";
import {VisualPartsEditor, visualPartsPayload, visualPartsValid} from "./theme-design-parts";
import type {PartLocale, VisualParts} from "./theme-design-parts";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages({
  "Visual theme editor":"Візуальний редактор теми",
  "Accent color":"Колір акценту",
  "Surface color":"Колір тла",
  "Text color":"Колір тексту",
  "Content width":"Ширина вмісту",
  "Reading":"Для читання",
  "Wide":"Широка",
  "Typeface":"Шрифт",
  "Sans serif":"Без зарубок",
  "Serif":"Із зарубками",
  "Site header":"Шапка сайту",
  "Title and tagline":"Назва й слоган",
  "Title only":"Лише назва",
  "Hidden":"Прихована",
  "Example page":"Зразок сторінки",
  "Example template":"Шаблон зразка",
  "Article template":"Шаблон статті",
  "Archive template":"Шаблон архіву",
  "Shared header part":"Спільна частина шапки",
  "Breadcrumbs":"Навігаційний шлях",
  "Title":"Заголовок",
  "Reading time":"Час читання",
  "Featured image":"Зображення статті",
  "Article body":"Текст статті",
  "Discussion":"Обговорення",
  "Translations":"Переклади",
  "Search":"Пошук",
  "Results":"Результати",
  "Pagination":"Навігація сторінками",
  "Site identity":"Назва й слоган сайту",
  "Navigation":"Навігація",
  "Move {block} up":"Перемістити вище: {block}",
  "Move {block} down":"Перемістити нижче: {block}",
  "Move up":"Вище",
  "Move down":"Нижче",
  "{block} moved to position {position}.":"«{block}» переміщено на позицію {position}.",
  "Home":"Головна",
  "About":"Про сайт",
  "3 minute read":"3 хвилини читання",
  "Older articles":"Попередні статті",
  "Field Journal":"Польовий журнал",
  "Notes from the garden":"Нотатки із саду",
  "An early start":"Ранній початок",
  "The first seeds went in as the sun came up.":"Перше насіння посіяли на світанку.",
  "Read the journal":"Читати журнал",
  "Loading the visual design…":"Завантаження візуального оформлення…",
  "Could not load the visual design.":"Не вдалося завантажити візуальне оформлення.",
  "Retry loading":"Повторити завантаження",
  "Save a version for preview":"Зберегти версію для попереднього перегляду",
  "Saving the design…":"Збереження оформлення…",
  "Could not save the visual design.":"Не вдалося зберегти візуальне оформлення.",
  "Saved design version":"Збережена версія оформлення",
  "Choose the saved release in an article’s theme preview to see it with real content.":"Виберіть збережений випуск у попередньому перегляді теми статті, щоб побачити його зі справжнім вмістом.",
  "Review activation of saved design":"Переглянути активацію збереженого оформлення",
} as const, {pl: {
  "Navigation": "Nawigacja",
  "Search": "Szukaj",
  "Title": "Tytuł",
  "Featured image": "Obraz wyróżniający",
  "Article body": "Treść artykułu",
}});

type Design = {
  accent:string;
  surface:string;
  text:string;
  width:"reading" | "wide";
  font:"sans" | "serif";
  header:"title-tagline" | "title" | "hidden";
  templates?:Partial<Record<TemplateName,BlockName[]>>;
  parts?:VisualParts;
};
const blockLabels = {
  breadcrumbs:"Breadcrumbs",title:"Title","reading-time":"Reading time","featured-image":"Featured image",
  body:"Article body",discussion:"Discussion",translations:"Translations",search:"Search",
  results:"Results",pagination:"Pagination",identity:"Site identity",navigation:"Navigation",
} as const;
type BlockName = keyof typeof blockLabels;
const templates = {
  article:{label:"Article template",blocks:["breadcrumbs","title","reading-time","featured-image","body","discussion"]},
  archive:{label:"Archive template",blocks:["title","translations","search","results","pagination"]},
  header:{label:"Shared header part",blocks:["identity","navigation"]},
} as const satisfies Record<string,{label:keyof typeof messages;blocks:readonly BlockName[]}>;
type TemplateName = keyof typeof templates;
const templateNames = Object.keys(templates) as TemplateName[];
const order = (design:Design, template:TemplateName):readonly BlockName[] =>
  design.templates?.[template] ?? templates[template].blocks;
const sameOrder = (a:readonly BlockName[],b:readonly BlockName[]) => a.length === b.length && a.every((block,index)=>block === b[index]);
function designChanged(draft:Design, baseline:Design) {
  return draft.accent !== baseline.accent || draft.surface !== baseline.surface || draft.text !== baseline.text ||
    draft.font !== baseline.font || draft.width !== baseline.width || draft.header !== baseline.header ||
    templateNames.some(template=>!sameOrder(order(draft,template),order(baseline,template))) ||
    JSON.stringify(visualPartsPayload(draft.parts)) !== JSON.stringify(visualPartsPayload(baseline.parts));
}
type DesignReceipt = {design:Design; release?:ThemeRelease};
const colors = [["accent","Accent color"],["surface","Surface color"],["text","Text color"]] as const;
const path = "/themes/design";

export function ThemeDesign({disabled, active, editing, onBusy, onSaved, review}: {
  disabled:boolean;
  active:ThemeRelease | null | undefined;
  editing?:ThemeRelease;
  onBusy:(busy:boolean)=>void;
  onSaved:()=>void;
  review:(release:ThemeRelease)=>void;
}) {
  const t = useMessages(messages);
  const heading = useId();
  const exampleHeading = useId();
  const [receipt,setReceipt] = useState<DesignReceipt>();
  const [draft,setDraft] = useState<Design>();
  const [attempt,setAttempt] = useState(0);
  const [problem,setProblem] = useState<"load" | "save">();
  const [saving,setSaving] = useState(false);
  const [example,setExample] = useState<"article" | "archive">("article");
  const [partLocale,setPartLocale] = useState<PartLocale>("en");
  const mutation = useRef<AbortController>(null);
  const section = useRef<HTMLElement>(null);
  const dirty = draft && receipt && designChanged(draft,receipt.design);

  useEffect(() => {
    const controller = new AbortController();
    setReceipt(undefined);
    setDraft(undefined);
    setProblem(undefined);
    const query = editing ? "?" + new URLSearchParams({id:editing.id,version:editing.version,digest:editing.digest}) : "";
    if (editing) section.current?.focus();
    void api<DesignReceipt>(path+query,"GET",undefined,undefined,controller.signal).then(value=>{
      if (!controller.signal.aborted) {
        setReceipt(value);
        setDraft(value.design);
      }
    }).catch(()=>{
      if (!controller.signal.aborted) setProblem("load");
    });
    return ()=>controller.abort();
  },[attempt,editing]);
  useEffect(()=>()=>mutation.current?.abort(),[]);

  function update<K extends keyof Design>(key:K, value:Design[K]) {
    setDraft(previous=>previous && {...previous,[key]:value});
  }

  function setOrder(template:TemplateName, blocks:BlockName[]) {
    if (template !== "header") setExample(template);
    setDraft(previous=>{
      if (!previous) return previous;
      const next = {...previous.templates};
      if (sameOrder(blocks,templates[template].blocks)) delete next[template];
      else next[template] = blocks;
      if (Object.keys(next).length) return {...previous,templates:next};
      const design = {...previous};
      delete design.templates;
      return design;
    });
  }

  async function save() {
    if (!draft || !visualPartsValid(draft.parts) || disabled || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    setSaving(true);
    setProblem(undefined);
    onBusy(true);
    try {
      const saved = await api<DesignReceipt>(path,"POST",{design:{...draft,parts:visualPartsPayload(draft.parts)}},undefined,controller.signal);
      if (controller.signal.aborted) return;
      setReceipt(saved);
      setDraft(saved.design);
      onSaved();
    } catch {
      if (!controller.signal.aborted) setProblem("save");
    } finally {
      mutation.current = null;
      if (!controller.signal.aborted) {
        setSaving(false);
        onBusy(false);
      }
    }
  }

  const release = receipt?.release;
  const live = !!release && release.id === active?.id && release.version === active.version && release.digest === active.digest;
  return <section className="ps-panel ps-theme-design" aria-labelledby={heading} ref={section} tabIndex={-1}>
    <h2 id={heading}>{t("Visual theme editor")}</h2>
    {problem && <p role="alert">{t(problem === "load" ? "Could not load the visual design." : "Could not save the visual design.")}</p>}
    {!draft && !problem && <p role="status">{t("Loading the visual design…")}</p>}
    {problem === "load" && <button type="button" disabled={disabled} onClick={()=>setAttempt(value=>value+1)}>{t("Retry loading")}</button>}
    {draft && <div className="ps-theme-design-layout">
      <form onSubmit={event=>{event.preventDefault();void save();}}>
        <fieldset disabled={disabled || saving}>
          {colors.map(([key,label])=><label key={key}>{t(label)}
            <input type="color" value={draft[key]} onChange={event=>update(key,event.target.value)}/>
          </label>)}
          <label>{t("Content width")}
            <select aria-label={t("Content width")} value={draft.width} onChange={event=>update("width",event.target.value === "wide" ? "wide" : "reading")}>
              <option value="reading">{t("Reading")}</option>
              <option value="wide">{t("Wide")}</option>
            </select>
          </label>
          <label>{t("Typeface")}
            <select aria-label={t("Typeface")} value={draft.font} onChange={event=>update("font",event.target.value === "serif" ? "serif" : "sans")}>
              <option value="sans">{t("Sans serif")}</option>
              <option value="serif">{t("Serif")}</option>
            </select>
          </label>
          <label>{t("Site header")}
            <select aria-label={t("Site header")} value={draft.header} onChange={event=>update("header",event.target.value as Design["header"])}>
              <option value="title-tagline">{t("Title and tagline")}</option>
              <option value="title">{t("Title only")}</option>
              <option value="hidden">{t("Hidden")}</option>
            </select>
          </label>
          {templateNames.map(template=><TemplateOrder key={template} template={template} blocks={order(draft,template)}
            onChange={blocks=>setOrder(template,blocks)}/>)}
          <VisualPartsEditor parts={draft.parts} locale={partLocale} setLocale={setPartLocale} change={parts=>update("parts",parts)}/>
          <button type="submit" className="ps-primary" disabled={!!release && !dirty || !visualPartsValid(draft.parts)}>{t("Save a version for preview")}</button>
        </fieldset>
      </form>
      <section aria-labelledby={exampleHeading}>
        <h3 id={exampleHeading}>{t("Example page")}</h3>
        <label>{t("Example template")}
          <select aria-label={t("Example template")} value={example} onChange={event=>setExample(event.target.value === "archive" ? "archive" : "article")}>
            <option value="article">{t("Article template")}</option>
            <option value="archive">{t("Archive template")}</option>
          </select>
        </label>
        <DesignExample draft={draft} example={example} partLocale={partLocale}/>
      </section>
    </div>}
    {saving && <p role="status">{t("Saving the design…")}</p>}
    {release && <div className="ps-theme-saved-design">
      <h3>{t("Saved design version")}</h3>
      <ThemeReleaseIdentity release={release}/>
      <p>{t("Choose the saved release in an article’s theme preview to see it with real content.")}</p>
      <button type="button" disabled={disabled || saving || live} onClick={()=>review(release)}>{t("Review activation of saved design")}</button>
    </div>}
  </section>;
}

function TemplateOrder({template,blocks,onChange}: {template:TemplateName;blocks:readonly BlockName[];onChange:(blocks:BlockName[])=>void}) {
  const t = useMessages(messages);
  const heading = useId();
  const [announcement,setAnnouncement] = useState("");
  function move(index:number, direction:-1 | 1) {
    const position = index+direction;
    if (position < 0 || position >= blocks.length) return;
    const next = [...blocks];
    const block = next[index];
    [next[index],next[position]] = [next[position],block];
    onChange(next);
    setAnnouncement(t("{block} moved to position {position}.",{block:t(blockLabels[block]),position:String(position+1)}));
  }
  return <details className="ps-theme-template-order" aria-labelledby={heading}>
    <summary id={heading}>{t(templates[template].label)}</summary>
    <ol>{blocks.map((block,index)=><li key={block}>
      <span>{t(blockLabels[block])}</span>
      <div>
        <button type="button" aria-label={t("Move {block} up",{block:t(blockLabels[block])})} aria-disabled={index === 0}
          onClick={()=>move(index,-1)}>{t("Move up")}</button>
        <button type="button" aria-label={t("Move {block} down",{block:t(blockLabels[block])})} aria-disabled={index === blocks.length-1}
          onClick={()=>move(index,1)}>{t("Move down")}</button>
      </div>
    </li>)}</ol>
    <p role="status" className="ps-theme-order-status">{announcement}</p>
  </details>;
}

function DesignExample({draft,example,partLocale}: {draft:Design;example:"article" | "archive";partLocale:PartLocale}) {
  const t = useMessages(messages);
  const accent = {color:draft.accent};
  const headerCopy = draft.parts?.header_copy?.[partLocale]?.trim();
  const footerCopy = draft.parts?.footer_copy?.[partLocale]?.trim();
  const footerMenu = draft.parts?.menu?.placement === "footer";
  const blocks:Record<BlockName,ReactNode> = {
    identity:(draft.header !== "hidden" || !!headerCopy) && <>
      {draft.header !== "hidden" && <strong>{t("Field Journal")}</strong>}
      {draft.header === "title-tagline" && <p>{t("Notes from the garden")}</p>}
      {headerCopy && <p lang={partLocale}>{headerCopy}</p>}
    </>,
    navigation:<p style={accent}>{t("Home")} · {t("About")}</p>,
    breadcrumbs:<small style={accent}>{t("Home")} › {t("Read the journal")}</small>,
    title:<h4>{t(example === "article" ? "An early start" : "Field Journal")}</h4>,
    "reading-time":<small>{t("3 minute read")}</small>,
    "featured-image":<p className="ps-theme-example-image" style={{borderColor:draft.accent}}>{t("Featured image")}</p>,
    body:<p>{t("The first seeds went in as the sun came up.")}</p>,
    discussion:<strong>{t("Discussion")}</strong>,
    translations:<p style={accent}>English · Українська</p>,
    search:<p style={accent}>{t("Search")}</p>,
    results:<p>{t("An early start")}</p>,
    pagination:<p style={accent}>{t("Older articles")} →</p>,
  };
  const render = (block:BlockName) => blocks[block] && <div data-example-block={block} key={block}>{blocks[block]}</div>;
  return <div className="ps-theme-example" data-width={draft.width}
    style={{backgroundColor:draft.surface,color:draft.text,fontFamily:draft.font === "serif" ? "Georgia, serif" : "system-ui, sans-serif"}}>
    <header style={{borderColor:draft.accent}}>{order(draft,"header").filter(block=>!footerMenu || block !== "navigation").map(render)}</header>
    <div data-example-template={example}>{order(draft,example).map(render)}</div>
    {(footerCopy || footerMenu) && <footer>
      {footerCopy && <p lang={partLocale}>{footerCopy}</p>}
      {footerMenu && render("navigation")}
    </footer>}
  </div>;
}
