export const aggregate = "commerce.catalog.products";
export const command = "commerce.catalog.save-product";
export const viewID = "commerce.catalog.product-inspector";
export const widgetID = "commerce.catalog.minor-units";

/** @param {import("pressprout-admin/sdk").BackendManifest} backend */
export function commerceManifest(backend) {
  const owner = backend.modules.find((module) => module.package.ID === "commerce.catalog")?.package;
  if (!owner) throw new Error("Compile commerce.catalog into the host before building its desk.");
  const messages = Object.fromEntries(
    Object.entries({
      catalog: "Commerce catalog",
      scope:
        "One product aggregate at a time. Native product publication, global SKU uniqueness, stock and payments are not provided by this view.",
      browse: "Browse products",
      next: "Next page",
      empty: "No products on this page.",
      "more-variants": "more variants",
      record: "Product UUID",
      load: "Load product",
      new: "New product",
      replace: "Replace this unsaved product draft?",
      version: "Version",
      unsaved: "Unsaved draft",
      saved: "Saved draft",
      currency: "Currency code",
      exponent: "Minor-unit exponent",
      variant: "Variant",
      sku: "SKU",
      sale: "Sale amount in minor units",
      cost: "Private supplier cost in minor units",
      add: "Add variant",
      save: "Save product draft",
      failed: "The operation did not complete. The draft remains unchanged; review it before trying again.",
    }).map(([key, en]) => [key, { en }]),
  );
  return {
    api: "pressprout.admin",
    version: 1,
    extensions: [{
      owner,
      widgets: [{ id: widgetID, version: 1, kind: "text" }],
      views: [{
        id: viewID,
        version: 1,
        title: { en: "Product inspector" },
        messages,
        aggregates: [aggregate],
        commands: [command],
      }],
    }],
  };
}
