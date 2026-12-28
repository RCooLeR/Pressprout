import {cleanDesign, readDesign, writeDesign} from "./features/editor/fields/design-model";
import type {Design, DesignCatalog} from "./features/editor/fields/design-model";
import {useEffect, useId, useLayoutEffect, useMemo, useRef, useState} from "react";
import type {ReactNode} from "react";
import {createPortal} from "react-dom";
import {useDeskLanguage, useMessages} from "./desk-language";
import {blockMessages} from "./block-messages";
import {errorText, parseJSON, writeJSON, can} from "./api";
import type {Session} from "./api";
import {MediaPicker} from "./features/media";
import type {MediaPick} from "./features/media";
import {MediaThumbnail} from "./features/media/media-thumbnail";
import {editorMessages} from "./features/editor/editor-messages";
import {BlockCanvas} from "./features/editor/blocks/block-canvas";
import type {CanvasBlock} from "./features/editor/blocks/block-canvas";
import {BlockIcon} from "./features/editor/blocks/block-icons";
import {blockEditorMessages} from "./features/editor/blocks/block-editor-messages";
import type {BlockEditorMessage} from "./features/editor/blocks/block-editor-messages";
import {blockPatterns, blockText, documentOutline, duplicateBlock, excerpt, inserterItems, kindLabels, listItemCount, listLabel, newBlock,
  patternBlocks, slashQuery, targetLabels, transformBlock, transformTargets} from "./features/editor/blocks/block-model";
import type {BlockKind, InsertableBlock, NewBlocks} from "./features/editor/blocks/block-model";
import {useDocumentHistory} from "./features/editor/blocks/document-history";
import type {BodySnapshot, HistoryAction} from "./features/editor/blocks/document-history";
import {savedPatternBlocks, useSavedPatterns} from "./features/editor/blocks/saved-patterns";
import {CreatePatternDialog} from "./features/editor/blocks/create-pattern";
import type {PatternCandidate} from "./features/editor/blocks/create-pattern";
import {preferencesAccount, rememberEditor, rememberedEditor, useEditorPreferences} from "./features/editor/editor-preferences";
import type {EditorMode} from "./features/editor/blocks/editor-mode";
import {MenuButton} from "./features/editor/blocks/ui/menu-button";
import {ReferencePicker, referenceID, useReferenceSummaries} from "./reference-picker";
import {ProductReferencePicker, useProductReferenceContext} from "./product-reference-picker";
import {productBlockType, productReferenceProblem} from "./product-reference-client";
import {RichTextEditor} from "./rich-editor";
import {ClassicBody} from "./classic-body";
import {ClassicImageViews} from "./classic-image-views";
import type {ImageAttrs} from "./classic-image-views";
import {ClassicImages} from "./classic-images";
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

/**
 * The body a type without the block editor saves: the blocks go, with the lists that name some of
 * them. Everything else the document holds stays: excerpt, SEO fields, the design of field rows.
 */
export function withoutBlocks(body: string): string {
  const doc = object(parseJSON(body));
  if (doc?.format !== format) return emptyBody();
  return writeJSON({...doc, blocks: [], list_blocks: undefined, field_row_blocks: undefined}, true);
}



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
  if (block.type === productBlockType && block.version === 1 && productReferenceProblem(block)) return "Choose a product for each reference block or remove the empty block.";
  if (block.type === sectionType && !readSectionPin(object(block.attrs))) return "Choose a saved revision for each reusable section or remove the empty block.";
  return "";
}

// An existing anchor wins over one in a copied block, just as when expanding linked sections.
function copiedDesign(existing: unknown, additions: Record<string, Design>, replacedID?: string) {
  const map = {...object(existing)};
  const anchors = new Set<string>();
  for (const [id, settings] of Object.entries(map)) {
    if (id.toLowerCase() === replacedID?.toLowerCase()) delete map[id];
    else anchors.add(str(object(settings)?.anchor));
  }
  for (const [id, settings] of Object.entries(additions)) {
    const next = settings.anchor && anchors.has(settings.anchor) ? cleanDesign({...settings, anchor: undefined}) : settings;
    if (next) map[id] = next;
    if (settings.anchor) anchors.add(settings.anchor);
  }
  return Object.keys(map).length ? map : undefined;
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


/** What the block canvas reports to the edit screen: whether it shows, and the selected block. */
export interface BlockCanvasState {active: boolean; selected: string}

// The media picker inserts image blocks (block editor), replaces an image block, inserts images at the
// classic editor's caret, or replaces a classic image.
type Picking = {kind: "insert"; at: number} | {kind: "replace"; id: string} | {kind: "classic"} | {kind: "classic-replace"; key: number};

const kindIcon = (kind: BlockKind, list?: ListAttributes) => kind === "list" ? list?.ordered ? "numbered-list" : "bulleted-list" : kind;

export function BlocksEditor({value, change, disabled, referenceScope, locale, savedOpaque, allowSections, sectionOnly, post, flexibleRows, focusFields,
  onSourceDirty, preferStructured = false, session, articleID = "", defaultEditor, rememberKey = "", inspectorHost, onCanvasState, onShowSettings, designCatalog, publicURL}: {
  value: string; change: (value: string) => void;
  /** The active theme's design scale; blocks then have a Design tab in their settings. */
  designCatalog?: DesignCatalog;
  /** The article's public address, for anchor links. */
  publicURL?: string; disabled: boolean; referenceScope: string; locale: string; savedOpaque: ReadonlySet<string>;
  /** With a session, new images come from the media picker, which copies the library alt text and caption. */
  session?: Session;
  articleID?: string;
  allowSections?: boolean; sectionOnly?: boolean; post?: boolean; onSourceDirty?:(dirty:boolean)=>void; preferStructured?:boolean;
  flexibleRows?: FlexibleRowChoice[]; focusFields?:(row?:FlexibleRowChoice)=>void;
  /** The content type's editor: "classic" (the default) or "block". */
  defaultEditor?: EditorMode;
  /** The article ID under which the account's preferences remember the author's editor choice. */
  rememberKey?: string;
  /** Where the block settings show (the edit screen's sidebar); without it they show under the canvas. */
  inspectorHost?: HTMLElement | null;
  onCanvasState?: (state: BlockCanvasState) => void;
  /** Asks the edit screen to bring the block settings into view. */
  onShowSettings?: () => void;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const products = useProductReferenceContext(session, articleID, referenceScope);
  const t = useMessages(blockMessages);
  const b = useMessages(blockEditorMessages);
  const e = useMessages(editorMessages);
  const [picking, setPicking] = useState<Picking>();
  const [imageViews] = useState(() => new ClassicImageViews());
  const excerptID = useId();
  const pinHelp = useId();
  const modeHint = useId();
  const [showJSON, setShowJSON] = useState(false);
  // The account's preferences may load after the editor opens; until the author picks an editor
  // here, the remembered choice applies once it arrives.
  const preferences = useEditorPreferences(session ? preferencesAccount(session) : "");
  const remembered = session ? rememberedEditor(preferences.preferences, rememberKey) : undefined;
  const [choice, setChoice] = useState<EditorMode | undefined>();
  const [sourcePending,setSourcePending] = useState(false);
  const [selected, setSelected] = useState("");
  // The block "Create pattern" started from, while its dialog is open.
  const [creatingPattern, setCreatingPattern] = useState("");
  const [listProblem, setListProblem] = useState("");
  useEffect(() => setListProblem(""), [value]);
  const [patternNotice, setPatternNotice] = useState("");
  const history = useDocumentHistory();
  const savedPatterns = useSavedPatterns(can(session, "content") && !disabled, locale, (document, at) => {
    const created = savedPatternBlocks(document, newID);
    return created && fitsListBudget(created) ? placed(created, at, 0, "", "pattern") : undefined;
  });
  const root = useRef<HTMLDivElement>(null);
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
  // A new draft remembers its choice once it is saved and has an ID.
  useEffect(() => { if (choice && rememberKey && session) rememberEditor(rememberKey, choice); }, [rememberKey]);
  // Another article starts with an empty history.
  useEffect(() => { history.clear(); }, [rememberKey, history.clear]);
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
  const preferred: EditorMode = choice ?? remembered ?? (preferStructured ? "block" : defaultEditor ?? "classic");
  const classicMode = !!canvasModel && preferred === "classic" && !forceStructured;
  const canvasActive = !!blocks && !showJSON && !classicMode;
  const selectedID = canvasActive && blocks.some(entry => str(object(entry)?.id) === selected) ? selected : "";
  const reportCanvas = useRef(onCanvasState);
  reportCanvas.current = onCanvasState;
  useLayoutEffect(() => { reportCanvas.current?.({active: canvasActive, selected: selectedID}); }, [canvasActive, selectedID]);
  useEffect(() => () => reportCanvas.current?.({active: false, selected: ""}), []);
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
  const listItemsUsed = [...lists.values()].reduce((count, list) => count + listItemIDs(list).length, 0);
  const canAddListItem = listItemsUsed < listItemLimit;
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
  const snapshot = (source = doc): BodySnapshot => ({
    blocks:(bodyBlocks(source) ?? []).map(entry => object(entry) ?? {}), lists:registeredLists(source),
    rows:registeredFieldRows(source), design:object(source?.design),
  });
  // A structural edit (an action) is recorded for document undo; text edits keep their editor's own undo.
  const update = (newBlocks: unknown[], listIDs?: string[], fieldRowIDs?: string[], action?: HistoryAction, additions?: Record<string, Design>) => {
    const next = {...doc, blocks: newBlocks.filter(entry => entry !== writingPlaceholder)};
    if (additions) Object.assign(next, {design: copiedDesign(doc?.design, additions)});
    if (listIDs) Object.assign(next,{list_blocks:listIDs.length ? listIDs : undefined});
    if (fieldRowIDs) Object.assign(next,{field_row_blocks:fieldRowIDs.length ? fieldRowIDs : undefined});
    if (action) history.record(action, snapshot(), snapshot(next));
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
  // Select a block and focus it once the canvas shows it (an insert can switch the canvas on).
  const focusBlock = (id: string) => {
    setSelected(id);
    requestAnimationFrame(() => root.current?.querySelector<HTMLElement>(`.ps-block[data-block-id="${CSS.escape(id)}"]`)?.focus());
  };
  // Each picked version becomes an image block with its own copy of the library texts.
  const insertImages = (picks: MediaPick[], at = blocks?.length ?? 0) => {
    if (!picks.length || !blocks) return;
    const created = picks.map(pick => ({id: newID(), type: "core.image", version: 1, attrs: {version_id: pick.version.version_id,
      alt: clip(pick.texts?.alt ?? "", imageTextLimits.alt), caption: clip(pick.texts?.caption ?? "", imageTextLimits.caption)}}));
    update([...blocks.slice(0, at), ...created, ...blocks.slice(at)], undefined, undefined, "insert");
    focusBlock(created[created.length - 1].id);
  };
  // A replacement keeps the block's own texts; empty ones take the library's.
  const replaceImage = (id: string, pick: MediaPick | undefined) => {
    const index = blocks?.findIndex(entry => str(object(entry)?.id) === id) ?? -1;
    const block = object(blocks?.[index]);
    if (!pick || !blocks || !block) return;
    const attrs = object(block.attrs) ?? {};
    update(blocks.map((entry, offset) => offset !== index ? entry : {...block, attrs: {...attrs, version_id: pick.version.version_id,
      alt: attrs.decorative === true ? "" : str(attrs.alt) || clip(pick.texts?.alt ?? "", imageTextLimits.alt),
      caption: str(attrs.caption) || clip(pick.texts?.caption ?? "", imageTextLimits.caption)}}));
  };
  const addMedia = (at?: number) => !session ? add("core.image")
    : setPicking(classicMode && at === undefined ? {kind: "classic"} : {kind: "insert", at: at ?? blocks?.length ?? 0});
  const pickedImage = (pick: MediaPick): ImageAttrs => ({versionID: pick.version.version_id, alt: clip(pick.texts?.alt ?? "", imageTextLimits.alt),
    caption: clip(pick.texts?.caption ?? "", imageTextLimits.caption), decorative: false});
  // Images go in at the classic editor's caret; with its code view open, after the last block.
  const insertClassicImages = (picks: MediaPick[]) => {
    if (picks.length && !imageViews.commands?.insert(picks.map(pickedImage))) insertImages(picks);
  };
  // A replacement keeps the image's own texts; empty ones take the library's.
  const replaceClassicImage = (key: number, pick: MediaPick | undefined) => {
    const current = imageViews.view(key)?.attrs;
    if (!pick || !current) return;
    const library = pickedImage(pick);
    imageViews.commands?.update(key, {versionID: library.versionID, alt: current.decorative ? "" : current.alt || library.alt,
      caption: current.caption || library.caption});
  };
  const chooseMode = (mode: EditorMode) => {
    setChoice(mode);
    if (session) rememberEditor(rememberKey, mode);
  };
  const pickerFor = picking && blocks ? picking.kind === "replace" ? object(blocks.find(entry => str(object(entry)?.id) === picking.id)) : undefined : undefined;
  const replacing = picking?.kind === "replace" ? str(object(pickerFor?.attrs)?.version_id)
    : picking?.kind === "classic-replace" ? imageViews.view(picking.key)?.attrs.versionID ?? "" : "";

  // --- Block canvas ---
  const blockIndex = (id: string) => blocks?.findIndex(entry => str(object(entry)?.id) === id) ?? -1;
  const kindOf = (block: ObjectValue | undefined): BlockKind => {
    const type = str(block?.type), attrs = object(block?.attrs), id = str(block?.id);
    if (type === headingType && (block?.version === 1 || block?.version === 2)) return "heading";
    if (type === "core.paragraph" && block?.version === 1) return "paragraph";
    if (type === "core.rich-text" && block?.version === 1) return attrs?.blockquote === true ? "quote" : "rich-text";
    if (lists.has(id)) return "list";
    if (editableImage(block, savedOpaque)) return "image";
    if (editableResourceSummary(block, savedOpaque)) return "resource";
    if (type === productBlockType && block?.version === 1 && (!savedOpaque.has(id) || !productReferenceProblem(block))) return "product";
    if (type === sectionType && block?.version === 1) return "section";
    if (isFieldRow(block) && nativeFieldRows.some(row => row.toLowerCase() === id.toLowerCase())) return "field-row";
    if (type === "wordpress.source" && block?.version === 1 && typeof attrs?.source_html === "string") return "source";
    return "extension";
  };
  // Transforms rewrite only native shapes the format defines; saved data the desk preserves stays as it is.
  const transformable = (block: ObjectValue, kind: BlockKind) => {
    const attrs = object(block.attrs);
    if (!attrs || savedOpaque.has(str(block.id))) return false;
    if (kind === "paragraph") return hasOnlyKeys(attrs, ["text"]) && typeof attrs.text === "string";
    if (kind === "heading") return block.version === 1 ? hasOnlyKeys(attrs, ["level", "text"]) : hasOnlyKeys(attrs, ["level", "document"]);
    if (kind === "rich-text" || kind === "quote") return hasOnlyKeys(attrs, ["document", "blockquote"]);
    return kind === "list";
  };
  const placed = (created: NewBlocks, at: number, replacing = 0, removedList = "", action: HistoryAction = "insert", design?: Design) => {
    if (!blocks) return;
    const listIDs = created.lists.length || removedList ? [...nativeLists.filter(id => id.toLowerCase() !== removedList.toLowerCase()), ...created.lists] : undefined;
    const rowIDs = created.fieldRows.length ? [...nativeFieldRows, ...created.fieldRows] : undefined;
    const firstID = str(created.blocks[0]?.id);
    update([...blocks.slice(0, at), ...created.blocks, ...blocks.slice(at + replacing)], listIDs ? [...new Set(listIDs)] : undefined,
      rowIDs, action, design && firstID ? {[firstID]: design} : undefined);
    return firstID || undefined;
  };
  const newItems = (created: NewBlocks) => created.blocks.reduce((count, block) => count + (created.lists.includes(str(block.id))
    ? listItemCount(block.attrs as ListAttributes) : 0), 0);
  const fitsListBudget = (created: NewBlocks, freed = 0) => listItemsUsed - freed + newItems(created) <= listItemLimit;
  // Inserts a new block at the position, or in place of `replacing` blocks there (the "/" menu's paragraph).
  const insertBlock = (key: InsertableBlock, at: number, replacing = 0) => {
    if (key === "image" && session && !replacing) { setPicking({kind: "insert", at}); return; }
    const row = key === "field-row" ? flexibleRows?.[0] : undefined;
    if (key === "field-row" && !row) return;
    const created = newBlock(key, newID, row && rowAttrs(row));
    if (!fitsListBudget(created)) return;
    const id = placed(created, at, replacing);
    // From the "/" menu an image starts empty, then the picker opens to fill it.
    if (key === "image" && id) {
      if (session) setPicking({kind: "replace", id});
      else setNewImage(id);
    }
    return id;
  };
  const removeBlock = (id: string) => {
    const index = blockIndex(id);
    if (!blocks || index < 0) return;
    const listIDs = nativeLists.filter(entry => entry.toLowerCase() !== id.toLowerCase());
    const rowIDs = nativeFieldRows.filter(entry => entry.toLowerCase() !== id.toLowerCase());
    update(blocks.filter((_, offset) => index !== offset), listIDs.length !== nativeLists.length ? listIDs : undefined,
      rowIDs.length !== nativeFieldRows.length ? rowIDs : undefined, "remove");
  };
  const outline = documentOutline((blocks ?? []).map(entry => {
    const block = object(entry) ?? {};
    return {block, kind: kindOf(block), list: lists.get(str(block.id))};
  }));
  const canvasBlocks: CanvasBlock[] = !canvasActive ? [] : blocks.map((value, index) => {
    const block = object(value) ?? {};
    const attrs = object(block.attrs);
    const replace = (next: ObjectValue, version = block.version) =>
      update(blocks.map((entry, offset) => index === offset ? {...block, version, attrs: next} : entry));
    const type = str(block.type);
    const kind = kindOf(block);
    const blockID = str(block.id) || `block-${index}`;
    const plainHeading = kind === "heading" && block.version === 1;
    const richHeading = kind === "heading" && block.version === 2;
    const visualParagraph = kind === "paragraph" && typeof attrs?.text === "string" && hasOnlyKeys(attrs, ["text"]);
    const list = lists.get(str(block.id));
    const level = Number(attrs?.level) || 2;
    const label = kind === "list" ? b(listLabel(list)) : kind === "extension" ? type || b("Extension block") : b(kindLabels[kind]);
    let content: ReactNode, settings: ReactNode, tools: ReactNode;
    switch (kind) {
      case "heading":
        content = <div className={`ps-heading-canvas ps-heading-level-${level}`}>
          {plainHeading && <textarea lang={locale || undefined} dir="auto" aria-label={t("Heading text")} value={str(attrs?.text)} rows={1} disabled={disabled}
            onChange={event => replace({...attrs, text:event.target.value})}/>}
          {richHeading && <RichTextEditor locale={locale} label="Heading text" mode="heading" value={attrs} readOnly={disabled}
            onChange={document => replace({...attrs, document})} />}
        </div>;
        tools = <MenuButton toolbarItem className="ps-toolbar-level" label={b("Change heading level")} content={<strong>H{level}</strong>}
          items={[2, 3, 4, 5, 6].map(option => ({key: String(option), label: b("Heading {level}", {level: option}), checked: option === level,
            onSelect: () => replace({...attrs, level: option})}))}/>;
        settings = <>
          <label>{t("Heading level")} <select aria-label={t("Heading level")} disabled={disabled} value={level} onChange={event => replace({...attrs, level: Number(event.target.value)})}>
            {[2, 3, 4, 5, 6].map(option => <option key={option} value={option}>H{option}</option>)}
          </select></label>
          {plainHeading && attrs && typeof attrs.text === "string" && headingLevel(attrs.level) && hasOnlyKeys(attrs, ["level", "text"]) &&
            <button type="button" className="ps-quiet" disabled={disabled}
              onClick={() => replace({level: attrs.level, document: plainHeadingDocument(str(attrs.text))}, 2)}>{t("Add heading formatting")}</button>}
        </>;
        break;
      case "paragraph":
        content = visualParagraph
          ? <NativeTextBlock block={block} paragraph locale={locale} disabled={disabled} defer={blocks.length > 24}
            change={next => update(blocks.map((entry, offset) => index === offset ? next : entry))}/>
          : <textarea lang={locale || undefined} dir="auto" aria-label={t("Paragraph text")} value={str(attrs?.text)} rows={3} disabled={disabled} onChange={event => replace({...attrs, text:event.target.value})}/>;
        break;
      case "rich-text":
      case "quote":
        content = <div className={kind === "quote" ? "ps-quote-canvas" : undefined}>
          <NativeTextBlock block={block} paragraph={false} locale={locale} disabled={disabled} defer={blocks.length > 24}
            change={next => update(blocks.map((entry, offset) => index === offset ? next : entry))}/>
        </div>;
        settings = <label className="ps-checkbox"><input type="checkbox" checked={attrs?.blockquote === true} disabled={disabled}
          onChange={event => replace({...attrs, blockquote:event.target.checked || undefined})}/> {t("Format as quotation")}</label>;
        break;
      case "list":
        content = list && <ListEditor list={list} locale={locale} depth={1} canAdd={canAddListItem} disabled={disabled} inlineSettings={false}
          change={next => replace({...next})} />;
        settings = list && <ListSettings list={list} disabled={disabled} change={next => replace({...next})}/>;
        break;
      case "image": {
        const imageVersion = str(attrs?.version_id), imageID = referenceID(imageVersion), summary = images.lookup(imageID);
        const media = typeof summary === "object" ? summary.media : undefined;
        const fallback = <ReferencePicker key={referenceScope} kind="image" label={t("Inline image")} value={imageVersion}
          summary={typeof summary === "object" ? summary : undefined} disabled={disabled} required
          autoOpen={!!blockID && newImage === blockID} loading={!!imageID && summary === undefined} loadFailed={summary === "failed"}
          onChange={version => {
            setNewImage("");
            replace({...attrs, version_id: version, alt: str(attrs?.alt), caption: str(attrs?.caption)});
          }} />;
        content = <figure className="ps-image-canvas">
          {!session ? fallback : imageID ? <>
            <button type="button" className="ps-image-preview" disabled={disabled} aria-label={b("Replace image: {name}", {name: media?.name ?? imageVersion})}
              onClick={() => setPicking({kind: "replace", id: blockID})}>
              {media ? <MediaThumbnail item={media} withPreview={can(session, "media")}/>
                : <span className="ps-image-placeholder">{summary === "failed" ? b("Could not load image details") : summary === "unavailable" ? b("Image unavailable") : b("Loading image details…")}</span>}
            </button>
          </> : <div className="ps-image-placeholder ps-image-empty">
            <BlockIcon name="image" size={28}/>
            <span>{b("Choose an image from the media library.")}</span>
            <button type="button" className="btn btn-sm" disabled={disabled} onClick={() => setPicking({kind: "replace", id: blockID})}>{b("Choose image")}</button>
          </div>}
          {str(attrs?.caption) && <figcaption lang={locale || undefined} dir="auto">{str(attrs?.caption)}</figcaption>}
          {typeof summary === "object" && summary.inlinePrepared === false &&
            <p className="ps-muted">{t("An administrator can prepare this version in Media to show it in previews and published articles.")}</p>}
        </figure>;
        if (session && !disabled) tools = <button type="button" className="ps-tool-button" data-toolbar-item="" onClick={() => setPicking({kind: "replace", id: blockID})}>
          <BlockIcon name="replace"/><span>{b(imageID ? "Replace" : "Choose image")}</span></button>;
        settings = <div role="group" aria-label={b("Image settings")} className="ps-image-settings">
          {session && <button type="button" className="btn btn-sm" disabled={disabled} onClick={() => setPicking({kind: "replace", id: blockID})}>{b(imageID ? "Replace image" : "Choose image")}</button>}
          <label>{t("Alt text")}<input value={str(attrs?.alt)} lang={locale || undefined} dir="auto" disabled={disabled || attrs?.decorative === true}
            onChange={event => replace({...attrs, alt: event.target.value})} /></label>
          <label className="ps-checkbox"><input type="checkbox" checked={attrs?.decorative === true} disabled={disabled || !!str(attrs?.alt)}
            onChange={event => replace({...attrs, decorative: event.target.checked})} /> {t("Decorative image")}</label>
          <label>{t("Caption")}<textarea rows={2} value={str(attrs?.caption)} lang={locale || undefined} dir="auto" disabled={disabled}
            onChange={event => replace({...attrs, caption: event.target.value})} /></label>
        </div>;
        break;
      }
      case "product": {
        content = <ProductReferencePicker key={JSON.stringify([referenceScope, locale])} value={str(attrs?.product_id)}
          articleID={articleID} context={products.context} retry={products.retry}
          disabled={disabled || !can(session, "settings") || !articleID}
          onChange={productID => replace({product_id: productID})}/>;
        break;
      }
      case "resource": {
        const resource = str(attrs?.content_id), resourceID = referenceID(resource), resourceDetails = resources.lookup(resourceID);
        content = <ReferencePicker key={JSON.stringify([referenceScope, locale])} kind="article" label={t("Resource")} value={resource}
          articleFilter={{typeKey:"resource", locale}}
          summary={typeof resourceDetails === "object" ? resourceDetails : undefined} disabled={disabled || !locale.trim()} required
          autoOpen={false} loading={!!resourceID && resourceDetails === undefined} loadFailed={resourceDetails === "failed"}
          chooseLabel="Replace resource" missingMessage="Choose a resource or remove this summary block."
          onChange={content_id => replace({...attrs, content_id})} />;
        settings = <>
          <label>{t("Custom link text (optional)")}<input value={str(attrs?.label)} lang={locale || undefined} dir="auto" disabled={disabled}
            onChange={event => {
              const next = {...attrs};
              if (event.target.value) next.label = event.target.value;
              else delete next.label;
              replace(next);
            }} /></label>
          <p className="ps-muted">{t("The site shows this block when Resource Tools is enabled and the selected resource is public.")}</p>
        </>;
        break;
      }
      case "section":
        content = <SectionControl key={locale} locale={locale} pinned={readSectionPin(attrs)} disabled={disabled}
          link={pin => replace({...pin})} copy={copied => {
            const current = latestDocument.current;
            const currentBlocks = bodyBlocks(current);
            const position = currentBlocks?.findIndex(entry => object(entry)?.id === block.id) ?? -1;
            const at = object(currentBlocks?.[position]);
            if (!currentBlocks || position < 0 || at?.type !== sectionType || writeJSON(at.attrs) !== writeJSON(attrs)) {
              throw new Error("The section block changed before its copy was ready.");
            }
            const next = [...currentBlocks];
            next.splice(position, 1, ...copied.blocks);
            const listIDs = [...registeredLists(current), ...(copied.list_blocks ?? [])];
            const design = copiedDesign(current?.design, copied.design ?? {}, str(block.id));
            const detached = {...current, blocks:next, list_blocks:listIDs.length ? listIDs : undefined, design};
            history.record("detach", snapshot(current), snapshot(detached));
            change(writeJSON(detached, true));
          }}/>;
        break;
      case "field-row": {
        const referencedRow = rowChoices.get(readFieldRow(attrs));
        content = <>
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
        </>;
        break;
      }
      case "source":
        content = <WordPressSource source={str(attrs?.source_html)} locale={locale}/>;
        break;
      case "extension":
        content = <><p className="ps-muted"><code>{type || "?"}</code></p><p className="ps-muted">{t("Extension data is preserved. Use Edit JSON to inspect it.")}</p></>;
        break;
    }
    const transforms = !disabled && transformable(block, kind) ? transformTargets(block, kind, list)
      .filter(target => !target.endsWith("-list") || kind === "list" || canAddListItem)
      .map(target => ({target, label: b(targetLabels[target])})) : [];
    return {id: blockID, type, kind, icon: kindIcon(kind, list), label, content, settings, tools: disabled ? undefined : tools, transforms,
      canDuplicate: !disabled && !savedOpaque.has(str(block.id)) && kind !== "field-row" && kind !== "source" && kind !== "extension",
      writing: kind === "rich-text" || kind === "quote" || visualParagraph, excerpt: excerpt(blockText(block, kind, list)),
      slash: disabled || savedOpaque.has(str(block.id)) ? undefined : slashQuery(block, kind)};
  });
  const available = (key: InsertableBlock) => key === "bulleted-list" || key === "numbered-list" ? canAddListItem
    : key === "product" ? !sectionOnly && !!articleID && can(session, "settings") && !!products.context : key === "resource" ? !sectionOnly : key === "section" ? !!allowSections && !!locale.trim()
    : key === "field-row" ? !sectionOnly && !!flexibleRows?.length : true;
  // Undo and redo put the restored document in place without recording a new step.
  const applyHistory = (result: ReturnType<typeof history.undo>) => {
    if (!result) return;
    const {blocks, lists, rows, design} = result.document;
    change(writeJSON({...doc, blocks, list_blocks:lists.length ? lists : undefined,
      field_row_blocks:rows.length ? rows : undefined, design}, true));
    return result.action;
  };
  // Blocks a pattern can hold, for "Create pattern".
  const patternCandidates = (): PatternCandidate[] => (blocks ?? []).flatMap((entry, index) => {
    const block = object(entry);
    if (!block || entry === writingPlaceholder || savedOpaque.has(str(block.id))) return [];
    const kind = kindOf(block), id = str(block.id), list = lists.get(id);
    const savable = kind === "paragraph" || kind === "heading" || kind === "rich-text" || kind === "quote" || kind === "list" ||
      (kind === "image" && !imageProblem(block)) || (kind === "section" && !!readSectionPin(object(block.attrs)));
    return savable ? [{id, number: index + 1, icon: kindIcon(kind, list), label: kind === "list" ? b(listLabel(list)) : b(kindLabels[kind]),
      excerpt: excerpt(blockText(block, kind, list)), block}] : [];
  });
  const insertionPoint = () => {
    const index = blockIndex(selectedID);
    return index < 0 ? blocks?.length ?? 0 : index + 1;
  };

  return <div className="ps-block-editor" lang={deskLocale} ref={root}>
    {listProblem && <p className="ps-notice" role="status">{listProblem}</p>}
    {/* The editor sits inside the draft form, and a form inside a form breaks the picker's search: render it in
        the body, and keep its submit from bubbling (through React) into the draft's onSubmit. */}
    {picking && session && createPortal(<div className="ps-media-picker-host" lang={deskLocale} onSubmit={event => event.stopPropagation()}>
      {picking.kind === "insert" || picking.kind === "classic"
        ? <MediaPicker session={session} title={t("Add media")} confirmLabel={e("Insert into article")} kind="image" multiple
          locale={locale || undefined} onClose={() => setPicking(undefined)} onSelect={picks => {
            setPicking(undefined);
            if (picking.kind === "classic") insertClassicImages(picks);
            else insertImages(picks, picking.at);
          }}/>
        : <MediaPicker session={session} title={b("Replace image")} confirmLabel={b("Use this image")} kind="image"
          locale={locale || undefined} initialSelection={referenceID(replacing) ? [replacing] : undefined} onClose={() => setPicking(undefined)}
          onSelect={picks => {
            setPicking(undefined);
            if (picking.kind === "classic-replace") replaceClassicImage(picking.key, picks[0]);
            else replaceImage(picking.id, picks[0]);
          }}/>}
    </div>, document.body)}
    <div className="ps-body-controls">
      <h3 className="visually-hidden">{t("Article body")}</h3>
      {blocks && !showJSON && !disabled && classicMode && <div className="ps-body-insert-controls">
        <button type="button" className="btn btn-sm btn-outline-secondary" disabled={disabled || sourcePending} onClick={() => addMedia()}>{t("Add media")}</button>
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
        <button type="button" disabled={disabled || sourcePending} onClick={() => addMedia()}>{t("Add image")}</button>
        {!sectionOnly && <button type="button" disabled={disabled || sourcePending} onClick={() => add(resourceSummaryType)}>{t("Add resource summary")}</button>}
        {allowSections && <button type="button" disabled={disabled || sourcePending || !locale.trim()} onClick={() => add(sectionType)}>{t("Add reusable section")}</button>}
      </div>
        </details>
      </div>}
      <div className="ps-body-view-controls">
        {blocks && !showJSON && !sectionOnly && !forceStructured && <div className="ps-editor-mode" role="group" aria-label={b("Editor")}>
          <button type="button" aria-pressed={classicMode} disabled={!canvasModel || sourcePending} aria-describedby={!canvasModel ? modeHint : undefined}
            onClick={() => chooseMode("classic")}>{b("Classic editor")}</button>
          <button type="button" aria-pressed={!classicMode} disabled={sourcePending} onClick={() => chooseMode("block")}>{b("Block editor")}</button>
          {!canvasModel && <span id={modeHint} className="visually-hidden">{b("The classic editor cannot show some blocks of this article, such as reusable sections, resource summaries or extension blocks.")}</span>}
        </div>}
        {blocks && <button type="button" className="ps-quiet" disabled={sourcePending} onClick={()=>setShowJSON(!showJSON)}>{t(showJSON ? "Visual editor" : "Edit JSON")}</button>}
      </div>
    </div>
    {(!blocks || showJSON) ? <>
      {!blocks && !problem && <p className="ps-muted">{t("This document format is not supported by the visual editor. You can edit its JSON.")}</p>}
      <textarea lang={locale || undefined} dir="ltr" aria-label={t("Article body JSON")} className="ps-code" value={value} disabled={disabled} onChange={event => change(event.target.value)} />
      {problem && <p className="ps-muted">{t("Fix the JSON to return to the visual editor.")}</p>}
    </> : <>
      {classicMode && canvasModel ? <>
        <ClassicBody key={articleID} model={canvasModel} blocked={!classicModel} value={value} locale={locale} disabled={disabled} makeID={newID} imageViews={imageViews}
          change={(blocks,listIDs)=>update(blocks,listIDs)} onSourceDirty={dirty=>{setSourcePending(dirty);onSourceDirty?.(dirty);}}/>
        <ClassicImages views={imageViews} session={session} locale={locale} disabled={disabled} summary={versionID => images.lookup(referenceID(versionID))}
          onReplace={session ? key => setPicking({kind: "classic-replace", key}) : undefined}/>
      </>
        : <BlockCanvas blocks={canvasBlocks} disabled={disabled} selected={selectedID} onSelect={setSelected} outline={outline}
          inspectorHost={inspectorHost} onSettings={onShowSettings}
          design={designCatalog ? {catalog: designCatalog, of: id => readDesign(value)[id.toLowerCase()],
            change: (id, next) => change(writeDesign(value, id, next)), disabled, url: publicURL} : undefined}
          onMove={(id, delta) => {
            const from = blockIndex(id);
            if (from >= 0 && from + delta >= 0 && from + delta < blocks.length) update(move(blocks, from, from + delta), undefined, undefined, "move");
          }}
          onMoveTo={(id, to) => {
            const from = blockIndex(id);
            if (from >= 0 && to >= 0 && to < blocks.length && to !== from) update(move(blocks, from, to), undefined, undefined, "move");
          }}
          onRemove={removeBlock}
          onDuplicate={id => {
            const index = blockIndex(id), block = object(blocks[index]);
            const copy = block && duplicateBlock(block, kindOf(block), newID);
            return copy && fitsListBudget(copy) ? placed(copy, index + 1, 0, "", "duplicate", readDesign(value)[id.toLowerCase()]) : undefined;
          }}
          onTransform={(id, target) => {
            const index = blockIndex(id), block = object(blocks[index]);
            if (!block) return;
            const kind = kindOf(block), list = lists.get(str(block.id));
            const result = transformBlock(block, kind, target, newID, list);
            if (!result) return;
            const freed = list ? listItemIDs(list).length : 0;
            if (!fitsListBudget(result, freed)) {
              setListProblem(b("This conversion needs {needed} list items. Remaining capacity: {remaining}.",
                {needed:String(newItems(result)), remaining:String(listItemLimit - listItemsUsed + freed)}));
              return;
            }
            return placed(result, index, 1, kind === "list" ? str(block.id) : "", "transform");
          }}
          inserter={disabled ? undefined : {items: inserterItems.filter(item => available(item.key)),
            patterns: blockPatterns.filter(pattern => pattern.parts.every(available)),
            insert: insertBlock,
            insertPattern: (pattern, at) => {
              const created = patternBlocks(pattern, newID);
              return fitsListBudget(created) ? placed(created, at, 0, "", "pattern") : undefined;
            },
            replace: (key, id) => {
              const at = blockIndex(id);
              return at < 0 ? undefined : insertBlock(key, at, 1);
            },
            saved: savedPatterns}}
          history={{canUndo: history.canUndo, canRedo: history.canRedo,
            undo: () => applyHistory(history.undo(snapshot())), redo: () => applyHistory(history.redo(snapshot()))}}
          onCreatePattern={can(session, "content") && !disabled ? id => setCreatingPattern(id) : undefined}
          tools={<button type="button" className="ps-tool-button" data-toolbar-item="" disabled={sourcePending} onClick={() => addMedia(insertionPoint())}>
            <BlockIcon name="image"/><span>{t("Add media")}</span></button>}/>}
      {creatingPattern && <CreatePatternDialog candidates={patternCandidates()} lists={nativeLists} initial={creatingPattern}
        onClose={() => setCreatingPattern("")} onCreated={pattern => {
          savedPatterns?.created(pattern);
          setCreatingPattern("");
          setPatternNotice(b("Pattern “{title}” created.", {title: pattern.title}));
        }}/>}
      <p className="visually-hidden" role="status">{patternNotice}</p>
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
            focusBlock(id);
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
        <textarea id={excerptID} lang={locale || undefined} dir="auto" rows={3} value={str(doc?.excerpt)} disabled={disabled}
          aria-describedby={`${excerptID}-help`} ref={field => {
            if (!field) return;
            const value = field.value;
            const problem = /(?![\t\n\r])\p{Cc}|[￾￿]|\p{Cs}/u.test(value)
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

const numberingLabels: Record<string, BlockEditorMessage> = {"1": "1, 2, 3", "a": "a, b, c", "A": "A, B, C", "i": "i, ii, iii", "I": "I, II, III"};

/** A list's own settings: style, first number, numbering and counting down. */
function ListSettings({list, disabled, change}: {list: ListAttributes; disabled: boolean; change: (list: ListAttributes) => void}) {
  const b = useMessages(blockEditorMessages);
  return <fieldset className="ps-list-settings" disabled={disabled}>
    <legend className="visually-hidden">{b("List settings")}</legend>
    <label>{b("List style")}<select value={list.ordered ? "numbered" : "bulleted"} onChange={event => {
      const ordered = event.target.value === "numbered";
      change(ordered ? {...list, ordered} : {ordered, items: list.items});
    }}>
      <option value="bulleted">{b("Bulleted")}</option>
      <option value="numbered">{b("Numbered")}</option>
    </select></label>
    {list.ordered && <>
      <label>{b("First number")}<input type="text" inputMode="numeric" value={list.start ?? ""} onChange={event => {
        const entered = event.target.value;
        const number = Number(entered);
        const start = entered === "" ? undefined : /^-?\d+$/.test(entered) && validListStart(number) ? number : entered;
        change({...list, start});
      }} /></label>
      <label>{b("Numbering style")}<select value={list.type ?? "1"} onChange={event => {
        change({...list, type: event.target.value === "1" ? undefined : event.target.value});
      }}>
        {numberingStyles.map(style => <option key={style} value={style}>{b(numberingLabels[style])}</option>)}
      </select></label>
      <label className="ps-checkbox"><input type="checkbox" checked={list.reversed === true}
        onChange={event => change({...list, reversed: event.target.checked || undefined})} /> {b("Count down")}</label>
    </>}
  </fieldset>;
}

function ListEditor({list, locale, depth, canAdd, disabled, change, remove, inlineSettings = true}: {
  list: ListAttributes; locale: string; depth: number; canAdd: boolean; disabled: boolean;
  change: (list: ListAttributes) => void; remove?: () => void;
  /** Shows the list settings inside the list; the canvas shows a top-level list's settings in the inspector. */
  inlineSettings?: boolean;
}) {
  const b = useMessages(blockEditorMessages);
  const updateItems = (items: ListItem[]) => change({...list, items});
  const Tag = list.ordered ? "ol" : "ul";
  return <fieldset className={`ps-rich ps-list-canvas ps-list-${list.ordered ? "numbered" : "bulleted"}`} disabled={disabled}>
    <legend className={depth === 1 ? "visually-hidden" : undefined}>{b(depth === 1 ? "List" : "Nested list")}</legend>
    {inlineSettings && <ListSettings list={list} disabled={disabled} change={change}/>}
    <Tag className="ps-list-items" start={list.ordered && typeof list.start === "number" ? list.start : undefined} reversed={list.ordered && list.reversed ? true : undefined}
      type={list.ordered && list.type ? list.type as "1" | "a" | "A" | "i" | "I" : undefined}>
    {list.items.map((item, index) => {
      const number = index + 1;
      const replace = (next: ListItem) => updateItems(list.items.map(entry => entry.id === item.id ? next : entry));
      return <li className="ps-block-list-item" key={item.id}>
        <div className="ps-list-item-row" role="group" aria-label={b("Item {number}", {number})}>
          <RichTextEditor locale={locale} label="Item text" mode="inline" value={item.content} readOnly={disabled}
            onChange={content => { if (Array.isArray(content)) replace({...item, content}); }} />
          {!disabled && <MenuButton className="ps-list-item-menu" label={b("Item {number} options", {number})} content={<BlockIcon name="more" size={16}/>} align="end"
            items={[
              {key: "up", label: b("Move item up"), disabled: index === 0, onSelect: () => updateItems(move(list.items, index, index - 1))},
              {key: "down", label: b("Move item down"), disabled: index === list.items.length - 1, onSelect: () => updateItems(move(list.items, index, index + 1))},
              ...(!item.list ? [{key: "nest", label: b("Add nested list"), disabled: !canAdd || depth === listDepthLimit,
                onSelect: () => replace({...item, list: newList(false)})}] : []),
              {key: "remove", label: b("Remove item"), danger: true, onSelect: () => updateItems(list.items.filter(entry => entry.id !== item.id))},
            ]}/>}
        </div>
        {item.list && <ListEditor list={item.list} locale={locale} depth={depth + 1} canAdd={canAdd} disabled={disabled}
          change={next => replace({...item, list: next})} remove={() => replace({...item, list: undefined})} />}
      </li>;
    })}
    </Tag>
    {!disabled && <div className="ps-actions">
      <button type="button" className="ps-list-action" disabled={!canAdd} onClick={() => updateItems([...list.items, newListItem()])}>{b("Add item")}</button>
      {remove && <button type="button" className="ps-list-action" onClick={remove}>{b("Remove nested list")}</button>}
    </div>}
  </fieldset>;
}
