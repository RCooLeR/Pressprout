import {useMemo} from "react";
import {useDeskLanguage, useMessages} from "./desk-language";
import type {FocusDocument} from "./seo-focus-values";
import {readabilityAnalyzer, readabilityLimits} from "./seo-readability-values";

const messages = {
  "SEO readability":"Читабельність тексту",
  "No readability issues found by these checks.":"Ці перевірки не виявили проблем із читабельністю.",
  "Analyze the current draft’s paragraphs and headings. These editorial suggestions are optional.":"Аналізуються абзаци й заголовки поточної чернетки. Це необов’язкові редакторські підказки.",
  "Fix the draft JSON to analyze readability.":"Виправте JSON чернетки, щоб проаналізувати читабельність.",
  "Add a paragraph or heading to see readability feedback.":"Додайте абзац або заголовок, щоб отримати підказки щодо читабельності.",
  "Long sentences or headings (over {limit} words)":"Довгі речення або заголовки (понад {limit} слів)",
  "Long paragraphs (over {limit} words)":"Довгі абзаци (понад {limit} слів)",
  "Repeated openings ({limit} or more consecutive sentences in one paragraph)":"Повторювані початки (щонайменше {limit} речення поспіль в одному абзаці)",
  "Repeated openings use the first two words of each sentence. Word counts exclude links written as addresses.":"Для повторів порівнюються перші два слова кожного речення. Вебадреси до підрахунку слів не входять.",
  "Up to three examples are shown for each check.":"Для кожної перевірки показано до трьох прикладів.",
  "Words ({number})":"Слова ({number})",
  "Consecutive sentences ({number})":"Речення поспіль ({number})",
} as const;

export function SEOReadabilityPanel({open, setOpen, doc, articleLocale}: {
  open:boolean;
  setOpen:(open:boolean)=>void;
  doc?:FocusDocument;
  articleLocale:string;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const analyze = useMemo(()=>open ? readabilityAnalyzer(articleLocale) : undefined,[open,articleLocale]);
  const data = useMemo(()=>doc && analyze?.(doc.passages),[doc,analyze]);
  const number = new Intl.NumberFormat(locale);
  const lengthChecks = data && [
    {label:"Long sentences or headings (over {limit} words)",limit:readabilityLimits.sentence,findings:data.longSentences},
    {label:"Long paragraphs (over {limit} words)",limit:readabilityLimits.paragraph,findings:data.longParagraphs},
  ] as const;

  return <details className="ps-readability-panel" onToggle={event=>setOpen(event.currentTarget.open)}>
    <summary>{t("SEO readability")}</summary>
    {open && <section aria-label={t("SEO readability")}>
      <p>{t("Analyze the current draft’s paragraphs and headings. These editorial suggestions are optional.")}</p>
      {!data ? <p role="status">{t("Fix the draft JSON to analyze readability.")}</p> :
        data.sentences === 0 ? <p>{t("Add a paragraph or heading to see readability feedback.")}</p> : <>
          {[data.longSentences,data.longParagraphs,data.repeatedOpenings].every(check=>check.count===0) &&
            <p className="ps-readability-summary">{t("No readability issues found by these checks.")}</p>}
          <dl className="ps-readability-checks">
            {lengthChecks?.map(({label,limit,findings})=><div key={label}>
              <dt>{t(label,{limit:number.format(limit)})}</dt>
              <dd><span className="ps-readability-count">{number.format(findings.count)}</span>
                {findings.examples.length > 0 && <ul>{findings.examples.map((example,index)=><li key={index}>
                  {t("Words ({number})",{number:number.format(example.words)})} <q lang={articleLocale}>{example.text}</q>
                </li>)}</ul>}
              </dd>
            </div>)}
            <div>
              <dt>{t("Repeated openings ({limit} or more consecutive sentences in one paragraph)",{limit:number.format(readabilityLimits.repeated)})}</dt>
              <dd><span className="ps-readability-count">{number.format(data.repeatedOpenings.count)}</span>
                {data.repeatedOpenings.examples.length > 0 && <ul>{data.repeatedOpenings.examples.map((example,index)=><li key={index}>
                  <strong lang={articleLocale}>{example.opening}</strong> · {t("Consecutive sentences ({number})",{number:number.format(example.sentences)})}{" "}
                  <q lang={articleLocale}>{example.text}</q>
                </li>)}</ul>}
              </dd>
            </div>
          </dl>
          <p className="ps-readability-help">{t("Repeated openings use the first two words of each sentence. Word counts exclude links written as addresses.")}</p>
          {[data.longSentences,data.longParagraphs,data.repeatedOpenings].some(check=>check.count > check.examples.length) &&
            <p className="ps-muted">{t("Up to three examples are shown for each check.")}</p>}
        </>}
    </section>}
  </details>;
}
