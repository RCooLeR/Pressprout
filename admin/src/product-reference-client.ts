import { boundedRequest } from "./admin-extension-client";
import { canonicalUUID, ExtensionProblem, packageHeader } from "./admin-extension-state";
import type { ActiveModule, UIState } from "./admin-extension-state";

export const productBlockType = "commerce.product";
export type ProductReferenceContext = { siteID: string; actorID: string; module: ActiveModule };
export type ProductTarget = { record_id: string; label: string };
export type ProductTargetPage = { items: ProductTarget[]; next_cursor?: string };

export function productContext(state: UIState, siteID?: string, actorID?: string): ProductReferenceContext {
  if (state.siteId !== siteID || state.actorId !== actorID) throw new ExtensionProblem("conflict");
  const module = state.modules.find((item) =>
    item.package.ID === "commerce.catalog" && item.aggregates.includes("commerce.catalog.products")
  );
  if (!module) throw new ExtensionProblem("module-changed");
  return { siteID: state.siteId, actorID: state.actorId, module };
}

export function productReferenceProblem(block: Record<string, unknown>): boolean {
  const attrs = block.attrs;
  return !attrs || typeof attrs !== "object" || Array.isArray(attrs) ||
    Object.keys(attrs).length !== 1 || !("product_id" in attrs) ||
    typeof attrs.product_id !== "string" ||
    (!canonicalUUID.test(attrs.product_id) || attrs.product_id === "00000000-0000-0000-0000-000000000000") ||
    Object.keys(block).some((key) => !["id", "type", "version", "attrs", "children"].includes(key)) ||
    (block.children != null && (!Array.isArray(block.children) || block.children.length !== 0));
}

export function readProductTargets(raw: unknown): ProductTargetPage {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new ExtensionProblem("invalid");
  const page = raw as ProductTargetPage;
  if (
    Object.keys(page).some((key) => key !== "items" && key !== "next_cursor") || !Array.isArray(page.items) ||
    page.items.length > 10 || page.next_cursor !== undefined &&
      (typeof page.next_cursor !== "string" || page.next_cursor.length < 1 || page.next_cursor.length > 1024)
  ) {
    throw new ExtensionProblem("invalid");
  }
  const ids = new Set<string>();
  for (const item of page.items) {
    if (
      !item || typeof item !== "object" || Object.keys(item).some((key) => key !== "record_id" && key !== "label") ||
      typeof item.record_id !== "string" || !canonicalUUID.test(item.record_id) || ids.has(item.record_id) ||
      typeof item.label !== "string" || [...item.label].length > 256 || /\p{Cc}/u.test(item.label)
    ) {
      throw new ExtensionProblem("invalid");
    }
    ids.add(item.record_id);
  }
  return page;
}

export async function productTargets(
  context: ProductReferenceContext,
  articleID: string,
  query: { after?: string; selected?: string },
  signal: AbortSignal,
): Promise<ProductTargetPage> {
  if (!canonicalUUID.test(articleID)) throw new ExtensionProblem("invalid");
  const params = new URLSearchParams(query);
  const raw = await boundedRequest(
    `/content/${articleID}/module-block-targets/${productBlockType}${params.size ? "?" + params : ""}`,
    "GET",
    undefined,
    signal,
    {
      "X-Pressprout-Module-Package": packageHeader(context.module.package),
      "X-Pressprout-Module-Context": `${context.siteID}/${context.actorID}/${context.module.generation}`,
    },
  );
  return readProductTargets(raw);
}
