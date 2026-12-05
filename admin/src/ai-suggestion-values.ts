// Suggestions address only explicitly selected plain-text fields in a saved draft.
import {canonicalJSON, parseJSON, writeJSON} from "./api";
import {richSuggestionFields, sameRichTarget, validRichReplacement, replaceRichText} from "./ai-rich-values";
import type {RichTargetGuard} from "./ai-rich-values";
import {writingFieldLabels} from "./ai-writing-messages";
import type {AIWritingTranslator} from "./ai-writing-messages";
import {headingLevel} from "./rich-document";

export interface SuggestionDraft {title: string; body: string;}
export interface SuggestionField {field: string; label: string; localizedLabel?: string; value: string; identity?: string; rich?:RichTargetGuard;}
export interface SuggestionChange {field: string; value: string;}
const object = (value: unknown): Record<string, unknown> | undefined =>
  value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const encoder = new TextEncoder();
const seoSuggestionFields = [
  {field:"seo_title", key:"title", label:"Search title override", limit:256},
  {field:"seo_description", key:"description", label:"Search description override", limit:512},
  {field:"social_title", key:"social_title", label:"Social title override", limit:256},
  {field:"social_description", key:"social_description", label:"Social description override", limit:512},
  {field:"twitter_title", key:"twitter_title", label:"Twitter title override", limit:256},
  {field:"twitter_description", key:"twitter_description", label:"Twitter description override", limit:512},
] as const;
/** Search and social overrides, which only an account with the seo capability changes. */
export const isSEOSuggestion = (field: string) => seoSuggestionFields.some(candidate => candidate.field === field);
export const suggestionByteLimit = (field: string) => field === "title" ? 1024 : field.endsWith(":alt") ? 2048 : seoSuggestionFields.find(candidate => candidate.field === field)?.limit ?? 8192;
export const suggestionSourceTooLong = (field: SuggestionField) => encoder.encode(field.value).length > suggestionByteLimit(field.field);

function nativeBody(body: string) {
  try {
    const doc = object(parseJSON(body));
    if (doc?.format === "pressprout.blocks" && doc.version === 1 && Array.isArray(doc.blocks)) return doc;
  } catch { /* Malformed and historical documents offer only the article title. */ }
}

export function suggestionFields(draft: SuggestionDraft, alternate?: AIWritingTranslator): SuggestionField[] {
  const fields: SuggestionField[] = [{field:"title", ...writingFieldLabels("Title", alternate), value:draft.title}];
  const doc = nativeBody(draft.body);
  if (!doc) return fields;
  const seo = object(doc.seo);
  if (doc.seo == null || seo) {
    for (const {field, key, label} of seoSuggestionFields) {
      if (seo?.[key] === undefined || typeof seo[key] === "string") {
        fields.push({field, ...writingFieldLabels(label, alternate), value:typeof seo?.[key] === "string" ? seo[key] as string : ""});
      }
    }
  }
  const blocks = doc.blocks as unknown[];
  const counts = new Map<string, number>();
  for (const raw of blocks) {
    const id = object(raw)?.id;
    if (typeof id === "string") counts.set(id.toLowerCase(), (counts.get(id.toLowerCase()) ?? 0) + 1);
  }
  for (const [index, raw] of blocks.entries()) {
    const block = object(raw), attrs = object(block?.attrs);
    const id = block?.id;
    const richHeading = block?.type === "core.heading" && block.version === 2;
    if (typeof id !== "string" || !uuid.test(id) || /^0{8}-0{4}-0{4}-0{4}-0{12}$/.test(id) ||
      counts.get(id.toLowerCase()) !== 1 ||
      !block || (block.version !== 1 && !richHeading) || !attrs ||
      Object.keys(block).some(key => !["id", "type", "version", "attrs", "children"].includes(key)) ||
      (block.children != null && (!Array.isArray(block.children) || block.children.length > 0))) continue;
    if (block.type === "core.image") {
      if (typeof attrs.version_id !== "string" || !uuid.test(attrs.version_id) || attrs.version_id === "00000000-0000-0000-0000-000000000000" ||
        typeof attrs.alt !== "string" || typeof attrs.caption !== "string" ||
        (attrs.decorative !== undefined && typeof attrs.decorative !== "boolean") || (attrs.decorative === true && attrs.alt !== "") ||
        Object.keys(attrs).some(key => !["version_id", "alt", "caption", "decorative"].includes(key))) continue;
      const identity=canonicalJSON({...block,attrs:{...attrs,alt:undefined,caption:undefined}});
      if (attrs.decorative !== true) fields.push({field:`block:${id.toLowerCase()}:alt`,
        ...writingFieldLabels("Image {number} alt text", alternate, {number:index + 1}), value:attrs.alt, identity});
      fields.push({field:`block:${id.toLowerCase()}:caption`,
        ...writingFieldLabels("Image {number} caption", alternate, {number:index + 1}), value:attrs.caption, identity});
      continue;
    }
    if (block.type === "core.rich-text" || richHeading) {
      fields.push(...richSuggestionFields(block,index,alternate));
      continue;
    }
    if ((block.type !== "core.paragraph" && block.type !== "core.heading") || typeof attrs.text !== "string" ||
      (block.type === "core.heading" && !headingLevel(attrs.level)) ||
      Object.keys(attrs).some(key => !["text", ...(block.type === "core.heading" ? ["level"] : [])].includes(key))) continue;
    fields.push({field:`block:${id.toLowerCase()}`, ...writingFieldLabels(block.type === "core.heading" ? "Heading {number}" : "Paragraph {number}", alternate, {number:index + 1}),
      value:attrs.text, identity:canonicalJSON({...block, attrs:{...attrs, text:undefined}})});
  }
  return fields;
}

export function matchingSuggestionField(draft: SuggestionDraft, saved: SuggestionField) {
  if (saved.field === "title") return draft.title === saved.value;
  const current = suggestionFields(draft).find(candidate => candidate.field === saved.field);
  return sameSuggestionField(current,saved);
}

export function sameSuggestionField(current:SuggestionField | undefined,saved:SuggestionField):boolean {
  return !!current && current.value===saved.value && current.identity===saved.identity && sameRichTarget(current.rich,saved.rich);
}

export function readSuggestionChanges(payload: unknown, revision: number, selected: SuggestionField[]): SuggestionChange[] {
  const result = object(payload);
  if (String(result?.revision) !== String(revision) || !Array.isArray(result?.changes) || result.changes.length > selected.length) {
    throw new Error("These suggestions do not match the saved draft. Request them again.");
  }
  const seen = new Set<string>();
  return result.changes.map(raw => {
    const change = object(raw);
    const field = selected.find(candidate => candidate.field === change?.field);
    if (!field || seen.has(field.field) || typeof change?.value !== "string") throw new Error("The service returned an unexpected suggestion.");
    const value = change.value;
    const limit = suggestionByteLimit(field.field);
    const imageText = field.field.endsWith(":alt") || field.field.endsWith(":caption");
    if (encoder.encode(value).length > limit || /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u.test(value) || /\0/u.test(value) ||
      (!field.field.startsWith("block:") && /\p{Cc}/u.test(value)) || ((field.field === "title" || imageText) && !value.trim()) ||
      (imageText && [...value].some(character => /\p{Cc}/u.test(character) && !"\t\r\n".includes(character)))) {
      throw new Error("The service returned text that does not fit this field.");
    }
    if (field.rich && !validRichReplacement(field.value,value)) throw new Error("Rich-text suggestions must keep the original boundary spaces and cannot add line breaks.");
    seen.add(field.field);
    return {field:field.field, value};
  });
}

export function applySuggestion(draft: SuggestionDraft, saved: SuggestionField, value: string): SuggestionDraft {
  if (!matchingSuggestionField(draft, saved)) throw new Error("This field changed. Keep your edits or request new suggestions after saving.");
  if (saved.rich && !validRichReplacement(saved.value,value)) throw new Error("Keep the rich-text boundary spaces and structural line breaks unchanged.");
  if (saved.field === "title") return {...draft, title:value};
  const doc = nativeBody(draft.body)!;
  const metadata = seoSuggestionFields.find(candidate => candidate.field === saved.field);
  if (metadata) {
    const seo = {...object(doc.seo), [metadata.key]:value};
    return {...draft, body:writeJSON({...doc, seo}, true)};
  }
  return {...draft, body:writeJSON({...doc, blocks:(doc.blocks as unknown[]).map(raw => {
    const block = object(raw);
    const [,id,attribute="text"]=saved.field.split(":");
    if (String(block?.id).toLowerCase()===id && saved.rich) return replaceRichText(block!,saved.rich,value);
    return String(block?.id).toLowerCase() === id ? {...block, attrs:{...object(block?.attrs), [attribute]:value}} : raw;
  })}, true)};
}
