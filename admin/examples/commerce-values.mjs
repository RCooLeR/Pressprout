const maximumVersion = "9223372036854775807";
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const object = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
const exact = (value) => typeof value === "string" && /^(0|[1-9][0-9]{0,18})$/.test(value) &&
  (value.length < maximumVersion.length || value <= maximumVersion);

function product(value) {
  if (!object(value) || typeof value.id !== "string" || !uuid.test(value.id) ||
      typeof value.currency !== "string" || !/^[A-Z]{3}$/.test(value.currency) ||
      !Number.isInteger(value.exponent) || value.exponent < 0 || value.exponent > 4 ||
      ![undefined, "", "digital", "physical"].includes(value.kind) ||
      !Array.isArray(value.variants) || value.variants.length < 1 || value.variants.length > 100) {
    throw new Error("Invalid catalog draft");
  }
  const ids = new Set(), skus = new Set();
  const variants = value.variants.map((variant) => {
    if (!object(variant) || typeof variant.id !== "string" || !uuid.test(variant.id) || ids.has(variant.id) ||
        typeof variant.sku !== "string" || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(variant.sku) || skus.has(variant.sku) ||
        !exact(variant.sale_amount_minor) ||
        (variant.private_supplier_cost_minor !== undefined && variant.private_supplier_cost_minor !== null && !exact(variant.private_supplier_cost_minor))) {
      throw new Error("Invalid catalog variant");
    }
    ids.add(variant.id);
    skus.add(variant.sku);
    const result = {
      id: variant.id,
      sku: variant.sku,
      sale_amount_minor: variant.sale_amount_minor,
    };
    if (variant.private_supplier_cost_minor != null) {
      result.private_supplier_cost_minor = variant.private_supplier_cost_minor;
    }
    return result;
  });
  return {
    id: value.id,
    kind: value.kind ?? "",
    currency: value.currency,
    exponent: value.exponent,
    variants,
  };
}

/** Private operator reads accept the explicit record format or exact legacy meaning. */
export function privateProduct(value, recordID) {
  if (!object(value)) throw new Error("Invalid catalog record");
  if (value.format === undefined) {
    if (Object.hasOwn(value, "kind") || Object.hasOwn(value, "version") || Object.hasOwn(value, "offer")) throw new Error("Mixed legacy catalog record");
    const draft = product(value);
    if (draft.id !== recordID) throw new Error("Catalog identity mismatch");
    return {
      product: draft,
      offer: { state: "unpublished", offer_revision: "0", source_aggregate_version: "0" },
      legacy: true,
    };
  }
  if (value.format !== "commerce.catalog.record" || value.version !== 2 || !object(value.offer)) throw new Error("Unsupported catalog format");
  const draft = product(value.draft), offer = value.offer;
  if (draft.id !== recordID || !["unpublished", "published", "withdrawn"].includes(offer.state) ||
      !exact(offer.offer_revision) || !exact(offer.source_aggregate_version)) throw new Error("Invalid catalog approval");
  if (offer.state === "unpublished" ? offer.offer_revision !== "0" || offer.source_aggregate_version !== "0" :
      offer.offer_revision === "0" || offer.source_aggregate_version === "0") throw new Error("Invalid catalog approval counters");
  // Deliberately discard retained approved_source: this editor holds only the
  // editable private draft and small approval metadata, never duplicate costs.
  return {
    product: draft,
    offer: {
      state: offer.state,
      offer_revision: offer.offer_revision,
      source_aggregate_version: offer.source_aggregate_version,
    },
    legacy: false,
  };
}

/** Listing summaries use only approved public fields, never a private draft. */
export function publicSummary(value) {
  if (!object(value) || value.format !== "commerce.catalog.offer" || value.version !== 1 ||
      !["unpublished", "published", "withdrawn"].includes(value.state) || !exact(value.offer_revision) || !exact(value.source_aggregate_version)) return undefined;
  if (value.state !== "published") return { state: value.state, skus: [], remaining: 0 };
  try {
    if (!object(value.product) || value.product.id !== value.product_id || !["digital", "physical"].includes(value.product.kind)) return undefined;
    if (value.product.variants.some(variant => object(variant) && Object.hasOwn(variant, "private_supplier_cost_minor"))) return undefined;
    const projected = product(value.product);
    if (projected.variants.some(variant => variant.private_supplier_cost_minor !== undefined)) return undefined;
    return {
      state: "published",
      currency: projected.currency,
      skus: projected.variants.slice(0, 3).map((variant) => variant.sku),
      remaining: projected.variants.length - Math.min(3, projected.variants.length),
    };
  } catch {
    return undefined;
  }
}

// Management reads are serialized by the SDK. Only retain draft SKUs for
// the matching page, leaving the approved offer projection untouched.
export async function browseProducts(client, aggregate, query, after) {
  const needle = query.trim().toLowerCase();
  const items = [];
  do {
    const page = await client.list(aggregate, after ? {after} : {});
    for (const item of page.items) {
      const row = await client.read(aggregate, item.recordId);
      const {product} = privateProduct(row.privateData, row.recordId);
      const skus = product.variants.map(variant => variant.sku)
        .filter(sku => sku.toLowerCase().includes(needle));
      if (skus.length) items.push({recordId:row.recordId, version:row.version, publicData:row.publicData,
        draftSKUs:skus.slice(0, 3), remaining:skus.length - Math.min(3, skus.length)});
    }
    after = page.nextCursor;
  } while (needle && !items.length && after);
  return {items, nextCursor:after};
}
