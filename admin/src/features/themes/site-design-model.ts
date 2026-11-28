// The visual design a site edits under Appearance → Site design: colours, width, typeface, header,
// block order per template and the shared parts. Saving compiles it into an immutable release.
import type {ThemeRelease} from "./themes-api";
import type {VisualParts} from "./site-design-parts";
import {visualPartsPayload} from "./site-design-parts";

export type Design = {
  accent: string;
  surface: string;
  text: string;
  width: "reading" | "wide";
  font: "sans" | "serif";
  header: "title-tagline" | "title" | "hidden";
  templates?: Partial<Record<TemplateName, BlockName[]>>;
  parts?: VisualParts;
};

export type DesignReceipt = {design: Design; release?: ThemeRelease};

export const blockLabels = {
  breadcrumbs: "Breadcrumbs", title: "Title", "reading-time": "Reading time", "featured-image": "Featured image",
  body: "Article body", discussion: "Discussion", translations: "Translations", search: "Search",
  results: "Results", pagination: "Pagination", identity: "Site identity", navigation: "Navigation",
} as const;
export type BlockName = keyof typeof blockLabels;

export const templates = {
  article: {label: "Article template", blocks: ["breadcrumbs", "title", "reading-time", "featured-image", "body", "discussion"]},
  archive: {label: "Archive template", blocks: ["title", "translations", "search", "results", "pagination"]},
  header: {label: "Shared header part", blocks: ["identity", "navigation"]},
} as const satisfies Record<string, {label: string; blocks: readonly BlockName[]}>;
export type TemplateName = keyof typeof templates;
export const templateNames = Object.keys(templates) as TemplateName[];

export const colorFields = [["accent", "Accent color"], ["surface", "Surface color"], ["text", "Text color"]] as const;

export function blockOrder(design: Design, template: TemplateName): readonly BlockName[] {
  return design.templates?.[template] ?? templates[template].blocks;
}

function sameOrder(left: readonly BlockName[], right: readonly BlockName[]) {
  return left.length === right.length && left.every((block, index) => block === right[index]);
}

/** A design with the template's order set; the built-in order is stored as no override. */
export function withOrder(design: Design, template: TemplateName, blocks: BlockName[]): Design {
  const next = {...design.templates};
  if (sameOrder(blocks, templates[template].blocks)) delete next[template];
  else next[template] = blocks;
  if (Object.keys(next).length) return {...design, templates: next};
  const result = {...design};
  delete result.templates;
  return result;
}

export function designChanged(draft: Design, baseline: Design) {
  return draft.accent !== baseline.accent || draft.surface !== baseline.surface || draft.text !== baseline.text ||
    draft.font !== baseline.font || draft.width !== baseline.width || draft.header !== baseline.header ||
    templateNames.some(template => !sameOrder(blockOrder(draft, template), blockOrder(baseline, template))) ||
    JSON.stringify(visualPartsPayload(draft.parts)) !== JSON.stringify(visualPartsPayload(baseline.parts));
}

/** WCAG 2 contrast ratio of two #rrggbb colours, from 1 to 21. */
export function contrastRatio(first: string, second: string) {
  const luminance = (hex: string) => {
    const channels = [1, 3, 5].map(offset => parseInt(hex.slice(offset, offset + 2), 16) / 255)
      .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
    return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
  };
  const [light, dark] = [luminance(first), luminance(second)].sort((a, b) => b - a);
  return (light + 0.05) / (dark + 0.05);
}
