import {focusCounter, wordTokenizer} from "../../seo-focus-values";
import type {FocusDocument} from "../../seo-focus-values";
import {parseFieldValues} from "../../field-values";
import {readabilityAnalyzer, readabilityLimits} from "../../seo-readability-values";
import type {SEOCheckMessage} from "./seo-check-messages";

// The SEO box's checks, in the familiar plugin style: each check passes, needs improving or
// fails, and the score counts a passed check fully and one to improve by half. Everything runs
// on the current draft in the browser; nothing here is saved or sent.

export type SEOCheckState = "pass" | "improve" | "fail";
export type SEOCheckGroup = "basic" | "additional" | "title" | "readability";
export const seoCheckGroups: readonly SEOCheckGroup[] = ["basic", "additional", "title", "readability"];

export interface SEOCheck {
  id: string;
  group: SEOCheckGroup;
  state: SEOCheckState;
  message: SEOCheckMessage;
  values?: Readonly<Record<string, number>>;
}

export interface SEOCheckInput {
  /** The article's language, for word boundaries and sentence rules. */
  locale: string;
  /** The primary focus phrase and its variants; empty when none is set. */
  phrases: readonly string[];
  /** What search results show as the title: the override, else the article title. */
  title: string;
  /** The written description: the override, else the excerpt; empty when neither is set. */
  description: string;
  slug: string;
  /** The article's address path, such as /en/seed-packets. */
  path: string;
  /** The draft's text; undefined while its JSON is invalid. */
  doc?: FocusDocument;
  /** Alternative texts of the images in the body. */
  imageAlts: readonly string[];
  /** Additional authored text from structured custom fields (e.g. hero/section fields on pages). */
  extraText?: readonly string[];
}

const nonCopyValue = /^(https?:\/\/\S+|\/\S*|#[0-9a-f]{3,8}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[a-z0-9._/-]+)$/i;

/** Extracts readable plain text from custom field values so pages built with structured fields get accurate word counts. */
export function extractCustomFieldText(rawValues?: string): string[] {
  if (!rawValues) return [];
  const parsed = parseFieldValues(rawValues);
  if (!parsed) return [];
  const out: string[] = [];
  for (const item of parsed) {
    if (item.kind !== "text" || typeof item.text_value !== "string") continue;
    const raw = item.text_value.trim();
    if (!raw) continue;
    const stripped = raw
      .replace(/<[^>]+>/g, " ")
      .replace(/&nbsp;/gi, " ")
      .replace(/&amp;/gi, "&")
      .replace(/&lt;/gi, "<")
      .replace(/&gt;/gi, ">")
      .replace(/&quot;/gi, "\"")
      .replace(/&#39;/gi, "'")
      .replace(/\s+/g, " ")
      .trim();
    if (!stripped || nonCopyValue.test(stripped)) continue;
    out.push(stripped);
  }
  return out;
}

export interface SEOAnalysis {
  checks: SEOCheck[];
  /** 0–100, or undefined without a focus phrase. */
  score?: number;
}

export const seoLimits = {words: 600, shortWords: 300, title: 60, descriptionMin: 120, description: 160, path: 75,
  densityMin: 0.5, densityMax: 2.5} as const;

const weights: Record<SEOCheckGroup, number> = {basic: 2, additional: 1, title: 1, readability: 1};
const points: Record<SEOCheckState, number> = {pass: 1, improve: 0.5, fail: 0};

export function seoScore(checks: readonly SEOCheck[]): number {
  const total = checks.reduce((sum, check) => sum + weights[check.group], 0);
  if (!total) return 0;
  return Math.round(100 * checks.reduce((sum, check) => sum + weights[check.group] * points[check.state], 0) / total);
}

/** The words of a slug or path: its separators are not part of any word. */
const addressWords = (value: string) => {
  let decoded = value;
  try { decoded = decodeURIComponent(value); } catch { /* Keep the raw text. */ }
  return decoded.replace(/[-_/.+]+/g, " ");
};

export function seoChecks(input: SEOCheckInput): SEOAnalysis {
  const {words} = wordTokenizer(input.locale);
  const phrases = input.phrases.map(phrase => phrase.trim()).filter(Boolean);
  const hasPhrase = phrases.length > 0;
  const counter = focusCounter(phrases, words);
  const checks: SEOCheck[] = [];
  const add = (id: string, group: SEOCheckGroup, state: SEOCheckState, message: SEOCheckMessage, values?: Record<string, number>) =>
    checks.push({id, group, state, message, ...(values ? {values} : {})});
  const doc = input.doc;
  const extraText = input.extraText ?? [];
  const textUnits = [...(doc ? [...doc.headings, ...doc.body] : []), ...extraText];
  const wordCount = textUnits.reduce((sum, unit) => sum + words(unit).length, 0);
  const firstParagraph = doc?.passages.find(passage => passage.kind === "paragraph")?.text ?? extraText[0] ?? "";

  if (!hasPhrase) {
    add("phrase", "basic", "fail", "Set a focus phrase to see where it appears.");
  } else {
    const inTitle = counter.text([input.title]) > 0;
    add("phrase-title", "basic", inTitle ? "pass" : "fail",
      inTitle ? "The focus phrase appears in the search title." : "Add the focus phrase to the search title.");
    if (input.description.trim()) {
      const inDescription = counter.text([input.description]) > 0;
      add("phrase-description", "basic", inDescription ? "pass" : "fail",
        inDescription ? "The focus phrase appears in the search description." : "Add the focus phrase to the search description.");
    }
    const inSlug = counter.text([addressWords(input.slug)]) > 0;
    add("phrase-slug", "basic", inSlug ? "pass" : "fail",
      inSlug ? "The focus phrase appears in the slug." : "Use the focus phrase in the slug.");
    if (doc) {
      const inFirst = !!firstParagraph && counter.text([firstParagraph]) > 0;
      add("phrase-first-paragraph", "basic", inFirst ? "pass" : "fail",
        inFirst ? "The focus phrase appears in the first paragraph." : "Use the focus phrase in the first paragraph.");
      const matches = counter.text(textUnits);
      add("phrase-text", "basic", matches > 0 ? "pass" : "fail",
        matches > 0 ? "The focus phrase appears in the text." : "The focus phrase does not appear in the text.");
    }
  }
  if (doc) {
    add("length", "basic", wordCount >= seoLimits.words ? "pass" : wordCount >= seoLimits.shortWords ? "improve" : "fail",
      wordCount >= seoLimits.words ? "Words in the text: {count}." : "Words in the text: {count}. Aim for at least {limit}.",
      {count: wordCount, limit: seoLimits.words});
  }

  if (hasPhrase && doc) {
    const headings = doc.headings.filter(heading => heading.trim());
    if (!headings.length) add("phrase-subheading", "additional", "improve", "Add subheadings to break up the text.");
    else {
      const inHeading = counter.text(headings) > 0;
      add("phrase-subheading", "additional", inHeading ? "pass" : "improve",
        inHeading ? "The focus phrase appears in a subheading." : "Use the focus phrase in at least one subheading.");
    }
    if (wordCount > 0) {
      const matches = counter.text(textUnits);
      const phraseWords = Math.max(1, words(phrases[0]).length);
      const density = Math.round(1000 * matches * phraseWords / wordCount) / 10;
      const good = density >= seoLimits.densityMin && density <= seoLimits.densityMax;
      add("density", "additional", good ? "pass" : "improve",
        good ? "Focus phrase density: {density}%." : "Focus phrase density: {density}%. Aim for {min}–{max}%.",
        {density, min: seoLimits.densityMin, max: seoLimits.densityMax});
    }
    const alts = input.imageAlts.filter(alt => alt.trim());
    if (!input.imageAlts.length) add("image-alt", "additional", "improve", "Add an image to the text.");
    else {
      const inAlt = counter.text(alts) > 0;
      add("image-alt", "additional", inAlt ? "pass" : "improve",
        inAlt ? "The focus phrase appears in an image’s alternative text." : "Use the focus phrase in an image’s alternative text.");
    }
  }
  if (input.path) {
    const length = Array.from(input.path).length;
    add("path-length", "additional", length <= seoLimits.path ? "pass" : "improve",
      length <= seoLimits.path ? "The address is {count} characters long." : "The address is {count} characters long. Keep it under {limit}.",
      {count: length, limit: seoLimits.path});
  }

  const titleLength = Array.from(input.title.trim()).length;
  if (hasPhrase && titleLength) {
    const titleWords = words(input.title);
    const position = matchStart(titleWords, phrases.map(words).filter(phrase => phrase.length));
    const early = position >= 0 && position <= Math.floor(titleWords.length / 2);
    add("phrase-title-start", "title", early ? "pass" : "improve",
      early ? "The focus phrase is near the beginning of the search title." : "Move the focus phrase towards the beginning of the search title.");
  }
  add("title-length", "title", !titleLength ? "fail" : titleLength <= seoLimits.title ? "pass" : "improve",
    !titleLength ? "Add a title." : titleLength <= seoLimits.title ? "Search title length: {count} characters."
      : "Search title length: {count} characters. Search results may cut it after about {limit}.",
    {count: titleLength, limit: seoLimits.title});
  const descriptionLength = Array.from(input.description.trim()).length;
  add("description-length", "title",
    !descriptionLength ? "fail" : descriptionLength >= seoLimits.descriptionMin && descriptionLength <= seoLimits.description ? "pass" : "improve",
    !descriptionLength ? "Add a search description." :
      descriptionLength < seoLimits.descriptionMin ? "Search description length: {count} characters. Aim for {min}–{limit}." :
        descriptionLength <= seoLimits.description ? "Search description length: {count} characters."
          : "Search description length: {count} characters. Search results may cut it after about {limit}.",
    {count: descriptionLength, min: seoLimits.descriptionMin, limit: seoLimits.description});

  if (doc && doc.passages.length) {
    const readability = readabilityAnalyzer(input.locale)(doc.passages);
    const paragraphs = readability.longParagraphs.count;
    add("paragraphs", "readability", paragraphs ? "improve" : "pass",
      paragraphs ? "Paragraphs over {limit} words: {count}." : "Paragraphs are short.", {count: paragraphs, limit: readabilityLimits.paragraph});
    const sentences = readability.longSentences.count;
    add("sentences", "readability", sentences ? "improve" : "pass",
      sentences ? "Sentences or headings over {limit} words: {count}." : "Sentences are short.", {count: sentences, limit: readabilityLimits.sentence});
    const openings = readability.repeatedOpenings.count;
    add("openings", "readability", openings ? "improve" : "pass",
      openings ? "Runs of sentences with the same opening: {count}." : "Sentences start in varied ways.", {count: openings});
  }
  return {checks, score: hasPhrase ? seoScore(checks) : undefined};
}

/** Index of the first title word where any phrase starts, or -1. */
function matchStart(tokens: readonly string[], phrases: readonly string[][]): number {
  for (let index = 0; index < tokens.length; index++) {
    if (phrases.some(phrase => phrase.every((word, offset) => word === tokens[index + offset]))) return index;
  }
  return -1;
}

/** The alternative texts of the images in a pressprout.blocks body. */
export function bodyImageAlts(raw: string): string[] {
  let value: unknown;
  try { value = JSON.parse(raw); } catch { return []; }
  const blocks = value && typeof value === "object" && Array.isArray((value as {blocks?: unknown}).blocks) ? (value as {blocks: unknown[]}).blocks : [];
  return blocks.flatMap(block => {
    if (!block || typeof block !== "object") return [];
    const {type, attrs} = block as {type?: unknown; attrs?: unknown};
    if (type !== "core.image" || !attrs || typeof attrs !== "object") return [];
    const alt = (attrs as {alt?: unknown}).alt;
    return [typeof alt === "string" ? alt : ""];
  });
}
