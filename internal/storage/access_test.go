package storage

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestAccessZeroValuesAllowNothing(t *testing.T) {
	var zero Access
	allCaps := append(CapabilityNames(), string(CapReadDraft), string(CapPreview))
	target := TargetFor(uuid.New(), "en", uuid.New(), uuid.New())
	for _, capName := range allCaps {
		c := Capability(capName)
		if zero.Item(c, target) || zero.Item(c, Target{}) || zero.Place(c, Place{}) || zero.Place(c, WholeSite) || zero.Site(c) || zero.Anywhere(c) || zero.AnyPlace(c) {
			t.Fatalf("zero Access allowed %q", capName)
		}
		if !zero.Reach(c).Empty() {
			t.Fatalf("zero Access returned non-empty Reach for %q", capName)
		}
	}
	if len(zero.Capabilities()) != 0 {
		t.Fatalf("zero Access capabilities = %v", zero.Capabilities())
	}
	if !zero.Equal(Access{}) {
		t.Fatal("zero Access not equal to zero Access")
	}
	var empty Reach
	if !empty.Empty() || !empty.Narrow("en").Empty() || !empty.Narrow("").Empty() {
		t.Fatal("zero Reach was not empty")
	}
	if sqlText, args := empty.where("i"); sqlText != "1=0" || len(args) != 0 {
		t.Fatalf("zero Reach SQL = %q %v, want 1=0", sqlText, args)
	}
}

// TestAccessAnswerTable verifies complete equivalence between the legacy
// UserGrant.Allows/AllowsPublication rules and the explicit Access questions
// across all built-in roles, four custom roles, unscoped and language-scoped
// grants, every capability, own/foreign languages, and agent scopes.
func TestAccessAnswerTable(t *testing.T) {
	mustBits := func(names ...string) RoleCapabilities {
		t.Helper()
		bits, err := parseRoleCapabilities(names)
		if err != nil {
			t.Fatal(err)
		}
		return bits
	}
	roleFixtures := []struct {
		name string
		role string
		caps RoleCapabilities
	}{
		{"admin", "admin", 0},
		{"editor", "editor", 0},
		{"publisher", "publisher", 0},
		{"translator", "translator", 0},
		{"custom-reviewer", "custom:reviewer", mustBits("publish")},
		{"custom-moderator", "custom:moderator", mustBits("discussion")},
		{"custom-designer", "custom:designer", mustBits("themes", "menus", "media")},
		{"custom-seo-forms", "custom:seo-forms", mustBits("seo", "forms", "analytics")},
	}
	agentScopes := []RoleCapabilities{
		0,
		capContent | capSEO,
		capPublish,
		capMedia | capMenus | capSettings,
	}
	// The smaller rights that each of these scopes carries.
	carried := map[RoleCapabilities]RoleCapabilities{
		capContent | capSEO: capView | capOwnContent | capComment,
		capPublish:          capView | capReview | capTrash | capComment,
	}
	capabilities := append(CapabilityNames(), string(CapReadDraft), string(CapPreview), "unknown")

	// Reference legacy evaluator matching pre-refactor UserGrant.Allows / AllowsPublication.
	legacyAllows := func(g UserGrant, scope RoleCapabilities, capName, locale string) bool {
		if g.Locale != "" && g.Locale != locale {
			return false
		}
		held := g.Held()
		if scope != 0 {
			held &= scope
		}
		return held.holds(capName)
	}

	checks := 0
	for _, rf := range roleFixtures {
		for _, grantLocale := range []string{"", "uk"} {
			for _, scope := range agentScopes {
				grant := UserGrant{Role: rf.role, Locale: grantLocale, Capabilities: rf.caps}
				acc := grant.Access().narrowCapabilities(scope)

				wantHeld := grant.Held()
				if scope != 0 {
					wantHeld &= scope | carried[scope]
				}
				if !slices.Equal(acc.Capabilities(), capabilityNames(wantHeld)) {
					t.Fatalf("capabilities mismatch for %+v scope=%d: got %v want %v", grant, scope, acc.Capabilities(), capabilityNames(wantHeld))
				}

				for _, capName := range capabilities {
					c := Capability(capName)
					// 1. Item checks (own locale, foreign locale, empty locale).
					for _, targetLocale := range []string{"uk", "en", ""} {
						want := legacyAllows(grant, scope, capName, targetLocale)
						got := acc.Item(c, TargetFor(uuid.New(), targetLocale, uuid.New(), uuid.New()))
						if got != want {
							t.Fatalf("Item(%q, %q) for %s locale=%q scope=%d: got %t want %t", capName, targetLocale, rf.name, grantLocale, scope, got, want)
						}
						checks++
					}
					// 2. Site check (equivalent to legacy Allows(cap, "")).
					wantSite := legacyAllows(grant, scope, capName, "")
					if got := acc.Site(c); got != wantSite {
						t.Fatalf("Site(%q) for %s locale=%q scope=%d: got %t want %t", capName, rf.name, grantLocale, scope, got, wantSite)
					}
					// 3. Place check: zero Place always fails closed; WholeSite matches Site.
					if acc.Place(c, Place{}) {
						t.Fatalf("Place(%q, zero Place) allowed for %s locale=%q scope=%d", capName, rf.name, grantLocale, scope)
					}
					if got := acc.Place(c, WholeSite); got != wantSite {
						t.Fatalf("Place(%q, WholeSite) for %s locale=%q scope=%d: got %t want %t", capName, rf.name, grantLocale, scope, got, wantSite)
					}
					// 4. Anywhere check (equivalent to legacy Allows(cap, grant.Locale)).
					wantAny := legacyAllows(grant, scope, capName, grant.Locale)
					if got := acc.Anywhere(c); got != wantAny {
						t.Fatalf("Anywhere(%q) for %s locale=%q scope=%d: got %t want %t", capName, rf.name, grantLocale, scope, got, wantAny)
					}
					// 5. Reach check matches Item across locales.
					reach := acc.Reach(c)
					if reach.Empty() == wantAny {
						t.Fatalf("Reach(%q).Empty()=%t disagrees with Anywhere=%t for %s locale=%q", capName, reach.Empty(), wantAny, rf.name, grantLocale)
					}
					for _, loc := range []string{"uk", "en"} {
						wantLoc := legacyAllows(grant, scope, capName, loc)
						if got := reach.covers(loc); got != wantLoc {
							t.Fatalf("Reach(%q).covers(%q)=%t want %t for %s locale=%q", capName, loc, got, wantLoc, rf.name, grantLocale)
						}
					}
					checks += 5
				}
			}
		}
	}
	if checks < 4000 {
		t.Fatalf("expected thorough answer table coverage, ran %d checks", checks)
	}
}

func TestReachSQLParityAcrossEngines(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		store := &Store{engine: engine}
		// Unlimited reach produces no extra SQL condition.
		if clause, args := EverythingReach().where("i"); clause != "" || len(args) != 0 {
			t.Fatalf("[%s] unlimited reach SQL = %q %v", engine, clause, args)
		}
		// Single-locale reach produces the exact same bound predicate as before.
		clause, args := LocaleReach("uk").where("i")
		bound := store.bind("SELECT 1 FROM content_items i WHERE i.site_id=? AND " + clause)
		want := "SELECT 1 FROM content_items i WHERE i.site_id=? AND i.locale=?"
		if engine == PostgreSQL {
			want = "SELECT 1 FROM content_items i WHERE i.site_id=$1 AND i.locale=$2"
		}
		if bound != want || len(args) != 1 || args[0] != "uk" {
			t.Fatalf("[%s] single-locale SQL = %q (%v), want %q", engine, bound, args, want)
		}
		// Narrowing unlimited by reader filter emits single locale; mismatching yields Empty.
		if narrowed := EverythingReach().Narrow("en"); narrowed.Empty() || !narrowed.covers("en") || narrowed.covers("uk") {
			t.Fatalf("[%s] unlimited.Narrow(en) failed: %+v", engine, narrowed)
		}
		if mismatch := LocaleReach("uk").Narrow("en"); !mismatch.Empty() {
			t.Fatalf("[%s] uk.Narrow(en) should be empty: %+v", engine, mismatch)
		}
		if same := LocaleReach("uk").Narrow("uk"); same.Empty() || !same.covers("uk") {
			t.Fatalf("[%s] uk.Narrow(uk) failed: %+v", engine, same)
		}
		if unchanged := LocaleReach("uk").Narrow(""); unchanged.Empty() || !unchanged.covers("uk") {
			t.Fatalf("[%s] uk.Narrow('') failed: %+v", engine, unchanged)
		}
		if union := LocaleReach("uk").Union(LocaleReach("en")); !union.Equal(LocaleReach("en").Union(LocaleReach("uk"))) {
			t.Fatalf("[%s] Reach.Union should be order-independent", engine)
		}
	}
	// EditorialScope with zero Reach fails closed even when Locale is set.
	if !(EditorialScope{SiteID: uuid.New(), Locale: "en"}).effectiveReach().Empty() {
		t.Fatal("zero Reach in EditorialScope must fail closed")
	}
	// Reader Locale narrows Reach and cannot widen a restricted Reach.
	if r := (EditorialScope{SiteID: uuid.New(), Reach: EverythingReach(), Locale: "uk"}).effectiveReach(); !r.Equal(LocaleReach("uk")) {
		t.Fatalf("EverythingReach + Locale=uk: got %+v", r)
	}
	if r := (EditorialScope{SiteID: uuid.New(), Reach: LocaleReach("en"), Locale: "uk"}).effectiveReach(); !r.Empty() {
		t.Fatalf("LocaleReach(en) + Locale=uk must be empty, got %+v", r)
	}
}
