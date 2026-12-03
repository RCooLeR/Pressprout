export function operationCatalog(ids = ["article", "history", "save"]) {
  return {presets: [], operations: ids.map(id => ({id, semantic_version: 1,
    domain: ["article", "history", "save"].includes(id) ? "content" : id.includes("Discussion") ? "discussion" : ["getGeneralSettings", "setGeneralSettings", "getReadingSettings", "setReadingSettings", "listReadingTargets"].includes(id) ? "settings" : "analytics",
    binding_kind: ["article", "history", "save"].includes(id) ? "selected_article" : "per_call",
    scope_kind: ["article", "history", "save", "listDiscussion", "getDiscussionPolicy", "setDiscussionPolicy", "moderateDiscussion"].includes(id) ? "article" : "site",
    effect: ["save", "setAnalyticsSettings", "setDiscussionPolicy", "moderateDiscussion", "setDiscussionSettings", "setGeneralSettings", "setReadingSettings"].includes(id) ? "write" : id === "exportAnalytics" ? "transfer" : "read", eligible: true}))};
}
