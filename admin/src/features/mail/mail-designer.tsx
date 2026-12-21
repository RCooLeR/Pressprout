import {useImperativeHandle, useMemo, useRef, useState} from "react";
import type {DragEvent, ReactNode, Ref} from "react";
import {blockMessages} from "../../block-messages";
import {useMessages} from "../../desk-language";
import {DeskIcon} from "../../desk-icons";
import {blockEditorMessages} from "../editor/blocks/block-editor-messages";
import {BlockIcon} from "../editor/blocks/block-icons";
import {placeholder} from "./labels";
import {blockType, MailCanvas} from "./mail-canvas";
import type {DragItem, Selection} from "./mail-canvas";
import {allBlocks, blockLimit, blockTypes, designText, layouts, layoutSection, newBlock, placeBlock, readDesign, sectionLimit, writeDesign} from "./mail-design";
import type {BlockType, Design, Pattern, Position} from "./mail-design";
import {BlockSettings, Color, LayoutIcon, Padding, SectionSettings} from "./mail-design-settings";
import {mailMessages} from "./mail-messages";
import {MailPatterns} from "./mail-patterns";
import {ConfirmButton} from "./ui/parts";

export interface DesignerHandle {insert: (variable: string) => void}

const initial: Selection = {section: 0, column: 0, block: 0, level: "block"};
const icons = {Text: "paragraph", Heading: "heading", Button: "field-row", Image: "image", Divider: "list-view", Spacer: "section"} as const;
type Snapshot = {source: string; selected: Selection};

// Group successive keystrokes in the same field, but keep each operation on
// the document tree as an independent step. Undo includes source edits.
function useHistory(current: Snapshot, apply: (state: Snapshot) => void) {
  const history = useRef({past: [] as Snapshot[], future: [] as Snapshot[], field: "", time: 0});
  const {past, future} = history.current;
  function change(next: Snapshot, field = "") {
    if (next.source === current.source) return;
    const time = Date.now();
    if (!field || field !== history.current.field || time - history.current.time > 750) {
      past.push(current);
      if (past.length > 60) past.shift();
    }
    history.current.field = field;
    history.current.time = time;
    future.length = 0;
    apply(next);
  }
  function step(redo: boolean) {
    const state = (redo ? future : past).pop();
    if (!state) return;
    (redo ? past : future).push(current);
    history.current.field = "";
    apply(state);
  }
  return {change, step, canUndo: !!past.length, canRedo: !!future.length};
}

function clampSelection(design: Design | undefined, selected: Selection): Selection {
  if (!design) return initial;
  const section = Math.min(selected.section, design.sections.length - 1);
  const columns = design.sections[section].columns;
  const column = Math.min(selected.column, columns.length - 1);
  const length = columns[column].blocks.length;
  const level = selected.level === "block" && !length ? "column" : selected.level;
  return {section, column, block: Math.max(0, Math.min(length - 1, selected.block)), level};
}

function move<T>(items: T[], index: number, to: number) {
  items.splice(to, 0, items.splice(index, 1)[0]);
}

// One draft feeds the canvas, source view, preview, test and save.
export function MailDesigner({source, locale, links, disabled, ref, onChange, onPlain, onFocus, save, variables}: {
  source: string; locale: string; links: string[]; disabled: boolean; ref: Ref<DesignerHandle>;
  onChange: (value: string) => void; onPlain: (body: string) => void; onFocus: () => void; save: ReactNode; variables: ReactNode;
}) {
  const t = useMessages(mailMessages);
  const b = useMessages(blockEditorMessages);
  const fields = useMessages(blockMessages);
  const design = useMemo(() => readDesign(source), [source]);
  const [code, setCode] = useState(false);
  const [mobile, setMobile] = useState(false);
  const [cursor, select] = useState(initial);
  const [drag, setDrag] = useState<DragItem>();
  const [target, hover] = useState<Position>();
  const root = useRef<HTMLFieldSetElement>(null);
  const selected = clampSelection(design, cursor);
  const {section: s, column: c, block: i, level} = selected;
  const section = design?.sections[s];
  const column = section?.columns[c];
  const block = column?.blocks[i];
  const visual = !!design && !code;
  const history = useHistory({source, selected}, state => { select(state.selected); onChange(state.source); });
  const update = (next: Design, at = selected, field = "") => history.change({source: writeDesign(next), selected: at}, field);
  const edit = (pos: Position, text: string) => {
    if (!design) return;
    const next = structuredClone(design);
    next.sections[pos.section].columns[pos.column].blocks[pos.block].text = text;
    update(next, {...pos, level: "block"}, `text-${pos.section}-${pos.column}-${pos.block}`);
  };
  const selector = (pos: Position) => `[data-section="${pos.section}"] [data-column="${pos.column}"] [data-block="${pos.block}"]`;
  const focus = (pos: Position) => requestAnimationFrame(() => {
    root.current?.querySelector<HTMLElement>(selector(pos) + " .ps-mail-block-face")?.focus();
  });
  const place = (item: DragItem, pos: Position) => {
    if (!design || disabled) return;
    if ("columns" in item || "fromSection" in item) {
      const next = structuredClone(design);
      let at = pos.section;
      if ("fromSection" in item) {
        if (item.fromSection < at) at--;
        move(next.sections, item.fromSection, at);
      } else {
        next.sections.splice(at, 0, item);
      }
      update(next, {...initial, section: at, level: "section"});
      requestAnimationFrame(() => root.current?.querySelector<HTMLElement>(`[data-section="${at}"] .ps-mail-section-label`)?.focus());
    } else {
      if ("tag" in item && allBlocks(design).length >= blockLimit) return;
      const {next, position} = placeBlock(design, item, pos);
      update(next, {...position, level: "block"});
      focus(position);
    }
  };
  useImperativeHandle(ref, () => ({
    insert(name) {
      const token = placeholder(name);
      if (visual && level === "block" && block?.tag === "mj-button" && links.includes(token)) {
        const next = structuredClone(design);
        next.sections[s].columns[c].blocks[i].attrs.href = token;
        update(next);
        return;
      }
      const input = root.current?.querySelector<HTMLTextAreaElement>(visual ? selector(selected) + " textarea" : ".ps-mail-source");
      if (!input || visual && level !== "block") {
        place(newBlock("Text", token), {...selected, block: block ? i + 1 : 0});
        return;
      }
      const cursor = input.selectionStart;
      const next = input.value.slice(0, cursor) + token + input.value.slice(input.selectionEnd);
      if (visual) edit(selected, next);
      else history.change({source: next, selected});
      requestAnimationFrame(() => { input.focus(); input.setSelectionRange(cursor + token.length, cursor + token.length); });
    },
  }));
  const startDrag = (event: DragEvent, item: DragItem) => {
    if (disabled) return;
    event.dataTransfer.setData("application/x-pressprout-mail", "1");
    event.dataTransfer.effectAllowed = "columns" in item || "tag" in item ? "copy" : "move";
    setDrag(item);
  };
  const endDrag = () => { setDrag(undefined); hover(undefined); };
  const label = (type: BlockType) => type === "Heading" || type === "Image" || type === "Text" ? b(type) : t(type);
  const workbench = () => {
    if (!design || !section || !column) return;
    const block = column.blocks[i];
    const blocks = allBlocks(design);
    const count = blocks.length;
    const canInsert = (item: Pattern) => "tag" in item ? count < blockLimit :
      design.sections.length < sectionLimit && count + allBlocks({sections: [item]}).length <= blockLimit;
    const insert = (item: Pattern) => place(item, "columns" in item ? {...initial, section: s + 1} : {...selected, block: column.blocks.length});
    const changeAttr = (name: string, value: string) => {
      const next = structuredClone(design);
      const row = next.sections[s];
      const col = row.columns[c];
      const node = level === "section" ? row : level === "column" ? col : col.blocks[i];
      if (value || ["href", "alt", "src"].includes(name)) node.attrs[name] = value;
      else delete node.attrs[name];
      update(next, selected, `${level}-${s}-${c}-${i}-${name}`);
    };
    const resize = (widths: number[]) => {
      const next = structuredClone(design);
      next.sections[s] = layoutSection(widths, section);
      update(next, selected, `widths-${s}-${widths.length}`);
    };
    const resizeEvenly = (next: Design) => {
      for (const col of next.sections[s].columns) delete col.attrs.width;
    };
    const index = level === "section" ? s : level === "column" ? c : i;
    const length = level === "section" ? design.sections.length : level === "column" ? section.columns.length : column.blocks.length;
    const shift = (delta: number) => {
      const next = structuredClone(design);
      if (level === "section") {
        move(next.sections, s, s + delta);
        update(next, {...selected, section: s + delta});
      } else if (level === "column") {
        move(next.sections[s].columns, c, c + delta);
        update(next, {...selected, column: c + delta});
      } else {
        place(selected, {...selected, block: delta < 0 ? i - 1 : i + 2});
      }
    };
    const duplicate = () => {
      if (level === "section") insert(section);
      if (level === "block" && block) place(block, {...selected, block: i + 1});
      if (level === "column") {
        const next = structuredClone(design);
        next.sections[s].columns.splice(c + 1, 0, structuredClone(column));
        resizeEvenly(next);
        update(next, {...selected, column: c + 1});
      }
    };
    const remove = () => {
      const next = structuredClone(design);
      if (level === "section") next.sections.splice(s, 1);
      if (level === "column") {
        next.sections[s].columns.splice(c, 1);
        resizeEvenly(next);
      }
      if (level === "block") next.sections[s].columns[c].blocks.splice(i, 1);
      update(next, clampSelection(next, selected));
    };
    const current = level === "section" ? section : level === "column" ? column : block;
    const number = blocks.indexOf(block) + 1;
    const canDuplicate = level === "column" ? section.columns.length < 4 && count + column.blocks.length <= blockLimit :
      level === "section" ? canInsert(section) : count < blockLimit;
    const title = level === "section" ? `${t("Section")} ${s + 1}` : level === "column" ? `${t("Column")} ${c + 1}` : label(blockType(block));
    return <div className="ps-mail-workspace">
      <div className="ps-mail-palette">
        <strong>{t("Add section")}</strong>
        <div className="ps-mail-layouts" role="group" aria-label={t("Add section")}>
          {layouts.map(widths => {
            const row = layoutSection(widths);
            const name = `${t("Add section")} · ${widths.join(" / ")}`;
            return <button type="button" key={name} disabled={!canInsert(row)} aria-label={name} title={name}
              draggable={!disabled && canInsert(row)} onDragStart={event => startDrag(event, row)} onDragEnd={endDrag}
              onClick={() => insert(row)}><LayoutIcon widths={widths}/></button>;
          })}
        </div>
        <div className="ps-mail-design-head"><strong>{b("Blocks")}</strong><span>{count} / {blockLimit}</span></div>
        <div className="ps-mail-blocks" role="group" aria-label={b("Add block")}>
          {blockTypes.map(type => {
            const item = newBlock(type, "", links[0]);
            return <button type="button" key={type} disabled={!canInsert(item)}
              draggable={!disabled && canInsert(item)} onDragStart={event => startDrag(event, item)} onDragEnd={endDrag}
              onClick={() => insert(item)}><BlockIcon name={icons[type]} size={19}/>{label(type)}</button>;
          })}
        </div>
        <MailPatterns current={level === "block" ? block : section} canInsert={canInsert} insert={insert} startDrag={startDrag} endDrag={endDrag}/>
      </div>
      <MailCanvas design={design} locale={locale} disabled={disabled} mobile={mobile} selected={selected} drag={drag} target={target}
        label={label} select={select} edit={edit} startDrag={startDrag} endDrag={endDrag} hover={hover}
        drop={pos => { if (drag) place(drag, pos); endDrag(); }}/>
      <div className="ps-mail-inspector">
        <div className="ps-mail-segmented" role="group" aria-label={b("Block settings")}>
          <button type="button" aria-pressed={level === "section"} onClick={() => select({...selected, level: "section"})}>{t("Section")}</button>
          <button type="button" aria-pressed={level === "column"} onClick={() => select({...selected, level: "column"})}>{t("Column")}</button>
          <button type="button" aria-pressed={level === "block"} disabled={!block} onClick={() => select({...selected, level: "block"})}>{b("Block")}</button>
        </div>
        <strong>{title}</strong>
        <div className="ps-mail-block-tools">
          <button type="button" aria-label={level === "block" ? b("Move block {number} up", {number}) : b("Move item up")} disabled={index === 0}
            onClick={() => shift(-1)}><BlockIcon name="up"/></button>
          <button type="button" aria-label={level === "block" ? b("Move block {number} down", {number}) : b("Move item down")} disabled={index + 1 === length}
            onClick={() => shift(1)}><BlockIcon name="down"/></button>
          <button type="button" disabled={!canDuplicate} onClick={duplicate}>{b("Duplicate")}</button>
          <button type="button" aria-label={level === "block" ? b("Remove block") : b("Remove item")} title={t("Remove")}
            disabled={level !== "block" && length === 1} onClick={remove}><DeskIcon name="trash" size={16}/></button>
        </div>
        <div className="ps-mail-block-settings">
          {level === "section" && <SectionSettings section={section} resize={resize}/>}
          {level === "block" ? <>
            {(design.sections.length > 1 || section.columns.length > 1) && <label className="ps-mail-destination">{b("Move block")}
              <select className="form-select" value={s + "-" + c} onChange={event => {
                const [section, column] = event.target.value.split("-").map(Number);
                place(selected, {section, column, block: design.sections[section].columns[column].blocks.length});
              }}>
                {design.sections.flatMap((row, section) => row.columns.map((_, column) =>
                  <option key={section + "-" + column} value={section + "-" + column}>{t("Section")} {section + 1} · {t("Column")} {column + 1}</option>))}
              </select>
            </label>}
            <BlockSettings block={block} links={links} change={changeAttr}/>
          </> : <Color label={t("Background")} value={current.attrs["background-color"] ?? section.attrs["background-color"] ?? "#ffffff"}
            change={value => changeAttr("background-color", value)}/>}
          <Padding value={current.attrs.padding} change={changeAttr}/>
        </div>
        <Color label={t("Message background")} value={design.background ?? "#ffffff"} change={background => update({...design, background}, selected, "background")}/>
      </div>
    </div>;
  };
  return <fieldset ref={root} disabled={disabled} className="ps-mail-designer"
    onFocus={event => { if (!event.target.closest(".ps-mail-variable")) onFocus(); }}
    onKeyDown={event => {
      if (event.key === "Enter" && event.target instanceof HTMLInputElement && event.target.type === "text") event.preventDefault();
      if (!event.metaKey && !event.ctrlKey || event.altKey || (event.target as HTMLElement).closest(".ps-mail-patterns")) return;
      const key = event.key.toLowerCase();
      if (key === "z" || key === "y") {
        event.preventDefault();
        history.step(key === "y" || event.shiftKey);
      }
    }}>
    <legend className="rc-visually-hidden">{t("Message")}</legend>
    <div className="ps-mail-design-head">
      <div className="ps-mail-segmented" role="group" aria-label={t("Message")}>
        <button type="button" aria-pressed={visual} disabled={!design} onClick={() => setCode(false)}>{fields("Visual editor")}</button>
        <button type="button" aria-pressed={!visual} onClick={() => setCode(true)}>MJML</button>
      </div>
      <div className="ps-mail-history">
        <button type="button" title={b("Undo")} aria-label={b("Undo")} disabled={!history.canUndo} onClick={() => history.step(false)}><BlockIcon name="undo"/></button>
        <button type="button" title={b("Redo")} aria-label={b("Redo")} disabled={!history.canRedo} onClick={() => history.step(true)}><BlockIcon name="redo"/></button>
        {visual && <button type="button" aria-pressed={mobile} onClick={() => setMobile(!mobile)}><DeskIcon name="layout" size={16}/>{t("Mobile layout")}</button>}
      </div>
      {save}
    </div>
    {visual ? workbench() : <>
      <textarea className="form-control ps-mail-body ps-mail-source" aria-label="MJML" dir="ltr" spellCheck={false}
        rows={16} value={source} onChange={event => history.change({source: event.target.value, selected}, "source")}/>
      <p className="ps-mail-note">{t("Use sections with one to four columns. Set widths in whole percentages totaling 100 or leave them equal. HTML inside blocks is disabled.")}</p>
    </>}
    <div className="ps-mail-design-head">
      {variables}
      {design && <ConfirmButton label={t("Convert to plain text")} question={t("Remove formatting and images? The text and button links will stay.")}
        confirmLabel={t("Convert to plain text")} cancelLabel={t("Cancel")} onConfirm={() => onPlain(designText(design))}/>}
    </div>
  </fieldset>;
}
