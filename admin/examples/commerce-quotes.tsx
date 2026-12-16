import { useEffect, useId, useRef, useState } from "react";
import { newID } from "pressprout-admin/sdk";
import type { AdminViewProps } from "pressprout-admin/sdk";
import { approvedQuoteProduct, immutableQuote, quoteAmount } from "./commerce-quotes-values.mjs";
import type { ApprovedQuoteProduct, ImmutableQuote } from "./commerce-quotes-values.mjs";
import {
  aggregate,
  createOrderCommand,
  createQuoteCommand,
  orderAggregate,
  quoteAggregate,
} from "./commerce-manifest.mjs";
import { preparedOrder } from "./commerce-orders-values.mjs";
import type { PreparedOrder } from "./commerce-orders-values.mjs";

type Line = Pick<ApprovedQuoteProduct, "currency" | "exponent"> & { product_id: string; variant_id: string; quantity: string };
type Draft = {
  recordID: string;
  requestID: string;
  lines: Line[];
  pending: boolean;
  quote?: ImmutableQuote;
  order?: PreparedOrder;
};
const fresh = (): Draft => ({ recordID: newID(), requestID: newID(), lines: [], pending: false });
const quantity = (value: string) => /^[1-9][0-9]{0,2}$/.test(value);

export function QuoteInspector(props: AdminViewProps) {
  return <PriceInspector {...props} orderMode={false} />;
}

export function OrderInspector(props: AdminViewProps) {
  return <PriceInspector {...props} orderMode />;
}

function PriceInspector(props: AdminViewProps & { orderMode: boolean }) {
  const t = (key: string) => props.t(props.orderMode ? key.replace(/^quote-/, "order-") : key);
  const targetAggregate = props.orderMode ? orderAggregate : quoteAggregate;
  const targetCommand = props.orderMode ? createOrderCommand : createQuoteCommand;
  const decoded = (value: unknown, id: string) =>
    props.orderMode
      ? { order: preparedOrder(value, id), quote: undefined }
      : { quote: immutableQuote(value, id), order: undefined };
  const productField = useId(), variantField = useId();
  const [initial] = useState(fresh);
  const memory = props.draft.value as Partial<Draft> | null;
  const draft: Draft = memory && typeof memory.recordID === "string" && typeof memory.requestID === "string" &&
      Array.isArray(memory.lines) && memory.lines.length <= 20
    ? memory as Draft
    : initial;
  const pricing = draft.order?.pricing_snapshots[0];
  const result = draft.quote ?? (draft.order && pricing
    ? {
      id: draft.order.id,
      created_at: pricing.prepared_at,
      expires_at: pricing.valid_until,
      currency: pricing.currency,
      exponent: pricing.exponent,
      lines: pricing.lines,
      total_amount_minor: pricing.subtotal_amount_minor,
    }
    : undefined);
  const [products, setProducts] = useState<ApprovedQuoteProduct[]>([]),
    [next, setNext] = useState<string | undefined>();
  const [listed, setListed] = useState(false),
    [productID, setProductID] = useState(""),
    [variantID, setVariantID] = useState("");
  const [lookup, setLookup] = useState(draft.recordID);
  const [displayTime, setDisplayTime] = useState(Date.now);
  useEffect(() => {
    if (!result) return;
    const timer = setInterval(() => setDisplayTime(Date.now()), 30000);
    return () => clearInterval(timer);
  }, [result?.id]);
  const [busy, setBusy] = useState(false), [problem, setProblem] = useState("");
  const active = useRef<AbortController | undefined>(undefined);
  const product = products.find((item) => item.id === productID);
  const incompatible = product && draft.lines.some((line) =>
    line.currency !== product.currency || line.exponent !== product.exponent
  );
  useEffect(() => () => active.current?.abort(), []);
  const remember = (value: Draft, dirty = true) => props.draft.replace(value, { dirty });
  const run = async (operation: (signal: AbortSignal) => Promise<void>) => {
    if (busy || props.busy) return;
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    props.setBusy(true);
    setProblem("");
    try {
      await operation(request.signal);
    } catch {
      if (!request.signal.aborted) setProblem(t("quote-failed"));
    } finally {
      setBusy(false);
      props.setBusy(false);
      if (active.current === request) active.current = undefined;
    }
  };
  const browse = (after?: string) =>
    run(async (signal) => {
      const page = await props.client.list(aggregate, after ? { after } : {}, signal);
      if (signal.aborted) return;
      const found = page.items.flatMap((row) => {
        const item = approvedQuoteProduct(row.publicData, row.recordId);
        return item ? [item] : [];
      });
      setProducts(found);
      setNext(page.nextCursor);
      setListed(true);
      setProductID(found[0]?.id ?? "");
      setVariantID(found[0]?.variants[0]?.id ?? "");
    });
  const load = (recordID = lookup) =>
    run(async (signal) => {
      if (
        recordID !== draft.recordID && (props.draft.dirty || draft.pending) &&
        !window.confirm(t("quote-load-confirm"))
      ) return;
      const record = await props.client.read(targetAggregate, recordID, signal);
      if (signal.aborted) return;
      if (record.version !== "1") throw Error("Immutable quote version changed");
      const value = decoded(record.privateData, record.recordId);
      remember({ ...draft, recordID: record.recordId, ...value, pending: false }, false);
    });
  const create = () =>
    run(async (signal) => {
      if (props.readOnly) return;
      if (!draft.lines.length || draft.lines.some((line) => !quantity(line.quantity))) return;
      const submitted = { ...draft, pending: true };
      remember(submitted);
      const receipt = await props.client.run(targetCommand, {
        recordId: draft.recordID,
        requestId: draft.requestID,
        expectedVersion: "0",
        payload: {
          lines: draft.lines.map((line) => ({
            product_id: line.product_id,
            variant_id: line.variant_id,
            quantity: Number(line.quantity),
          })),
        },
      }, signal);
      if (signal.aborted) return;
      const record = await props.client.read(targetAggregate, receipt.recordId, signal);
      if (signal.aborted) return;
      if (record.version !== "1") throw Error("Immutable quote version changed");
      remember({ ...submitted, ...decoded(record.privateData, record.recordId), pending: false }, false);
    });
  const locked = busy || props.busy;
  const editable = !locked && !props.readOnly && !draft.pending && !result;
  return (
    <section dir={props.direction}>
      <p>{t("quote-scope")}</p>
      <fieldset disabled={locked}>
        <legend>{t("quote-quote-i-d")}</legend>
        <code dir="ltr">{draft.recordID}</code>
        <button
          type="button"
          disabled={props.readOnly}
          onClick={() => {
            if ((props.draft.dirty || draft.pending) && !window.confirm(t("quote-new-confirm"))) return;
            const nextDraft = fresh();
            setLookup(nextDraft.recordID);
            setProblem("");
            remember(nextDraft);
          }}
        >
          {t("quote-new")}
        </button>
        <label>
          {t("quote-saved-i-d")}
          <input value={lookup} maxLength={36} onChange={(event) => setLookup(event.target.value)} />
        </label>
        <button type="button" onClick={() => void load()}>{t("quote-load")}</button>
      </fieldset>
      {problem && <p role="alert">{problem}</p>}
      {draft.pending && <p role="status">{t("quote-unconfirmed")}</p>}
      {!result && (
        <>
          <fieldset disabled={!editable}>
            <legend>{t("quote-approved")}</legend>
            <button type="button" onClick={() => void browse()}>{t("quote-browse")}</button>
            {listed && products.length === 0 && <p role="status">{t("quote-empty")}</p>}
            {!!products.length && (
              <>
                <label htmlFor={productField}>{t("quote-product")}</label>
                <select
                  id={productField}
                  value={productID}
                  onChange={(event) => {
                    const id = event.target.value;
                    setProductID(id);
                    setVariantID(products.find((item) => item.id === id)?.variants[0]?.id ?? "");
                  }}
                >
                  {products.map((item) => (
                    <option key={item.id} value={item.id}>{item.variants[0]?.sku} · {item.currency} · {t("quote-exponent")} {item.exponent} · {item.id}</option>
                  ))}
                </select>
                <label htmlFor={variantField}>{t("quote-variant")}</label>
                <select id={variantField} value={variantID} onChange={(event) => setVariantID(event.target.value)}>
                  {product?.variants.map((item) => (
                    <option key={item.id} value={item.id}>{item.sku} · {item.id}</option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={draft.lines.length >= 20 || incompatible || !product || !variantID || draft.lines.some((line) =>
                    line.product_id === productID && line.variant_id === variantID
                  ) || new Set([...draft.lines.map((line) => line.product_id), productID]).size > 16}
                  onClick={() =>
                    product && remember({
                      ...draft,
                      lines: [...draft.lines, {
                        product_id: productID,
                        variant_id: variantID,
                        currency: product.currency,
                        exponent: product.exponent,
                        quantity: "1",
                      }],
                    })}
                >
                  {t("quote-add")}
                </button>
                {incompatible && <p role="status">{t("quote-incompatible")}</p>}
              </>
            )}
            {next && <button type="button" onClick={() => void browse(next)}>{t("quote-next")}</button>}
          </fieldset>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void create();
            }}
          >
            <fieldset disabled={!editable}>
              <legend>{t("quote-lines")}</legend>
              {draft.lines.map((line, index) => (
                <div key={line.product_id + "/" + line.variant_id}>
                  <code dir="ltr">{line.product_id} / {line.variant_id}</code>
                  <span> {line.currency} · {t("quote-exponent")} {line.exponent}</span>
                  <label>
                    {t("quote-quantity")}
                    <input
                      aria-label={t("quote-quantity") + " " + (index + 1)}
                      inputMode="numeric"
                      pattern="[1-9][0-9]{0,2}"
                      maxLength={3}
                      required
                      value={line.quantity}
                      onChange={(event) =>
                        remember({
                          ...draft,
                          lines: draft.lines.map((item, at) =>
                            at === index ? { ...item, quantity: event.target.value } : item
                          ),
                        })}
                    />
                  </label>
                  <button
                    type="button"
                    onClick={() => remember({ ...draft, lines: draft.lines.filter((_, at) => at !== index) })}
                  >
                    {t("quote-remove")}
                  </button>
                </div>
              ))}
              <button
                type="submit"
                disabled={!draft.lines.length || draft.lines.some((line) => !quantity(line.quantity))}
              >
                {t("quote-create")}
              </button>
            </fieldset>
          </form>
          {draft.pending && (
            <button type="button" disabled={locked || props.readOnly} onClick={() => void create()}>
              {t("quote-retry")}
            </button>
          )}
        </>
      )}
      {result && (
        <section aria-label={t("quote-result")}>
          <p role="status">
            {t(Date.parse(result.expires_at) <= displayTime ? "quote-expired" : "quote-retained")}
          </p>
          <p>{t("quote-expiry-help")}</p>
          {draft.order && (
            <section aria-label={t("order-policies")}>
              <p role="status">{t("order-prepared")}</p>
              <dl>
                <dt>{t("order-customer")}</dt>
                <dd>{t("order-unprovided")}</dd>
                <dt>{t("order-tax")}</dt>
                <dd>{t("order-unassessed")}</dd>
                <dt>{t("order-shipping")}</dt>
                <dd>{t("order-unassessed")}</dd>
                <dt>{t("order-stock")}</dt>
                <dd>{t("order-unreserved")}</dd>
                <dt>{t("order-payment")}</dt>
                <dd>{t("order-not-started")}</dd>
              </dl>
              <p>{t("order-not-payable")}</p>
              <p>
                {t("order-pricing-revision")} <code>{draft.order.active_pricing_revision}</code>
              </p>
            </section>
          )}
          <p>
            {t("quote-created")} <time dateTime={result.created_at}>{result.created_at}</time>
          </p>
          <p>
            {t("quote-expires")} <time dateTime={result.expires_at}>{result.expires_at}</time>
          </p>
          <p>
            {t("quote-units")} <code>{result.currency}</code> · {t("quote-exponent")} {result.exponent}
          </p>
          <table>
            <caption>{t("quote-lines")}</caption>
            <thead>
              <tr>
                <th scope="col">SKU</th>
                <th scope="col">{t("quote-quantity")}</th>
                <th scope="col">{t("quote-unit")}</th>
                <th scope="col">{t("quote-line-total")}</th>
                <th scope="col">{t("quote-approval")}</th>
              </tr>
            </thead>
            <tbody>
              {result.lines.map((line) => (
                <tr key={line.product_id + "/" + line.variant_id}>
                  <th scope="row">
                    <bdi>{line.sku}</bdi>
                    <br />
                    <code dir="ltr">{line.product_id} / {line.variant_id}</code>
                  </th>
                  <td>{line.quantity}</td>
                  <td>
                    <output>
                      {quoteAmount(line.unit_amount_minor, result.exponent)} {result.currency}
                    </output>
                    <small>({line.unit_amount_minor})</small>
                  </td>
                  <td>
                    <output>
                      {quoteAmount(line.line_amount_minor, result.exponent)} {result.currency}
                    </output>
                    <small>({line.line_amount_minor})</small>
                  </td>
                  <td>
                    <code>{line.offer_revision} / {line.source_aggregate_version}</code>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <p>
            <output aria-label={t("quote-readable-total")}>
              {quoteAmount(result.total_amount_minor, result.exponent)} {result.currency}
            </output>
          </p>
          <p>
            {t("quote-total")} <output aria-label={t("quote-total")}>{result.total_amount_minor}</output>
          </p>
        </section>
      )}
    </section>
  );
}
