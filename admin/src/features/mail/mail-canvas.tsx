import type {CSSProperties, DragEvent} from "react";
import {DeskIcon} from "../../desk-icons";
import {useMessages} from "../../desk-language";
import {blockEditorMessages} from "../editor/blocks/block-editor-messages";
import {BlockIcon} from "../editor/blocks/block-icons";
import {widthsOf} from "./mail-design";
import type {Block, BlockType, Design, Pattern, Position} from "./mail-design";
import {mailMessages} from "./mail-messages";

export type Selection = Position & {level: "section" | "column" | "block"};
export type DragItem = Pattern | Position | {fromSection: number};

export function blockType({tag, attrs}: Block): BlockType {
  switch (tag) {
  case "mj-button": return "Button";
  case "mj-image": return "Image";
  case "mj-spacer": return "Spacer";
  case "mj-divider": return "Divider";
  case "mj-text": return attrs["font-weight"] === "bold" ? "Heading" : "Text";
  }
}

// Handle the whole stage, including the gutters, stacked columns and space
// below the last section. Use the same gap for the marker and the drop.
function dropGap(event: DragEvent, sectionDrag: boolean): Position {
  function gap(parent: Element, selector: string) {
    const items = Array.from(parent.querySelectorAll(selector));
    const index = items.findIndex(item => {
      const rect = item.getBoundingClientRect();
      return event.clientY < rect.top + rect.height / 2;
    });
    return index < 0 ? items.length : index;
  }
  if (sectionDrag) return {section: gap(event.currentTarget, "[data-section]"), column: 0, block: 0};
  const columns = event.currentTarget.querySelectorAll<HTMLElement>("[data-column]");
  let closest = columns[0];
  let distance = Infinity;
  for (const item of Array.from(columns)) {
    const rect = item.getBoundingClientRect();
    const dx = Math.max(rect.left - event.clientX, event.clientX - rect.right, 0);
    const dy = Math.max(rect.top - event.clientY, event.clientY - rect.bottom, 0);
    if (dx + dy < distance) {
      closest = item;
      distance = dx + dy;
      if (!distance) break;
    }
  }
  return {section: Number(closest.closest<HTMLElement>("[data-section]")?.dataset.section),
    column: Number(closest.dataset.column), block: gap(closest, "[data-block]")};
}

export function MailCanvas({design, locale, disabled, mobile, selected, drag, target, label, select, edit, startDrag, endDrag, hover, drop}: {
  design: Design; locale: string; disabled: boolean; mobile: boolean; selected: Selection; drag?: DragItem; target?: Position;
  label: (type: BlockType) => string; select: (next: Selection) => void; edit: (at: Position, text: string) => void;
  startDrag: (event: DragEvent, item: DragItem) => void; endDrag: () => void; hover: (pos?: Position) => void; drop: (pos: Position) => void;
}) {
  const t = useMessages(mailMessages);
  const b = useMessages(blockEditorMessages);
  const direction = ["Arab", "Hebr"].includes(new Intl.Locale(locale).maximize().script ?? "") ? "rtl" : "ltr";
  const sectionDrag = !!drag && ("columns" in drag || "fromSection" in drag);
  let number = 0;
  return <div className="ps-mail-stage" style={{backgroundColor: design.background ?? "#ffffff"}}
    onDragOver={event => { if (drag) { event.preventDefault(); hover(dropGap(event, sectionDrag)); } }}
    onDrop={event => { if (drag) { event.preventDefault(); drop(dropGap(event, sectionDrag)); } }}
    onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) hover(undefined); }}>
    <div className={`ps-mail-sheet${mobile ? " is-mobile" : ""}`}>
      {design.sections.map((section, s) => {
        const focused = s === selected.section;
        const row = {section: s, column: 0, block: 0};
        return <div key={s} data-section={s} className={`ps-mail-section${focused ? " is-current" : ""}${sectionDrag && target?.section === s ? " is-target" : ""}`}
          style={{backgroundColor: section.attrs["background-color"]}}>
          <button type="button" className="ps-mail-section-label" draggable={!disabled} aria-pressed={focused && selected.level === "section"}
            onDragStart={event => startDrag(event, {fromSection: s})} onDragEnd={endDrag} onClick={() => select({...row, level: "section"})}>
            <BlockIcon name="drag" size={15}/>{t("Section")} {s + 1}
          </button>
          <div className="ps-mail-row" dir={direction}
            style={{gridTemplateColumns: widthsOf(section).map(width => `minmax(0, ${width}fr)`).join(" "), padding: section.attrs.padding}}>
            {section.columns.map((column, c) => {
              const current = focused && selected.column === c;
              const pos = {...row, column: c};
              const gap = !sectionDrag && target?.section === s && target.column === c ? target.block : undefined;
              const columnName = `${t("Column")} ${c + 1}`;
              const selectColumn = () => select({...pos, level: "column"});
              return <div key={c} className={`ps-mail-column${current && selected.level === "column" ? " is-current" : ""}`}
                data-column={c} style={{backgroundColor: column.attrs["background-color"], padding: column.attrs.padding}}
                onClick={event => { if (event.target === event.currentTarget) selectColumn(); }}>
                {section.columns.length > 1 && <button type="button" className="ps-mail-column-label" aria-pressed={current && selected.level === "column"}
                  onClick={selectColumn}>{columnName}</button>}
                {column.blocks.map((block, i) => {
                  const at = {...pos, block: i};
                  const {tag, text, attrs} = block;
                  const button = tag === "mj-button";
                  const type = label(blockType(block));
                  const name = b("Block {number}: {type}", {number: ++number, type});
                  const focus = () => select({...at, level: "block"});
                  const align = attrs.align as CSSProperties["textAlign"];
                  const active = current && selected.level === "block" && i === selected.block;
                  return <div key={i} data-block={i} className={`ps-mail-block${active ? " is-active" : ""}${gap === i ? " is-target" : ""}`}
                    onFocus={focus}>
                    <div className="ps-mail-block-row" lang={locale} style={{textAlign: align ?? (button || tag === "mj-image" ? "center" : undefined),
                      padding: attrs.padding}}>
                      <span className="ps-mail-grip" draggable={!disabled} aria-hidden="true" title={b("Drag to move")}
                        onDragStart={event => startDrag(event, at)} onDragEnd={endDrag}><BlockIcon name="drag" size={16}/></span>
                      {button || tag === "mj-text" ? <textarea aria-label={name} rows={1} placeholder={type} value={text}
                        className={`ps-mail-block-face${button ? " is-button" : ""}`}
                        style={{color: attrs.color, backgroundColor: attrs["background-color"], fontSize: attrs["font-size"],
                          fontWeight: attrs["font-weight"], borderRadius: attrs["border-radius"]}}
                        onChange={event => edit(at, event.target.value)}/>
                        : <button type="button" className="ps-mail-block-face" aria-label={name} onClick={focus}>
                          {tag === "mj-divider" ? <span className="ps-mail-rule" style={{borderColor: attrs["border-color"], borderTopWidth: attrs["border-width"]}}/> :
                            tag === "mj-spacer" ? <span className="ps-mail-space" style={{height: attrs.height}}/> :
                            <span className="ps-mail-image" style={{width: attrs.width}}><DeskIcon name="media"/>{attrs.alt || type}</span>}
                        </button>}
                    </div>
                  </div>;
                })}
                {gap === column.blocks.length && <div className="is-target"/>}
                {!column.blocks.length && <button type="button" className="ps-mail-empty" onClick={selectColumn}>
                  <BlockIcon name="plus" size={18}/>{t("Drop a block here")}
                </button>}
              </div>;
            })}
          </div>
        </div>;
      })}
      {sectionDrag && target?.section === design.sections.length && <div className="is-target"/>}
    </div>
  </div>;
}
