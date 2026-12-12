import {useEffect, useId, useMemo, useState} from "react";
import {useMessages} from "./desk-language";
import {formatRichHTML, parseRichHTML, type RichHTMLDocument} from "./rich-html";
import {RichHTMLVisualEditor} from "./rich-editor";
import {CodeField} from "./code-field";
import {writeClassicDocument, type ClassicDocument} from "./classic-document";
import {defineMessages} from "./desk-language-packs";
import type {ClassicImageViews} from "./classic-image-views";

export const classicBodyMessages = defineMessages("classic-body", [
  "Visual",
  "Code",
  "Article body",
  "Body editing mode",
  "Body HTML",
  "This HTML cannot be preserved as native content. Keep editing the code or revert these code changes.",
  "Revert code changes",
  "Words: {count}",
]);

export function ClassicBody({model, value, locale, disabled, makeID, change, onSourceDirty, blocked = false, imageViews}: {
  model:ClassicDocument; value:string; locale:string; disabled:boolean; blocked?:boolean; makeID:()=>string;
  change:(blocks:Record<string,unknown>[],listIDs:string[])=>string; onSourceDirty:(dirty:boolean)=>void;
  /** Images between the text blocks: the editor announces them here, the caller renders their tools. */
  imageViews?:ClassicImageViews;
}) {
  const t = useMessages(classicBodyMessages);
  const problemID = useId();
  const [mode,setMode] = useState<"visual"|"code">("visual");
  const [edit,setEdit] = useState<{body:string; content:string; source:string; document:RichHTMLDocument; invalid:boolean}>();
  const content = JSON.stringify(model.document);
  const current = edit?.invalid || edit?.body === value || edit?.content === content ? edit : undefined;
  const document = current?.document ?? model.document;
  const source = current?.source ?? formatRichHTML(document);
  const invalid = !!current?.invalid;
  useEffect(() => {onSourceDirty(invalid);},[invalid,onSourceDirty]);
  const words = useMemo(() => {
    const text = (value:unknown):string => {
      if (!value || typeof value !== "object") return "";
      const node=value as {type?:string;text?:string;content?:unknown[]};
      if (node.type === "hardBreak") return "\n";
      return node.text ?? node.content?.map(text).join(node.type === "paragraph" || node.type === "heading" ? "" : " ") ?? "";
    };
    return (text(document).match(/[\p{L}\p{N}]+(?:['’][\p{L}\p{N}]+)*/gu) ?? []).length;
  },[document]);
  const apply = (next:RichHTMLDocument, html:string) => {
    const native = blocked ? undefined : writeClassicDocument(next,model,makeID);
    if (!native) {
      setEdit({body:value, content, source:html, document, invalid:true});
      setMode("code");
      onSourceDirty(true);
      return;
    }
    const body = change(native.blocks,native.listIDs);
    setEdit({body, content:JSON.stringify(next), source:html, document:next, invalid:false});
  };
  return <section className="ps-classic-body">
    <div className="ps-classic-tabs" role="group" aria-label={t("Body editing mode")}>
      <button type="button" className="btn btn-sm" aria-pressed={mode === "visual"} disabled={invalid} onClick={()=>setMode("visual")}>{t("Visual")}</button>
      <button type="button" className="btn btn-sm" aria-pressed={mode === "code"} onClick={()=>setMode("code")}>{t("Code")}</button>
    </div>
    {mode === "visual"
      ? <RichHTMLVisualEditor persistent compactStructure label={t("Article body")} locale={locale} value={document} readOnly={disabled} imageViews={imageViews}
          onChange={next=>apply(next,formatRichHTML(next))}/>
      : <>
        <CodeField label={t("Body HTML")} value={source} locale={locale} disabled={disabled}
          problem={invalid ? t("This HTML cannot be preserved as native content. Keep editing the code or revert these code changes.") : ""}
          describedBy={invalid ? problemID : undefined} onChange={html=>{
            const next = parseRichHTML(html,{images:true});
            if (next) apply(next,html);
            else {setEdit({body:value,content,source:html,document,invalid:true});onSourceDirty(true);}
          }}/>
        {invalid && <p id={problemID} className="ps-notice" role="alert">{t("This HTML cannot be preserved as native content. Keep editing the code or revert these code changes.")}</p>}
        {invalid && <button type="button" className="ps-quiet" onClick={()=>{setEdit(undefined);onSourceDirty(false);}}>{t("Revert code changes")}</button>}
      </>}
    {/* An empty body is optional (a type's fields may carry the text), so it shows no "0 words". */}
    <div className="ps-classic-status" role="status">{words > 0 ? t("Words: {count}").replace("{count}",String(words)) : ""}</div>
  </section>;
}
