export const orderID = "10000000-0000-4000-8000-000000000303";
export const actorID = "10000000-0000-4000-8000-000000000304";
export function preparedOrderFixture() {
  return {
    format: "commerce.catalog.order",
    version: 1,
    id: orderID,
    state: "prepared",
    created_at: "2026-12-01T12:00:00Z",
    prepared_by_actor_id: actorID,
    active_pricing_revision: "1",
    policies: {
      customer: "unprovided",
      tax: "unassessed",
      shipping: "unassessed",
      stock: "unreserved",
      payment: "not_started",
    },
    pricing_snapshots: [{
      revision: "1",
      prepared_at: "2026-12-01T12:00:00Z",
      valid_until: "2026-12-01T12:15:00Z",
      currency: "UAH",
      exponent: 2,
      subtotal_amount_minor: "18014398509481986",
      lines: [{
        product_id: "10000000-0000-4000-8000-000000000301",
        variant_id: "10000000-0000-4000-8000-000000000302",
        quantity: 2,
        sku: "PREPARED",
        kind: "physical",
        unit_amount_minor: "9007199254740993",
        line_amount_minor: "18014398509481986",
        offer_revision: "1",
        source_aggregate_version: "1",
      }],
    }],
  };
}
