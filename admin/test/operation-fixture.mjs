export function operationCatalog(ids = ["article", "history", "save"]) {
  return {presets: [], operations: ids.map(id => ({id, semantic_version: 1,
    domain: ["article", "history", "save"].includes(id) ? "content" : "analytics",
    scope_kind: ["article", "history", "save"].includes(id) ? "article" : "site",
    effect: id === "save" || id === "setAnalyticsSettings" ? "write" : id === "exportAnalytics" ? "transfer" : "read", eligible: true}))};
}
