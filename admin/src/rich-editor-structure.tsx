import {useId, useState, type MouseEvent} from "react";
import type {Editor} from "@tiptap/core";
import {liftTarget} from "@tiptap/pm/transform";
import {setBlockType, wrapIn} from "@tiptap/pm/commands";
import {closeHistory} from "@tiptap/pm/history";
import {NodeRange} from "@tiptap/pm/model";
import {liftListItem, sinkListItem, wrapInList} from "@tiptap/pm/schema-list";
import {TextSelection, type Command, type EditorState} from "@tiptap/pm/state";
import {headingLevels, listStart} from "./rich-extensions";
import {useMessages} from "./desk-language";
import {canWriteClassicDocument} from "./classic-document";
import {richEditorMessages} from "./rich-editor-messages";

function enclosing(state: EditorState, ...names: string[]) {
  const {$from, $to} = state.selection;
  for (let depth = $from.depth; depth > 0; depth--) {
    const node = $from.node(depth);
    if (names.includes(node.type.name) && depth <= $to.depth && $from.before(depth) === $to.before(depth)) {
      return {node, pos: $from.before(depth)};
    }
  }
}

function toggleQuote(state: EditorState, dispatch: Parameters<Command>[1]) {
  const quote = enclosing(state, "blockquote");
  if (!quote) return wrapIn(state.schema.nodes.blockquote)(state, dispatch);
  const from = state.doc.resolve(quote.pos + 1);
  const to = state.doc.resolve(quote.pos + quote.node.nodeSize - 1);
  const range = new NodeRange(from, to, from.depth);
  const target = liftTarget(range);
  if (target == null) return false;
  dispatch?.(state.tr.lift(range, target).scrollIntoView());
  return true;
}

function toggleList(name: "orderedList" | "bulletList"): Command {
  return (state, dispatch) => {
    const nodes = state.schema.nodes;
    const list = enclosing(state, "orderedList", "bulletList");
    const target = nodes[name];
    if (!list) return wrapInList(target)(state, dispatch);
    if (target === list.node.type) return liftListItem(nodes.listItem)(state, dispatch);
    dispatch?.(state.tr.setNodeMarkup(list.pos, target));
    return true;
  };
}

const addListItem: Command = (state, dispatch) => {
  const active = enclosing(state, "listItem");
  if (!active) return false;
  const item = state.schema.nodes.listItem.createAndFill();
  if (!item) return false;
  if (dispatch) {
    const position = active.pos + active.node.nodeSize;
    const transaction = state.tr.insert(position, item);
    dispatch(transaction.setSelection(TextSelection.near(transaction.doc.resolve(position + 1))).scrollIntoView());
  }
  return true;
};

function keepSelection(event: MouseEvent<HTMLButtonElement>) {
  event.preventDefault();
}

function OrderedStart({start, apply}: {start: number; apply: (value: number) => void}) {
  const t = useMessages(richEditorMessages);
  const [value, setValue] = useState(String(start));
  const parsed = listStart(value);
  const error = useId();
  return <div className="rich-editor-list-start">
    <label>{t("List start")}
      <input aria-label={t("List start")} inputMode="text" value={value}
        aria-invalid={parsed === undefined || undefined} aria-describedby={parsed === undefined ? error : undefined}
        onChange={event => setValue(event.target.value)} onKeyDown={event => {
          if (event.key === "Enter" && !event.nativeEvent.isComposing) {
            event.preventDefault();
            if (parsed !== undefined && parsed !== start) apply(parsed);
          }
        }} />
    </label>
    <button type="button" disabled={parsed === undefined || parsed === start} onClick={() => {
      if (parsed !== undefined) apply(parsed);
    }}>{t("Apply list start")}</button>
    {parsed === undefined && <span id={error}>{t("Enter a whole number from -2,147,483,648 to 2,147,483,647.")}</span>}
  </div>;
}

function StructureIcon({name}: {name:keyof typeof richEditorMessages}) {
  return <svg aria-hidden="true" width="18" height="18" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
    {name === "Block quote" ? <path d="M4 7h4v5H4V7Zm0 5v2l2-2m6-5h4v5h-4V7Zm0 5v2l2-2"/>
      : name === "Bulleted list" ? <><path d="M8 5h9M8 10h9M8 15h9"/><path d="M3 5h.1M3 10h.1M3 15h.1" strokeWidth="3"/></>
      : name === "Numbered list" ? <><path d="M8 5h9M8 10h9M8 15h9"/><text x="1" y="7" fill="currentColor" stroke="none" fontSize="7">1</text><text x="1" y="15" fill="currentColor" stroke="none" fontSize="7">2</text></>
      : name === "Add list item" ? <><path d="M3 5h14M8 10h9M8 15h9M3 11v6M.5 14h5"/></>
      : name === "Indent list item" ? <><path d="M3 4h14M9 9h8M9 14h8M3 18h14M2 8l4 3-4 3"/></>
      : <><path d="M3 4h14M9 9h8M9 14h8M3 18h14M6 8l-4 3 4 3"/></>}
  </svg>;
}

export function RichEditorStructure({editor, label, compact = false}: {editor: Editor; label: string; compact?:boolean}) {
  const t = useMessages(richEditorMessages);
  const {state, view} = editor;
  const nodes = state.schema.nodes;
  const paragraph = state.selection.$from.parent;
  const style = paragraph.type === nodes.heading ? String(paragraph.attrs.level) : "";
  const list = enclosing(state, "orderedList", "bulletList");
  const numbered = list?.node.type === nodes.orderedList;
  const quote = enclosing(state, "blockquote");
  const textStyle = (level: string) => level ? setBlockType(nodes.heading, {level: Number(level)}) : setBlockType(nodes.paragraph);
  const canRun = (command:Command) => {
    if (!compact) return command(state);
    let representable = false;
    const supported = command(state,transaction=>{
      representable=canWriteClassicDocument(transaction.doc.toJSON());
    },view);
    return supported && representable;
  };
  const run = (command: Command) => {
    command(view.state, transaction => {
      if (compact && !canWriteClassicDocument(transaction.doc.toJSON())) return;
      // Undo explicit structure changes independently of surrounding typing.
      view.dispatch(closeHistory(transaction));
      view.dispatch(closeHistory(view.state.tr));
    }, view);
    view.focus();
  };
  const actions: {name: keyof typeof richEditorMessages; command: Command; pressed?: boolean}[] = [
    {name: "Block quote", command: toggleQuote, pressed: !!quote},
    {name: "Bulleted list", command: toggleList("bulletList"), pressed: list?.node.type === nodes.bulletList},
    {name: "Numbered list", command: toggleList("orderedList"), pressed: numbered},
    {name: "Add list item", command: addListItem},
    {name: "Indent list item", command: sinkListItem(nodes.listItem)},
    {name: "Outdent list item", command: liftListItem(nodes.listItem)},
  ];

  return <div className={compact ? "rich-editor-toolbar ps-compact-structure" : "rich-editor-toolbar"} role="group" aria-label={t("{label} structure").replace("{label}", () => label)}>
    <label className={compact ? "ps-text-style" : undefined}><span className={compact ? "visually-hidden" : undefined}>{t("Text style")}</span><select aria-label={t("Text style")} value={style} onChange={event => run(textStyle(event.target.value))}>
      <option value="" disabled={style !== "" && !canRun(textStyle(""))}>{t("Paragraph")}</option>
      {headingLevels.filter(level=>!compact || level!==1).map(level => <option key={level} value={level}
        disabled={style !== String(level) && !canRun(textStyle(String(level)))}>{t("Heading {level}").replace("{level}", String(level))}</option>)}
    </select></label>
    {actions.filter((_action,index)=>!compact || !!list || index<3).map(({name, command, pressed}) => <button type="button" key={name}
      className={compact ? "ps-format-button btn btn-sm" : undefined} aria-label={t(name)} title={t(name)}
      aria-pressed={pressed} disabled={!canRun(command)} onMouseDown={keepSelection} onClick={() => run(command)}>{compact ? <StructureIcon name={name}/> : t(name)}</button>)}
    {numbered && <OrderedStart key={`${list.pos}:${list.node.attrs.start}`} start={list.node.attrs.start}
      apply={start => run((state, dispatch) => {
        const current = enclosing(state, "orderedList", "bulletList");
        if (current?.node.type !== nodes.orderedList || current.node.attrs.start === start) return false;
        dispatch?.(state.tr.setNodeMarkup(current.pos, undefined, {start}));
        return true;
      })} />}
  </div>;
}
