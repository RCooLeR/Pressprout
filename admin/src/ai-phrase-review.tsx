import {useId, useMemo, useState} from "react";
import {compareReviewPhrases, parseReviewPhrases, phraseReviewSupported} from "./ai-phrase-values";
import {useMessages} from "./desk-language";

const messages = {
  "Check exact phrases": "Перевірити точні формулювання",
  "Phrases to check": "Фрази для перевірки",
  "Enter one name, time or phrase per line. The browser checks the wording and capitalization in each suggestion.": "Введіть кожну назву, час або фразу з нового рядка. Браузер перевірить написання та регістр літер у кожній пропозиції.",
  "Phrase comparison": "Порівняння фраз",
  "Missing phrases": "Відсутні фрази",
  "Present phrases": "Знайдені фрази",
  "Shorten the phrase list to 4096 characters or fewer.": "Скоротіть список фраз до 4096 символів.",
  "Use up to 32 distinct phrases in one review.": "За раз можна перевірити до 32 різних фраз.",
} as const;

// Each editor chooses their own checks. The strings stay in this mounted
// review and are never included in a model request or in the saved article.
export function usePhraseReview(contextKey?: string, contentLocale?: string) {
  const t = useMessages(messages);
  const inputID = useId();
  const [entry, setEntry] = useState({key: contextKey, text: ""});
  const text = entry.key === contextKey ? entry.text : "";
  if (entry.key !== contextKey) setEntry({key: contextKey, text: ""});
  const {phrases, error} = useMemo(() => parseReviewPhrases(text), [text]);
  const control = phraseReviewSupported && <details>
    <summary>{t("Check exact phrases")}</summary>
    <label htmlFor={inputID}>{t("Phrases to check")}</label>
    <textarea id={inputID} rows={3} lang={contentLocale} value={text}
      onChange={event => setEntry({key: contextKey, text: event.target.value})}/>
    <p>{t("Enter one name, time or phrase per line. The browser checks the wording and capitalization in each suggestion.")}</p>
    {error && <p role="alert">{t(error)}</p>}
  </details>;
  const compare = (value: string) => {
    if (!phraseReviewSupported || !phrases.length) return null;
    const {present, missing} = compareReviewPhrases(value, phrases);
    return <section aria-label={t("Phrase comparison")}>
      {missing.length > 0 && <><p>{t("Missing phrases")}</p><ul lang={contentLocale}>{missing.map(phrase => <li className="ps-ai-text" key={phrase}>{phrase}</li>)}</ul></>}
      {present.length > 0 && <><p>{t("Present phrases")}</p><ul lang={contentLocale}>{present.map(phrase => <li className="ps-ai-text" key={phrase}>{phrase}</li>)}</ul></>}
    </section>;
  };
  return {control, compare};
}
