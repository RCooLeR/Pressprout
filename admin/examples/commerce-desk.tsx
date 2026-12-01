import { useState } from "react";
import { AdminWidget, mountDesk, newID } from "pressprout-admin/sdk";
import type { AdminViewProps, BackendManifest, DeskOptions, TextWidgetProps } from "pressprout-admin/sdk";

import { aggregate, command, commerceManifest, viewID, widgetID } from "./commerce-manifest.mjs";
export { commerceManifest } from "./commerce-manifest.mjs";

interface Variant {
  id: string;
  sku: string;
  sale_amount_minor: string;
  private_supplier_cost_minor?: string;
}
interface Product {
  id: string;
  currency: string;
  exponent: number;
  variants: Variant[];
}
interface Draft {
  recordId: string;
  version: string;
  product: Product;
}

function publicSummary(value: unknown): {currency: string; skus: string[]; remaining: number} | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const product = value as Record<string, unknown>;
  if (typeof product.currency !== "string" || !/^[A-Z]{3}$/.test(product.currency) ||
      !Array.isArray(product.variants) || product.variants.length > 100) return undefined;
  const skus: string[] = [];
  for (const variant of product.variants.slice(0, 3)) {
    if (!variant || typeof variant !== "object" || Array.isArray(variant)) return undefined;
    const sku = (variant as Record<string, unknown>).sku;
    if (typeof sku !== "string" || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(sku)) return undefined;
    skus.push(sku);
  }
  return {currency: product.currency, skus, remaining: product.variants.length - skus.length};
}

function MinorUnits(props: TextWidgetProps) {
  return (
    <input
      id={props.inputId}
      aria-labelledby={props.labelledBy}
      aria-describedby={props.describedBy}
      aria-invalid={props.invalid}
      required={props.required}
      readOnly={props.readOnly}
      disabled={props.disabled}
      inputMode="numeric"
      pattern="0|[1-9][0-9]{0,18}"
      maxLength={19}
      value={props.value}
      onChange={(event) => props.onChange(event.target.value)}
    />
  );
}

function ProductInspector(props: AdminViewProps) {
  const draft = props.draft.value as Draft | null;
  const [recordID, setRecordID] = useState(draft?.recordId ?? ""),
    [busy, setBusy] = useState(false),
    [problem, setProblem] = useState("");
  const [products, setProducts] = useState<readonly {recordId: string; version: string; publicData: unknown}[]>([]),
    [nextCursor, setNextCursor] = useState<string | undefined>(),
    [listed, setListed] = useState(false);
  const replace = (product: Product) =>
    props.draft.replace({ ...draft, recordId: product.id, version: draft?.version ?? "0", product });
  const updateVariant = (index: number, field: keyof Variant, value: string) => {
    if (!draft) return;
    const variants = draft.product.variants.map((variant, at) =>
      at === index ? { ...variant, [field]: value } : variant
    );
    replace({ ...draft.product, variants });
  };
  const run = async (operation: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    props.setBusy(true);
    setProblem("");
    try {
      await operation();
    } catch {
      setProblem(props.t("failed"));
    } finally {
      setBusy(false);
      props.setBusy(false);
    }
  };
  const browse = (after?: string) =>
    run(async () => {
      const page = await props.client.list(aggregate, after ? {after} : {});
      setProducts(page.items);
      setNextCursor(page.nextCursor);
      setListed(true);
    });
  const load = () =>
    run(async () => {
      if (props.draft.dirty && !window.confirm(props.t("replace"))) return;
      const row = await props.client.read(aggregate, recordID);
      props.draft.replace({ recordId: row.recordId, version: row.version, product: row.privateData }, { dirty: false });
    });
  const save = () =>
    run(async () => {
      if (!draft) return;
      const receipt = await props.client.run(command, {
        recordId: draft.recordId,
        requestId: newID(),
        expectedVersion: draft.version,
        payload: draft.product,
      });
      props.draft.replace({ ...draft, version: receipt.version }, { dirty: false });
    });
  return (
    <section aria-label={props.t("catalog")} dir={props.direction}>
      <p>{props.t("scope")}</p>
      <button type="button" disabled={busy} onClick={() => void browse()}>{props.t("browse")}</button>
      {listed && <div>
        {products.length === 0 ? <p>{props.t("empty")}</p> : <ul>{products.map((item) => {
          const summary = publicSummary(item.publicData);
          return <li key={item.recordId}>
            <button type="button" disabled={busy} onClick={() => setRecordID(item.recordId)}>{item.recordId}</button>
            {" - "}{props.t("version")}: {item.version}
            {summary && <> {" - "}{summary.currency}{summary.skus.length > 0 && <>: {summary.skus.join(", ")}</>}
              {summary.remaining > 0 && <> ({summary.remaining} {props.t("more-variants")})</>}</>}
          </li>;
        })}</ul>}
        {nextCursor && <button type="button" disabled={busy} onClick={() => void browse(nextCursor)}>{props.t("next")}</button>}
      </div>}
      <label htmlFor="catalog-record">{props.t("record")}</label>
      <input
        id="catalog-record"
        value={recordID}
        onChange={(event) => setRecordID(event.target.value)}
        disabled={busy}
      />
      <button type="button" onClick={() => void load()} disabled={busy || !recordID}>{props.t("load")}</button>
      <button
        type="button"
        disabled={busy || props.readOnly}
        onClick={() => {
          if (props.draft.dirty && !window.confirm(props.t("replace"))) return;
          const id = newID();
          setRecordID(id);
          props.draft.replace({
            recordId: id,
            version: "0",
            product: { id, currency: "UAH", exponent: 2, variants: [{ id: newID(), sku: "", sale_amount_minor: "0" }] },
          });
        }}
      >
        {props.t("new")}
      </button>
      {problem && <p role="alert">{problem}</p>}
      {draft && (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <p>
            {props.t("version")}: <output>{draft.version}</output> -{" "}
            <span role="status">{props.draft.dirty ? props.t("unsaved") : props.t("saved")}</span>
          </p>
          <fieldset disabled={busy || props.readOnly}>
            <label htmlFor="catalog-currency">{props.t("currency")}</label>
            <input
              id="catalog-currency"
              required
              pattern="[A-Z]{3}"
              maxLength={3}
              value={draft.product.currency}
              onChange={(event) => replace({ ...draft.product, currency: event.target.value })}
            />
            <label htmlFor="catalog-exponent">{props.t("exponent")}</label>
            <input
              id="catalog-exponent"
              required
              type="number"
              min={0}
              max={4}
              step={1}
              value={draft.product.exponent}
              onChange={(event) => {
                if (/^[0-4]$/.test(event.target.value)) {
                  replace({ ...draft.product, exponent: Number(event.target.value) });
                }
              }}
            />
            {draft.product.variants.map((variant, index) => (
              <fieldset key={variant.id}>
                <legend>{props.t("variant")} {index + 1}</legend>
                <label htmlFor={`catalog-sku-${index}`}>{props.t("sku")}</label>
                <input
                  id={`catalog-sku-${index}`}
                  required
                  maxLength={64}
                  value={variant.sku}
                  onChange={(event) => updateVariant(index, "sku", event.target.value)}
                />
                <AdminWidget
                  id={widgetID}
                  kind="text"
                  label={props.t("sale")}
                  required
                  value={variant.sale_amount_minor}
                  onChange={(value) => updateVariant(index, "sale_amount_minor", value)}
                />
                {variant.private_supplier_cost_minor !== undefined && (
                  <AdminWidget
                    id={widgetID}
                    kind="text"
                    label={props.t("cost")}
                    value={variant.private_supplier_cost_minor}
                    onChange={(value) => updateVariant(index, "private_supplier_cost_minor", value)}
                  />
                )}
              </fieldset>
            ))}
            <button
              type="button"
              disabled={draft.product.variants.length >= 100}
              onClick={() =>
                replace({
                  ...draft.product,
                  variants: [...draft.product.variants, { id: newID(), sku: "", sale_amount_minor: "0" }],
                })}
            >
              {props.t("add")}
            </button>
            <button type="submit" disabled={!props.draft.dirty}>{props.t("save")}</button>
          </fieldset>
        </form>
      )}
    </section>
  );
}

export function commerceDeskOptions(backend: BackendManifest): DeskOptions {
  return {
    manifest: commerceManifest(backend),
    widgets: { [widgetID]: { kind: "text", render: MinorUnits } },
    views: { [viewID]: ProductInspector },
  };
}
export function mountCommerceDesk(root: HTMLElement, backend: BackendManifest) {
  return mountDesk(root, commerceDeskOptions(backend));
}
