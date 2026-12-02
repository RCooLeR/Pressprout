import { validatePricingLines } from "./commerce-quotes-values.mjs";

const object = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
const closed = (value, keys) =>
  object(value) && Object.keys(value).length === keys.length && keys.every((key) => Object.hasOwn(value, key));
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** Strict prepared state only; this cannot turn an unresolved subtotal into a payment. */
export function preparedOrder(value, recordID) {
  if (
    !closed(value, [
      "format",
      "version",
      "id",
      "state",
      "created_at",
      "prepared_by_actor_id",
      "active_pricing_revision",
      "pricing_snapshots",
      "policies",
    ]) ||
    value.format !== "commerce.catalog.order" || value.version !== 1 || value.id !== recordID ||
    !uuid.test(recordID) || value.state !== "prepared" || !uuid.test(value.prepared_by_actor_id) ||
    value.prepared_by_actor_id === "00000000-0000-0000-0000-000000000000" ||
    value.active_pricing_revision !== "1" || !Array.isArray(value.pricing_snapshots) ||
    value.pricing_snapshots.length !== 1
  ) throw Error("Invalid prepared order");
  const policies = value.policies;
  if (
    !closed(policies, ["customer", "tax", "shipping", "stock", "payment"]) ||
    policies.customer !== "unprovided" || policies.tax !== "unassessed" || policies.shipping !== "unassessed" ||
    policies.stock !== "unreserved" || policies.payment !== "not_started"
  ) throw Error("Unimplemented order policy transition");
  const pricing = value.pricing_snapshots[0];
  if (
    !closed(pricing, [
      "revision",
      "prepared_at",
      "valid_until",
      "currency",
      "exponent",
      "lines",
      "subtotal_amount_minor",
    ]) ||
    pricing.revision !== "1" || value.created_at !== pricing.prepared_at
  ) throw Error("Invalid prepared pricing history");
  const timestamp = (text) =>
    typeof text === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(text) &&
    Number.isFinite(Date.parse(text)) && new Date(text).toISOString().replace(".000Z", "Z") === text;
  if (
    !timestamp(pricing.prepared_at) || !timestamp(pricing.valid_until) ||
    Date.parse(pricing.valid_until) - Date.parse(pricing.prepared_at) !== 900000
  ) throw Error("Invalid order review window");
  validatePricingLines({
    currency: pricing.currency,
    exponent: pricing.exponent,
    lines: pricing.lines,
    total_amount_minor: pricing.subtotal_amount_minor,
  });
  return structuredClone(value);
}
