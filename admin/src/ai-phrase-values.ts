export const phraseReviewSupported = typeof Intl.Segmenter === "function";
let words: Intl.Segmenter | undefined;
const startsWithWordCharacter = /^[\p{L}\p{M}\p{N}\p{Pc}]/u;
const endsWithWordCharacter = /[\p{L}\p{M}\p{N}\p{Pc}]$/u;

// Bound work on pasted lists and show an error before comparing a partial list.
type PhraseError = "Shorten the phrase list to 4096 characters or fewer." | "Use up to 32 distinct phrases in one review.";
export function parseReviewPhrases(input: string): {phrases: string[]; error?: PhraseError} {
  // UTF-16 can use two units per code point. Count only ambiguous lengths.
  if (input.length > 8192 || (input.length > 4096 && [...input].length > 4096)) {
    return {phrases: [], error: "Shorten the phrase list to 4096 characters or fewer."};
  }
  const phrases = new Set<string>();
  for (const line of input.split(/\r\n|[\r\n]/u)) {
    const phrase = line.trim().normalize("NFC");
    if (phrase) phrases.add(phrase);
  }
  if (phrases.size > 32) return {phrases: [], error: "Use up to 32 distinct phrases in one review."};
  return {phrases: [...phrases]};
}

export function compareReviewPhrases(text: string, phrases: readonly string[]) {
  const present: string[] = [];
  const missing: string[] = [];
  const candidate = text.normalize("NFC");
  const boundaries = new Set<number>([candidate.length]);
  words ??= new Intl.Segmenter(undefined, {granularity: "word"});
  for (const part of words.segment(candidate)) boundaries.add(part.index);
  for (const phrase of phrases) {
    // A later occurrence may be an exact name even if the first is part of a
    // longer word. Segment indexes and indexOf both count UTF-16 code units.
    let offset = candidate.indexOf(phrase);
    while (offset >= 0) {
      const end = offset + phrase.length;
      if ((!startsWithWordCharacter.test(phrase) || boundaries.has(offset)) &&
          (!endsWithWordCharacter.test(phrase) || boundaries.has(end))) break;
      offset = candidate.indexOf(phrase, offset + 1);
    }
    (offset >= 0 ? present : missing).push(phrase);
  }
  return {present, missing};
}
