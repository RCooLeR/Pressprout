package storage

import (
	"bytes"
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
	CapView       Capability = "view"
	CapOwnContent Capability = "own_content"
	CapReview     Capability = "review"
	CapTrash      Capability = "trash"
	CapComment    Capability = "comment"

	// CapReadDraft and CapPreview come with CapContent, CapSEO, CapPublish,
	// CapView, CapReview or CapTrash (and CapOwnContent on own drafts).
	CapReadDraft Capability = "content.read_draft"
	CapPreview   Capability = "content.preview"
)

// Target is one article as far as permissions are concerned.
// Construct with TargetOf (from ContentStatus) or TargetFor (explicit fields).
// The zero Target has an empty garden and locale, so garden-scoped or
// language-scoped grants will not match it.
type Target struct {
	gardenID        uuid.UUID
	locale          string
	typeID, ownerID uuid.UUID
}

// TargetOf builds an article Target from a loaded ContentStatus.
func TargetOf(s ContentStatus) Target { return s.Target() }

// TargetFor builds an article Target with explicit garden, locale, type, and owner.
func TargetFor(gardenID uuid.UUID, locale string, typeID, ownerID uuid.UUID) Target {
	return Target{gardenID: gardenID, locale: locale, typeID: typeID, ownerID: ownerID}
}

// Place is a part of the site that owns menus, files, page tree, redirects,
// forms, analytics, or garden settings. The zero Place allows nothing; build a
// garden place with PlaceIn(gardenID) or use WholeSite for explicit site-wide
// exceptions.
type Place struct {
	gardenID  uuid.UUID
	wholeSite bool
}

// PlaceIn targets a specific garden. Passing uuid.Nil yields a zero Place that
// allows nothing.
func PlaceIn(gardenID uuid.UUID) Place { return Place{gardenID: gardenID} }

// WholeSite is the explicit exception for Place checks that truly apply to the
// entire site rather than one garden. Every use is auditable by grep.
var WholeSite = Place{wholeSite: true}

// Access is what an account (or narrowed agent/key credential) may do now.
// Its zero value allows nothing. It is intentionally non-comparable with ==
// or !=; use Equal.
type Access struct {
	grants []Grant
	// userID identifies the account holding these grants so own_content
	// grants (Author) match only articles owned by that account.
	userID uuid.UUID
	// scope, when nonzero, narrows held capabilities to an agent connection's
	// or personal key's granted scopes.
	scope        RoleCapabilities
	incomparable []struct{}
}

// AccessFromGrant builds an Access view from a stored or live UserGrant.
func AccessFromGrant(g UserGrant) Access {
	if g.Grants != nil {
		return Access{grants: cloneGrants(g.Grants), userID: g.UserID}
	}
	if g.Role == "" {
		return Access{}
	}
	return Access{grants: []Grant{LegacyGrant(g.Role, g.Locale, g.Capabilities)}, userID: g.UserID}
}

// WithUser returns a copy of a bound to userID for own-content ownership checks.
func (a Access) WithUser(userID uuid.UUID) Access {
	a.userID = userID
	return a
}

// UserID returns the account ID bound to a, or uuid.Nil if unbound.
func (a Access) UserID() uuid.UUID { return a.userID }

// AccessFromGrants builds an Access view directly from a multi-grant list.
func AccessFromGrants(grants []Grant) Access {
	if len(grants) == 0 {
		return Access{}
	}
	return Access{grants: cloneGrants(grants)}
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
	return Access{grants: []Grant{LegacyGrant("custom:session", locale, bits)}}
}

func cloneGrants(src []Grant) []Grant {
	if len(src) == 0 {
		return nil
	}
	out := make([]Grant, len(src))
	for i, g := range src {
		g.Gardens = slices.Clone(g.Gardens)
		g.effectiveGardens = slices.Clone(g.effectiveGardens)
		g.Locales = slices.Clone(g.Locales)
		g.Types = slices.Clone(g.Types)
		if g.EndsAt != nil {
			t := *g.EndsAt
			g.EndsAt = &t
		}
		out[i] = g
	}
	return out
}

// Access returns the explicit Access view of g.
func (g UserGrant) Access() Access { return AccessFromGrant(g) }

// grantHeld returns the capability bitmask for a single grant after applying
// any credential scope narrowing (without implied expansion).
func (a Access) grantHeld(g Grant) RoleCapabilities {
	held := g.Held()
	if a.scope != 0 {
		held &= scopeMask(a.scope)
	}
	return held
}

// scopeMask expands a 13-area OAuth/key scope to the sub-capabilities those
// areas carry: content carries own_content and comment; publish carries
// review, trash and comment; and every area that reads drafts carries view.
// The result only narrows a grant, so a connection never holds more than its
// account does.
func scopeMask(scope RoleCapabilities) RoleCapabilities {
	mask := scope
	if mask&(capContent|capSEO|capPublish) != 0 {
		mask |= capView
	}
	if mask&capContent != 0 {
		mask |= capOwnContent | capComment
	}
	if mask&capPublish != 0 {
		mask |= capReview | capTrash | capComment
	}
	return mask
}

// grantEffectiveHeld returns the effective capability bitmask for a single
// grant, narrowing first by any credential scope (with area sub-capabilities)
// and then expanding implied capabilities.
func (a Access) grantEffectiveHeld(g Grant) RoleCapabilities {
	held := g.Held()
	if a.scope != 0 {
		held &= scopeMask(a.scope)
	}
	return effectiveCapabilities(held)
}

// delegableAreas names the areas through which an account can pass its rights to
// an agent or a personal key. It is the reverse of scopeMask: an account that may
// only view drafts, or edit its own, delegates that through content, and one that
// may only review or trash does so through publish.
func delegableAreas(held RoleCapabilities) RoleCapabilities {
	areas := held & areaCapabilities
	if held&(capOwnContent|capView|capComment) != 0 {
		areas |= capContent
	}
	if held&(capReview|capTrash) != 0 {
		areas |= capPublish
	}
	return areas
}

func (a Access) ownContentMatches(need Capability, on Target) bool {
	return (need == CapContent || need == CapReadDraft || need == CapPreview) &&
		a.userID != uuid.Nil && on.ownerID == a.userID
}

// held returns the union of effective capabilities across all grants.
func (a Access) held() RoleCapabilities {
	var union RoleCapabilities
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		union |= a.grantHeld(g)
	}
	return union
}

// siteManagedCapabilities returns the union of effective capabilities held on
// site-wide (all gardens, all languages, all content types) grants that also
// include CapUsers. Scoped grants such as garden_admin cannot escalate a
// site-wide user manager's manageable capabilities.
func (a Access) siteManagedCapabilities() RoleCapabilities {
	if a.isUnrestrictedAdmin() {
		return allCapabilities
	}
	var union RoleCapabilities
	for _, g := range a.grants {
		if !g.nonEmpty() || !g.AllGardens || !g.AllLocales || !g.AllTypes {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff&capUsers != 0 {
			union |= eff
		}
	}
	return union
}

// Grants returns a copy of the active grants backing a.
func (a Access) Grants() []Grant {
	return cloneGrants(a.grants)
}

// isUnrestrictedAdmin reports whether a holds an unrestricted administrator grant
// without agent/key scope narrowing.
func (a Access) isUnrestrictedAdmin() bool {
	if a.scope != 0 {
		return false
	}
	for _, g := range a.grants {
		if g.isUnrestrictedAdmin() {
			return true
		}
	}
	return false
}

// narrowCapabilities restricts a to the capabilities in scope (for agent
// connections and personal keys). A zero scope leaves a unchanged.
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

// narrowLocale restricts every grant in a to one locale (for language-scoped
// personal keys). Any grant that does not cover locale is dropped.
func (a Access) narrowLocale(locale string) Access {
	if locale == "" {
		return a
	}
	filtered := make([]Grant, 0, len(a.grants))
	for _, g := range a.grants {
		if !g.coversLocale(locale) {
			continue
		}
		cp := g
		cp.AllLocales = false
		cp.Locales = []string{locale}
		filtered = append(filtered, cp)
	}
	return Access{grants: filtered, userID: a.userID, scope: a.scope}
}

// locale returns the single locale restriction when a is restricted to one
// language across all its grants, or "" otherwise (legacy summary helper).
func (a Access) locale() string {
	if len(a.grants) == 1 && !a.grants[0].AllLocales && len(a.grants[0].Locales) == 1 {
		return a.grants[0].Locales[0]
	}
	return ""
}

// Item reports whether at least one grant in a authorizes need on the specific
// article target. Grants add up and never mix across grant boundaries.
func (a Access) Item(need Capability, on Target) bool {
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		if !g.coversGarden(on.gardenID) || !g.coversLocale(on.locale) || !g.coversType(on.typeID) {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff.holds(string(need)) {
			return true
		}
		if eff&capOwnContent != 0 && a.ownContentMatches(need, on) {
			return true
		}
	}
	return false
}

// EveryLanguage reports whether a authorizes need for every language in locales
// on the given garden, type, and owner (used for shared field values and moves).
func (a Access) EveryLanguage(need Capability, gardenID, typeID, ownerID uuid.UUID, locales []string) bool {
	if len(locales) == 0 {
		return false
	}
	for _, loc := range locales {
		if !a.Item(need, TargetFor(gardenID, loc, typeID, ownerID)) {
			return false
		}
	}
	return true
}

// Place reports whether at least one grant in a authorizes need in a garden
// (or WholeSite) without a language or content-type restriction (menus, files,
// page tree, redirects, forms, reading settings, garden look). The zero Place
// always returns false.
func (a Access) Place(need Capability, on Place) bool {
	if !on.wholeSite && on.gardenID == uuid.Nil {
		return false
	}
	for _, g := range a.grants {
		if !g.nonEmpty() || !g.AllLocales || !g.AllTypes {
			continue
		}
		if !a.grantEffectiveHeld(g).holds(string(need)) {
			continue
		}
		if on.wholeSite {
			if g.AllGardens {
				return true
			}
			continue
		}
		if g.coversGarden(on.gardenID) {
			return true
		}
	}
	return false
}

// PlaceGardens reports whether a authorizes need in every garden (all == true)
// or in a specific sorted set of gardens (including expanded child gardens)
// without language/content-type limits.
func (a Access) PlaceGardens(need Capability) (bool, []uuid.UUID) {
	var gardens []uuid.UUID
	for _, g := range a.grants {
		if !g.nonEmpty() || !g.AllLocales || !g.AllTypes {
			continue
		}
		if !a.grantEffectiveHeld(g).holds(string(need)) {
			continue
		}
		if g.AllGardens {
			return true, nil
		}
		for _, id := range g.EffectiveGardens() {
			if !slices.Contains(gardens, id) {
				gardens = append(gardens, id)
			}
		}
	}
	slices.SortFunc(gardens, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return false, gardens
}

// AnyPlace reports whether at least one non-empty grant in a authorizes need
// in at least one garden without a language or content-type restriction.
// Use for UI affordances and multi-garden entrypoints whose queries then check
// the concrete garden with PlaceIn or filter by PlaceGardens.
func (a Access) AnyPlace(need Capability) bool {
	all, gardens := a.PlaceGardens(need)
	return all || len(gardens) > 0
}

// MediaIn reports whether at least one non-empty grant in a holds CapMedia in
// the target garden (or WholeSite). Media files have no language or content
// type, so language- and type-scoped editorial grants that hold CapMedia keep
// media access within their gardens.
func (a Access) MediaIn(on Place) bool {
	if !on.wholeSite && on.gardenID == uuid.Nil {
		return false
	}
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		if !a.grantEffectiveHeld(g).holds(string(CapMedia)) {
			continue
		}
		if on.wholeSite {
			if g.AllGardens {
				return true
			}
			continue
		}
		if g.coversGarden(on.gardenID) {
			return true
		}
	}
	return false
}

// MediaGardens reports whether a holds CapMedia in every garden (all == true)
// or in a specific sorted set of gardens (including expanded child gardens),
// regardless of language or content-type restrictions on the grant.
func (a Access) MediaGardens() (bool, []uuid.UUID) {
	var gardens []uuid.UUID
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		if !a.grantEffectiveHeld(g).holds(string(CapMedia)) {
			continue
		}
		if g.AllGardens {
			return true, nil
		}
		for _, id := range g.EffectiveGardens() {
			if !slices.Contains(gardens, id) {
				gardens = append(gardens, id)
			}
		}
	}
	slices.SortFunc(gardens, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return false, gardens
}

// AnyMedia reports whether a holds CapMedia in at least one garden.
func (a Access) AnyMedia() bool {
	all, gardens := a.MediaGardens()
	return all || len(gardens) > 0
}

// MediaCoversArticle reports whether at least one non-empty grant in a holding
// CapMedia covers the article's garden, language, and content type.
func (a Access) MediaCoversArticle(gardenID uuid.UUID, locale string, typeID uuid.UUID) bool {
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		if !a.grantEffectiveHeld(g).holds(string(CapMedia)) {
			continue
		}
		if g.coversGarden(gardenID) && g.coversLocale(locale) && g.coversType(typeID) {
			return true
		}
	}
	return false
}

// MediaTextsIn reports whether a may write localized alt text and caption for
// a media version owned by gardenID in locale. Full garden media managers
// (AllLocales && AllTypes) and language/type-limited media grants covering
// (gardenID, locale) are allowed; other languages and foreign gardens are refused.
func (a Access) MediaTextsIn(gardenID uuid.UUID, locale string) bool {
	if gardenID == uuid.Nil {
		return false
	}
	canon, err := CanonicalLocale(locale)
	if err != nil {
		return false
	}
	return a.Place(CapMedia, PlaceIn(gardenID)) || a.CoversLocaleInGarden(CapMedia, gardenID, canon)
}

// CoversLocale reports whether at least one non-empty grant in a authorizes
// need in locale for at least one garden (and any content type). Use for
// shared-across-gardens locale-keyed resources such as taxonomy term lists,
// writing guides, and editorial calendar locale filters.
func (a Access) CoversLocale(need Capability, locale string) bool {
	return a.CoversLocaleInGarden(need, uuid.Nil, locale)
}

// CoversLocaleInGarden reports whether at least one non-empty grant in a
// authorizes need in (gardenID, locale) for at least one content type. When
// gardenID is uuid.Nil, any covered garden matches.
func (a Access) CoversLocaleInGarden(need Capability, gardenID uuid.UUID, locale string) bool {
	if locale == "" {
		return false
	}
	for _, g := range a.grants {
		if !g.nonEmpty() || !g.coversLocale(locale) {
			continue
		}
		if gardenID != uuid.Nil && !g.coversGarden(gardenID) {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff.holds(string(need)) {
			return true
		}
		if (need == CapContent || need == CapReadDraft || need == CapPreview) && eff&capOwnContent != 0 && a.userID != uuid.Nil {
			return true
		}
	}
	return false
}

// CoversDraftCreate reports whether at least one non-empty grant in a
// authorizes creating a new draft of (gardenID, locale, typeID). When gardenID
// is uuid.Nil, any covered garden matches.
func (a Access) CoversDraftCreate(gardenID uuid.UUID, locale string, typeID uuid.UUID) bool {
	if locale == "" || typeID == uuid.Nil {
		return false
	}
	for _, g := range a.grants {
		if !g.nonEmpty() || !g.coversLocale(locale) || !g.coversType(typeID) {
			continue
		}
		if gardenID != uuid.Nil && !g.coversGarden(gardenID) {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff.holds(string(CapContent)) {
			return true
		}
		if eff&capOwnContent != 0 && a.userID != uuid.Nil {
			return true
		}
	}
	return false
}

// Site reports whether at least one grant in a authorizes need for the whole
// site (no garden, language, or content-type restriction).
func (a Access) Site(need Capability) bool {
	for _, g := range a.grants {
		if !g.AllGardens || !g.AllLocales || !g.AllTypes {
			continue
		}
		if a.grantEffectiveHeld(g).holds(string(need)) {
			return true
		}
	}
	return false
}

// Anywhere reports whether at least one non-empty grant in a holds need in any
// scope (for screen visibility and navigation affordances).
func (a Access) Anywhere(need Capability) bool {
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff.holds(string(need)) {
			return true
		}
		if (need == CapContent || need == CapReadDraft || need == CapPreview) && eff&capOwnContent != 0 {
			return true
		}
	}
	return false
}

// canTranslateIn reports whether a authorizes creating a translation in some
// language other than sourceLocale for (gardenID, typeID).
func (a Access) canTranslateIn(gardenID, typeID uuid.UUID, sourceLocale string) bool {
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if !eff.holds(string(CapContent)) && !(eff&capOwnContent != 0 && a.userID != uuid.Nil) {
			continue
		}
		if !g.coversGarden(gardenID) || !g.coversType(typeID) {
			continue
		}
		if g.AllLocales {
			return true
		}
		for _, loc := range g.Locales {
			if loc != sourceLocale {
				return true
			}
		}
	}
	return false
}

// ReachClause is one grant's exact filter across garden, language, type, and
// optional owner (for Author / own_content-only grants). Multiple grants
// combine as OR of clauses so grants never mix across rows.
type ReachClause struct {
	allGardens bool
	gardens    []uuid.UUID
	allLocales bool
	locales    []string
	allTypes   bool
	types      []uuid.UUID
	ownerID    uuid.UUID
}

func (c ReachClause) empty() bool {
	return (!c.allGardens && len(c.gardens) == 0) ||
		(!c.allLocales && len(c.locales) == 0) ||
		(!c.allTypes && len(c.types) == 0)
}

func (c ReachClause) unrestricted() bool {
	return c.allGardens && c.allLocales && c.allTypes && c.ownerID == uuid.Nil
}

func (c ReachClause) equal(other ReachClause) bool {
	return c.allGardens == other.allGardens &&
		c.allLocales == other.allLocales &&
		c.allTypes == other.allTypes &&
		c.ownerID == other.ownerID &&
		slices.Equal(c.gardens, other.gardens) &&
		slices.Equal(c.locales, other.locales) &&
		slices.Equal(c.types, other.types)
}

// Reach returns the exact content reach authorized for need, for SQL list
// filtering. Each qualifying grant becomes one ReachClause combined with OR.
func (a Access) Reach(need Capability) Reach {
	var clauses []ReachClause
	for _, g := range a.grants {
		if !g.nonEmpty() {
			continue
		}
		eff := a.grantEffectiveHeld(g)
		if eff.holds(string(need)) {
			if g.AllGardens && g.AllLocales && g.AllTypes {
				return Reach{all: true}
			}
			c := ReachClause{
				allGardens: g.AllGardens,
				gardens:    slices.Clone(g.EffectiveGardens()),
				allLocales: g.AllLocales,
				locales:    slices.Clone(g.Locales),
				allTypes:   g.AllTypes,
				types:      slices.Clone(g.Types),
			}
			if !c.empty() {
				clauses = append(clauses, c)
			}
			continue
		}
		if (need == CapContent || need == CapReadDraft || need == CapPreview) && eff&capOwnContent != 0 && a.userID != uuid.Nil {
			c := ReachClause{
				allGardens: g.AllGardens,
				gardens:    slices.Clone(g.EffectiveGardens()),
				allLocales: g.AllLocales,
				locales:    slices.Clone(g.Locales),
				allTypes:   g.AllTypes,
				types:      slices.Clone(g.Types),
				ownerID:    a.userID,
			}
			if !c.empty() {
				clauses = append(clauses, c)
			}
		}
	}
	if len(clauses) == 0 {
		return Reach{}
	}
	return Reach{clauses: clauses}
}

// Equal reports whether a and b represent the exact same effective grant set.
func (a Access) Equal(b Access) bool {
	if a.userID != b.userID || a.scope != b.scope || len(a.grants) != len(b.grants) {
		return false
	}
	for i := range a.grants {
		if !a.grants[i].equal(b.grants[i]) {
			return false
		}
	}
	return true
}

// Capabilities lists the held capability names across all grants in stable order.
func (a Access) Capabilities() []string {
	return capabilityNames(a.held())
}

// Reach is the part of the site's content an account may see. Its zero value
// is empty (sees nothing), never unlimited. Only storage turns Reach into SQL.
type Reach struct {
	all     bool
	clauses []ReachClause
}

// EverythingReach returns an unrestricted reach for trusted internal callers
// (worker, importer, quality sweeps) that intentionally read every article.
func EverythingReach() Reach { return Reach{all: true} }

// LocaleReach returns a reach restricted to a single non-empty locale.
// An empty locale yields an empty reach.
func LocaleReach(locale string) Reach {
	if locale == "" {
		return Reach{}
	}
	return Reach{clauses: []ReachClause{{allGardens: true, locales: []string{locale}, allTypes: true}}}
}

// Empty reports whether the reach matches no content.
func (r Reach) Empty() bool { return !r.all && len(r.clauses) == 0 }

// Union returns a reach covering everything in either r or other.
func (r Reach) Union(other Reach) Reach {
	if r.all || other.all {
		return Reach{all: true}
	}
	if len(r.clauses) == 0 {
		return other
	}
	if len(other.clauses) == 0 {
		return r
	}
	// Optimize merging two simple locale-only clauses (allGardens && allTypes && no owner restriction) into one.
	if len(r.clauses) == 1 && len(other.clauses) == 1 &&
		r.clauses[0].allGardens && r.clauses[0].allTypes && r.clauses[0].ownerID == uuid.Nil &&
		other.clauses[0].allGardens && other.clauses[0].allTypes && other.clauses[0].ownerID == uuid.Nil {
		merged := slices.Clone(r.clauses[0].locales)
		for _, loc := range other.clauses[0].locales {
			if !slices.Contains(merged, loc) {
				merged = append(merged, loc)
			}
		}
		slices.Sort(merged)
		return Reach{clauses: []ReachClause{{allGardens: true, locales: merged, allTypes: true}}}
	}
	combined := make([]ReachClause, 0, len(r.clauses)+len(other.clauses))
	combined = append(combined, r.clauses...)
	for _, c := range other.clauses {
		dup := false
		for _, existing := range combined {
			if existing.equal(c) {
				dup = true
				break
			}
		}
		if !dup {
			combined = append(combined, c)
		}
	}
	return Reach{clauses: combined}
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
	if r.all {
		return LocaleReach(locale)
	}
	var out []ReachClause
	for _, c := range r.clauses {
		if !c.allLocales && !slices.Contains(c.locales, locale) {
			continue
		}
		cp := c
		cp.allLocales = false
		cp.locales = []string{locale}
		out = append(out, cp)
	}
	if len(out) == 0 {
		return Reach{}
	}
	return Reach{clauses: out}
}

// NarrowType restricts r to one content type. A nil typeID leaves r unchanged.
func (r Reach) NarrowType(typeID uuid.UUID) Reach {
	if r.Empty() {
		return Reach{}
	}
	if typeID == uuid.Nil {
		return r
	}
	if r.all {
		return Reach{clauses: []ReachClause{{allGardens: true, allLocales: true, types: []uuid.UUID{typeID}}}}
	}
	var out []ReachClause
	for _, c := range r.clauses {
		if !c.allTypes && !slices.Contains(c.types, typeID) {
			continue
		}
		cp := c
		cp.allTypes = false
		cp.types = []uuid.UUID{typeID}
		out = append(out, cp)
	}
	if len(out) == 0 {
		return Reach{}
	}
	return Reach{clauses: out}
}

// CoversType reports whether r includes typeID in at least one clause.
func (r Reach) CoversType(typeID uuid.UUID) bool {
	if r.Empty() || typeID == uuid.Nil {
		return false
	}
	if r.all {
		return true
	}
	for _, c := range r.clauses {
		if c.empty() {
			continue
		}
		if c.allTypes || slices.Contains(c.types, typeID) {
			return true
		}
	}
	return false
}

// covers reports whether r includes locale in at least one clause.
func (r Reach) covers(locale string) bool {
	if r.all {
		return true
	}
	if locale == "" {
		return false
	}
	for _, c := range r.clauses {
		if c.allLocales || slices.Contains(c.locales, locale) {
			return true
		}
	}
	return false
}

// coversGarden reports whether r includes gardenID in at least one clause.
func (r Reach) coversGarden(gardenID uuid.UUID) bool {
	if r.all {
		return true
	}
	if gardenID == uuid.Nil {
		return false
	}
	for _, c := range r.clauses {
		if c.empty() {
			continue
		}
		if c.allGardens || slices.Contains(c.gardens, gardenID) {
			return true
		}
	}
	return false
}

// reachFormSubmissionWhere returns the SQL predicate (without leading AND) and
// bind parameters restricting form_submissions (subAlias) joined with
// public_forms (formAlias). Garden-limited grants match only forms belonging to
// their gardens with all_gardens=FALSE; submissions of all_gardens=TRUE forms
// are visible only to grants covering all gardens.
func (s *Store) reachFormSubmissionWhere(r Reach, formAlias, subAlias string) (string, []any) {
	if r.all {
		return "", nil
	}
	if len(r.clauses) == 0 {
		return "1=0", nil
	}
	allGardensCol := aliasCol(formAlias, "all_gardens")
	gardenCol := aliasCol(formAlias, "garden_id")
	localeCol := aliasCol(subAlias, "submission_locale")
	typeCol := aliasCol(subAlias, "type_id")
	var clauseSQL []string
	var args []any
	for _, c := range r.clauses {
		if c.empty() || c.ownerID != uuid.Nil {
			continue
		}
		if c.unrestricted() {
			return "", nil
		}
		var parts []string
		if !c.allGardens {
			parts = append(parts, allGardensCol+"=FALSE")
			if len(c.gardens) == 1 {
				parts = append(parts, gardenCol+"=?")
				args = append(args, s.id(c.gardens[0]))
			} else {
				parts = append(parts, gardenCol+" IN ("+placeholders(len(c.gardens))+")")
				for _, g := range c.gardens {
					args = append(args, s.id(g))
				}
			}
		}
		if !c.allLocales {
			if len(c.locales) == 1 {
				parts = append(parts, localeCol+"=?")
				args = append(args, c.locales[0])
			} else {
				parts = append(parts, localeCol+" IN ("+placeholders(len(c.locales))+")")
				for _, loc := range c.locales {
					args = append(args, loc)
				}
			}
		}
		if !c.allTypes {
			if len(c.types) == 1 {
				parts = append(parts, typeCol+"=?")
				args = append(args, s.id(c.types[0]))
			} else {
				parts = append(parts, typeCol+" IN ("+placeholders(len(c.types))+")")
				for _, t := range c.types {
					args = append(args, s.id(t))
				}
			}
		}
		if len(parts) == 0 {
			return "", nil
		}
		if len(parts) == 1 {
			clauseSQL = append(clauseSQL, parts[0])
		} else {
			clauseSQL = append(clauseSQL, "("+strings.Join(parts, " AND ")+")")
		}
	}
	if len(clauseSQL) == 0 {
		return "1=0", nil
	}
	if len(clauseSQL) == 1 {
		return clauseSQL[0], args
	}
	return "(" + strings.Join(clauseSQL, " OR ") + ")", args
}

// coversTarget reports whether r matches a specific (gardenID, locale, typeID).
func (r Reach) coversTarget(gardenID uuid.UUID, locale string, typeID uuid.UUID) bool {
	if r.all {
		return true
	}
	for _, c := range r.clauses {
		if !c.allGardens && (gardenID == uuid.Nil || !slices.Contains(c.gardens, gardenID)) {
			continue
		}
		if !c.allLocales && (locale == "" || !slices.Contains(c.locales, locale)) {
			continue
		}
		if !c.allTypes && (typeID == uuid.Nil || !slices.Contains(c.types, typeID)) {
			continue
		}
		return true
	}
	return false
}

// singleLocale reports whether r matches exactly one language (and has no
// garden, type, or owner restriction).
func (r Reach) singleLocale() (string, bool) {
	if !r.all && len(r.clauses) == 1 && !r.clauses[0].allLocales && len(r.clauses[0].locales) == 1 && r.clauses[0].ownerID == uuid.Nil {
		return r.clauses[0].locales[0], true
	}
	return "", false
}

// localeFilter returns (true, nil) when r covers all languages, or (false, sortedLocales)
// for the union of languages across r's clauses (used by locale-only resources such as forms).
func (r Reach) localeFilter() (bool, []string) {
	if r.all {
		return true, nil
	}
	var locales []string
	for _, c := range r.clauses {
		if c.empty() {
			continue
		}
		if c.allLocales {
			return true, nil
		}
		for _, loc := range c.locales {
			if !slices.Contains(locales, loc) {
				locales = append(locales, loc)
			}
		}
	}
	slices.Sort(locales)
	return false, locales
}

// GardenFilter returns (true, nil) when r covers all gardens, or (false, sortedGardens)
// for the union of gardens across r's clauses.
func (r Reach) GardenFilter() (bool, []uuid.UUID) {
	return r.gardenFilter()
}

func (r Reach) gardenFilter() (bool, []uuid.UUID) {
	if r.all {
		return true, nil
	}
	var gardens []uuid.UUID
	for _, c := range r.clauses {
		if c.empty() {
			continue
		}
		if c.allGardens {
			return true, nil
		}
		for _, id := range c.gardens {
			if !slices.Contains(gardens, id) {
				gardens = append(gardens, id)
			}
		}
	}
	slices.SortFunc(gardens, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return false, gardens
}

// where returns the SQL predicate (without leading AND) and bind parameters
// restricting alias.garden_id, alias.locale, alias.type_id, and alias.owner_id.
// Prefer s.reachWhere / s.reachWhereCols in Store queries so UUIDs encode
// cleanly as BINARY(16) on MySQL/MariaDB.
func (r Reach) where(alias string) (string, []any) {
	return r.whereWithID(func(u uuid.UUID) any { return u }, aliasCol(alias, "garden_id"), aliasCol(alias, "locale"), aliasCol(alias, "type_id"), aliasCol(alias, "owner_id"))
}

// notWhere returns the negated SQL predicate matching rows outside r.
func (r Reach) notWhere(alias string) (string, []any) {
	return r.notWhereWithID(func(u uuid.UUID) any { return u }, aliasCol(alias, "garden_id"), aliasCol(alias, "locale"), aliasCol(alias, "type_id"), aliasCol(alias, "owner_id"))
}

func aliasCol(alias, col string) string {
	if alias == "" {
		return col
	}
	return alias + "." + col
}

func (s *Store) reachWhere(r Reach, alias string) (string, []any) {
	return r.whereWithID(s.id, aliasCol(alias, "garden_id"), aliasCol(alias, "locale"), aliasCol(alias, "type_id"), aliasCol(alias, "owner_id"))
}

func (s *Store) reachWhereCols(r Reach, gardenCol, localeCol, typeCol, ownerCol string) (string, []any) {
	return r.whereWithID(s.id, gardenCol, localeCol, typeCol, ownerCol)
}

func (s *Store) reachNotWhereCols(r Reach, gardenCol, localeCol, typeCol, ownerCol string) (string, []any) {
	return r.notWhereWithID(s.id, gardenCol, localeCol, typeCol, ownerCol)
}

func (r Reach) whereWithID(encodeID func(uuid.UUID) any, gardenCol, localeCol, typeCol, ownerCol string) (string, []any) {
	if r.all {
		return "", nil
	}
	if len(r.clauses) == 0 {
		return "1=0", nil
	}
	var clauseSQL []string
	var args []any
	for _, c := range r.clauses {
		if c.empty() {
			continue
		}
		if c.unrestricted() {
			return "", nil
		}
		var parts []string
		if !c.allGardens && gardenCol != "" {
			if len(c.gardens) == 1 {
				parts = append(parts, gardenCol+"=?")
				args = append(args, encodeID(c.gardens[0]))
			} else {
				parts = append(parts, gardenCol+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(c.gardens)), ",")+")")
				for _, g := range c.gardens {
					args = append(args, encodeID(g))
				}
			}
		}
		if !c.allLocales && localeCol != "" {
			if len(c.locales) == 1 {
				parts = append(parts, localeCol+"=?")
				args = append(args, c.locales[0])
			} else {
				parts = append(parts, localeCol+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(c.locales)), ",")+")")
				for _, loc := range c.locales {
					args = append(args, loc)
				}
			}
		}
		if !c.allTypes && typeCol != "" {
			if len(c.types) == 1 {
				parts = append(parts, typeCol+"=?")
				args = append(args, encodeID(c.types[0]))
			} else {
				parts = append(parts, typeCol+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(c.types)), ",")+")")
				for _, t := range c.types {
					args = append(args, encodeID(t))
				}
			}
		}
		if c.ownerID != uuid.Nil {
			if ownerCol == "" {
				// Fail closed when an own-content clause cannot match owner_id.
				continue
			}
			parts = append(parts, ownerCol+"=?")
			args = append(args, encodeID(c.ownerID))
		}
		if len(parts) == 0 {
			return "", nil
		}
		if len(parts) == 1 {
			clauseSQL = append(clauseSQL, parts[0])
		} else {
			clauseSQL = append(clauseSQL, "("+strings.Join(parts, " AND ")+")")
		}
	}
	if len(clauseSQL) == 0 {
		return "1=0", nil
	}
	if len(clauseSQL) == 1 {
		return clauseSQL[0], args
	}
	return "(" + strings.Join(clauseSQL, " OR ") + ")", args
}

func (r Reach) notWhereWithID(encodeID func(uuid.UUID) any, gardenCol, localeCol, typeCol, ownerCol string) (string, []any) {
	if r.all {
		return "", nil
	}
	if len(r.clauses) == 0 {
		return "1=1", nil
	}
	// Special-case a single locale-only clause for identical SQL on legacy queries.
	if len(r.clauses) == 1 && r.clauses[0].allGardens && r.clauses[0].allTypes && r.clauses[0].ownerID == uuid.Nil && !r.clauses[0].allLocales && localeCol != "" {
		locs := r.clauses[0].locales
		if len(locs) == 1 {
			return localeCol + "<>?", []any{locs[0]}
		}
		args := make([]any, len(locs))
		for i, loc := range locs {
			args[i] = loc
		}
		return localeCol + " NOT IN (" + strings.TrimSuffix(strings.Repeat("?,", len(locs)), ",") + ")", args
	}
	pos, args := r.whereWithID(encodeID, gardenCol, localeCol, typeCol, ownerCol)
	if pos == "" {
		return "", nil
	}
	return "NOT (" + pos + ")", args
}

// Equal reports whether r and other represent the exact same reach.
func (r Reach) Equal(other Reach) bool {
	if r.all != other.all || len(r.clauses) != len(other.clauses) {
		return false
	}
	for i := range r.clauses {
		if !r.clauses[i].equal(other.clauses[i]) {
			return false
		}
	}
	return true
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

// effectiveReach combines the account's reach limit with the reader's optional
// locale filter.
func (s EditorialScope) effectiveReach() Reach {
	return s.Reach.Narrow(s.Locale)
}
