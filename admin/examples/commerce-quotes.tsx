import { useEffect, useId, useRef, useState } from "react";
import { newID } from "pressprout-admin/sdk";
import type { AdminViewProps } from "pressprout-admin/sdk";
import { approvedQuoteProduct, immutableQuote, quoteAmount } from "./commerce-quotes-values.mjs";
import type { ApprovedQuoteProduct, ImmutableQuote } from "./commerce-quotes-values.mjs";
import { aggregate, createQuoteCommand, quoteAggregate } from "./commerce-manifest.mjs";

type Line = { product_id: string; variant_id: string; quantity: string };
type Draft = { recordID: string; requestID: string; lines: Line[]; pending: boolean; quote?: ImmutableQuote };
const fresh = (): Draft => ({ recordID: newID(), requestID: newID(), lines: [], pending: false });
const quantity = (value: string) => /^[1-9][0-9]{0,2}$/.test(value);

export function QuoteInspector(props: AdminViewProps) {
  const productField = useId(), variantField = useId();
  const [initial] = useState(fresh);
  const memory = props.draft.value as Partial<Draft> | null;
  const draft: Draft = memory && typeof memory.recordID === "string" && typeof memory.requestID === "string" &&
      Array.isArray(memory.lines) && memory.lines.length <= 20
    ? memory as Draft
    : initial;
  const [products, setProducts] = useState<ApprovedQuoteProduct[]>([]),
    [next, setNext] = useState<string | undefined>();
  const [listed, setListed] = useState(false),
    [productID, setProductID] = useState(""),
    [variantID, setVariantID] = useState("");
  const [lookup, setLookup] = useState(draft.recordID);
  const [displayTime, setDisplayTime] = useState(Date.now);
  useEffect(() => {
    if (!draft.quote) return;
    const timer = setInterval(() => setDisplayTime(Date.now()), 30000);
    return () => clearInterval(timer);
  }, [draft.quote?.id]);
  const [busy, setBusy] = useState(false), [problem, setProblem] = useState("");
  const active = useRef<AbortController | undefined>(undefined);
  const product = products.find((item) => item.id === productID);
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
      if (!request.signal.aborted) setProblem(props.t("quote-failed"));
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
        !window.confirm(props.t("quote-load-confirm"))
      ) return;
      const record = await props.client.read(quoteAggregate, recordID, signal);
      if (signal.aborted) return;
      if (record.version !== "1") throw Error("Immutable quote version changed");
      const quote = immutableQuote(record.privateData, record.recordId);
      remember({ ...draft, recordID: record.recordId, quote, pending: false }, false);
    });
  const create = () =>
    run(async (signal) => {
      if (props.readOnly) return;
      if (!draft.lines.length || draft.lines.some((line) => !quantity(line.quantity))) return;
      const submitted = { ...draft, pending: true };
      remember(submitted);
      const receipt = await props.client.run(createQuoteCommand, {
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
      const record = await props.client.read(quoteAggregate, receipt.recordId, signal);
      if (signal.aborted) return;
      if (record.version !== "1") throw Error("Immutable quote version changed");
      remember({ ...submitted, quote: immutableQuote(record.privateData, record.recordId), pending: false }, false);
    });
  const locked = busy || props.busy;
  const editable = !locked && !props.readOnly && !draft.pending && !draft.quote;
  return (
    <section dir={props.direction}>
      <p>{props.t("quote-scope")}</p>
      <fieldset disabled={locked}>
        <legend>{props.t("quote-quote-i-d")}</legend>
        <code dir="ltr">{draft.recordID}</code>
        <button
          type="button"
          disabled={props.readOnly}
          onClick={() => {
            if ((props.draft.dirty || draft.pending) && !window.confirm(props.t("quote-new-confirm"))) return;
            remember(fresh());
          }}
        >
          {props.t("quote-new")}
        </button>
        <label>
          {props.t("quote-saved-i-d")}
          <input value={lookup} maxLength={36} onChange={(event) => setLookup(event.target.value)} />
        </label>
        <button type="button" onClick={() => void load()}>{props.t("quote-load")}</button>
      </fieldset>
      {problem && <p role="alert">{problem}</p>}
      {draft.pending && <p role="status">{props.t("quote-unconfirmed")}</p>}
      {!draft.quote && (
        <>
          <fieldset disabled={!editable}>
            <legend>{props.t("quote-approved")}</legend>
            <button type="button" onClick={() => void browse()}>{props.t("quote-browse")}</button>
            {listed && products.length === 0 && <p role="status">{props.t("quote-empty")}</p>}
            {!!products.length && (
              <>
                <label htmlFor={productField}>{props.t("quote-product")}</label>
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
                    <option key={item.id} value={item.id}>{item.variants[0]?.sku} · {item.id}</option>
                  ))}
                </select>
                <label htmlFor={variantField}>{props.t("quote-variant")}</label>
                <select id={variantField} value={variantID} onChange={(event) => setVariantID(event.target.value)}>
                  {product?.variants.map((item) => (
                    <option key={item.id} value={item.id}>{item.sku} · {item.id}</option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={draft.lines.length >= 20 || !productID || !variantID || draft.lines.some((line) =>
                    line.product_id === productID && line.variant_id === variantID
                  ) || new Set([...draft.lines.map((line) => line.product_id), productID]).size > 16}
                  onClick={() =>
                    remember({
                      ...draft,
                      lines: [...draft.lines, { product_id: productID, variant_id: variantID, quantity: "1" }],
                    })}
                >
                  {props.t("quote-add")}
                </button>
              </>
            )}
            {next && <button type="button" onClick={() => void browse(next)}>{props.t("quote-next")}</button>}
          </fieldset>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void create();
            }}
          >
            <fieldset disabled={!editable}>
              <legend>{props.t("quote-lines")}</legend>
              {draft.lines.map((line, index) => (
                <div key={line.product_id + "/" + line.variant_id}>
                  <code dir="ltr">{line.product_id} / {line.variant_id}</code>
                  <label>
                    {props.t("quote-quantity")}
                    <input
                      aria-label={props.t("quote-quantity") + " " + (index + 1)}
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
                    {props.t("quote-remove")}
                  </button>
                </div>
              ))}
              <button
                type="submit"
                disabled={!draft.lines.length || draft.lines.some((line) => !quantity(line.quantity))}
              >
                {props.t("quote-create")}
              </button>
            </fieldset>
          </form>
          {draft.pending && (
            <button type="button" disabled={locked || props.readOnly} onClick={() => void create()}>
              {props.t("quote-retry")}
            </button>
          )}
        </>
      )}
      {draft.quote && (
        <section aria-label={props.t("quote-result")}>
          <p role="status">
            {props.t(Date.parse(draft.quote.expires_at) <= displayTime ? "quote-expired" : "quote-retained")}
          </p>
          <p>{props.t("quote-expiry-help")}</p>
          <p>
            {props.t("quote-created")} <time dateTime={draft.quote.created_at}>{draft.quote.created_at}</time>
          </p>
          <p>
            {props.t("quote-expires")} <time dateTime={draft.quote.expires_at}>{draft.quote.expires_at}</time>
          </p>
          <p>
            {props.t("quote-units")} <code>{draft.quote.currency}</code> · {props.t("quote-exponent")}{" "}
            {draft.quote.exponent}
          </p>
          <table>
            <caption>{props.t("quote-lines")}</caption>
            <thead>
              <tr>
                <th scope="col">SKU</th>
                <th scope="col">{props.t("quote-quantity")}</th>
                <th scope="col">{props.t("quote-unit")}</th>
                <th scope="col">{props.t("quote-line-total")}</th>
                <th scope="col">{props.t("quote-approval")}</th>
              </tr>
            </thead>
            <tbody>
              {draft.quote.lines.map((line) => (
                <tr key={line.product_id + "/" + line.variant_id}>
                  <th scope="row">
                    <bdi>{line.sku}</bdi>
                    <br />
                    <code dir="ltr">{line.product_id} / {line.variant_id}</code>
                  </th>
                  <td>{line.quantity}</td>
                  <td>
                    <output>
                      {quoteAmount(line.unit_amount_minor, draft.quote!.exponent)} {draft.quote!.currency}
                    </output>
                    <small>({line.unit_amount_minor})</small>
                  </td>
                  <td>
                    <output>
                      {quoteAmount(line.line_amount_minor, draft.quote!.exponent)} {draft.quote!.currency}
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
            <output aria-label={props.t("quote-readable-total")}>
              {quoteAmount(draft.quote.total_amount_minor, draft.quote.exponent)} {draft.quote.currency}
            </output>
          </p>
          <p>
            {props.t("quote-total")}{" "}
            <output aria-label={props.t("quote-total")}>{draft.quote.total_amount_minor}</output>
          </p>
        </section>
      )}
    </section>
  );
}
