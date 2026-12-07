// The article body's "design" map: an editor's design settings for blocks and flexible modules, keyed
// by block ID or module row ID, and the active theme's design catalog that says what to offer.
import {parseJSON, writeJSON} from "../../../api";
import type {Session} from "../../../api";

export const spacingSteps = ["none", "s", "m", "l", "xl"] as const;
export const fontSizeSteps = ["xs", "s", "m", "l", "xl", "2xl", "3xl"] as const;
export const widths = ["content", "wide", "full"] as const;
export const textAligns = ["start", "center", "end"] as const;
export const verticalAligns = ["start", "center", "end", "stretch"] as const;
export const supports = ["background", "image", "text", "elements", "padding", "margin", "width", "align", "anchor"] as const;
export const backgroundSizes = ["cover", "contain"] as const;
export const backgroundPositions = ["top-left", "top", "top-right", "left", "center", "right", "bottom-left", "bottom", "bottom-right"] as const;
export const overlayOpacities = [10, 20, 30, 40, 50, 60, 70, 80, 90] as const;
export type SpacingStep = typeof spacingSteps[number];
export type Support = typeof supports[number];

export interface Sides {top?: string; right?: string; bottom?: string; left?: string;}
export interface TextStyle {color?: string; size?: string; weight?: number;}
export interface Alignment {text?: string; vertical?: string;}
export interface DesignOverrides {padding?: Sides; margin?: Sides; text?: TextStyle; elements?: Record<string, TextStyle>; align?: Alignment;}
/** An image version from the media library behind a section, how it fits and an overlay over it. */
export interface BackgroundImage {version_id: string; size?: string; position?: string; overlay?: string; opacity?: number;}
export interface Background {color?: string; gradient?: string; image?: BackgroundImage;}
export interface Design {
  preset?: string; background?: Background; text?: TextStyle; elements?: Record<string, TextStyle>;
  padding?: Sides; margin?: Sides; width?: string; align?: Alignment; anchor?: string; mobile?: DesignOverrides;
}

export interface PaletteColor {key: string; label: string; value: string;}
/** A gradient token; its value has colour references resolved, so the desk can draw it. */
export interface GradientChoice {key: string; label: string; value: string;}
/** Named settings a theme declares; a target offers the ones it lists, and the editor's own go on top. */
export interface DesignPreset {label: string; description?: string; design: Design;}
export interface DesignTarget {
  supports: Support[]; elements?: {key: string; label: string}[]; presets?: string[];
  /** A flexible layout's sentence and preview image address for the module picker. */
  description?: string; preview?: string;
}
export interface DesignCatalog {
  palette?: PaletteColor[]; gradients?: GradientChoice[]; font_sizes?: string[]; font_weights?: number[]; spacing?: string[]; widths?: string[];
  responsive?: boolean; presets?: Record<string, DesignPreset>;
  blocks?: DesignTarget; layouts?: Record<string, DesignTarget>; repeaters?: Record<string, DesignTarget>;
}

/** Design for the rows or blocks of one editor, read from and written to the article body. */
export interface DesignControl {
  catalog: DesignCatalog;
  of: (id: string) => Design | undefined;
  change: (id: string, next: Design | undefined) => void;
  disabled: boolean;
  /** The article's public address, to show where an anchor links. */
  url?: string;
  /** What a background image picker needs: the desk session and the editor's reference scope. */
  media?: DesignMedia;
}

/** The media library for background images. */
export interface DesignMedia {session: Session; scope: string; locale?: string;}

const object = (value: unknown): Record<string, unknown> | undefined =>
  value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;

/** The catalog from a layout catalog response, or undefined for a theme without a design scale. */
export function readCatalog(raw: unknown): DesignCatalog | undefined {
  const catalog = object(raw);
  if (!catalog) return undefined;
  const strings = (value: unknown) => Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === "string") : undefined;
  const text = (value: unknown) => typeof value === "string" && value ? value : undefined;
  const target = (value: unknown): DesignTarget | undefined => {
    const entry = object(value);
    if (!entry || !Array.isArray(entry.supports)) return undefined;
    return {supports: entry.supports.filter((support): support is Support => (supports as readonly string[]).includes(String(support))),
      elements: Array.isArray(entry.elements) ? entry.elements.filter(element => typeof element?.key === "string" && typeof element.label === "string") : undefined,
      presets: strings(entry.presets), description: text(entry.description), preview: text(entry.preview)};
  };
  const presets: Record<string, DesignPreset> = {};
  for (const [key, entry] of Object.entries(object(catalog.presets) ?? {})) {
    const preset = object(entry);
    if (preset && typeof preset.label === "string" && object(preset.design)) {
      presets[key] = {label: preset.label, description: text(preset.description), design: preset.design as Design};
    }
  }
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
    gradients: Array.isArray(catalog.gradients) ? catalog.gradients.filter(gradient => typeof gradient?.key === "string" && typeof gradient.value === "string") : undefined,
    presets,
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

/** The presets a target offers, in its order, that the catalog declares. */
export function targetPresets(catalog: DesignCatalog, target: DesignTarget): [string, DesignPreset][] {
  return (target.presets ?? []).flatMap(key => catalog.presets?.[key] ? [[key, catalog.presets[key]] as [string, DesignPreset]] : []);
}

/**
 * over's settings on top of base's, value by value, as the server applies a preset under an editor's
 * own settings. The anchor and the image are the editor's alone.
 */
export function mergeDesign(base: Design | undefined, over: Design | undefined): Design {
  const a = base ?? {}, b = over ?? {};
  const pick = <T,>(value: T | undefined, fallback: T | undefined) => value || fallback || undefined;
  const text = (style?: TextStyle, fallback?: TextStyle): TextStyle | undefined => style && fallback
    ? {color: pick(style.color, fallback.color), size: pick(style.size, fallback.size), weight: pick(style.weight, fallback.weight)} : style ?? fallback;
  const sides = (value?: Sides, fallback?: Sides): Sides | undefined => value && fallback
    ? {top: pick(value.top, fallback.top), right: pick(value.right, fallback.right), bottom: pick(value.bottom, fallback.bottom), left: pick(value.left, fallback.left)}
    : value ?? fallback;
  const align = (value?: Alignment, fallback?: Alignment): Alignment | undefined => value && fallback
    ? {text: pick(value.text, fallback.text), vertical: pick(value.vertical, fallback.vertical)} : value ?? fallback;
  const elements = (value?: Record<string, TextStyle>, fallback?: Record<string, TextStyle>) => {
    if (!value || !fallback) return value ?? fallback;
    const merged = {...fallback};
    for (const [name, style] of Object.entries(value)) merged[name] = text(style, fallback[name])!;
    return merged;
  };
  const merged: Design = {preset: b.preset, text: text(b.text, a.text), elements: elements(b.elements, a.elements), padding: sides(b.padding, a.padding),
    margin: sides(b.margin, a.margin), width: pick(b.width, a.width), align: align(b.align, a.align), anchor: b.anchor};
  if (a.background || b.background) {
    merged.background = {color: pick(b.background?.color, a.background?.color), gradient: pick(b.background?.gradient, a.background?.gradient), image: b.background?.image};
  }
  if (a.mobile || b.mobile) {
    const m = a.mobile ?? {}, n = b.mobile ?? {};
    merged.mobile = {padding: sides(n.padding, m.padding), margin: sides(n.margin, m.margin), text: text(n.text, m.text),
      elements: elements(n.elements, m.elements), align: align(n.align, m.align)};
  }
  return merged;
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

/**
 * A short summary of a module's design for its closed header: its preset, background colour, gradient
 * and image, vertical padding and anchor.
 */
export function designSummary(design: Design | undefined, catalog: DesignCatalog | undefined): string {
  if (!design) return "";
  const parts: string[] = [];
  const preset = design.preset ? catalog?.presets?.[design.preset] : undefined;
  if (preset) parts.push(preset.label);
  const color = catalog?.palette?.find(entry => entry.key === design.background?.color);
  if (color) parts.push(color.label || color.key);
  const gradient = catalog?.gradients?.find(entry => entry.key === design.background?.gradient);
  if (gradient) parts.push(gradient.label || gradient.key);
  if (design.background?.image) parts.push("▣");
  const top = design.padding?.top, bottom = design.padding?.bottom;
  if (top || bottom) parts.push(`${top ? "↑" + (stepMarks[top] ?? top) : ""}${top && bottom ? " " : ""}${bottom ? "↓" + (stepMarks[bottom] ?? bottom) : ""}`);
  if (design.anchor) parts.push("#" + design.anchor);
  return parts.join(" · ");
}
