// Package machineops is the closed inventory of implemented delegated CMS
// permissions. Catalog groups are request presets, never durable authority.
package machineops

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxOperations      = 1024
	MaxIDBytes         = 128
	MaxSemanticVersion = 2147483647
	MaxCanonicalBytes  = MaxOperations*(MaxIDBytes+12) + 1
)

// Definition names the one capability an operation needs: one of the area
// capabilities, or content.read_draft for reads that come with content, SEO or
// publishing.
type Definition struct {
	ID              string `json:"id"`
	SemanticVersion int    `json:"semantic_version"`
	Domain          string `json:"domain"`
	Effect          string `json:"effect"`
	ScopeKind       string `json:"scope_kind"`
	BindingKind     string `json:"binding_kind"`
	Capability      string `json:"capability"`
}

var definitions = []Definition{
	{"getTypeSettings", 1, "schemas", "read", "site", "per_call", "settings"},
	{"getFieldGroup", 1, "schemas", "read", "site", "per_call", "settings"},
	{"getSiteHealth", 1, "diagnostics", "read", "site", "per_call", "settings"},
	{"getCrawlerReadiness", 1, "diagnostics", "read", "site", "per_call", "settings"},
	{"listSiteRedirects", 1, "redirects", "read", "site", "per_call", "seo"},
	{"listPrefixRedirects", 1, "redirects", "read", "site", "per_call", "seo"},
	{"taxonomyTermUsage", 1, "taxonomy", "read", "site", "per_call", "taxonomy"},
	{"listTaxonomyTranslations", 1, "taxonomy", "read", "site", "per_call", "taxonomy"},
	{"listTaxonomyAliases", 1, "taxonomy", "read", "site", "per_call", "taxonomy"},
	{"setMediaTexts", 1, "media", "write", "site", "per_call", "media"},
	{"setImageDescription", 1, "media", "write", "site", "per_call", "media"},
	{"saveMediaRights", 1, "media", "write", "site", "per_call", "media"},
	{"restoreRevision", 1, "content", "write", "article", "per_call", "content"},
	{"listEditorialReviews", 1, "reviews", "read", "editorial", "per_call", "content.read_draft"},
	{"listEditorialReviewComments", 1, "reviews", "read", "article", "per_call", "content.read_draft"},
	{"appendEditorialReviewComment", 1, "reviews", "write", "article", "per_call", "content.read_draft"},

	{"trashArticle", 1, "content", "write", "article", "per_call", "publish"},
	{"restoreTrashedArticle", 1, "content", "write", "article", "per_call", "publish"},
	{"saveEditorialSEO", 1, "seo", "write", "article", "per_call", "seo"},
	{"setArticleSEOFocus", 1, "seo", "write", "article", "per_call", "seo"},
	{"setSiteSEOSettings", 1, "seo", "write", "site", "per_call", "seo"},
	{"listEditorialSEODrafts", 1, "seo", "read", "editorial", "per_call", "seo"},
	{"getSEOOverview", 1, "seo", "read", "editorial", "per_call", "seo"},
	{"getArticleSEOFocus", 1, "seo", "read", "article", "per_call", "content.read_draft"},
	{"getSiteSEOSettings", 1, "seo", "read", "site", "per_call", "seo"},

	{"listArticleEditorialReviews", 1, "reviews", "read", "article", "per_call", "content.read_draft"},
	{"listEligibleEditorialReviewers", 1, "reviews", "read", "article", "per_call", "content"},
	{"requestEditorialReview", 1, "reviews", "write", "article", "per_call", "content"},
	{"decideEditorialReview", 1, "reviews", "write", "article", "per_call", "publish"},
	{"getNavigationLocations", 1, "navigation", "read", "site", "per_call", "menus"},
	{"assignNavigationLocations", 1, "navigation", "write", "site", "per_call", "menus"},
	{"deleteNavigationMenu", 1, "navigation", "write", "site", "per_call", "menus"},

	{"getSchedule", 1, "content", "read", "article", "per_call", "publish"},
	{"schedule", 1, "content", "write", "article", "per_call", "publish"},
	{"cancelSchedule", 1, "content", "write", "article", "per_call", "publish"},
	{"listTranslations", 1, "content", "read", "article", "per_call", "content.read_draft"},
	{"createTranslation", 1, "content", "write", "editorial", "per_call", "content"},
	{"listGrantCapabilities", 1, "roles", "read", "site", "per_call", "users"},
	{"listManagedUserRoles", 1, "roles", "read", "site", "per_call", "users"},
	{"listManagedUsers", 1, "users", "read", "site", "per_call", "users"},
	{"countManagedUsers", 1, "users", "read", "site", "per_call", "users"},
	{"getManagedUser", 1, "users", "read", "site", "per_call", "users"},
	{"listAccountActivity", 1, "users", "read", "site", "per_call", "users"},
	{"listManagedUserGrantHistory", 1, "users", "read", "site", "per_call", "users"},
	{"createManagedUserRole", 1, "roles", "write", "site", "per_call", "users"},
	{"updateManagedUserRole", 1, "roles", "write", "site", "per_call", "users"},
	{"deleteManagedUserRole", 1, "roles", "write", "site", "per_call", "users"},
	{"listLayouts", 1, "schemas", "read", "editorial", "per_call", "content.read_draft"},
	{"listTypes", 1, "schemas", "read", "editorial", "per_call", "content.read_draft"},
	{"typeSchema", 1, "schemas", "read", "editorial", "per_call", "content.read_draft"},
	{"listEditorialModuleFields", 1, "modules", "read", "editorial", "per_call", "content"},

	{"publish", 1, "content", "write", "article", "per_call", "publish"},
	{"unpublish", 1, "content", "write", "article", "per_call", "publish"},
	{"createDraft", 1, "content", "write", "editorial", "per_call", "content"},
	{"convertHTMLFragment", 1, "content", "read", "editorial", "per_call", "content"},
	{"listNavigationMenus", 1, "navigation", "read", "site", "per_call", "menus"},
	{"getNavigationMenu", 1, "navigation", "read", "site", "per_call", "menus"},
	{"saveNavigationMenu", 1, "navigation", "write", "site", "per_call", "menus"},
	{"listMediaMonths", 1, "media", "read", "site", "per_call", "media"},
	{"getImageDescription", 1, "media", "read", "site", "per_call", "media"},
	{"getMediaRights", 1, "media", "read", "site", "per_call", "media"},
	{"getMediaTexts", 1, "media", "read", "site", "per_call", "media"},
	{"listMediaSelections", 1, "media", "read", "site", "per_call", "media"},
	{"mediaSelectionSummaries", 1, "media", "read", "site", "per_call", "media"},
	{"listMediaRightsHistory", 1, "media", "read", "site", "per_call", "media"},
	{"listFormSubmissions", 1, "forms", "read", "editorial", "per_call", "forms"},
	{"getFormSubmission", 1, "forms", "read", "editorial", "per_call", "forms"},
	{"createDraftFromFormSubmission", 1, "forms", "write", "editorial", "per_call", "forms"},
	{"listMedia", 1, "media", "read", "site", "per_call", "media"},
	{"listMediaVersions", 1, "media", "read", "site", "per_call", "media"},
	{"article", 1, "content", "read", "article", "selected_article", "content.read_draft"},
	{"save", 1, "content", "write", "article", "selected_article", "content"},
	{"history", 1, "content", "read", "article", "selected_article", "content.read_draft"},
	{"getAnalyticsSummary", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"getAnalyticsOverview", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"listAnalyticsArticles", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"getAnalyticsArticle", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"listAnalyticsListings", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"listAnalyticsReferrers", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"listAnalyticsSearches", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"getAnalyticsNotFound", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"getAnalyticsSettings", 1, "analytics", "read", "site", "per_call", "analytics"},
	{"setAnalyticsSettings", 1, "analytics", "write", "site", "per_call", "analytics"},
	{"exportAnalytics", 1, "analytics", "transfer", "site", "per_call", "analytics"},
	{"listDiscussion", 1, "discussion", "read", "article", "per_call", "discussion"},
	{"getDiscussionPolicy", 1, "discussion", "read", "article", "per_call", "discussion"},
	{"setDiscussionPolicy", 1, "discussion", "write", "article", "per_call", "discussion"},
	{"moderateDiscussion", 1, "discussion", "write", "article", "per_call", "discussion"},
	{"getDiscussionSettings", 1, "discussion", "read", "site", "per_call", "discussion"},
	{"setDiscussionSettings", 1, "discussion", "write", "site", "per_call", "discussion"},
	{"getMeasurementSettings", 1, "settings", "read", "site", "per_call", "settings"},
	{"setMeasurementSettings", 1, "settings", "write", "site", "per_call", "settings"},
	{"getGeneralSettings", 1, "settings", "read", "site", "per_call", "settings"},
	{"setGeneralSettings", 1, "settings", "write", "site", "per_call", "settings"},
	{"getConsentSettings", 1, "settings", "read", "site", "per_call", "settings"},
	{"setConsentSettings", 1, "settings", "write", "site", "per_call", "settings"},
	{"getConsentPolicies", 1, "settings", "read", "site", "per_call", "settings"},
	{"getConsentReceipts", 1, "settings", "read", "site", "per_call", "settings"},
	{"getReadingSettings", 1, "settings", "read", "site", "per_call", "settings"},
	{"setReadingSettings", 1, "settings", "write", "site", "per_call", "settings"},
	{"listReadingTargets", 1, "settings", "read", "site", "per_call", "settings"},
	{"getSearchSettings", 1, "settings", "read", "site", "per_call", "settings"},
	{"setSearchSettings", 1, "settings", "write", "site", "per_call", "settings"},
	{"listArticles", 1, "content", "read", "editorial", "per_call", "content.read_draft"},
	{"listArticleFilters", 1, "content", "read", "editorial", "per_call", "content.read_draft"},
	{"listTaxonomyTerms", 1, "content", "read", "editorial", "per_call", "content.read_draft"},
	{"createTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call", "taxonomy"},
	{"updateTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call", "taxonomy"},
	{"deleteTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call", "taxonomy"},
}

// moduleOperations names the built-in module that owns an operation. While
// the module is off the operation leaves agent tool lists and key scopes, and
// every call is refused as module_disabled. Operations not listed are core.
var moduleOperations = map[string]string{
	"listFormSubmissions": "forms", "getFormSubmission": "forms", "createDraftFromFormSubmission": "forms",
	"getAnalyticsSummary": "analytics", "getAnalyticsOverview": "analytics", "listAnalyticsArticles": "analytics", "getAnalyticsArticle": "analytics",
	"listAnalyticsListings": "analytics", "listAnalyticsReferrers": "analytics", "listAnalyticsSearches": "analytics", "getAnalyticsNotFound": "analytics",
	"getAnalyticsSettings": "analytics", "setAnalyticsSettings": "analytics", "exportAnalytics": "analytics",
	"listDiscussion": "discussion", "getDiscussionPolicy": "discussion", "setDiscussionPolicy": "discussion", "moderateDiscussion": "discussion",
	"getDiscussionSettings": "discussion", "setDiscussionSettings": "discussion",
	"getMeasurementSettings": "consent", "setMeasurementSettings": "consent", "getConsentSettings": "consent", "setConsentSettings": "consent",
	"getConsentPolicies": "consent", "getConsentReceipts": "consent",
}

// Module returns the built-in module that owns the operation, or "" for core.
func (d Definition) Module() string { return moduleOperations[d.ID] }

// ModuleOf returns the built-in module that owns an operation ID, or "".
func ModuleOf(id string) string { return moduleOperations[id] }

func Definitions() []Definition { return slices.Clone(definitions) }

// Available lists the definitions whose built-in module is on (core always).
func Available(on func(module string) bool) []Definition {
	result := []Definition{}
	for _, definition := range definitions {
		if module := definition.Module(); module == "" || on(module) {
			result = append(result, definition)
		}
	}
	return result
}
func Lookup(id string) (Definition, bool) {
	for _, definition := range definitions {
		if definition.ID == id {
			return definition, true
		}
	}
	return Definition{}, false
}

type Entry struct {
	ID              string `json:"id"`
	SemanticVersion int    `json:"semantic_version"`
}

// Set is immutable and comparable. Its canonical sorted exact entries remain
// bounded independently of the number of operations implemented in this build.
type Set struct{ encoded string }

func New(ids []string) (Set, error) {
	entries := make([]Entry, 0, len(ids))
	for _, id := range ids {
		definition, ok := Lookup(id)
		if !ok {
			return Set{}, errors.New("unsupported operation")
		}
		entries = append(entries, Entry{id, definition.SemanticVersion})
	}
	return FromEntries(entries)
}

func FromEntries(entries []Entry) (Set, error) {
	if len(entries) < 1 || len(entries) > MaxOperations {
		return Set{}, errors.New("invalid operation count")
	}
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	var encoded strings.Builder
	encoded.WriteByte('\n')
	for index, entry := range entries {
		definition, ok := Lookup(entry.ID)
		if !ok || len(entry.ID) > MaxIDBytes || entry.SemanticVersion < 1 || entry.SemanticVersion > MaxSemanticVersion || entry.SemanticVersion > definition.SemanticVersion || index > 0 && entries[index-1].ID == entry.ID {
			return Set{}, errors.New("invalid operation entry")
		}
		encoded.WriteString(entry.ID)
		encoded.WriteByte('@')
		encoded.WriteString(strconv.Itoa(entry.SemanticVersion))
		encoded.WriteByte('\n')
	}
	if encoded.Len() > MaxCanonicalBytes {
		return Set{}, errors.New("operation set exceeds limit")
	}
	return Set{encoded.String()}, nil
}

func (s Set) Entries() []Entry {
	result := []Entry{}
	for _, value := range strings.Split(strings.Trim(s.encoded, "\n"), "\n") {
		if value == "" {
			continue
		}
		id, version, _ := strings.Cut(value, "@")
		n, _ := strconv.Atoi(version)
		result = append(result, Entry{id, n})
	}
	return result
}
func (s Set) IDs() []string {
	result := []string{}
	for _, entry := range s.Entries() {
		result = append(result, entry.ID)
	}
	return result
}
func (s Set) Has(id string) bool {
	definition, ok := Lookup(id)
	return ok && strings.Contains(s.encoded, "\n"+id+"@"+strconv.Itoa(definition.SemanticVersion)+"\n")
}
func (s Set) HasEntry(entry Entry) bool {
	return strings.Contains(s.encoded, "\n"+entry.ID+"@"+strconv.Itoa(entry.SemanticVersion)+"\n")
}

// ContainsID is metadata/set membership only; execution must use Has, which
// additionally requires the current implemented semantic version.
func (s Set) ContainsID(id string) bool {
	for _, entry := range s.Entries() {
		if entry.ID == id {
			return true
		}
	}
	return false
}

// Retain preserves the old versions exactly. Policy reduction is not consent
// to a newer implementation of a retained operation ID.
func (s Set) Retain(ids []string) (Set, error) {
	old := make(map[string]Entry)
	for _, entry := range s.Entries() {
		old[entry.ID] = entry
	}
	entries := make([]Entry, 0, len(ids))
	for _, id := range ids {
		entry, ok := old[id]
		if !ok {
			return Set{}, errors.New("operation was not granted")
		}
		entries = append(entries, entry)
	}
	return FromEntries(entries)
}
func (s Set) Empty() bool { return s.encoded == "" }
func (s Set) IsSubsetOf(old Set) bool {
	for _, entry := range s.Entries() {
		if !old.HasEntry(entry) {
			return false
		}
	}
	return !s.Empty()
}
func (s Set) Versions() map[string]int {
	result := make(map[string]int)
	for _, entry := range s.Entries() {
		result[entry.ID] = entry.SemanticVersion
	}
	return result
}

// Requested expands only currently implemented site operations into a frozen
// request snapshot. Article requests use their existing separate vocabulary.
func Requested(scopes string) (Set, error) {
	effects := map[string]bool{}
	for _, scope := range strings.Split(scopes, " ") {
		var effect string
		switch scope {
		case "admin:read":
			effect = "read"
		case "admin:write":
			effect = "write"
		case "admin:transfer":
			effect = "transfer"
		default:
			return Set{}, errors.New("unsupported site request scope")
		}
		if effects[effect] {
			return Set{}, errors.New("duplicate site request scope")
		}
		effects[effect] = true
	}
	ids := []string{}
	for _, definition := range definitions {
		if definition.BindingKind == "per_call" && effects[definition.Effect] {
			ids = append(ids, definition.ID)
		}
	}
	return New(ids)
}
