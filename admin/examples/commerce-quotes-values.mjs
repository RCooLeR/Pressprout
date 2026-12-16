const maximum = 9223372036854775807n;
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const object = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
const exact = (value) => typeof value === "string" && /^(0|[1-9][0-9]{0,18})$/.test(value) && BigInt(value) <= maximum;
const closed = (value, keys) =>
  object(value) && Object.keys(value).length === keys.length && keys.every((key) => Object.hasOwn(value, key));

export function approvedQuoteProduct(value, recordID) {
  if (
    !closed(value, [
      "format",
      "version",
      "product_id",
      "state",
      "offer_revision",
      "source_aggregate_version",
      "product",
    ]) || value.format !== "commerce.catalog.offer" || value.version !== 1 || value.product_id !== recordID ||
    !uuid.test(recordID) || value.state !== "published" || !exact(value.offer_revision) ||
    value.offer_revision === "0" || !exact(value.source_aggregate_version) || value.source_aggregate_version === "0"
  ) return undefined;
  const product = value.product;
  if (
    !closed(product, ["kind", "id", "currency", "exponent", "variants"]) || product.id !== recordID ||
    !["physical", "digital"].includes(product.kind) || typeof product.currency !== "string" || !/^[A-Z]{3}$/.test(product.currency) ||
    !Number.isInteger(product.exponent) || product.exponent < 0 || product.exponent > 4 ||
    !Array.isArray(product.variants) || product.variants.length < 1 || product.variants.length > 100
  ) return undefined;
  const ids = new Set(), skus = new Set();
  for (const variant of product.variants) {
    if (
      !closed(variant, ["id", "sku", "sale_amount_minor"]) || !uuid.test(variant.id) || ids.has(variant.id) ||
      typeof variant.sku !== "string" || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(variant.sku) ||
      skus.has(variant.sku) || !exact(variant.sale_amount_minor)
    ) return undefined;
    ids.add(variant.id);
    skus.add(variant.sku);
  }
  return {
    id: recordID,
    currency: product.currency,
    exponent: product.exponent,
    variants: product.variants.map((variant) => ({ id: variant.id, sku: variant.sku })),
  };
}

// Re-read approved public data only. Historical prices never enter a new request.
export function currentLine(value, line) {
  const product = approvedQuoteProduct(value, line.product_id);
  const variant = product && value.product.variants.find(item => item.id === line.variant_id);
  if (!variant) return {...line, unavailable:true, unit:undefined, minor:undefined};
  return {...line, unavailable:false, currency:product.currency, exponent:product.exponent,
    sku:variant.sku, minor:variant.sale_amount_minor, unit:quoteAmount(variant.sale_amount_minor, product.exponent)};
}

export function immutableQuote(value, recordID) {
  if (
    !closed(value, [
      "format",
      "version",
      "id",
      "created_at",
      "expires_at",
      "currency",
      "exponent",
      "lines",
      "total_amount_minor",
    ]) || value.format !== "commerce.catalog.quote" || value.version !== 1 || value.id !== recordID ||
    !uuid.test(recordID) || typeof value.currency !== "string" || !/^[A-Z]{3}$/.test(value.currency) ||
    !Number.isInteger(value.exponent) || value.exponent < 0 || value.exponent > 4 || !exact(value.total_amount_minor) ||
    !Array.isArray(value.lines) || value.lines.length < 1 || value.lines.length > 20
  ) throw Error("Invalid immutable quote");
  const timestamp = (text) =>
    typeof text === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(text) && Number.isFinite(Date.parse(text)) &&
    new Date(text).toISOString().replace(".000Z", "Z") === text;
  if (
    !timestamp(value.created_at) || !timestamp(value.expires_at) ||
    Date.parse(value.expires_at) - Date.parse(value.created_at) !== 900000
  ) throw Error("Invalid trusted quote lifetime");
  validatePricingLines(value);
  return structuredClone(value);
}

/** Exact display from decimal integer strings; never converts money to Number. */
export function quoteAmount(amount, exponent) {
  if (!exact(amount) || !Number.isInteger(exponent) || exponent < 0 || exponent > 4) {
    throw Error("Invalid quote amount");
  }
  if (exponent === 0) return amount;
  const digits = amount.padStart(exponent + 1, "0");
  return digits.slice(0, -exponent) + "." + digits.slice(-exponent);
}

/** Validate exact approved line facts independently of record format and time policy. */
export function validatePricingLines(value) {
  if (
    !object(value) || typeof value.currency !== "string" || !/^[A-Z]{3}$/.test(value.currency) ||
    !Number.isInteger(value.exponent) || value.exponent < 0 || value.exponent > 4 || !exact(value.total_amount_minor) ||
    !Array.isArray(value.lines) || value.lines.length < 1 || value.lines.length > 20
  ) throw Error("Invalid retained pricing");
  const ids = new Set(), products = new Set();
  let total = 0n;
  for (const line of value.lines) {
    if (
      !closed(line, [
        "product_id",
        "variant_id",
        "quantity",
        "sku",
        "kind",
        "unit_amount_minor",
        "line_amount_minor",
        "offer_revision",
        "source_aggregate_version",
      ]) || !uuid.test(line.product_id) || !uuid.test(line.variant_id) || !Number.isInteger(line.quantity) ||
      line.quantity < 1 || line.quantity > 999 || typeof line.sku !== "string" ||
      !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(line.sku) || !["digital", "physical"].includes(line.kind) ||
      !exact(line.unit_amount_minor) || !exact(line.line_amount_minor) || !exact(line.offer_revision) ||
      line.offer_revision === "0" || !exact(line.source_aggregate_version) || line.source_aggregate_version === "0"
    ) throw Error("Invalid approved quote line");
    const key = line.product_id + "/" + line.variant_id;
    if (ids.has(key)) throw Error("Duplicate quoted line");
    ids.add(key);
    products.add(line.product_id);
    if (BigInt(line.unit_amount_minor) * BigInt(line.quantity) !== BigInt(line.line_amount_minor)) {
      throw Error("Invalid exact quote multiplication");
    }
    total += BigInt(line.line_amount_minor);
    if (total > maximum) throw Error("Quote total exceeds int64");
  }
  if (products.size > 16 || total !== BigInt(value.total_amount_minor)) throw Error("Invalid quote total");
}
