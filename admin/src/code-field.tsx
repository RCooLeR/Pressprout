import {useLayoutEffect, useMemo, useRef} from "react";

// Highlight only tokens. React escapes source text, including executable HTML.
export function CodeField({label, value, disabled, locale, problem = "", describedBy, onChange}: {
  label:string; value:string; disabled:boolean; locale?:string; problem?:string; describedBy?:string; onChange:(value:string)=>void;
}) {
  const preview = useRef<HTMLPreElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(()=>{input.current?.setCustomValidity(problem);},[problem]);
  const tokens = useMemo(() => value.length > 200_000 ? [value] : value.split(/(<!--[\s\S]*?-->|\/\/[^\n]*|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|<\/?[\w:-]+|\b(?:true|false|null|const|let|function|return|if|else|import|from)\b|\b\d+(?:\.\d+)?\b)/g), [value]);
  return <div className="ps-source-editor">
    <pre ref={preview} aria-hidden="true"><code>{tokens.map((token,index) =>
      <span key={index} className={index % 2 ? token.startsWith("<") ? "ps-token-tag" : /^['"]/.test(token) ? "ps-token-string" : "ps-token-keyword" : undefined}>{token}</span>)}{"\n"}</code></pre>
    <textarea ref={input} aria-invalid={!!problem || undefined} aria-describedby={describedBy} aria-label={label} lang={locale} className="ps-code" spellCheck={false} autoCapitalize="off"
      value={value} disabled={disabled} rows={8} wrap="off"
      onScroll={event => {if (preview.current) {preview.current.scrollTop=event.currentTarget.scrollTop; preview.current.scrollLeft=event.currentTarget.scrollLeft;}}}
      onChange={event => onChange(event.target.value)}/>
  </div>;
}
