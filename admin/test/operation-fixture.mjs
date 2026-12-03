export function operationCatalog(ids = ["article", "history", "save"]) {
  return {presets: [], operations: ids.map(id => ({id, semantic_version: 1,
    domain: ["listNavigationMenus", "getNavigationMenu", "saveNavigationMenu"].includes(id) ? "navigation" : ["article", "history", "save", "listArticles", "listArticleFilters", "createDraft", "publish", "unpublish"].includes(id) ? "content" : ["listMedia", "listMediaVersions"].includes(id) ? "media" : id.includes("Discussion") ? "discussion" : ["getGeneralSettings", "setGeneralSettings", "getReadingSettings", "setReadingSettings", "listReadingTargets", "getSearchSettings", "setSearchSettings"].includes(id) ? "settings" : "analytics",
    binding_kind: ["article", "history", "save"].includes(id) ? "selected_article" : "per_call",
    scope_kind: ["listArticles", "listArticleFilters", "createDraft"].includes(id) ? "editorial" : ["article", "history", "save", "listDiscussion", "getDiscussionPolicy", "setDiscussionPolicy", "moderateDiscussion", "publish", "unpublish"].includes(id) ? "article" : "site",
    effect: ["createDraft", "saveNavigationMenu", "save", "setAnalyticsSettings", "setDiscussionPolicy", "moderateDiscussion", "setDiscussionSettings", "setGeneralSettings", "setReadingSettings", "setSearchSettings"].includes(id) ? "write" : id === "exportAnalytics" ? "transfer" : "read", eligible: true}))};
}
