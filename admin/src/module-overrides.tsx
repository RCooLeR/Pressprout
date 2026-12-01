import {useEffect, useState} from "react";
import {api} from "./api";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("module-overrides#screen", [
  "Loading module fields…",
  "Could not load module fields.",
  "Retry module fields",
  "Calculated fields",
  "Leave a field blank to use the automatically calculated value.",
  "Automatic",
]);


interface ModuleField {
  id: string;
  label: string;
}

export function useModuleFields(typeID: string) {
  const [result, setResult] = useState<{typeID: string; items: ModuleField[] | null}>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!typeID) return;
    const request = new AbortController();
    api<{items: ModuleField[]}>(`/types/${typeID}/module-fields`, "GET", undefined, undefined,
      AbortSignal.any([request.signal, AbortSignal.timeout(10_000)])).then(({items}) => {
      if (!Array.isArray(items) || !items.every(item => typeof item?.id === "string" && typeof item.label === "string")) {
        throw new Error("Invalid module field catalog.");
      }
      if (!request.signal.aborted) setResult({typeID, items});
    }).catch(() => {
      if (!request.signal.aborted) setResult({typeID, items: null});
    });
    return () => request.abort();
  }, [typeID, attempt]);
  return {items: result?.typeID === typeID ? result.items : undefined, retry: () => {
    setResult(undefined);
    setAttempt(previous => previous + 1);
  }};
}

export function ModuleOverrides({catalog, saved, edits, disabled, change}: {
  catalog: ReturnType<typeof useModuleFields>; saved?: Record<string, number>; edits: Record<string, string>;
  disabled: boolean; change: (id: string, value: string) => void;
}) {
  const t = useMessages(screenMessages);
  if (catalog.items === undefined) return <p className="ps-muted" role="status">{t("Loading module fields…")}</p>;
  if (catalog.items === null) return <div className="ps-actions">
    <p className="ps-muted" role="status">{t("Could not load module fields.")}</p>
    <button type="button" onClick={catalog.retry} disabled={disabled}>{t("Retry module fields")}</button>
  </div>;
  if (!catalog.items.length) return null;
  return <section className="ps-metabox ps-calculated-fields" aria-labelledby="article-module-overrides">
    <h2 id="article-module-overrides">{t("Calculated fields")}</h2>
    <p id="article-module-automatic" className="ps-muted">{t("Leave a field blank to use the automatically calculated value.")}</p>
    {catalog.items.map(({id, label}) => <label key={id}><span dir="auto">{label}</span>
      <input type="number" min={1} max={1000000} step={1} aria-describedby="article-module-automatic"
        placeholder={t("Automatic")} disabled={disabled} value={edits[id] ?? saved?.[id] ?? ""}
        onChange={event => change(id, event.target.value)} />
    </label>)}
  </section>;
}
