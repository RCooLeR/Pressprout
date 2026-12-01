export type ProductKind = "" | "digital" | "physical";
export interface Variant {
  id: string;
  sku: string;
  sale_amount_minor: string;
  private_supplier_cost_minor?: string;
}
export interface Product {
  id: string;
  kind?: ProductKind;
  currency: string;
  exponent: number;
  variants: Variant[];
}
export interface OfferMetadata {
  state: "unpublished" | "published" | "withdrawn";
  offer_revision: string;
  source_aggregate_version: string;
}
export function privateProduct(value: unknown, recordID: string): {product: Product; offer: OfferMetadata; legacy: boolean};
export function publicSummary(value: unknown): {state: OfferMetadata["state"]; currency?: string; skus: string[]; remaining: number} | undefined;
