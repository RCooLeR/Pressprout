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

type Definition struct {
	ID              string `json:"id"`
	SemanticVersion int    `json:"semantic_version"`
	Domain          string `json:"domain"`
	Effect          string `json:"effect"`
	ScopeKind       string `json:"scope_kind"`
	BindingKind     string `json:"binding_kind"`
}

var definitions = []Definition{
	{"getTypeSettings", 1, "schemas", "read", "site", "per_call"},
	{"getFieldGroup", 1, "schemas", "read", "site", "per_call"},
	{"getSiteHealth", 1, "diagnostics", "read", "site", "per_call"},
	{"getCrawlerReadiness", 1, "diagnostics", "read", "site", "per_call"},
	{"listSiteRedirects", 1, "redirects", "read", "site", "per_call"},
	{"listPrefixRedirects", 1, "redirects", "read", "site", "per_call"},
	{"taxonomyTermUsage", 1, "taxonomy", "read", "site", "per_call"},
	{"listTaxonomyTranslations", 1, "taxonomy", "read", "site", "per_call"},
	{"listTaxonomyAliases", 1, "taxonomy", "read", "site", "per_call"},
	{"setMediaTexts", 1, "media", "write", "site", "per_call"},
	{"setImageDescription", 1, "media", "write", "site", "per_call"},
	{"saveMediaRights", 1, "media", "write", "site", "per_call"},
	{"restoreRevision", 1, "content", "write", "article", "per_call"},
	{"listEditorialReviews", 1, "reviews", "read", "editorial", "per_call"},
	{"listEditorialReviewComments", 1, "reviews", "read", "article", "per_call"},
	{"appendEditorialReviewComment", 1, "reviews", "write", "article", "per_call"},

	{"trashArticle", 1, "content", "write", "article", "per_call"},
	{"restoreTrashedArticle", 1, "content", "write", "article", "per_call"},
	{"saveEditorialSEO", 1, "seo", "write", "article", "per_call"},
	{"setArticleSEOFocus", 1, "seo", "write", "article", "per_call"},
	{"setSiteSEOSettings", 1, "seo", "write", "site", "per_call"},
	{"listEditorialSEODrafts", 1, "seo", "read", "editorial", "per_call"},
	{"getSEOOverview", 1, "seo", "read", "editorial", "per_call"},
	{"getArticleSEOFocus", 1, "seo", "read", "article", "per_call"},
	{"getSiteSEOSettings", 1, "seo", "read", "site", "per_call"},

	{"listArticleEditorialReviews", 1, "reviews", "read", "article", "per_call"},
	{"listEligibleEditorialReviewers", 1, "reviews", "read", "article", "per_call"},
	{"requestEditorialReview", 1, "reviews", "write", "article", "per_call"},
	{"decideEditorialReview", 1, "reviews", "write", "article", "per_call"},
	{"getNavigationLocations", 1, "navigation", "read", "site", "per_call"},
	{"assignNavigationLocations", 1, "navigation", "write", "site", "per_call"},
	{"deleteNavigationMenu", 1, "navigation", "write", "site", "per_call"},

	{"getSchedule", 1, "content", "read", "article", "per_call"},
	{"schedule", 1, "content", "write", "article", "per_call"},
	{"cancelSchedule", 1, "content", "write", "article", "per_call"},
	{"listTranslations", 1, "content", "read", "article", "per_call"},
	{"createTranslation", 1, "content", "write", "editorial", "per_call"},
	{"listGrantCapabilities", 1, "roles", "read", "site", "per_call"},
	{"listManagedUserRoles", 1, "roles", "read", "site", "per_call"},
	{"listManagedUsers", 1, "users", "read", "site", "per_call"},
	{"countManagedUsers", 1, "users", "read", "site", "per_call"},
	{"getManagedUser", 1, "users", "read", "site", "per_call"},
	{"listAccountActivity", 1, "users", "read", "site", "per_call"},
	{"listManagedUserGrantHistory", 1, "users", "read", "site", "per_call"},
	{"createManagedUserRole", 1, "roles", "write", "site", "per_call"},
	{"updateManagedUserRole", 1, "roles", "write", "site", "per_call"},
	{"deleteManagedUserRole", 1, "roles", "write", "site", "per_call"},
	{"listLayouts", 1, "schemas", "read", "editorial", "per_call"},
	{"listTypes", 1, "schemas", "read", "editorial", "per_call"},
	{"typeSchema", 1, "schemas", "read", "editorial", "per_call"},
	{"listEditorialModuleFields", 1, "modules", "read", "editorial", "per_call"},

	{"publish", 1, "content", "write", "article", "per_call"},
	{"unpublish", 1, "content", "write", "article", "per_call"},
	{"createDraft", 1, "content", "write", "editorial", "per_call"},
	{"listNavigationMenus", 1, "navigation", "read", "site", "per_call"},
	{"getNavigationMenu", 1, "navigation", "read", "site", "per_call"},
	{"saveNavigationMenu", 1, "navigation", "write", "site", "per_call"},
	{"listMediaMonths", 1, "media", "read", "site", "per_call"},
	{"getImageDescription", 1, "media", "read", "site", "per_call"},
	{"getMediaRights", 1, "media", "read", "site", "per_call"},
	{"getMediaTexts", 1, "media", "read", "site", "per_call"},
	{"listMediaSelections", 1, "media", "read", "site", "per_call"},
	{"mediaSelectionSummaries", 1, "media", "read", "site", "per_call"},
	{"listMediaRightsHistory", 1, "media", "read", "site", "per_call"},
	{"listFormSubmissions", 1, "forms", "read", "editorial", "per_call"},
	{"getFormSubmission", 1, "forms", "read", "editorial", "per_call"},
	{"createDraftFromFormSubmission", 1, "forms", "write", "editorial", "per_call"},
	{"listMedia", 1, "media", "read", "site", "per_call"},
	{"listMediaVersions", 1, "media", "read", "site", "per_call"},
	{"article", 1, "content", "read", "article", "selected_article"},
	{"save", 1, "content", "write", "article", "selected_article"},
	{"history", 1, "content", "read", "article", "selected_article"},
	{"getAnalyticsSummary", 1, "analytics", "read", "site", "per_call"},
	{"getAnalyticsOverview", 1, "analytics", "read", "site", "per_call"},
	{"listAnalyticsArticles", 1, "analytics", "read", "site", "per_call"},
	{"getAnalyticsArticle", 1, "analytics", "read", "site", "per_call"},
	{"listAnalyticsListings", 1, "analytics", "read", "site", "per_call"},
	{"listAnalyticsReferrers", 1, "analytics", "read", "site", "per_call"},
	{"listAnalyticsSearches", 1, "analytics", "read", "site", "per_call"},
	{"getAnalyticsNotFound", 1, "analytics", "read", "site", "per_call"},
	{"getAnalyticsSettings", 1, "analytics", "read", "site", "per_call"},
	{"setAnalyticsSettings", 1, "analytics", "write", "site", "per_call"},
	{"exportAnalytics", 1, "analytics", "transfer", "site", "per_call"},
	{"listDiscussion", 1, "discussion", "read", "article", "per_call"},
	{"getDiscussionPolicy", 1, "discussion", "read", "article", "per_call"},
	{"setDiscussionPolicy", 1, "discussion", "write", "article", "per_call"},
	{"moderateDiscussion", 1, "discussion", "write", "article", "per_call"},
	{"getDiscussionSettings", 1, "discussion", "read", "site", "per_call"},
	{"setDiscussionSettings", 1, "discussion", "write", "site", "per_call"},
	{"getMeasurementSettings", 1, "settings", "read", "site", "per_call"},
	{"setMeasurementSettings", 1, "settings", "write", "site", "per_call"},
	{"getGeneralSettings", 1, "settings", "read", "site", "per_call"},
	{"setGeneralSettings", 1, "settings", "write", "site", "per_call"},
	{"getConsentSettings", 1, "settings", "read", "site", "per_call"},
	{"setConsentSettings", 1, "settings", "write", "site", "per_call"},
	{"getConsentPolicies", 1, "settings", "read", "site", "per_call"},
	{"getConsentReceipts", 1, "settings", "read", "site", "per_call"},
	{"getReadingSettings", 1, "settings", "read", "site", "per_call"},
	{"setReadingSettings", 1, "settings", "write", "site", "per_call"},
	{"listReadingTargets", 1, "settings", "read", "site", "per_call"},
	{"getSearchSettings", 1, "settings", "read", "site", "per_call"},
	{"setSearchSettings", 1, "settings", "write", "site", "per_call"},
	{"listArticles", 1, "content", "read", "editorial", "per_call"},
	{"listArticleFilters", 1, "content", "read", "editorial", "per_call"},
	{"listTaxonomyTerms", 1, "content", "read", "editorial", "per_call"},
	{"createTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call"},
	{"updateTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call"},
	{"deleteTaxonomyTerm", 1, "taxonomy", "write", "site", "per_call"},
}

func Definitions() []Definition { return slices.Clone(definitions) }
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
