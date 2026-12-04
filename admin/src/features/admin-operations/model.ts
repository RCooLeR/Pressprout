export interface OperationReference {id: string; semantic_version: number;}
export interface AdminOperation extends OperationReference {
  domain: string;
  effect: "read" | "write" | "transfer";
  scope_kind: "article" | "editorial" | "site";
  binding_kind: "selected_article" | "per_call";
  eligible: boolean;
  reason?: string;
}
export interface OperationCatalog {
  operations: AdminOperation[];
  presets: {id: string; operations: string[]}[];
}

export const operationLabels = {
  getTypeSettings: "Read content type settings",
  getFieldGroup: "Read private field definitions",
  getSiteHealth: "Read database and schema health",
  getCrawlerReadiness: "Read public discovery configuration",
  listSiteRedirects: "Read exact article redirects",
  listPrefixRedirects: "Read prefix redirects",
  taxonomyTermUsage: "Inspect term deletion usage",
  listTaxonomyTranslations: "Read term translations",
  listTaxonomyAliases: "Read historical term slugs",
  setMediaTexts: "Change media alt text and captions",
  setImageDescription: "Change image descriptions",
  saveMediaRights: "Change media rights",
  article: "Read drafts", history: "Read revision history", save: "Save drafts",
  getAnalyticsSummary: "Read analytics summary",
  getAnalyticsOverview: "Read analytics overview",
  listAnalyticsArticles: "Read article statistics",
  getAnalyticsArticle: "Read individual article statistics",
  listAnalyticsListings: "Read listing statistics",
  listAnalyticsReferrers: "Read referrer statistics",
  listAnalyticsSearches: "Read search statistics",
  getAnalyticsNotFound: "Read not-found statistics",
  getAnalyticsSettings: "Read analytics settings",
  setAnalyticsSettings: "Change analytics settings",
  exportAnalytics: "Export analytics",
  listDiscussion: "Read comments",
  getDiscussionPolicy: "Read article comment policy",
  setDiscussionPolicy: "Change article comment policy",
  moderateDiscussion: "Moderate comments",
  getDiscussionSettings: "Read discussion settings",
  setDiscussionSettings: "Change discussion settings",
  getConsentSettings: "Read consent settings",
  setConsentSettings: "Change consent settings",
  getConsentPolicies: "Read consent policy history",
  getConsentReceipts: "Read consent receipt history",
  getMeasurementSettings: "Read measurement settings",
  setMeasurementSettings: "Change measurement settings",
  getGeneralSettings: "Read general site settings",
  setGeneralSettings: "Change general site settings",
  getReadingSettings: "Read reading settings",
  setReadingSettings: "Change reading settings",
  listReadingTargets: "Find homepage and posts page choices",
  getSearchSettings: "Read Search settings and index readiness",
  setSearchSettings: "Change Search settings",
  listMediaMonths: "Read media library months",
  getImageDescription: "Read image descriptions",
  getMediaTexts: "Read media alt text and captions",
  listMediaSelections: "Find shared media",
  mediaSelectionSummaries: "Read media selection summaries",
  getMediaRights: "Read media rights",
  listMediaRightsHistory: "Read media rights history",
  listFormSubmissions: "Read form submission list",
  getFormSubmission: "Read form submission fields",
  createDraftFromFormSubmission: "Create drafts from form submissions",
  listMedia: "Read media library",
  listMediaVersions: "Read media version history",
  listArticles: "Find articles",
  listArticleFilters: "Read article filters and counts",
  listTaxonomyTerms: "Read taxonomy terms",
  createTaxonomyTerm: "Create taxonomy terms",
  updateTaxonomyTerm: "Update taxonomy terms",
  deleteTaxonomyTerm: "Delete taxonomy terms",
  listTranslations: "Read article translations",
  listNavigationMenus: "Read navigation menus",
  getNavigationMenu: "Read a navigation menu",
  saveNavigationMenu: "Change a navigation menu",
  getNavigationLocations: "Read navigation locations",
  assignNavigationLocations: "Assign navigation locations",
  deleteNavigationMenu: "Delete navigation menus",
  createDraft: "Create article drafts",
  trashArticle: "Move articles to Trash",
  restoreTrashedArticle: "Restore articles from Trash",
  restoreRevision: "Restore retained revisions as drafts",

  createTranslation: "Create translation drafts from current source",
  publish: "Publish articles",
  unpublish: "Unpublish articles",
  listArticleEditorialReviews: "Read article reviews",
  listEditorialReviews: "Read editorial review queue",
  listEditorialReviewComments: "Read review comments",
  appendEditorialReviewComment: "Add review comments",
  listEligibleEditorialReviewers: "Find eligible reviewers",
  requestEditorialReview: "Request article reviews",
  decideEditorialReview: "Approve reviews or request changes",
  listEditorialSEODrafts: "Read draft SEO",
  getSEOOverview: "Read SEO overview",
  getArticleSEOFocus: "Read article focus phrases",
  getSiteSEOSettings: "Read site SEO settings",
  saveEditorialSEO: "Save draft SEO",
  setArticleSEOFocus: "Change article focus phrases",
  setSiteSEOSettings: "Change site SEO settings",
  getSchedule: "Read publication schedules",
  schedule: "Schedule article publication",
  cancelSchedule: "Cancel publication schedules",
  listGrantCapabilities: "Read grant capabilities",
  listManagedUserRoles: "Read custom roles",
  listManagedUsers: "List managed accounts",
  countManagedUsers: "Read account counts",
  getManagedUser: "Read managed account",
  listAccountActivity: "Read account activity",
  listManagedUserGrantHistory: "Read account grant history",
  createManagedUserRole: "Create custom roles",
  updateManagedUserRole: "Change custom roles",
  deleteManagedUserRole: "Delete custom roles",
  listLayouts: "Read article layouts",
  listTypes: "Read content types",
  typeSchema: "Read a content type schema",
  listEditorialModuleFields: "Read module field definitions",
} as const;

export function operationLabel(id: string): typeof operationLabels[keyof typeof operationLabels] | undefined {
  return Object.hasOwn(operationLabels, id) ? operationLabels[id as keyof typeof operationLabels] : undefined;
}

export function supportedOperation(operation: OperationReference): boolean {
  return operation.semantic_version === 1 && Object.hasOwn(operationLabels, operation.id);
}

export function selectedArticleOperation(id: string): boolean {
  return ["article", "history", "save"].includes(id);
}

export function editorialCollectionOperation(id: string): boolean {
  return id === "listArticles" || id === "listArticleFilters" || id === "listTaxonomyTerms";
}

export function draftCreationOperation(id: string): boolean {
  return id === "createDraft" || translationCreationOperation(id);
}

export function translationCreationOperation(id: string): boolean {
  return id === "createTranslation";
}

export function formReviewOperation(id: string): boolean {
  return id === "listFormSubmissions" || id === "getFormSubmission" || id === "createDraftFromFormSubmission";
}

export function editorialOperation(id: string): boolean {
  return editorialCollectionOperation(id) || draftCreationOperation(id);
}

export function editorialSchemaOperation(id: string): boolean {
  return ["listLayouts", "listTypes", "typeSchema", "listEditorialModuleFields"].includes(id);
}

export function editorialSEOOperation(id: string): boolean {
  return id === "listEditorialSEODrafts" || id === "getSEOOverview";
}

export function seoReadOperation(id: string): boolean {
  return editorialSEOOperation(id) || id === "getArticleSEOFocus" || id === "getSiteSEOSettings";
}

export function articleReviewOperation(id: string): boolean {
  return ["listArticleEditorialReviews", "listEligibleEditorialReviewers", "requestEditorialReview", "decideEditorialReview", "listEditorialReviewComments", "appendEditorialReviewComment"].includes(id);
}

export function seoWriteOperation(id: string): boolean {
  return ["saveEditorialSEO", "setArticleSEOFocus", "setSiteSEOSettings"].includes(id);
}

export function editorialReviewOperation(id: string): boolean {
  return id === "listEditorialReviews";
}

// Unknown retained operations stay conservatively site-wide until removed.
export function wholeSiteOperation(id: string): boolean {
  return !formReviewOperation(id) && !selectedArticleOperation(id) && !editorialOperation(id) && !editorialSchemaOperation(id) && !editorialSEOOperation(id) && !articleReviewOperation(id) && !editorialReviewOperation(id) && !["listDiscussion", "getDiscussionPolicy", "setDiscussionPolicy", "moderateDiscussion", "listTranslations", "trashArticle", "restoreTrashedArticle", "restoreRevision", "publish", "unpublish", "getSchedule", "schedule", "cancelSchedule", "getArticleSEOFocus", "saveEditorialSEO", "setArticleSEOFocus"].includes(id);
}

// Consent intersects the frozen request, current eligibility and the meaning this Desk can display.
export function selectableAdminOperations(requested: OperationReference[], eligible: OperationReference[], catalog?: OperationCatalog): Set<string> {
  return new Set(requested.filter(request => supportedOperation(request) && !selectedArticleOperation(request.id) &&
    eligible.some(operation => operation.id === request.id && operation.semantic_version === request.semantic_version) &&
    catalog?.operations.some(operation => operation.id === request.id && operation.semantic_version === request.semantic_version &&
      operation.binding_kind === "per_call" &&
      (!["getTypeSettings", "getFieldGroup"].includes(operation.id) || operation.domain === "schemas" && operation.effect === "read") &&
      (!["getSiteHealth", "getCrawlerReadiness"].includes(operation.id) || operation.domain === "diagnostics" && operation.effect === "read") &&
      (!["listSiteRedirects", "listPrefixRedirects"].includes(operation.id) || operation.domain === "redirects" && operation.effect === "read") &&
      (!["taxonomyTermUsage", "listTaxonomyTranslations", "listTaxonomyAliases"].includes(operation.id) || operation.domain === "taxonomy" && operation.effect === "read") &&
      (!["listAccountActivity", "listManagedUserGrantHistory"].includes(operation.id) || operation.domain === "users" && operation.effect === "read") &&
      (!["listManagedUsers", "countManagedUsers", "getManagedUser"].includes(operation.id) || operation.domain === "users" && operation.effect === "read") &&
      (!["listGrantCapabilities", "listManagedUserRoles"].includes(operation.id) || operation.domain === "roles" && operation.effect === "read") &&
      (!["createManagedUserRole", "updateManagedUserRole", "deleteManagedUserRole"].includes(operation.id) || operation.domain === "roles" && operation.effect === "write") &&
      (!formReviewOperation(operation.id) || operation.domain === "forms" && operation.effect === (operation.id === "createDraftFromFormSubmission" ? "write" : "read")) &&
      (!["getMediaTexts","listMediaMonths","getImageDescription","getMediaRights","listMediaRightsHistory"].includes(operation.id) || operation.domain === "media" && operation.effect === "read") &&
      operation.scope_kind === (formReviewOperation(operation.id) || editorialOperation(operation.id) || editorialSchemaOperation(operation.id) || editorialSEOOperation(operation.id) || editorialReviewOperation(operation.id) ? "editorial" : wholeSiteOperation(operation.id) ? "site" : "article") &&
      (!["listMediaSelections", "mediaSelectionSummaries"].includes(operation.id) || operation.domain === "media" && operation.effect === "read") &&
      (!["setMediaTexts", "setImageDescription", "saveMediaRights"].includes(operation.id) || operation.domain === "media") &&
      (!["createTaxonomyTerm", "updateTaxonomyTerm", "deleteTaxonomyTerm"].includes(operation.id) || operation.domain === "taxonomy") &&
      (!editorialOperation(operation.id) || operation.domain === "content") &&
      (!editorialSchemaOperation(operation.id) || operation.domain === (operation.id === "listEditorialModuleFields" ? "modules" : "schemas")) &&
      (!(seoReadOperation(operation.id) || seoWriteOperation(operation.id)) || operation.domain === "seo") &&
      (!(articleReviewOperation(operation.id) || editorialReviewOperation(operation.id)) || operation.domain === "reviews") &&
      (operation.id !== "listTranslations" || operation.domain === "content") &&
      (!["trashArticle", "restoreTrashedArticle", "restoreRevision", "publish", "unpublish", "getSchedule", "schedule", "cancelSchedule"].includes(operation.id) || operation.domain === "content") && operation.eligible)
  ).map(operation => operation.id));
}

export function adminOperationSelectionValid(selected: string[], allowed: Set<string>): boolean {
  return selected.length > 0 && selected.length <= 1024 && new Set(selected).size === selected.length && selected.every(id => allowed.has(id));
}
