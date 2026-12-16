import { useState } from "react";
import { QuoteInspector, OrderInspector } from "./commerce-quotes";
import { AdminWidget, mountDesk, newID } from "pressprout-admin/sdk";
import type { AdminViewProps, BackendManifest, DeskOptions, TextWidgetProps } from "pressprout-admin/sdk";

import { privateProduct, publicSummary } from "./commerce-values.mjs";
import type { OfferMetadata, Product, ProductKind, Variant } from "./commerce-values.mjs";

import {
  aggregate,
  command,
  publishCommand,
  withdrawCommand,
  purgeCommand,
  commerceManifest,
  viewID,
  widgetID,
  quoteViewID,
  orderViewID,
} from "./commerce-manifest.mjs";
export { commerceManifest } from "./commerce-manifest.mjs";

interface Draft {
  recordId: string;
  version: string;
  product: Product;
  offer: OfferMetadata;
  legacy: boolean;
}

const unpublished: OfferMetadata = {
  state: "unpublished",
  offer_revision: "0",
  source_aggregate_version: "0",
};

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
  const memory = props.draft.value as Partial<Draft> | null;
  const draft = memory?.product && Array.isArray(memory.product.variants) &&
      typeof memory.recordId === "string" && typeof memory.version === "string"
    ? memory as Draft
    : null;
  const offer = draft?.offer ?? unpublished;
  const [unconfirmed, setUnconfirmed] = useState(false);
  const [recordID, setRecordID] = useState(draft?.recordId ?? ""),
    [busy, setBusy] = useState(false),
    [problem, setProblem] = useState("");
  const [products, setProducts] = useState<readonly { recordId: string; version: string; publicData: unknown }[]>([]),
    [nextCursor, setNextCursor] = useState<string | undefined>(),
    [listed, setListed] = useState(false);
  const replace = (product: Product) =>
    props.draft.replace({
      ...draft,
      recordId: product.id,
      version: draft?.version ?? "0",
      product,
      offer,
      legacy: draft?.legacy ?? false,
    });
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
      const page = await props.client.list(aggregate, after ? { after } : {});
      setProducts(page.items);
      setNextCursor(page.nextCursor);
      setListed(true);
    });
  const load = () =>
    run(async () => {
      if (props.draft.dirty && !window.confirm(props.t("replace"))) return;
      const row = await props.client.read(aggregate, recordID);
      const decoded = privateProduct(row.privateData, row.recordId);
      props.draft.replace({
        recordId: row.recordId,
        version: row.version,
        ...decoded,
      }, { dirty: false });
      setUnconfirmed(false);
    });
  const execute = (operation: string) =>
    run(async () => {
      if (!draft || unconfirmed) return;
      if (operation !== command && props.draft.dirty) return;
      if (operation === withdrawCommand && !window.confirm(props.t("withdraw-confirm"))) return;
      if (operation === purgeCommand && !window.confirm(props.t("purge-confirm"))) return;
      try {
        const receipt = await props.client.run(operation, {
          recordId: draft.recordId,
          requestId: newID(),
          expectedVersion: draft.version,
          payload: operation === command ? draft.product : {},
        });
        if (operation === purgeCommand) {
          props.draft.replace(null, { dirty: false });
          setRecordID("");
        } else {
          let nextOffer = offer;
          if (operation === publishCommand) {
            nextOffer = {
              state: "published",
              offer_revision: String(BigInt(offer.offer_revision) + 1n),
              source_aggregate_version: draft.version,
            };
          } else if (operation === withdrawCommand) {
            nextOffer = {
              ...offer,
              state: "withdrawn",
              offer_revision: String(BigInt(offer.offer_revision) + 1n),
            };
          }
          props.draft.replace({
            ...draft,
            version: receipt.version,
            offer: nextOffer,
            legacy: false,
          }, { dirty: false });
        }
        setProducts([]);
        setListed(false);
      } catch (error) {
        // A transport failure can follow a committed command. Keep the local
        // draft and require a fresh read before another publication attempt.
        setUnconfirmed(true);
        throw error;
      }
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
            {summary && <> {" - "}{props.t(`offer-${summary.state}`)} {summary.currency}{summary.skus.length > 0 && <>: {summary.skus.join(", ")}</>}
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
          setUnconfirmed(false);
          props.draft.replace({
            recordId: id,
            version: "0",
            product: {
              id,
              kind: "",
              currency: "UAH",
              exponent: 2,
              variants: [{ id: newID(), sku: "", sale_amount_minor: "0" }],
            },
            offer: { ...unpublished },
            legacy: false,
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
            void execute(command);
          }}
        >
          <p>
            {props.t("version")}: <output>{draft.version}</output> -{" "}
            <span role="status">{props.draft.dirty ? props.t("unsaved") : props.t("saved")}</span>
          </p>
          <p>{props.t("loaded-product")}: <code>{draft.recordId}</code></p>
          <p>
            {props.t(`offer-${offer.state}`)} · {props.t("offer-revision")}: <output>{offer.offer_revision}</output>
            {" · "}{props.t("offer-source")}: <output>{offer.source_aggregate_version}</output>
          </p>
          <p>{props.t("draft-boundary")}</p>
          {draft.legacy && <p>{props.t("legacy")}</p>}
          {unconfirmed && <p role="status">{props.t("reload-required")}</p>}
          <fieldset disabled={busy || props.readOnly}>
            <label htmlFor="catalog-kind">{props.t("kind")}</label>
            <select
              id="catalog-kind"
              value={draft.product.kind ?? ""}
              onChange={(event) => replace({ ...draft.product, kind: event.target.value as ProductKind })}
            >
              <option value="">{props.t("unclassified")}</option>
              <option value="digital">{props.t("digital")}</option>
              <option value="physical">{props.t("physical")}</option>
            </select>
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
                  pattern="[A-Za-z0-9][A-Za-z0-9._-]{0,63}"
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
                {draft.product.variants.length > 1 && (
                  <button
                    type="button"
                    onClick={() =>
                      replace({
                        ...draft.product,
                        variants: draft.product.variants.filter((_, at) => at !== index),
                      })}
                  >
                    {props.t("remove")}
                  </button>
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
            <button type="submit" disabled={!props.draft.dirty || unconfirmed}>{props.t("save")}</button>
            <button
              type="button"
              disabled={props.draft.dirty || unconfirmed || draft.version === "0" || !draft.product.kind}
              onClick={() => void execute(publishCommand)}
            >
              {props.t("publish")}
            </button>
            <button
              type="button"
              disabled={props.draft.dirty || unconfirmed || offer.state !== "published"}
              onClick={() => void execute(withdrawCommand)}
            >
              {props.t("withdraw")}
            </button>
            <button
              type="button"
              disabled={props.draft.dirty || unconfirmed || draft.version === "0" || offer.state === "published"}
              onClick={() => void execute(purgeCommand)}
            >
              {props.t("purge")}
            </button>
          </fieldset>
        </form>
      )}
    </section>
  );
}

export function commerceDeskOptions(backend: BackendManifest): DeskOptions {
  const manifest = commerceManifest(backend);
  const quotes = manifest.extensions.some((extension) => extension.views?.some((view) => view.id === quoteViewID));
  const orders = manifest.extensions.some((extension) => extension.views?.some((view) => view.id === orderViewID));
  return {
    manifest,
    widgets: { [widgetID]: { kind: "text", render: MinorUnits } },
    views: { [viewID]: ProductInspector, ...(quotes ? { [quoteViewID]: QuoteInspector } : {}), ...(orders ? { [orderViewID]: OrderInspector } : {}) },
  };
}
export function mountCommerceDesk(root: HTMLElement, backend: BackendManifest) {
  return mountDesk(root, commerceDeskOptions(backend));
}
