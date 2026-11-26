import {useLayoutEffect, useRef, useState} from "react";
import {useMessages} from "./desk-language";

const messages = {
  "Inspect original WordPress source": "Переглянути оригінал WordPress",
  "Inspect WordPress source at line {line}": "Переглянути джерело WordPress у рядку {line}",
  "Original WordPress markup": "Оригінальна розмітка WordPress",
};

export function WordPressSource({source, locale, line}: {source:string; locale?:string; line?:number}) {
  const t = useMessages(messages);
  const [open, setOpen] = useState(false);
  const field = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    if (!open || !line || !field.current) return;
    // The textarea normalizes all HTML line endings to LF. Select against its
    // actual value so decoded WXR with CRLF or a lone CR points to the same line.
    const textarea = field.current;
    const value = textarea.value;
    let start = 0;
    for (let index = 1; index < line; index++) {
      const end = value.indexOf("\n", start);
      if (end < 0) return;
      start = end + 1;
    }
    const end = value.indexOf("\n", start);
    textarea.focus();
    textarea.setSelectionRange(start, end < 0 ? value.length : end);
  }, [open, line, source]);
  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{line ? t("Inspect WordPress source at line {line}", {line}) : t("Inspect original WordPress source")}</summary>
    {open && <textarea ref={field} lang={locale || undefined} aria-label={t("Original WordPress markup")}
      readOnly spellCheck={false} rows={10} wrap="off" value={source}/>}
  </details>;
}
