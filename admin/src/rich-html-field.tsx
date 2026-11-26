import {useLayoutEffect, useMemo, useState} from "react";
import {RichHTMLVisualEditor} from "./rich-editor";
import {formatRichHTML, parseRichHTML, type RichHTMLDocument} from "./rich-html";
import {useDeskLanguage, useMessages} from "./desk-language";
import {richEditorMessages} from "./rich-editor-messages";

interface VisualEdit {
  originalSource: string;
  originalCanonical: string;
  source: string;
  document: RichHTMLDocument;
}

export function RichHTMLField({label, source, locale, disabled, onChange}: {
  label: string;
  source: string;
  locale?: string;
  disabled: boolean;
  onChange: (source: string) => void;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(richEditorMessages);
  const [mode, setMode] = useState<"visual" | "source">("visual");
  const [edit, setEdit] = useState<VisualEdit>();
  const current = edit?.source === source ? edit : undefined;
  const document = useMemo(() => disabled ? undefined : current?.document ?? parseRichHTML(source), [current, disabled, source]);
  const visual = mode === "visual" && !!document;
  const sourceLabel = t("{label} · HTML source").replace("{label}", () => label);

  useLayoutEffect(() => {
    if (edit && !current) setEdit(undefined);
  }, [current, edit]);

  function changeVisual(next: RichHTMLDocument) {
    if (!document) return;
    const originalSource = current?.originalSource ?? source;
    const originalCanonical = current?.originalCanonical ?? formatRichHTML(document);
    const canonical = formatRichHTML(next);
    // Reverting a visual edit restores the original spelling, entities, and whitespace.
    const nextSource = canonical === originalCanonical ? originalSource : canonical;
    // Keep the live document across the parent's source update so parsing cannot reset
    // the editor's selection or history while the author is typing.
    setEdit({originalSource, originalCanonical, source: nextSource, document: next});
    if (nextSource !== source) onChange(nextSource);
  }

  return <div className="ps-rich-html-field" lang={deskLocale}>
    {!disabled && <div className="ps-actions" role="group" aria-label={t("{label} editing mode").replace("{label}", () => label)}>
      <button type="button" aria-pressed={visual} disabled={!document} onClick={() => setMode("visual")}>{t("Visual")}</button>
      <button type="button" aria-pressed={!visual} onClick={() => setMode("source")}>{t("HTML source")}</button>
    </div>}
    {!disabled && !document && <p className="ps-muted" role="status">
      {t("This HTML has content that the visual editor cannot preserve. Edit the HTML source to use the visual editor.")}
    </p>}
    {visual
      ? <RichHTMLVisualEditor label={label} locale={locale} value={document} onChange={changeVisual} />
      : <label>{sourceLabel}
        <textarea aria-label={sourceLabel} lang={locale || undefined} className="ps-code" rows={5} value={source} disabled={disabled} onChange={event => {
          setMode("source");
          setEdit(undefined);
          const next = event.target.value;
          if (next !== source) onChange(next);
        }} />
      </label>}
  </div>;
}
