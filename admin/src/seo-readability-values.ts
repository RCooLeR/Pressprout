import {wordTokenizer} from "./seo-focus-values";
import type {AuthoredPassage} from "./seo-focus-values";

export const readabilityLimits = {sentence:25, paragraph:100, repeated:3};
const exampleLimit = 3;
const excerptLimit = 150;
const links = /(?<![\p{L}\p{N}])(?:https?:\/\/[^\s<>"“”«»]+|(?:[\p{L}\p{N}](?:[\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?\.){1,12}[a-zа-яіїєґ]{2,63}(?![\p{L}\p{N}-])(?::\d+)?(?:\/[^\s<>"“”«»]+)?)/giu;
const abbreviations = {
  en: /(?<!\p{L})(?:mr|mrs|ms|dr|prof|st|sr|jr|rev|mt)\.(?=\s+\p{L})|(?<!\p{L})(?:e\.g\.|i\.e\.)(?=\s+\p{L})/giu,
  uk: /(?<!\p{L})(?:проф|доц|акад|ім|вул|просп|пл|ред|рис|табл|стор|див|м|с)\.(?=\s+[\p{L}\p{N}])/giu,
};
const initialNumber = /^\s*\d{1,3}[.)]\s+/u;
const onlyNumber = /^\d{1,3}[.)]$/u;
const quoteEnd = /[.!?…][”’»"']$/u;
const quoteContinuation = /^(?:[,–—-]\s*)?\p{Ll}/u;

type Finding = {text:string; words:number};
type Opening = {text:string; opening:string; sentences:number};
type Findings<T> = {count:number; examples:T[]};
type Readability = {
  sentences:number;
  longSentences:Findings<Finding>;
  longParagraphs:Findings<Finding>;
  repeatedOpenings:Findings<Opening>;
};

function mapLinks(text: string, replace: (url:string)=>string) {
  return text.replace(links, match=>{
    const url = match.replace(/[.!?…,;:)\]}]+$/u,"");
    return replace(url)+match.slice(url.length);
  });
}

function passageSentences(text: string, segmenter: Intl.Segmenter, abbreviationPattern?: RegExp) {
  // Keep UTF-16 offsets unchanged so excerpts retain the authored punctuation.
  const mask = (value: string) => value.replace(/[.!?…]/gu,"\u2060");
  const masked = mapLinks(text,mask);
  const prepared = abbreviationPattern ? masked.replace(abbreviationPattern,mask) : masked;
  const sentences: string[] = [];
  let number = "";
  for (const {index,segment} of segmenter.segment(prepared)) {
    const original = text.slice(index,index+segment.length).trim();
    if (!original) continue;
    if (onlyNumber.test(original)) {
      number = original;
      continue;
    }
    const previous = sentences.at(-1);
    if (!number && previous && quoteEnd.test(previous) && quoteContinuation.test(original)) {
      sentences[sentences.length-1] = previous+" "+original;
    } else {
      sentences.push(number ? number+" "+original : original);
    }
    number = "";
  }
  return sentences;
}

function excerpt(text: string) {
  const compact = Array.from(text.trim().replace(/\s+/gu," "));
  return compact.length > excerptLimit ? compact.slice(0,excerptLimit).join("")+"…" : compact.join("");
}

export function readabilityAnalyzer(locale: string) {
  const {words} = wordTokenizer(locale);
  let segmenter: Intl.Segmenter;
  try { segmenter = new Intl.Segmenter(locale, {granularity:"sentence"}); }
  catch { segmenter = new Intl.Segmenter(undefined, {granularity:"sentence"}); }
  const language = segmenter.resolvedOptions().locale.split("-")[0];
  const pattern = language === "en" || language === "uk" ? abbreviations[language] : undefined;
  return (passages: AuthoredPassage[]): Readability => {
    const result: Readability = {sentences:0,longSentences:{count:0,examples:[]},
      longParagraphs:{count:0,examples:[]},repeatedOpenings:{count:0,examples:[]}};
    for (const {kind,text} of passages) {
      let paragraphWords = 0;
      let sequence: {opening:string; text:string; count:number} | undefined;
      function recordOpeningRun() {
        if (sequence && sequence.count >= readabilityLimits.repeated) {
          const findings = result.repeatedOpenings;
          findings.count++;
          if (findings.examples.length < exampleLimit) findings.examples.push({
            text:excerpt(sequence.text),opening:sequence.opening,sentences:sequence.count,
          });
        }
      }
      for (const sentence of passageSentences(text,segmenter,pattern)) {
        const tokens = words(mapLinks(sentence.replace(initialNumber,""),()=>" "));
        if (!tokens.length) continue;
        result.sentences++;
        paragraphWords += tokens.length;
        if (tokens.length > readabilityLimits.sentence) {
          const findings = result.longSentences;
          findings.count++;
          if (findings.examples.length < exampleLimit) findings.examples.push({text:excerpt(sentence),words:tokens.length});
        }
        if (kind !== "paragraph") continue;
        const [first,second] = tokens;
        const opening = second && /\p{L}/u.test(first) && /\p{L}/u.test(second) ? first+" "+second : "";
        if (opening && sequence?.opening === opening) {
          sequence.count++;
        } else {
          recordOpeningRun();
          sequence = opening ? {opening,text:sentence,count:1} : undefined;
        }
      }
      if (kind !== "paragraph" || paragraphWords === 0) continue;
      recordOpeningRun();
      if (paragraphWords > readabilityLimits.paragraph) {
        const findings = result.longParagraphs;
        findings.count++;
        if (findings.examples.length < exampleLimit) findings.examples.push({text:excerpt(text),words:paragraphWords});
      }
    }
    return result;
  };
}
