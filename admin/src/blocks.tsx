import {useEffect, useId, useMemo, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {useDeskLanguage, useMessages} from "./desk-language";
import {blockMessages} from "./block-messages";
import {errorText, parseJSON, writeJSON} from "./api";
import type {Session} from "./api";
import {MediaPicker} from "./features/media";
import type {MediaPick} from "./features/media";
import {editorMessages} from "./features/editor/editor-messages";
import {ReferencePicker, referenceID, useReferenceSummaries} from "./reference-picker";
import {RichTextEditor} from "./rich-editor";
import {ClassicBody} from "./classic-body";
import {readClassicDocument} from "./classic-document";
import {headingLevel, plainHeadingDocument, toEditorRuns} from "./rich-document";
import {SectionControl} from "./sections";
import {WordPressSource} from "./wordpress-source";
import type {SectionPin} from "./sections";
import type {FlexibleRowChoice} from "./fields";

type ObjectValue = Record<string, unknown>;
const format = "pressprout.blocks";
function object(value: unknown): ObjectValue | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as ObjectValue : undefined;
}
const str = (value: unknown) => typeof value === "string" ? value : "";
const imageTextLimits = {alt: 2048, caption: 8192};
const excerptLimit = 16 * 1024;
const resourceSummaryType = "library.resource-summary";
const resourceLabelLimit = 4096;
const listType = "core.list";
const fieldRowType = "core.field-row";
const sectionType = "core.section";
const headingType = "core.heading";
const listDepthLimit = 8;
const listItemLimit = 1000;
const numberingStyles = ["1", "a", "A", "i", "I"];
const encoder = new TextEncoder();
export const emptyBody = () => writeJSON({format, version: 1, blocks: []}, true);



function plainDocumentText(document: unknown): string | undefined {
  const paragraphs = object(document)?.content;
  if (!Array.isArray(paragraphs)) return;
  const lines: string[] = [];
  for (const paragraph of paragraphs) {
    const node = object(paragraph);
    if (node?.type !== "paragraph") return;
    const runs = node.content ?? [];
    if (!Array.isArray(runs)) return;
    let text = "";
    for (const run of runs) {
      const node = object(run);
      if (!node || (Array.isArray(node.marks) && node.marks.length)) return;
      if (node.type === "hardBreak") text += "\n";
      else if (node.type === "text" && typeof node.text === "string") text += node.text;
      else return;
    }
    lines.push(text);
  }
  return lines.join("\n");
}

function NativeTextBlock({block, paragraph, locale, disabled, defer, change}: {
  block:ObjectValue; paragraph:boolean; locale:string; disabled:boolean; defer:boolean; change:(block:ObjectValue)=>void;
}) {
  const attrs = object(block.attrs) ?? {};
  const host = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(!defer);
  useEffect(() => {
    if (!defer || visible || !host.current) return;
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) {setVisible(true); observer.disconnect();}
    }, {rootMargin:"300px"});
    observer.observe(host.current);
    return () => observer.disconnect();
  }, [defer, visible]);
  const [live, setLive] = useState<{text:string; document:unknown}>();
  const text = str(attrs.text);
  const document = paragraph ? live?.text === text ? live.document : plainHeadingDocument(text) : attrs.document;
  return <div ref={host} className={paragraph ? "ps-native-paragraph" : undefined}><RichTextEditor persistent={!defer || visible} locale={locale} readOnly={disabled}
    label={paragraph ? "Paragraph text" : attrs.blockquote === true ? "Quotation text" : "Rich text"}
    value={document} onChange={document => {
      const plain = paragraph ? plainDocumentText(document) : undefined;
      if (plain !== undefined) {
        // Keep the live paragraph structure and undo state while plain text stays native.
        setLive({text:plain, document});
        change({...block, attrs:{...attrs, text:plain}});
      } else change({...block, type:"core.rich-text", version:1,
        attrs:paragraph ? {document} : {...attrs, document}});
    }}/></div>;
}

export function newID() {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
  // Older local development origins expose getRandomValues without randomUUID.
  const id = crypto.getRandomValues(new Uint8Array(16));
  id[6] = (id[6] & 15) | 64;
  id[8] = (id[8] & 63) | 128;
  const hex = Array.from(id, byte => byte.toString(16).padStart(2, "0")).join("");
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

export function move<T>(items: T[], from: number, to: number) {
  const reordered = [...items];
  const [item] = reordered.splice(from, 1);
  reordered.splice(to, 0, item);
  return reordered;
}

function bodyBlocks(doc: ObjectValue | undefined): unknown[] | undefined {
  return doc?.format === format && doc.version === 1 && Array.isArray(doc.blocks) ? doc.blocks : undefined;
}

function isImage(block: ObjectValue | undefined): boolean {
  return block?.type === "core.image" && block.version === 1;
}

function imageProblem(block: ObjectValue): string {
  const attrs = object(block.attrs);
  if (!referenceID(str(attrs?.version_id))) return "Choose a media version for each image block or remove the empty block.";
  if (typeof attrs?.alt !== "string" || typeof attrs.caption !== "string" || attrs.alt.includes("\0") || attrs.caption.includes("\0")) {
    return "Image blocks require plain-text alt text and a caption. Either can be empty.";
  }
  if (encoder.encode(attrs.alt).length > imageTextLimits.alt) return `Image alt text must be at most ${imageTextLimits.alt} UTF-8 bytes.`;
  if (encoder.encode(attrs.caption).length > imageTextLimits.caption) return `Image captions must be at most ${imageTextLimits.caption} UTF-8 bytes.`;
  if (attrs.decorative !== undefined && typeof attrs.decorative !== "boolean") return "The decorative image setting must be true or false.";
  if (attrs.decorative && attrs.alt !== "") return "Decorative images require empty alt text.";
  if (Object.keys(attrs).some(key => !["version_id", "alt", "caption", "decorative"].includes(key)) ||
      Object.keys(block).some(key => !["id", "type", "version", "attrs", "children"].includes(key)) ||
      (block.children != null && (!Array.isArray(block.children) || block.children.length !== 0))) {
    return "This image block contains unsupported attributes or children.";
  }
  return "";
}

function isResourceSummary(block: ObjectValue | undefined): boolean {
  return block?.type === resourceSummaryType && block.version === 1;
}

function resourceSummaryProblem(block: ObjectValue): string {
  const attrs = object(block.attrs);
  if (!attrs || !referenceID(str(attrs.content_id))) return "Choose a resource for each summary block or remove the empty block.";
  if (attrs.label !== undefined && (typeof attrs.label !== "string" || /^\p{White_Space}*$/u.test(attrs.label) || /\p{Cc}/u.test(attrs.label))) {
    return "Enter resource summary link text without control characters, or leave it blank.";
  }
  if (encoder.encode(str(attrs.label)).length > resourceLabelLimit) {
    return `Resource summary link text must be at most ${resourceLabelLimit} UTF-8 bytes.`;
  }
  if (Object.keys(attrs).some(key => !["content_id", "label"].includes(key)) ||
      Object.keys(block).some(key => !["id", "type", "version", "attrs", "children"].includes(key)) ||
      (block.children != null && (!Array.isArray(block.children) || block.children.length !== 0))) {
    return "This resource summary contains unsupported attributes or children.";
  }
  return "";
}

function knownBlockProblem(block: ObjectValue): string {
  if (isImage(block)) return imageProblem(block);
  if (isResourceSummary(block)) return resourceSummaryProblem(block);
  if (block.type === sectionType && !readSectionPin(object(block.attrs))) return "Choose a saved revision for each reusable section or remove the empty block.";
  return "";
}

function readSectionPin(attrs: ObjectValue | undefined): SectionPin | undefined {
  const sectionID = referenceID(str(attrs?.section_id)), revision = attrs?.revision;
  if (sectionID && typeof revision === "number" && Number.isSafeInteger(revision) && revision > 0) {
    return {section_id:sectionID, revision};
  }
}

interface ListItem {
  id: string;
  content: unknown[];
  list?: ListAttributes;
}

interface ListAttributes {
  ordered: boolean;
  start?: number | string;
  reversed?: boolean;
  type?: string;
  items: ListItem[];
}

const isList = (block: ObjectValue | undefined) => block?.type === listType && block.version === 1;
const newListItem = (): ListItem => ({id: newID(), content: [{type: "text", text: "Text"}]});
const newList = (ordered: boolean): ListAttributes => ({ordered, items: [newListItem()]});
const hasOnlyKeys = (value: ObjectValue, keys: string[]) => Object.keys(value).every(key => keys.includes(key));
const validListStart = (value: unknown) => typeof value === "number" && Number.isInteger(value) && value >= -2147483648 && value <= 2147483647;
const listStartProblem = "Enter a whole number from -2147483648 through 2147483647, or leave the first number blank.";

function listAttributes(block: ObjectValue): ListAttributes | undefined {
  if (!hasOnlyKeys(block, ["id", "type", "version", "attrs", "children"]) ||
      (block.children != null && (!Array.isArray(block.children) || block.children.length))) return;

  const ids = new Set<string>();
  function matches(value: unknown, depth: number): value is ListAttributes {
    const list = object(value);
    if (!list || depth > listDepthLimit || !hasOnlyKeys(list, ["ordered", "start", "reversed", "type", "items"]) ||
        typeof list.ordered !== "boolean" || !Array.isArray(list.items) ||
        (list.start !== undefined && (!list.ordered || (typeof list.start !== "number" && typeof list.start !== "string"))) ||
        (list.reversed !== undefined && (!list.ordered || typeof list.reversed !== "boolean")) ||
        (list.type !== undefined && (!list.ordered || !numberingStyles.includes(str(list.type))))) return false;
    return list.items.every(entry => {
      const item = object(entry);
      const id = referenceID(str(item?.id));
      if (!item || !id || ids.has(id) || ids.size === listItemLimit || !hasOnlyKeys(item, ["id", "content", "list"]) ||
          !Array.isArray(item.content)) return false;
      ids.add(id);
      return item.list === undefined || matches(item.list, depth + 1);
    });
  }

  return matches(block.attrs, 1) ? block.attrs : undefined;
}

function listItemIDs(list: ListAttributes): string[] {
  const ids: string[] = [];
  function collect(level: ListAttributes) {
    for (const item of level.items) {
      ids.push(item.id.toLowerCase());
      if (item.list) collect(item.list);
    }
  }
  collect(list);
  return ids;
}

function listProblem(list: ListAttributes): string {
  if (list.start !== undefined && !validListStart(list.start)) return listStartProblem;
  for (const item of list.items) {
    if (!toEditorRuns(item.content)) return "This list item contains unsupported text or formatting. Use Edit JSON to review it.";
    if (item.list) {
      const problem = listProblem(item.list);
      if (problem) return problem;
    }
  }
  return "";
}

// Keep saved extension attributes intact when an author edits a different block.
export function savedOpaqueBlocks(body: unknown): Set<string> {
  const result = new Set<string>();
  for (const entry of bodyBlocks(object(body)) ?? []) {
    const block = object(entry);
    if (block && knownBlockProblem(block)) result.add(str(block.id));
  }
  return result;
}

function editableImage(block: ObjectValue | undefined, savedOpaque: ReadonlySet<string>): boolean {
  return !!block && isImage(block) && (!savedOpaque.has(str(block.id)) || !imageProblem(block));
}

function editableResourceSummary(block: ObjectValue | undefined, savedOpaque: ReadonlySet<string>): boolean {
  return !!block && isResourceSummary(block) && (!savedOpaque.has(str(block.id)) || !resourceSummaryProblem(block));
}

export function blockEditorProblem(body: unknown, savedOpaque: ReadonlySet<string>): string {
  const doc = object(body);
  const nativeLists = registeredLists(doc);
  const rowBlockProblem = "Choose a flexible row block target or remove the block.";
  const nativeFieldRows = registeredFieldRows(doc);
  const fieldRowIDs = new Set(nativeFieldRows.map(referenceID));
  if (doc?.field_row_blocks !== undefined && (!Array.isArray(doc.field_row_blocks) ||
      fieldRowIDs.size !== doc.field_row_blocks.length || fieldRowIDs.has(""))) return rowBlockProblem;
  const blocks = bodyBlocks(doc) ?? [];
  const ids = new Set(blocks.map(entry => referenceID(str(object(entry)?.id))));
  let itemCount = 0;
  for (const entry of blocks) {
    const block = object(entry);
    if (!block || savedOpaque.has(str(block.id))) continue;
    const problem = knownBlockProblem(block);
    if (problem) return problem;
    if (fieldRowIDs.delete(str(block.id).toLowerCase()) && (!isFieldRow(block) || !readFieldRow(object(block.attrs)) ||
        !hasOnlyKeys(block,["id","type","version","attrs","children"]) ||
        (block.children != null && (!Array.isArray(block.children) || block.children.length)))) return rowBlockProblem;
    if (!nativeLists.some(id => id.toLowerCase() === str(block.id).toLowerCase())) continue;
    if (!isList(block)) return "Registered lists must use version 1 of the list block.";
    const list = listAttributes(block);
    if (!list) return "This list block contains unsupported data, too many items, or too many levels.";
    const listIssue = listProblem(list);
    if (listIssue) return listIssue;
    for (const id of listItemIDs(list)) {
      if (ids.has(id)) return "Each block and list item must have a unique ID.";
      ids.add(id);
      itemCount++;
      if (itemCount > listItemLimit) return `An article can have at most ${listItemLimit} list items.`;
    }
  }
  if (fieldRowIDs.size) return rowBlockProblem;
  return "";
}

function registeredLists(doc: ObjectValue | undefined) {
  return Array.isArray(doc?.list_blocks) ? doc.list_blocks.filter(id => typeof id === "string") : [];
}

function registeredFieldRows(doc: ObjectValue | undefined) {
  return Array.isArray(doc?.field_row_blocks) ? doc.field_row_blocks.filter(id => typeof id === "string") : [];
}

function isFieldRow(block: ObjectValue | undefined) {
  return block?.type === fieldRowType && block.version === 1;
}

function readFieldRow(attrs: ObjectValue | undefined) {
  if (!attrs || !hasOnlyKeys(attrs,["field_id","row_id"])) return "";
  const field = referenceID(str(attrs?.field_id));
  const row = referenceID(str(attrs?.row_id));
  return field && row ? `${field}/${row}` : "";
}

const rowChoiceKey = (row: FlexibleRowChoice) => `${row.fieldID}/${row.rowID}`;
const rowAttrs = (row: FlexibleRowChoice) => ({field_id:row.fieldID,row_id:row.rowID});

export function readBlockDocument(value: string) {
  try {
    const parsed:unknown = parseJSON(value);
    if (Array.isArray(parsed) && parsed.length <= 1000 && parsed.every(entry => {
      const block = object(entry);
      return !!block && hasOnlyKeys(block,["type","text"]) && typeof block.text === "string" &&
        (block.type === "paragraph" || block.type === "heading");
    })) return {doc:{format, version:1, blocks:parsed.map(block => ({id:newID(), type:"core."+block.type,
      version:block.type === "heading" ? 2 : 1, attrs:block.type === "heading"
        ? {level:2,document:plainHeadingDocument(block.text)} : {text:block.text}}))} as ObjectValue, problem:""};
    return {doc:object(parsed), problem:""};
  } catch (error) {return {doc:undefined, problem:errorText(error)};}
}

export function BlocksEditor({value, change, disabled, referenceScope, locale, savedOpaque, allowSections, sectionOnly, post, flexibleRows, focusFields, onSourceDirty, preferStructured = false, session}: {
  value: string; change: (value: string) => void; disabled: boolean; referenceScope: string; locale: string; savedOpaque: ReadonlySet<string>;
  /** With a session, new images come from the media picker, which copies the library alt text and caption. */
  session?: Session;
  allowSections?: boolean; sectionOnly?: boolean; post?: boolean; onSourceDirty?:(dirty:boolean)=>void; preferStructured?:boolean;
  flexibleRows?: FlexibleRowChoice[]; focusFields?:(row?:FlexibleRowChoice)=>void;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(blockMessages);
  const e = useMessages(editorMessages);
  const [pickingMedia, setPickingMedia] = useState(false);
  const excerptID = useId();
  const pinHelp = useId();
  const [showJSON, setShowJSON] = useState(false);
  const [structured,setStructured] = useState(preferStructured);
  const [sourcePending,setSourcePending] = useState(false);
  const insertMenu = useRef<HTMLDetailsElement>(null);
  useEffect(()=>{
    const outside = (event:PointerEvent) => {
      const menu=insertMenu.current, target=event.target;
      if (!menu?.open || !(target instanceof Element) || menu.contains(target)) return;
      menu.open=false;
      // Keep focus on an outside control when it was intentionally selected.
      if (!target.closest('button,a[href],input,select,textarea,summary,[tabindex],[contenteditable="true"]')) {
        requestAnimationFrame(()=>menu.querySelector("summary")?.focus());
      }
    };
    document.addEventListener("pointerdown",outside);
    return ()=>document.removeEventListener("pointerdown",outside);
  },[]);
  const forceStructured = preferStructured && disabled;
  const [writingPlaceholder] = useState(() => ({id:newID(), type:"core.rich-text", version:1,
    attrs:{document:{type:"doc", content:[{type:"paragraph"}]}}}));
  const [newImage, setNewImage] = useState("");
  const [rowToAdd, setRowToAdd] = useState("");
  const {doc, problem} = useMemo(() => readBlockDocument(value), [value]);
  const [excerptOpen,setExcerptOpen] = useState(()=>!!str(doc?.excerpt));
  const latestDocument = useRef(doc);
  latestDocument.current = doc;
  const storedBlocks = bodyBlocks(doc);
  const blocks = storedBlocks?.length === 0 ? [writingPlaceholder] : storedBlocks;
  const nativeLists = registeredLists(doc);
  const classicModel = useMemo(()=>storedBlocks && !sectionOnly ? readClassicDocument(storedBlocks,nativeLists) : undefined,[doc,sectionOnly]);
  const lastClassicModel = useRef(classicModel);
  if (classicModel) lastClassicModel.current=classicModel;
  const canvasModel = classicModel ?? (sourcePending ? lastClassicModel.current : undefined);
  const nativeFieldRows = registeredFieldRows(doc);
  const rowChoices = new Map(flexibleRows?.map(row=>[rowChoiceKey(row),row]));
  const selectedRow = rowChoices.get(rowToAdd);
  const rowOptions = flexibleRows?.map(row => <option key={rowChoiceKey(row)} value={rowChoiceKey(row)}>
    {t("{field} · Row {number} · {layout}",{field:row.fieldLabel,number:String(row.position),layout:row.layoutLabel})}
  </option>);
  const lists = new Map<string, ListAttributes>();
  for (const entry of blocks ?? []) {
    const block = object(entry);
    const id = str(block?.id);
    const list = block && nativeLists.some(listID => listID.toLowerCase() === id.toLowerCase()) && isList(block) ? listAttributes(block) : undefined;
    if (list) lists.set(id, list);
  }
  const canAddListItem = [...lists.values()].reduce((count, list) => count + listItemIDs(list).length, 0) < listItemLimit;
  const imageVersions = (blocks ?? []).flatMap(entry => {
    const block = object(entry);
    return editableImage(block, savedOpaque) ? [str(object(block?.attrs)?.version_id)] : [];
  });
  const images = useReferenceSummaries("media", referenceScope, imageVersions);
  const resourceIDs = (blocks ?? []).flatMap(entry => {
    const block = object(entry);
    return editableResourceSummary(block, savedOpaque) ? [str(object(block?.attrs)?.content_id)] : [];
  });
  const resources = useReferenceSummaries("article", referenceScope, resourceIDs);
  const update = (newBlocks: unknown[], listIDs?: string[], fieldRowIDs?: string[]) => {
    const next = {...doc, blocks: newBlocks.filter(entry => entry !== writingPlaceholder)};
    if (listIDs) Object.assign(next,{list_blocks:listIDs.length ? listIDs : undefined});
    if (fieldRowIDs) Object.assign(next,{field_row_blocks:fieldRowIDs.length ? fieldRowIDs : undefined});
    const serialized = writeJSON(next,true);
    change(serialized);
    return serialized;
  };
  const add = (type: string, ordered = false) => {
    const attrs = type === listType ? newList(ordered) : type === headingType ? {level: 2, document: plainHeadingDocument("")} : type === "core.rich-text" ?
      {document: {type: "doc", content: [{type: "paragraph"}]}} : type === "core.image" ?
        {version_id: "", alt: "", caption: ""} : type === resourceSummaryType ? {content_id: ""} : type === sectionType ? {} : {text: ""};
    const id = newID();
    if (type === "core.image") setNewImage(id);
    const listIDs = type === listType ? [...nativeLists, id] : undefined;
    update([...(blocks ?? []), {id, type, version: type === headingType ? 2 : 1, attrs}], listIDs);
  };
  const clip = (text: string, limit: number) => Array.from(text).slice(0, limit).join("");
  // Each picked version becomes an image block with its own copy of the library texts.
  const insertImages = (picks: MediaPick[]) => {
    if (!picks.length) return;
    update([...(blocks ?? []), ...picks.map(pick => ({id: newID(), type: "core.image", version: 1, attrs: {version_id: pick.version.version_id,
      alt: clip(pick.texts?.alt ?? "", imageTextLimits.alt), caption: clip(pick.texts?.caption ?? "", imageTextLimits.caption)}}))]);
  };
  const addMedia = () => session ? setPickingMedia(true) : add("core.image");
  return <div className="ps-block-editor" lang={deskLocale}>
    {/* The editor sits inside the draft form, and a form inside a form breaks the picker's search: render it in
        the body, and keep its submit from bubbling (through React) into the draft's onSubmit. */}
    {pickingMedia && session && createPortal(<div className="ps-media-picker-host" lang={deskLocale} onSubmit={event => event.stopPropagation()}>
      <MediaPicker session={session} title={t("Add media")} confirmLabel={e("Insert into article")} kind="image" multiple
        locale={locale || undefined} onSelect={picks => { setPickingMedia(false); insertImages(picks); }} onClose={() => setPickingMedia(false)}/>
    </div>, document.body)}
    <div className="ps-body-controls">
      <h3 className="visually-hidden">{t("Article body")}</h3>
      {blocks && !showJSON && !disabled && <div className="ps-body-insert-controls">
        <button type="button" className="btn btn-sm btn-outline-secondary" disabled={disabled || sourcePending} onClick={addMedia}>{t("Add media")}</button>
        <details ref={insertMenu} className="ps-insert-menu" onClick={event=>{
          if ((event.target as HTMLElement).closest("button")) {event.currentTarget.open=false;event.currentTarget.querySelector("summary")?.focus();}
        }} onKeyDown={event=>{
          if (event.key === "Escape") {event.preventDefault();event.stopPropagation();event.currentTarget.open=false;event.currentTarget.querySelector("summary")?.focus();}
        }}>
          <summary className="btn btn-sm">{t("Insert")}</summary>
      <div className="ps-actions ps-block-inserter d-flex flex-wrap gap-2">
        <button type="button" className="btn btn-sm btn-outline-secondary" disabled={disabled || sourcePending} onClick={() => add("core.paragraph")}>{t("Add paragraph")}</button>
        <button type="button" disabled={disabled || sourcePending} onClick={() => add("core.heading")}>{t("Add heading")}</button>
        <button type="button" className="ps-primary" disabled={disabled || sourcePending} onClick={() => add("core.rich-text")}>{t("Add rich text")}</button>
        <button type="button" disabled={disabled || sourcePending || !canAddListItem} onClick={() => add(listType)}>{t("Add bulleted list")}</button>
        <button type="button" disabled={disabled || sourcePending || !canAddListItem} onClick={() => add(listType, true)}>{t("Add numbered list")}</button>
        <button type="button" disabled={disabled || sourcePending} onClick={addMedia}>{t("Add image")}</button>
        {!sectionOnly && <button type="button" disabled={disabled || sourcePending} onClick={() => add(resourceSummaryType)}>{t("Add resource summary")}</button>}
        {allowSections && <button type="button" disabled={disabled || sourcePending || !locale.trim()} onClick={() => add(sectionType)}>{t("Add reusable section")}</button>}
      </div>
        </details>
      </div>}
      <div className="ps-body-view-controls">
        {classicModel && !showJSON && !forceStructured && <button type="button" className="ps-quiet" disabled={sourcePending} onClick={()=>setStructured(!structured)}>{t(structured ? "Writing canvas" : "Structured editor")}</button>}
        {blocks && <button type="button" className="ps-quiet" disabled={sourcePending} onClick={()=>setShowJSON(!showJSON)}>{t(showJSON ? "Visual editor" : "Edit JSON")}</button>}
      </div>
    </div>
    {(!blocks || showJSON) ? <>
      {!blocks && !problem && <p className="ps-muted">{t("This document format is not supported by the visual editor. You can edit its JSON.")}</p>}
      <textarea lang={locale || undefined} aria-label={t("Article body JSON")} className="ps-code" value={value} disabled={disabled} onChange={event => change(event.target.value)} />
      {problem && <p className="ps-muted">{t("Fix the JSON to return to the visual editor.")}</p>}
    </> : <>
      {canvasModel && !structured && !forceStructured ? <ClassicBody model={canvasModel} blocked={!classicModel} value={value} locale={locale} disabled={disabled} makeID={newID}
        change={(blocks,listIDs)=>update(blocks,listIDs)} onSourceDirty={dirty=>{setSourcePending(dirty);onSourceDirty?.(dirty);}}/>
        : blocks.map((value, index) => {
        const block = object(value);
        const attrs = object(block?.attrs);
        const replace = (next: ObjectValue, version = block?.version) =>
          update(blocks.map((entry, offset) => index === offset ? {...block, version, attrs: next} : entry));
        const type = str(block?.type);
        const plainHeading = type === headingType && block?.version === 1;
        const richHeading = type === headingType && block?.version === 2;
        const heading = plainHeading || richHeading;
        const paragraph = type === "core.paragraph" && block?.version === 1;
        const visualParagraph = paragraph && typeof attrs?.text === "string" && hasOnlyKeys(attrs, ["text"]);
        const rich = type === "core.rich-text" && block?.version === 1;
        const blockID = str(block?.id);
        const source = type === "wordpress.source" && block?.version === 1 && typeof attrs?.source_html === "string";
        const list = lists.get(blockID);
        const image = editableImage(block, savedOpaque);
        const resourceSummary = editableResourceSummary(block, savedOpaque);
        const section = type === sectionType && block?.version === 1;
        const fieldRow = isFieldRow(block) && nativeFieldRows.some(id=>id.toLowerCase() === blockID.toLowerCase());
        const referencedRow = fieldRow && rowChoices.get(readFieldRow(attrs));
        const imageVersion = str(attrs?.version_id);
        const imageID = referenceID(imageVersion);
        const summary = images.lookup(imageID);
        const resource = str(attrs?.content_id);
        const resourceID = referenceID(resource);
        const resourceDetails = resources.lookup(resourceID);
        return <section key={str(block?.id) || index} className={rich || visualParagraph ? "ps-block ps-writing-block" : "ps-block"}>
          <div className="ps-section-heading">
            <strong>{heading ? t("Heading") : paragraph ? t("Paragraph") : rich ? t(attrs?.blockquote === true ? "Quotation" : "Rich text") : image ? t("Image") :
              list ? t(list.ordered ? "Numbered list" : "Bulleted list") :
              resourceSummary ? t("Resource summary") : section ? t("Reusable section") : fieldRow ? t("Flexible row") : type || t("Extension block")}</strong>
            <div className="ps-actions">
              <button type="button" className="ps-icon btn btn-sm btn-light" aria-label={t("Move block {number} up").replace("{number}", String(index + 1))} disabled={disabled || index === 0} onClick={() => update(move(blocks, index, index - 1))}>↑</button>
              <button type="button" className="ps-icon btn btn-sm btn-light" aria-label={t("Move block {number} down").replace("{number}", String(index + 1))} disabled={disabled || index === blocks.length - 1} onClick={() => update(move(blocks, index, index + 1))}>↓</button>
              <button type="button" className="ps-quiet" disabled={disabled} onClick={() => {
                const listIDs = nativeLists.filter(id => id.toLowerCase() !== blockID.toLowerCase());
                const rowIDs = nativeFieldRows.filter(id => id.toLowerCase() !== blockID.toLowerCase());
                update(blocks.filter((_, offset) => index !== offset), listIDs.length !== nativeLists.length ? listIDs : undefined,
                  rowIDs.length !== nativeFieldRows.length ? rowIDs : undefined);
              }}>{t("Remove")}</button>
            </div>
          </div>
          {heading && <label>{t("Heading level")} <select aria-label={t("Heading level")} disabled={disabled} value={Number(attrs?.level) || 2} onChange={event => replace({...attrs, level: Number(event.target.value)})}>
            {[2, 3, 4, 5, 6].map(level => <option key={level} value={level}>H{level}</option>)}
          </select></label>}
          {plainHeading && <textarea lang={locale || undefined} aria-label={t("Heading text")} value={str(attrs?.text)} rows={1} disabled={disabled} onChange={event => replace({...attrs, text:event.target.value})}/>}
          {paragraph && !visualParagraph && <textarea lang={locale || undefined} aria-label={t("Paragraph text")} value={str(attrs?.text)} rows={3} disabled={disabled} onChange={event => replace({...attrs, text:event.target.value})}/>}
          {plainHeading && attrs && typeof attrs.text === "string" && headingLevel(attrs.level) && hasOnlyKeys(attrs, ["level", "text"]) &&
            <button type="button" className="ps-quiet" disabled={disabled}
              onClick={() => replace({level: attrs.level, document: plainHeadingDocument(str(attrs.text))}, 2)}>{t("Add heading formatting")}</button>}
          {richHeading && <RichTextEditor locale={locale} label="Heading text" mode="heading" value={attrs} readOnly={disabled}
            onChange={document => replace({...attrs, document})} />}
          {(rich || visualParagraph) && block && <NativeTextBlock block={block} paragraph={!!visualParagraph} locale={locale} disabled={disabled} defer={blocks.length > 24}
            change={next => update(blocks.map((entry, offset) => index === offset ? next : entry))}/>}
          {rich && <label><input type="checkbox" checked={attrs?.blockquote === true} disabled={disabled}
            onChange={event => replace({...attrs, blockquote:event.target.checked || undefined})}/> {t("Format as quotation")}</label>}
          {list && <ListEditor list={list} locale={locale} depth={1} canAdd={canAddListItem} disabled={disabled}
            change={next => replace({...next})} />}
          {fieldRow && <>
            {!referencedRow && <p className="ps-muted">{t("The referenced row is unavailable. Choose another row or remove this block.")}</p>}
            <label>{t("Flexible row")}<select disabled={disabled || !rowChoices.size}
              value={referencedRow ? rowChoiceKey(referencedRow) : ""} onChange={event => {
                const target = rowChoices.get(event.target.value);
                if (target) replace(rowAttrs(target));
              }}>
              {!referencedRow && <option value="" disabled>{t("Choose a flexible row")}</option>}
              {rowOptions}
            </select></label>
            {referencedRow && focusFields && <button type="button" onClick={()=>focusFields(referencedRow)}>{t("Go to referenced row")}</button>}
          </>}
          {image && <>
            <div lang="en" style={{display:"contents"}}><ReferencePicker key={referenceScope} kind="image" label="Inline image" value={imageVersion}
              summary={typeof summary === "object" ? summary : undefined} disabled={disabled} required
              autoOpen={!!blockID && newImage === blockID} loading={!!imageID && summary === undefined} loadFailed={summary === "failed"}
              onChange={version => {
                setNewImage("");
                replace({...attrs, version_id: version, alt: str(attrs?.alt), caption: str(attrs?.caption)});
              }} /></div>
            {typeof summary === "object" && summary.inlinePrepared === false &&
              <p className="ps-muted">{t("An administrator can prepare this version in Media to show it in previews and published articles.")}</p>}
            <label>{t("Alt text")}<input value={str(attrs?.alt)} lang={locale || undefined} disabled={disabled || attrs?.decorative === true}
              onChange={event => replace({...attrs, alt: event.target.value})} /></label>
            <label><input type="checkbox" checked={attrs?.decorative === true} disabled={disabled || !!str(attrs?.alt)}
              onChange={event => replace({...attrs, decorative: event.target.checked})} /> {t("Decorative image")}</label>
            <label>{t("Caption")}<textarea rows={2} value={str(attrs?.caption)} lang={locale || undefined} disabled={disabled}
              onChange={event => replace({...attrs, caption: event.target.value})} /></label>
          </>}
          {resourceSummary && <>
            <div lang="en" style={{display:"contents"}}><ReferencePicker key={JSON.stringify([referenceScope, locale])} kind="article" label="Resource" value={resource}
              articleFilter={{typeKey:"resource", locale}}
              summary={typeof resourceDetails === "object" ? resourceDetails : undefined} disabled={disabled || !locale.trim()} required
              autoOpen={false} loading={!!resourceID && resourceDetails === undefined} loadFailed={resourceDetails === "failed"}
              chooseLabel="Replace resource" missingMessage="Choose a resource or remove this summary block."
              onChange={content_id => replace({...attrs, content_id})} /></div>
            <label>{t("Custom link text (optional)")}<input value={str(attrs?.label)} lang={locale || undefined} disabled={disabled}
              onChange={event => {
                const next = {...attrs};
                if (event.target.value) next.label = event.target.value;
                else delete next.label;
                replace(next);
              }} /></label>
            <p className="ps-muted">{t("The site shows this block when Resource Tools is enabled and the selected resource is public.")}</p>
          </>}
          {section && <div lang="en" style={{display:"contents"}}><SectionControl key={locale} locale={locale} pinned={readSectionPin(attrs)} disabled={disabled}
            link={pin => replace({...pin})} copy={copied => {
              const current = latestDocument.current;
              const currentBlocks = bodyBlocks(current);
              const position = currentBlocks?.findIndex(entry => object(entry)?.id === blockID) ?? -1;
              const at = object(currentBlocks?.[position]);
              if (!currentBlocks || position < 0 || at?.type !== sectionType || writeJSON(at.attrs) !== writeJSON(attrs)) {
                throw new Error("The section block changed before its copy was ready.");
              }
              const next = [...currentBlocks];
              next.splice(position, 1, ...copied.blocks);
              const listIDs = [...registeredLists(current), ...(copied.list_blocks ?? [])];
              change(writeJSON({...current, blocks:next, list_blocks:listIDs.length ? listIDs : undefined}, true));
            }}/></div>}
          {source && <WordPressSource source={str(attrs?.source_html)} locale={locale}/>}
          {!source && !heading && !paragraph && !rich && !list && !image && !resourceSummary && !section && !fieldRow && <p className="ps-muted">{t("Extension data is preserved. Use Edit JSON to inspect it.")}</p>}
        </section>;
      })}
      {flexibleRows && <fieldset className="ps-field">
        <legend>{t("Add flexible row block")}</legend>
        {rowChoices.size > 0 ? <>
          <label>{t("Flexible row to insert")}<select value={selectedRow ? rowToAdd : ""} disabled={disabled}
            onChange={event=>setRowToAdd(event.target.value)}>
            <option value="">{t("Choose a flexible row")}</option>
            {rowOptions}
          </select></label>
          <button type="button" disabled={disabled || !selectedRow} onClick={() => {
            if (!selectedRow) return;
            const id = newID();
            update([...blocks,{id,type:fieldRowType,version:1,attrs:rowAttrs(selectedRow)}],undefined,[...nativeFieldRows,id]);
            setRowToAdd("");
          }}>{t("Add flexible row block")}</button>
          <p className="ps-muted">{t("Save the draft to keep the row values and body placement.")}</p>
        </> : <p className="ps-muted">{t("Add a public flexible row in Custom fields to place it in the body.")}</p>}
        {focusFields && <button type="button" onClick={()=>focusFields()}>{t("Go to custom fields")}</button>}
      </fieldset>}
      {images.failed && <button type="button" onClick={images.retry}>{t("Retry inline image details")}</button>}
      {resources.failed && <button type="button" onClick={resources.retry}>{t("Retry resource details")}</button>}
    </>}
    {post && blocks && <div>
      <label><input type="checkbox" checked={doc?.sticky === true} disabled={disabled} aria-describedby={pinHelp}
        onChange={event => change(writeJSON({...doc, sticky:event.target.checked ? true : undefined},true))}/>
        {" "}{t("Pin this post")}
      </label>
      <p id={pinHelp} className="ps-muted">{t("After publication, this post appears at the top of the main articles archive and the blog page.")}</p>
    </div>}
    {blocks && !showJSON && <>
      {!sectionOnly && <details className="ps-body-excerpt" open={excerptOpen} onToggle={event=>setExcerptOpen(event.currentTarget.open)} onInvalid={event=>{event.currentTarget.open=true;setExcerptOpen(true);}}>
        <summary>{t("Excerpt (optional)")}</summary>
        <label className="visually-hidden" htmlFor={excerptID}>{t("Excerpt (optional)")}</label>
        <textarea id={excerptID} lang={locale || undefined} rows={3} value={str(doc?.excerpt)} disabled={disabled}
          aria-describedby={`${excerptID}-help`} ref={field => {
            if (!field) return;
            const value = field.value;
            const problem = /(?![\t\n\r])\p{Cc}|[\uFFFE\uFFFF]|\p{Cs}/u.test(value)
              ? t("Use plain text with valid characters in the excerpt.")
              : encoder.encode(value).length > excerptLimit ? t("Use at most {limit} UTF-8 bytes.", {limit: excerptLimit}) : "";
            field.setCustomValidity(problem);
          }} onChange={event => {
            const excerpt = event.target.value;
            const next = {...doc};
            if (/^\p{White_Space}*$/u.test(excerpt)) delete next.excerpt;
            else next.excerpt = excerpt;
            change(writeJSON(next, true));
          }}/>
        <p className="ps-muted" id={`${excerptID}-help`}>{t("Leave blank to generate a preview from the article body.")}</p>
      </details>}

    </>}

  </div>;
}

function ListEditor({list, locale, depth, canAdd, disabled, change, remove}: {
  list: ListAttributes; locale: string; depth: number; canAdd: boolean; disabled: boolean;
  change: (list: ListAttributes) => void; remove?: () => void;
}) {
  const updateItems = (items: ListItem[]) => change({...list, items});
  return <fieldset className="ps-rich" lang="en" disabled={disabled}>
    <legend>{depth === 1 ? "List" : "Nested list"}</legend>
    <div className="ps-form-row">
      <label>List style<select aria-label="List style" value={list.ordered ? "numbered" : "bulleted"} onChange={event => {
        const ordered = event.target.value === "numbered";
        change(ordered ? {...list, ordered} : {ordered, items: list.items});
      }}>
        <option value="bulleted">Bulleted</option>
        <option value="numbered">Numbered</option>
      </select></label>
      {list.ordered && <>
        <label>First number<input type="text" inputMode="numeric" value={list.start ?? ""} onChange={event => {
          const entered = event.target.value;
          const number = Number(entered);
          const start = entered === "" ? undefined : /^-?\d+$/.test(entered) && validListStart(number) ? number : entered;
          change({...list, start});
        }} /></label>
        <label>Numbering style<select aria-label="Numbering style" value={list.type ?? "1"} onChange={event => {
          change({...list, type: event.target.value === "1" ? undefined : event.target.value});
        }}>
          {numberingStyles.map(style => <option key={style}>{style}</option>)}
        </select></label>
        <label className="ps-checkbox"><input type="checkbox" checked={list.reversed === true}
          onChange={event => change({...list, reversed: event.target.checked || undefined})} /> Count down</label>
      </>}
    </div>
    {list.items.map((item, index) => {
      const label = `Item ${index + 1}`;
      const replace = (next: ListItem) => updateItems(list.items.map(entry => entry.id === item.id ? next : entry));
      return <fieldset className="ps-rich" key={item.id}>
        <legend>{label}</legend>
        <div className="ps-actions">
          <button type="button" className="ps-icon" aria-label={`Move ${label.toLowerCase()} up`} disabled={index === 0}
            onClick={() => updateItems(move(list.items, index, index - 1))}>↑</button>
          <button type="button" className="ps-icon" aria-label={`Move ${label.toLowerCase()} down`} disabled={index === list.items.length - 1}
            onClick={() => updateItems(move(list.items, index, index + 1))}>↓</button>
          <button type="button" className="ps-quiet" aria-label={`Remove ${label.toLowerCase()}`}
            onClick={() => updateItems(list.items.filter(entry => entry.id !== item.id))}>Remove item</button>
        </div>
        <RichTextEditor locale={locale} label="Item text" mode="inline" value={item.content} readOnly={disabled}
          onChange={content => { if (Array.isArray(content)) replace({...item, content}); }} />
        {item.list ? <ListEditor list={item.list} locale={locale} depth={depth + 1} canAdd={canAdd} disabled={disabled}
          change={next => replace({...item, list: next})} remove={() => replace({...item, list: undefined})} /> :
          <button type="button" className="ps-quiet" disabled={!canAdd || depth === listDepthLimit}
            onClick={() => replace({...item, list: newList(false)})}>Add nested list</button>}
      </fieldset>;
    })}
    <div className="ps-actions">
      <button type="button" disabled={!canAdd} onClick={() => updateItems([...list.items, newListItem()])}>Add item</button>
      {remove && <button type="button" className="ps-quiet" onClick={remove}>Remove nested list</button>}
    </div>
  </fieldset>;
}
