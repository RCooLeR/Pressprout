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

export function RichEditorStructure({editor, label}: {editor: Editor; label: string}) {
  const t = useMessages(richEditorMessages);
  const {state, view} = editor;
  const nodes = state.schema.nodes;
  const paragraph = state.selection.$from.parent;
  const style = paragraph.type === nodes.heading ? String(paragraph.attrs.level) : "";
  const list = enclosing(state, "orderedList", "bulletList");
  const numbered = list?.node.type === nodes.orderedList;
  const quote = enclosing(state, "blockquote");
  const textStyle = (level: string) => level ? setBlockType(nodes.heading, {level: Number(level)}) : setBlockType(nodes.paragraph);
  const run = (command: Command) => {
    command(view.state, transaction => {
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

  return <div className="rich-editor-toolbar" role="group" aria-label={t("{label} structure").replace("{label}", () => label)}>
    <label>{t("Text style")}<select aria-label={t("Text style")} value={style} onChange={event => run(textStyle(event.target.value))}>
      <option value="" disabled={style !== "" && !textStyle("")(state)}>{t("Paragraph")}</option>
      {headingLevels.map(level => <option key={level} value={level}
        disabled={style !== String(level) && !textStyle(String(level))(state)}>{t("Heading {level}").replace("{level}", String(level))}</option>)}
    </select></label>
    {actions.map(({name, command, pressed}) => <button type="button" key={name}
      aria-pressed={pressed} disabled={!command(state)} onMouseDown={keepSelection} onClick={() => run(command)}>{t(name)}</button>)}
    {numbered && <OrderedStart key={`${list.pos}:${list.node.attrs.start}`} start={list.node.attrs.start}
      apply={start => run((state, dispatch) => {
        const current = enclosing(state, "orderedList", "bulletList");
        if (current?.node.type !== nodes.orderedList || current.node.attrs.start === start) return false;
        dispatch?.(state.tr.setNodeMarkup(current.pos, undefined, {start}));
        return true;
      })} />}
  </div>;
}
