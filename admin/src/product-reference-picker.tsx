import {can} from "./api";
import { useEffect, useId, useRef, useState } from "react";
import { useMessages } from "./desk-language";
import { defineMessages } from "./desk-language-packs";
import { imagePickerMessages } from "./image-picker-messages";
import { loadUIState } from "./admin-extension-client";
import { productContext, productTargets } from "./product-reference-client";
import type { ProductReferenceContext, ProductTarget, ProductTargetPage } from "./product-reference-client";
import type { Session } from "./api";

export const productReferenceMessages = defineMessages("product-reference-picker", [
  "Loading products…",
  "More products",
  "Product reference",
  "Browse approved products",
  "Product unavailable",
  "Reload product access",
  "No approved products on this page.",
  "Product access changed. Your selection is preserved.",
], [imagePickerMessages]);

export function useProductReferenceContext(session: Session | undefined, articleID: string, scope: string) {
  const [state, setState] = useState<{ key: string; context?: ProductReferenceContext; failed?: boolean }>();
  const [attempt, retry] = useState(0);
  const key = JSON.stringify([
    scope,
    articleID,
    session?.site_id,
    session?.user_id,
    can(session, "content"),
    can(session, "settings"),
    attempt,
  ]);
  useEffect(() => {
    if (!session || !articleID || !can(session, "content") || !can(session, "settings")) return;
    const active = new AbortController();
    loadUIState(active.signal).then(async (value) => {
      const context = productContext(value, session.site_id, session.user_id);
      // Confirm the compiled block declaration and saved-article edit authority;
      // aggregate ownership alone does not imply this module version has a picker.
      await productTargets(context, articleID, {}, active.signal);
      if (!active.signal.aborted) setState({ key, context });
    }).catch(() => {
      if (!active.signal.aborted) setState({ key, failed: true });
    });
    return () => active.abort();
  }, [key]);
  return {
    context: state?.key === key ? state.context : undefined,
    failed: state?.key === key && !!state.failed,
    retry: () => retry((value) => value + 1),
  };
}

export function ProductReferencePicker({ value, onChange, articleID, context, disabled, retry }: {
  value: string;
  onChange: (id: string) => void;
  articleID: string;
  context?: ProductReferenceContext;
  disabled: boolean;
  retry: () => void;
}) {
  const t = useMessages(productReferenceMessages);
  const panelID = useId();
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<ProductTargetPage>();
  const [selection, setSelection] = useState<ProductTarget>();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const request = useRef<AbortController | undefined>(undefined);
  const toggle = useRef<HTMLButtonElement>(null);
  const choices = useRef<HTMLDivElement>(null);
  const allowed = !!context && !disabled;
  useEffect(() => {
    request.current?.abort();
    setPage(undefined);
    setSelection(undefined);
    setOpen(false);
    setBusy(false);
    setFailed(false);
    if (!allowed || !context || !value) return;
    const active = new AbortController();
    request.current = active;
    productTargets(context, articleID, { selected: value }, active.signal).then((result) => {
      if (!active.signal.aborted) setSelection(result.items.find((item) => item.record_id === value));
    }).catch(() => {
      if (!active.signal.aborted) setFailed(true);
    });
    return () => active.abort();
  }, [context, articleID, value, allowed]);
  useEffect(() => () => request.current?.abort(), []);
  async function browse(after?: string) {
    if (!context || !allowed || failed) return;
    request.current?.abort();
    const active = new AbortController();
    request.current = active;
    setBusy(true);
    setOpen(true);
    try {
      const result = await productTargets(context, articleID, after ? { after } : {}, active.signal);
      if (!active.signal.aborted) {
        setPage(result);
        requestAnimationFrame(() => choices.current?.querySelector<HTMLButtonElement>("button")?.focus());
      }
    } catch {
      if (!active.signal.aborted) {
        setFailed(true);
        setPage(undefined);
      }
    } finally {
      if (!active.signal.aborted) setBusy(false);
    }
  }
  function close() {
    request.current?.abort();
    setOpen(false);
    setPage(undefined);
    setBusy(false);
    requestAnimationFrame(() => toggle.current?.focus());
  }
  return (
    // Escape closes the open picker from its toggle as well as from the results, which take
    // focus only once they arrive.
    <div className="ps-reference-picker" role="group" aria-label={t("Product reference")} onKeyDown={(event) => {
      if (open && event.key === "Escape") {
        event.stopPropagation();
        close();
      }
    }}>
      <p className="ps-reference-selection">
        {selection ? <bdi>{selection.label}</bdi> : t("Product unavailable")}
        {value && (
          <>
            · <code dir="ltr">{value}</code>
          </>
        )}
      </p>
      {allowed && !failed && (
        <button
          ref={toggle}
          type="button"
          aria-expanded={open}
          aria-controls={panelID}
          onClick={() => open ? close() : void browse()}
        >
          {t("Browse approved products")}
        </button>
      )}
      {open && (
        <div id={panelID} className="ps-reference-search">
          {busy && <p role="status">{t("Loading products…")}</p>}
          {!busy && page && (
            <div ref={choices}>
              {page.items.length === 0 && <p role="status">{t("No approved products on this page.")}</p>}
              <ul className="ps-reference-results">
                {page.items.map((item) => (
                  <li key={item.record_id}>
                    <button
                      type="button"
                      disabled={disabled || failed}
                      onClick={() => {
                        if (!allowed || failed) return;
                        onChange(item.record_id);
                        close();
                      }}
                    >
                      <bdi>{item.label}</bdi> · <code dir="ltr">{item.record_id}</code>
                    </button>
                  </li>
                ))}
              </ul>
              {page.next_cursor && (
                <button type="button" disabled={busy} onClick={() => void browse(page.next_cursor)}>
                  {t("More products")}
                </button>
              )}
            </div>
          )}
          <button type="button" onClick={close}>{t("Cancel")}</button>
        </div>
      )}
      {failed && <p role="alert">{t("Product access changed. Your selection is preserved.")}</p>}
      {!disabled && (!context || failed) && <button type="button" onClick={retry}>{t("Reload product access")}</button>}
    </div>
  );
}
