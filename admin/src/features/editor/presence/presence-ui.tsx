import {createContext, useContext, useRef, useState} from "react";
import type {ComponentProps, CSSProperties, ReactNode, RefObject} from "react";
import {Popover} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {presenceMessages} from "./presence-messages";
import type {EditingPresence, PresenceEditor, TakeoverResult} from "./use-editing-presence";

// The editor's presence widgets: the avatar stack in the header, and the marker around a place
// (a block, a field occurrence, the title or slug) that shows who is there and, while another
// tab holds the place, makes it read-only here with a Take over button.

export interface PresenceContextValue {
  presence: EditingPresence;
  userID?: string;
  /** A short name for a place, such as "block 3". */
  placeLabel: (path: string) => string;
}

export const PresenceContext = createContext<PresenceContextValue | null>(null);

// Dark enough for white initials (at least 4.5:1) in both desk themes.
const palette = ["#6929c4", "#1158c7", "#005d5d", "#9f1853", "#8a3800", "#198038", "#a2191f", "#4d5358"];

/** A stable colour per account, shared by its avatar and its markers. */
export function presenceColor(actorID: string) {
  let hash = 0;
  for (const character of actorID) hash = (hash * 31 + character.charCodeAt(0)) >>> 0;
  return palette[hash % palette.length];
}

function initials(name: string) {
  const parts = name.trim().split(/[\s._-]+/).filter(Boolean);
  const letters = parts.slice(0, 2).map(part => Array.from(part)[0] ?? "");
  return (letters.join("") || "?").toLocaleUpperCase();
}

function colorStyle(actorID: string) {
  return {"--ps-presence-color": presenceColor(actorID)} as CSSProperties;
}

/** How an editor reads in the desk: a name, the tab of the same account, or a key or agent with its account. */
export function usePresenceName() {
  const t = useMessages(presenceMessages);
  const context = useContext(PresenceContext);
  return (editor: Pick<PresenceEditor, "name" | "kind" | "client" | "actor_id">) => {
    if (editor.kind === "key") return t("Integration key “{client}” of {name}", {client: editor.client ?? "", name: editor.name});
    if (editor.kind === "agent") return t("{client}, on behalf of {name}", {client: editor.client ?? "", name: editor.name});
    if (context?.userID && editor.actor_id === context.userID) return t("{name} (you, in another tab)", {name: editor.name});
    return editor.name;
  };
}

function Avatar({editor, name}: {editor: PresenceEditor; name: string}) {
  return <span className="ps-presence-avatar" data-kind={editor.kind} style={colorStyle(editor.actor_id)} title={name} aria-hidden="true">
    {initials(editor.name || editor.client || "?")}
  </span>;
}

/** The people who have the article open, as a stack of avatars that opens a list. */
export function PresenceAvatars() {
  const t = useMessages(presenceMessages);
  const context = useContext(PresenceContext);
  const nameOf = usePresenceName();
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  if (!context || !context.presence.available) return null;
  const {presence, placeLabel} = context;
  const others = presence.editors.filter(editor => editor.presence_id !== presence.self);
  if (!others.length) return null;
  const label = t("People editing this article: {names}", {names: others.map(nameOf).join(", ")});
  const status = (editor: PresenceEditor) => editor.focus ? t("Editing {place}", {place: placeLabel(editor.focus)})
    : editor.saved_revision ? t("Saved revision {revision}", {revision: String(editor.saved_revision)}) : t("Viewing the article");
  return <div className="ps-presence-avatars">
    <button ref={anchor} type="button" className="ps-presence-stack" aria-expanded={open} aria-label={label} onClick={() => setOpen(value => !value)}>
      {others.slice(0, 4).map(editor => <Avatar key={editor.presence_id} editor={editor} name={nameOf(editor)}/>)}
      {others.length > 4 && <span className="ps-presence-more" aria-hidden="true">+{others.length - 4}</span>}
    </button>
    <Popover open={open} onClose={() => setOpen(false)} anchorRef={anchor} label={label} placement="bottom-end" className="ps-presence-popover">
      <ul className="ps-presence-list">
        {others.map(editor => <li key={editor.presence_id}>
          <Avatar editor={editor} name={nameOf(editor)}/>
          <span className="ps-presence-who">
            <span className="ps-presence-name" dir="auto">{nameOf(editor)}</span>
            {editor.kind !== "desk" && <span className="ps-presence-badge">{t(editor.kind === "key" ? "Integration key" : "Agent")}</span>}
            <span className="ps-presence-status">{status(editor)}</span>
          </span>
        </li>)}
      </ul>
    </Popover>
  </div>;
}

export function TakeOverButton({presence, path, className, onTaken}: {
  presence: EditingPresence; path: string; className: string; onTaken?: () => void;
}) {
  const t = useMessages(presenceMessages);
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<TakeoverResult>();
  const takeOver = async () => {
    setPending(true);
    const next = await presence.takeOver(path);
    setPending(false);
    setResult(next);
    if (next === "taken") onTaken?.();
  };
  return <>
    {result && result !== "taken" && <span role="alert">{result === "expired"
      ? t("Your editing session expired. Try taking over again.")
      : result === "forbidden" ? t("This account cannot edit this article.") : t("Could not take over. Try again.")}</span>}
    <button type="button" className={className} disabled={pending} onClick={takeOver}>{t("Take over")}</button>
  </>;
}

/** Who is in a place, and the marker to show for it: a name chip, or a hold bar with Take over. */
function usePresencePlace(path: string | undefined, element: RefObject<HTMLElement | null>) {
  const t = useMessages(presenceMessages);
  const context = useContext(PresenceContext);
  const nameOf = usePresenceName();
  if (!path || !context || !context.presence.available) return {held: false, classes: "", style: undefined, chip: null, hold: null};
  const {presence} = context;
  const held = presence.heldByOther(path);
  const shown = held?.editor ?? presence.focusedBy(path)[0];
  const name = shown ? nameOf(shown) : "";
  const onTaken = () => {
    requestAnimationFrame(() => element.current?.querySelector<HTMLElement>(
      '[contenteditable="true"], textarea:not(:disabled), input:not(:disabled), select:not(:disabled)')?.focus());
  };
  return {
    held: !!held,
    classes: `${shown ? " has-presence" : ""}${held ? " is-held" : ""}`,
    style: shown ? colorStyle(shown.actor_id) : undefined,
    chip: !held && shown ? <span className="ps-presence-chip" dir="auto">{t("{name} is editing here", {name})}</span> : null,
    hold: held ? <div className="ps-presence-hold" role="note">
      <span dir="auto">{t("{name} is editing here. Take over to change it.", {name})}</span>
      <TakeOverButton presence={presence} path={path} className="ps-presence-take" onTaken={onTaken}/>
    </div> : null,
  };
}

/** A place in the draft. Marks who is there; a place another tab holds is read-only here. */
export function PresenceScope({path, children}: {path: string; children: ReactNode}) {
  const scope = useRef<HTMLDivElement>(null);
  const place = usePresencePlace(path, scope);
  return <div ref={scope} className={"ps-presence-scope" + place.classes} data-presence-path={path} style={place.style}>
    {place.hold ?? place.chip}
    <div className="ps-presence-body" inert={place.held}>{children}</div>
  </div>;
}

/** A field occurrence's own fieldset as a place: its structure stays as it is, the marker sits
 * just before it, and the fieldset is read-only while another tab holds it. */
export function PresenceFieldset({path, className, style, children, ...attributes}: ComponentProps<"fieldset"> & {path?: string}) {
  const element = useRef<HTMLFieldSetElement>(null);
  const place = usePresencePlace(path, element);
  return <>
    {place.chip && <div className="ps-presence-anchor" style={place.style}>{place.chip}</div>}
    {place.hold && <div style={place.style}>{place.hold}</div>}
    <fieldset {...attributes} ref={element} className={(className ?? "") + (place.classes ? " ps-presence-place" + place.classes : "")}
      style={place.style ? {...style, ...place.style} : style} data-presence-path={path} inert={place.held}>{children}</fieldset>
  </>;
}
