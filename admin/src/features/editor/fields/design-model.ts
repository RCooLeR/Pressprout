// The article body's "design" map: an editor's design settings for blocks and flexible modules, keyed
// by block ID or module row ID, and the active theme's design catalog that says what to offer.
import {parseJSON, writeJSON} from "../../../api";

export const spacingSteps = ["none", "s", "m", "l", "xl"] as const;
export const fontSizeSteps = ["xs", "s", "m", "l", "xl", "2xl", "3xl"] as const;
export const widths = ["content", "wide", "full"] as const;
export const textAligns = ["start", "center", "end"] as const;
export const verticalAligns = ["start", "center", "end", "stretch"] as const;
export const supports = ["background", "text", "elements", "padding", "margin", "width", "align", "anchor"] as const;
export type SpacingStep = typeof spacingSteps[number];
export type Support = typeof supports[number];

export interface Sides {top?: string; right?: string; bottom?: string; left?: string;}
export interface TextStyle {color?: string; size?: string; weight?: number;}
export interface Alignment {text?: string; vertical?: string;}
export interface DesignOverrides {padding?: Sides; margin?: Sides; text?: TextStyle; elements?: Record<string, TextStyle>; align?: Alignment;}
export interface Design {
  background?: {color?: string}; text?: TextStyle; elements?: Record<string, TextStyle>;
  padding?: Sides; margin?: Sides; width?: string; align?: Alignment; anchor?: string; mobile?: DesignOverrides;
}

export interface PaletteColor {key: string; label: string; value: string;}
export interface DesignTarget {supports: Support[]; elements?: {key: string; label: string}[];}
export interface DesignCatalog {
  palette?: PaletteColor[]; font_sizes?: string[]; font_weights?: number[]; spacing?: string[]; widths?: string[];
  responsive?: boolean; blocks?: DesignTarget; layouts?: Record<string, DesignTarget>; repeaters?: Record<string, DesignTarget>;
}

/** Design for the rows or blocks of one editor, read from and written to the article body. */
export interface DesignControl {
  catalog: DesignCatalog;
  of: (id: string) => Design | undefined;
  change: (id: string, next: Design | undefined) => void;
  disabled: boolean;
  /** The article's public address, to show where an anchor links. */
  url?: string;
}

const object = (value: unknown): Record<string, unknown> | undefined =>
  value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;

/** The catalog from a layout catalog response, or undefined for a theme without a design scale. */
export function readCatalog(raw: unknown): DesignCatalog | undefined {
  const catalog = object(raw);
  if (!catalog) return undefined;
  const target = (value: unknown): DesignTarget | undefined => {
    const entry = object(value);
    if (!entry || !Array.isArray(entry.supports)) return undefined;
    return {supports: entry.supports.filter((support): support is Support => (supports as readonly string[]).includes(String(support))),
      elements: Array.isArray(entry.elements) ? entry.elements.filter(element => typeof element?.key === "string" && typeof element.label === "string") : undefined};
  };
  const strings = (value: unknown) => Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === "string") : undefined;
  const targets = (value: unknown) => {
    const result: Record<string, DesignTarget> = {};
    for (const [key, entry] of Object.entries(object(value) ?? {})) {
      const read = target(entry);
      if (read) result[key] = read;
    }
    return result;
  };
  return {
    palette: Array.isArray(catalog.palette) ? catalog.palette.filter(color => typeof color?.key === "string" && typeof color.value === "string") : undefined,
    font_sizes: strings(catalog.font_sizes), spacing: strings(catalog.spacing), widths: strings(catalog.widths),
    font_weights: Array.isArray(catalog.font_weights) ? catalog.font_weights.filter(weight => Number.isInteger(weight)) : undefined,
    responsive: catalog.responsive === true, blocks: target(catalog.blocks), layouts: targets(catalog.layouts), repeaters: targets(catalog.repeaters),
  };
}

/**
 * What a block (no key), a flexible layout (its key) or a repeater (its field key, with kind "repeater")
 * supports, falling back to that kind's "*" entry; undefined when the theme offers nothing.
 */
export function designTarget(catalog: DesignCatalog | undefined, key?: string, kind: "layout" | "repeater" = "layout"): DesignTarget | undefined {
  if (!catalog) return undefined;
  const targets = kind === "repeater" ? catalog.repeaters : catalog.layouts;
  const target = key === undefined ? catalog.blocks : targets?.[key] ?? targets?.["*"];
  return target?.supports.length ? target : undefined;
}

function readDocument(body: string): Record<string, unknown> | undefined {
  try { return object(parseJSON(body)); } catch { return undefined; }
}

/** The body's design settings by lowercase ID. */
export function readDesign(body: string): Record<string, Design> {
  const map = object(readDocument(body)?.design);
  if (!map) return {};
  const result: Record<string, Design> = {};
  for (const [id, entry] of Object.entries(map)) if (object(entry)) result[id.toLowerCase()] = entry as Design;
  return result;
}

/** Removes empty objects, so a cleared choice leaves nothing behind. */
export function cleanDesign(value: unknown): unknown {
  if (Array.isArray(value)) return value;
  const entry = object(value);
  if (!entry) return value === "" || value === 0 ? undefined : value;
  const cleaned: Record<string, unknown> = {};
  for (const [key, inner] of Object.entries(entry)) {
    const next = cleanDesign(inner);
    if (next !== undefined && !(object(next) && Object.keys(next as object).length === 0)) cleaned[key] = next;
  }
  return Object.keys(cleaned).length ? cleaned : undefined;
}

/** The body with one ID's design replaced; an empty design removes the entry, and an empty map goes. */
export function writeDesign(body: string, id: string, next: Design | undefined): string {
  const document = readDocument(body);
  if (!document) return body;
  const map = {...object(document.design)};
  const key = id.toLowerCase();
  const cleaned = cleanDesign(next) as Design | undefined;
  if (cleaned) map[key] = cleaned;
  else delete map[key];
  const {design: _old, ...rest} = document;
  return writeJSON(Object.keys(map).length ? {...rest, design: map} : rest, true);
}

/** The body without design for blocks and rows that are gone. */
export function pruneDesign(body: unknown, rowIDs: ReadonlySet<string>): unknown {
  const document = object(body);
  const map = object(document?.design);
  if (!document || !map) return body;
  const live = new Set([...rowIDs].map(id => id.toLowerCase()));
  for (const block of Array.isArray(document.blocks) ? document.blocks : []) {
    const id = object(block)?.id;
    if (typeof id === "string") live.add(id.toLowerCase());
  }
  const kept = Object.fromEntries(Object.entries(map).filter(([id]) => live.has(id.toLowerCase())));
  if (Object.keys(kept).length === Object.keys(map).length) return body;
  const {design: _old, ...rest} = document;
  return Object.keys(kept).length ? {...rest, design: kept} : rest;
}

const stepMarks: Record<string, string> = {none: "0", s: "S", m: "M", l: "L", xl: "XL"};

/** A short summary of a module's design for its closed header: background colour and vertical padding. */
export function designSummary(design: Design | undefined, catalog: DesignCatalog | undefined): string {
  if (!design) return "";
  const parts: string[] = [];
  const color = catalog?.palette?.find(entry => entry.key === design.background?.color);
  if (color) parts.push(color.label || color.key);
  const top = design.padding?.top, bottom = design.padding?.bottom;
  if (top || bottom) parts.push(`${top ? "↑" + (stepMarks[top] ?? top) : ""}${top && bottom ? " " : ""}${bottom ? "↓" + (stepMarks[bottom] ?? bottom) : ""}`);
  if (design.anchor) parts.push("#" + design.anchor);
  return parts.join(" · ");
}
