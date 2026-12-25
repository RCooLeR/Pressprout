package storage

import (
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Capability names one area right. access.Capability aliases this type.
type Capability string

const (
	CapContent    Capability = "content"
	CapSEO        Capability = "seo"
	CapPublish    Capability = "publish"
	CapMedia      Capability = "media"
	CapMenus      Capability = "menus"
	CapTaxonomy   Capability = "taxonomy"
	CapDiscussion Capability = "discussion"
	CapForms      Capability = "forms"
	CapThemes     Capability = "themes"
	CapAnalytics  Capability = "analytics"
	CapDownloads  Capability = "downloads"
	CapUsers      Capability = "users"
	CapSettings   Capability = "settings"
	CapAgents     Capability = "agents"
	CapAdminBar   Capability = "admin_bar"
	CapDebugBar   Capability = "debug_bar"

	// CapReadDraft and CapPreview come with CapContent, CapSEO or CapPublish.
	CapReadDraft Capability = "content.read_draft"
	CapPreview   Capability = "content.preview"
)

// Target is one article as far as permissions are concerned.
type Target struct {
	GardenID        uuid.UUID
	Locale          string
	TypeID, OwnerID uuid.UUID
}

// Place is a part of the site that owns menus, files or settings.
// A site has one part today, so Place has no fields yet.
type Place struct{}

// Access is what an account (or narrowed agent/key credential) may do now.
// Its zero value allows nothing. It is intentionally non-comparable with ==
// or !=; use Equal.
type Access struct {
	grant UserGrant
	// scope, when nonzero, narrows held capabilities to an agent connection's
	// granted scopes. Only agent authority sets it.
	scope        RoleCapabilities
	incomparable []struct{}
}

// AccessFromGrant builds an Access view from a stored or live UserGrant.
func AccessFromGrant(g UserGrant) Access {
	return Access{grant: g}
}

// AccessFromCapabilities builds an Access view from a language restriction and
// explicit capability names (such as an MCP agent or personal-key session).
func AccessFromCapabilities(locale string, capabilities []string) Access {
	var bits RoleCapabilities
	for _, name := range capabilities {
		for _, c := range roleCapabilities {
			if c.name == name {
				bits |= c.bit
				break
			}
		}
	}
	if bits == 0 {
		return Access{}
	}
	return Access{grant: UserGrant{Role: "custom:session", Locale: locale, Capabilities: bits}}
}

// Access returns the explicit Access view of g.
func (g UserGrant) Access() Access { return AccessFromGrant(g) }

// held returns the effective capability bitmask, narrowed by scope when nonzero.
func (a Access) held() RoleCapabilities {
	held := a.grant.Held()
	if a.scope != 0 {
		held &= a.scope
	}
	return held
}

// narrowCapabilities restricts a to the capabilities in scope (for agent
// connections). A zero scope leaves a unchanged.
func (a Access) narrowCapabilities(scope RoleCapabilities) Access {
	if scope == 0 {
		return a
	}
	if a.scope == 0 {
		a.scope = scope
	} else {
		a.scope &= scope
	}
	return a
}

func (a Access) locale() string { return a.grant.Locale }

// Item reports whether a authorizes need on the specific article target.
func (a Access) Item(need Capability, on Target) bool {
	if a.grant.Locale != "" && a.grant.Locale != on.Locale {
		return false
	}
	return a.held().holds(string(need))
}

// Place reports whether a authorizes need in a part of the site without a
// language (menus, files, forms, redirects, analytics reading).
// Today a site has one place, so Place matches Site.
func (a Access) Place(need Capability, _ Place) bool {
	if a.grant.Locale != "" {
		return false
	}
	return a.held().holds(string(need))
}

// Site reports whether a authorizes need for the whole site.
func (a Access) Site(need Capability) bool {
	if a.grant.Locale != "" {
		return false
	}
	return a.held().holds(string(need))
}

// Anywhere reports whether a authorizes need in at least one scope (for screen
// visibility and navigation affordances).
func (a Access) Anywhere(need Capability) bool {
	return a.held().holds(string(need))
}

// Reach returns the content reach authorized for need, for SQL list filtering.
func (a Access) Reach(need Capability) Reach {
	if !a.held().holds(string(need)) {
		return Reach{}
	}
	if a.grant.Locale == "" {
		return Reach{all: true}
	}
	return Reach{locales: []string{a.grant.Locale}}
}

// Equal reports whether a and b represent the exact same effective grant.
func (a Access) Equal(b Access) bool {
	return a.grant == b.grant && a.scope == b.scope
}

// Capabilities lists the held capability names in stable order.
func (a Access) Capabilities() []string {
	return capabilityNames(a.held())
}

// Reach is the part of the site's content an account may see. Its zero value
// is empty (sees nothing), never unlimited. Only storage turns Reach into SQL.
type Reach struct {
	all     bool
	locales []string
}

// EverythingReach returns an unrestricted reach for trusted internal callers
// (worker, importer, quality sweeps) that intentionally read every locale.
func EverythingReach() Reach { return Reach{all: true} }

// LocaleReach returns a reach restricted to a single non-empty locale.
// An empty locale yields an empty reach.
func LocaleReach(locale string) Reach {
	if locale == "" {
		return Reach{}
	}
	return Reach{locales: []string{locale}}
}

// Empty reports whether the reach matches no content.
func (r Reach) Empty() bool { return !r.all && len(r.locales) == 0 }

// Union returns a reach covering everything in either r or other.
func (r Reach) Union(other Reach) Reach {
	if r.all || other.all {
		return Reach{all: true}
	}
	if len(r.locales) == 0 {
		return other
	}
	if len(other.locales) == 0 {
		return r
	}
	merged := slices.Clone(r.locales)
	for _, loc := range other.locales {
		if !slices.Contains(merged, loc) {
			merged = append(merged, loc)
		}
	}
	slices.Sort(merged)
	return Reach{locales: merged}
}

// Narrow restricts r to one language (for example, a language-scoped personal
// key or a reader's locale filter). An empty locale leaves r unchanged.
func (r Reach) Narrow(locale string) Reach {
	if r.Empty() {
		return Reach{}
	}
	if locale == "" {
		return r
	}
	if r.all || slices.Contains(r.locales, locale) {
		return Reach{locales: []string{locale}}
	}
	return Reach{}
}

// covers reports whether r includes locale.
func (r Reach) covers(locale string) bool {
	if r.all {
		return true
	}
	return locale != "" && slices.Contains(r.locales, locale)
}

// singleLocale reports whether r matches exactly one language.
func (r Reach) singleLocale() (string, bool) {
	if !r.all && len(r.locales) == 1 {
		return r.locales[0], true
	}
	return "", false
}

// where returns the SQL predicate (without leading AND) and bind parameters
// restricting column alias.locale (or locale when alias is "").
// An unlimited reach returns ("", nil) so queries emit the exact SQL of today.
func (r Reach) where(alias string) (string, []any) {
	if r.all {
		return "", nil
	}
	if len(r.locales) == 0 {
		return "1=0", nil
	}
	col := "locale"
	if alias != "" {
		col = alias + ".locale"
	}
	if len(r.locales) == 1 {
		return col + "=?", []any{r.locales[0]}
	}
	args := make([]any, len(r.locales))
	for i, loc := range r.locales {
		args[i] = loc
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(r.locales)), ",") + ")", args
}

// Equal reports whether r and other represent the exact same reach.
func (r Reach) Equal(other Reach) bool {
	return r.all == other.all && slices.Equal(r.locales, other.locales)
}

// Equal reports whether two editorial scopes match identically.
func (s EditorialScope) Equal(other EditorialScope) bool {
	return s.SiteID == other.SiteID &&
		s.GardenID == other.GardenID &&
		s.ContentID == other.ContentID &&
		s.TypeID == other.TypeID &&
		s.Reach.Equal(other.Reach) &&
		s.Locale == other.Locale &&
		s.TypeKey == other.TypeKey &&
		s.TypeNamespace == other.TypeNamespace
}

// notWhere returns the negated SQL predicate matching rows outside r
// (used for NOT EXISTS campaign visibility checks).
func (r Reach) notWhere(alias string) (string, []any) {
	if r.all {
		return "", nil
	}
	if len(r.locales) == 0 {
		return "1=1", nil
	}
	col := "locale"
	if alias != "" {
		col = alias + ".locale"
	}
	if len(r.locales) == 1 {
		return col + "<>?", []any{r.locales[0]}
	}
	args := make([]any, len(r.locales))
	for i, loc := range r.locales {
		args[i] = loc
	}
	return col + " NOT IN (" + strings.TrimSuffix(strings.Repeat("?,", len(r.locales)), ",") + ")", args
}

// effectiveReach combines the account's reach limit with the reader's optional
// locale filter.
func (s EditorialScope) effectiveReach() Reach {
	return s.Reach.Narrow(s.Locale)
}
