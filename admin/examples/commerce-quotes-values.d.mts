export interface ApprovedQuoteProduct {
  currency: string;
  exponent: number;
  id: string;
  variants: { id: string; sku: string }[];
}
export interface ImmutableQuoteLine {
  product_id: string;
  variant_id: string;
  quantity: number;
  sku: string;
  kind: "physical" | "digital";
  unit_amount_minor: string;
  line_amount_minor: string;
  offer_revision: string;
  source_aggregate_version: string;
}
export interface ImmutableQuote {
  format: "commerce.catalog.quote";
  version: 1;
  id: string;
  created_at: string;
  expires_at: string;
  currency: string;
  exponent: number;
  lines: ImmutableQuoteLine[];
  total_amount_minor: string;
}
export function approvedQuoteProduct(value: unknown, recordID: string): ApprovedQuoteProduct | undefined;
export function immutableQuote(value: unknown, recordID: string): ImmutableQuote;

export function quoteAmount(amount: string, exponent: number): string;

export function validatePricingLines(value: unknown): void;
export function currentLine<T extends {product_id:string; variant_id:string}>(value:unknown, line:T):
  T & {unavailable:boolean; sku?:string; minor?:string; unit?:string};
