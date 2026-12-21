import {useId, useImperativeHandle, useMemo, useRef, useState} from "react";
import type {DragEvent, Ref} from "react";
import {blockMessages} from "../../block-messages";
import {useMessages} from "../../desk-language";
import {DeskIcon} from "../../desk-icons";
import {blockEditorMessages} from "../editor/blocks/block-editor-messages";
import {BlockIcon} from "../editor/blocks/block-icons";
import {placeholder} from "./labels";
import {blockLimit, blockTypes, designText, newBlock, readDesign, writeDesign} from "./mail-design";
import type {Block, BlockType, Design} from "./mail-design";
import {mailMessages} from "./mail-messages";
import {ConfirmButton} from "./ui/parts";

export interface DesignerHandle {insert: (variable: string) => void}

function Color({label, value, change}: {label: string; value: string; change: (value: string) => void}) {
  return <label className="ps-mail-color"><input type="color" value={value} onChange={event => change(event.target.value)}/>{label}</label>;
}

function Settings({block, change, links}: {block: Block; change: (next: Block) => void; links: string[]}) {
  const t = useMessages(mailMessages);
  const fields = useMessages(blockMessages);
  const {tag, attrs} = block;
  const attr = (name: string, value: string) => change({...block, attrs: {...attrs, [name]: value}});
  const size = tag === "mj-text" ? "font-size" : "height";
  const sizes = tag === "mj-text" ? [12, 14, 16, 18, 20, 22, 24, 26, 28, 32, 36, 40] : [4, 8, 12, 16, 20, 24, 32, 40, 48, 56, 64];
  const listID = useId();
  return <div className="ps-mail-block-settings">
    {tag === "mj-button" && <>
      <label className="ps-mail-destination">{t("Button link")}
        <input className="form-control" dir="ltr" type="text" value={attrs.href ?? ""} placeholder="https://" list={listID}
          onChange={event => attr("href", event.target.value)}/>
      </label>
      <datalist id={listID}>{links.map(link => <option key={link} value={link}/>)}</datalist>
    </>}
    {tag === "mj-image" && <>
      <label className="ps-mail-destination">{t("Image URL")}
        <input className="form-control" dir="ltr" value={attrs.src ?? ""} placeholder="https://" onChange={event => attr("src", event.target.value)}/>
      </label>
      <label className="ps-mail-destination">{fields("Alt text")}
        <input className="form-control" dir="auto" value={attrs.alt ?? ""} onChange={event => attr("alt", event.target.value)}/>
      </label>
      <span className="ps-mail-note">{t("Use a public HTTPS image. The desk shows its alt text without loading it.")}</span>
    </>}
    {(tag === "mj-text" || tag === "mj-spacer") && <label>{tag === "mj-text" ? t("Font size") : t("Height")}
      <select className="form-select" value={attrs[size] ?? (tag === "mj-text" ? "13px" : "20px")} onChange={event => attr(size, event.target.value)}>
        {[...new Set([...sizes.map(value => value + "px"), attrs[size] ?? (tag === "mj-text" ? "13px" : "20px")])].map(value => <option key={value}>{value}</option>)}
      </select>
    </label>}
    {tag === "mj-text" && <button type="button" className="rc-button" aria-pressed={attrs["font-weight"] === "bold"}
      onClick={() => attr("font-weight", attrs["font-weight"] === "bold" ? "normal" : "bold")}><strong>{t("Bold")}</strong></button>}
    {(tag === "mj-text" || tag === "mj-button") && <>
      <label>{t("Alignment")}
        <select className="form-select" value={attrs.align ?? (tag === "mj-button" ? "center" : "")} onChange={event => attr("align", event.target.value)}>
          {!attrs.align && tag === "mj-text" && <option value="">—</option>}
          <option value="left">{t("Left")}</option><option value="center">{t("Center")}</option><option value="right">{t("Right")}</option>
        </select>
      </label>
      <Color label={t("Text color")} value={attrs.color ?? (tag === "mj-text" ? "#000000" : "#ffffff")} change={value => attr("color", value)}/>
    </>}
    {tag === "mj-button" && <Color label={t("Button color")} value={attrs["background-color"] ?? "#414141"} change={value => attr("background-color", value)}/>}
    {tag === "mj-divider" && <Color label={t("Divider")} value={attrs["border-color"] ?? "#000000"} change={value => attr("border-color", value)}/>}
  </div>;
}

// Keep one draft for the canvas, source editor, preview, test and save. Editing
// the source never replaces it with a partial or invalid visual interpretation.
export function MailDesigner({source, locale, links, disabled, ref, onChange, onPlain, onFocus}: {
  source: string; locale: string; links: string[]; disabled: boolean; ref: Ref<DesignerHandle>;
  onChange: (value: string) => void; onPlain: (body: string) => void; onFocus: () => void;
}) {
  const t = useMessages(mailMessages);
  const blocks = useMessages(blockEditorMessages);
  const fields = useMessages(blockMessages);
  const design = useMemo(() => readDesign(source), [source]);
  const [code, setCode] = useState(false);
  const [selected, setSelected] = useState(0);
  const [drag, setDrag] = useState<number | BlockType>();
  const [drop, setDrop] = useState<number>();
  const root = useRef<HTMLFieldSetElement>(null);
  const active = Math.min(selected, Math.max(0, (design?.blocks.length ?? 0) - 1));
  const visual = !!design && !code;
  const direction = ["Arab", "Hebr"].includes(new Intl.Locale(locale).maximize().script ?? "") ? "rtl" : "ltr";
  const label = (type: BlockType) => type === "Heading" || type === "Image" || type === "Text" ? blocks(type) : t(type);
  const update = (patch: Partial<Design>) => { if (design) onChange(writeDesign({...design, ...patch})); };
  const changeBlock = (at: number, block: Block) => update({blocks: design?.blocks.map((item, index) => index === at ? block : item)});
  const select = (index: number) => {
    setSelected(index);
    requestAnimationFrame(() => root.current?.querySelector<HTMLElement>(`[data-block="${index}"] .ps-mail-block-face`)?.focus());
  };
  const place = (item: number | Block, at: number) => {
    if (!design || disabled) return;
    const next = [...design.blocks];
    if (typeof item !== "number" && next.length >= blockLimit) return;
    const block = typeof item === "number" ? next.splice(item, 1)[0] : item;
    next.splice(at, 0, block);
    update({blocks: next});
    select(at);
  };
  const startDrag = (event: DragEvent, item: number | BlockType) => {
    event.dataTransfer.setData("text/plain", String(item));
    event.dataTransfer.effectAllowed = typeof item === "number" ? "move" : "copy";
    setDrag(item);
  };
  const endDrag = () => { setDrag(undefined); setDrop(undefined); };
  const add = (type: BlockType, at: number) => place(newBlock(type, "", links[0]), at);
  useImperativeHandle(ref, () => ({
    insert(name) {
      const token = placeholder(name);
      const block = design?.blocks[active];
      if (visual && block?.tag === "mj-button" && links.includes(token)) {
        changeBlock(active, {...block, attrs: {...block.attrs, href: token}});
        return;
      }
      const input = root.current?.querySelector<HTMLTextAreaElement>(visual ? `[data-block="${active}"] textarea` : "textarea");
      if (!input) {
        place(newBlock("Text", token), block ? active + 1 : 0);
        return;
      }
      const cursor = input.selectionStart;
      const next = input.value.slice(0, cursor) + token + input.value.slice(input.selectionEnd);
      if (visual && block) changeBlock(active, {...block, text: next});
      else onChange(next);
      requestAnimationFrame(() => { input.focus(); input.setSelectionRange(cursor + token.length, cursor + token.length); });
    },
  }));
  return <fieldset ref={root} disabled={disabled} className="ps-mail-designer" onFocus={onFocus}>
    <legend className="rc-visually-hidden">{t("Message")}</legend>
    <div className="ps-mail-design-head">
      <div className="ps-mail-segmented" role="group" aria-label={t("Message")}>
        <button type="button" aria-pressed={visual} disabled={!design} onClick={() => setCode(false)}>{fields("Visual editor")}</button>
        <button type="button" aria-pressed={!visual} onClick={() => setCode(true)}>MJML</button>
      </div>
      {design && <ConfirmButton label={t("Convert to plain text")} question={t("Remove formatting and images? The text and button links will stay.")}
        confirmLabel={t("Convert to plain text")} cancelLabel={t("Cancel")} onConfirm={() => onPlain(designText(design))}/>}
    </div>
    {design && visual ? <>
      <div className="ps-mail-palette" role="group" aria-label={blocks("Add block")}>
        {blockTypes.map(type => <button type="button" key={type} disabled={design.blocks.length >= blockLimit}
          draggable={!disabled && design.blocks.length < blockLimit} onDragStart={event => startDrag(event, type)} onDragEnd={endDrag}
          onClick={() => add(type, design.blocks.length)}><BlockIcon name="plus" size={15}/>{label(type)}</button>)}
      </div>
      <div className="ps-mail-stage" style={{backgroundColor: design.background ?? "#ffffff"}}>
        <div className="ps-mail-sheet" style={{backgroundColor: design.paper}} onDragOver={event => {
          if (drag === undefined) return;
          event.preventDefault();
          const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>("[data-block]"));
          const index = items.findIndex(item => { const rect = item.getBoundingClientRect(); return event.clientY < rect.top + rect.height / 2; });
          setDrop(index < 0 ? items.length : index);
        }} onDrop={event => {
          if (drag === undefined || drop === undefined) return;
          event.preventDefault();
          if (typeof drag === "number") place(drag, drag < drop ? drop - 1 : drop);
          else add(drag, drop);
          endDrag();
        }}>
          {design.blocks.map((block, index) => {
            const {tag, text, attrs} = block;
            const button = tag === "mj-button";
            const type = button ? "Button" : tag === "mj-image" ? "Image" : tag === "mj-spacer" ? "Spacer" : tag === "mj-divider" ? "Divider" :
              attrs["font-weight"] === "bold" ? "Heading" : "Text";
            const name = blocks("Block {number}: {type}", {number: index + 1, type: label(type)});
            const focus = () => setSelected(index);
            const align = attrs.align === "left" || attrs.align === "right" || attrs.align === "center" ? attrs.align : button ? "center" : undefined;
            return <div className={`ps-mail-block${index === active ? " is-active" : ""}${drop === index ? " is-target" : ""}`}
              key={index} data-block={index} onFocus={focus}>
              <div className="ps-mail-block-row" lang={locale} dir={direction} style={{textAlign: align}}>
                <span className="ps-mail-grip" draggable={!disabled} aria-hidden="true" title={blocks("Drag to move")}
                  onDragStart={event => startDrag(event, index)} onDragEnd={endDrag}><BlockIcon name="drag"/></span>
                {button || tag === "mj-text" ? <textarea aria-label={name} rows={1} placeholder={label(type)} value={text}
                  className={`ps-mail-block-face${button ? " is-button" : ""}`}
                  style={{color: attrs.color, backgroundColor: attrs["background-color"], fontSize: attrs["font-size"], fontWeight: attrs["font-weight"]}}
                  onChange={event => changeBlock(index, {...block, text: event.target.value})}/>
                  : <button type="button" className="ps-mail-block-face" aria-label={name} onClick={focus}>
                    {tag === "mj-divider" ? <span className="ps-mail-rule" style={{borderColor: attrs["border-color"]}}/> :
                      tag === "mj-spacer" ? <span className="ps-mail-space" style={{height: attrs.height}}/> :
                      <span className="ps-mail-image"><DeskIcon name="media"/>{attrs.alt || label("Image")}</span>}
                  </button>}
              </div>
              {index === active && <div className="ps-mail-inspector">
                <div className="ps-mail-block-tools">
                  <strong>{label(type)}</strong>
                  <button type="button" aria-label={blocks("Move block {number} up", {number: index + 1})} disabled={index === 0}
                    onClick={() => place(index, index - 1)}><BlockIcon name="up"/></button>
                  <button type="button" aria-label={blocks("Move block {number} down", {number: index + 1})} disabled={index + 1 === design.blocks.length}
                    onClick={() => place(index, index + 1)}><BlockIcon name="down"/></button>
                  <button type="button" disabled={design.blocks.length >= blockLimit} onClick={() => place(block, index + 1)}>{blocks("Duplicate")}</button>
                  <button type="button" aria-label={blocks("Remove block")} title={blocks("Remove block")} onClick={() => {
                    update({blocks: design.blocks.filter((_, i) => i !== index)});
                    select(Math.max(0, index - 1));
                  }}><DeskIcon name="trash" size={16}/></button>
                </div>
                <Settings block={block} links={links} change={next => changeBlock(index, next)}/>
              </div>}
            </div>;
          })}
          {drop === design.blocks.length && <div className="is-target"/>}
          {!design.blocks.length && <p className="ps-mail-note">{t("Add a text block or a button to start the message.")}</p>}
        </div>
      </div>
      <div className="ps-mail-design-head">
        <Color label={t("Background")} value={design.background ?? "#ffffff"} change={background => update({background})}/>
        <Color label={t("Message background")} value={design.paper ?? "#ffffff"} change={paper => update({paper})}/>
        <span className="ps-mail-note">{design.blocks.length} / {blockLimit}</span>
      </div>
    </> : <>
      <textarea className="form-control ps-mail-body ps-mail-source" aria-label="MJML" dir="ltr" spellCheck={false}
        rows={16} value={source} onChange={event => onChange(event.target.value)}/>
      <p className="ps-mail-note">{t("Use one section and column with text, buttons, images, dividers or spacers. HTML inside blocks is disabled.")}</p>
    </>}
  </fieldset>;
}
