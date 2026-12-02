import type { ImmutableQuoteLine } from "./commerce-quotes-values.mjs";
export interface PreparedOrder {
  format: "commerce.catalog.order";
  version: 1;
  id: string;
  state: "prepared";
  created_at: string;
  prepared_by_actor_id: string;
  active_pricing_revision: "1";
  pricing_snapshots: {
    revision: "1";
    prepared_at: string;
    valid_until: string;
    currency: string;
    exponent: number;
    lines: ImmutableQuoteLine[];
    subtotal_amount_minor: string;
  }[];
  policies: {
    customer: "unprovided";
    tax: "unassessed";
    shipping: "unassessed";
    stock: "unreserved";
    payment: "not_started";
  };
}
export function preparedOrder(value: unknown, recordID: string): PreparedOrder;
