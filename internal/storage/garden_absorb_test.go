package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestAbsorbedPath(t *testing.T) {
	parent := LanguageLayout{Default: "en", Locales: []string{"en", "ja", "zh-Hans"}, Codes: map[string]string{"zh-Hans": "zh"}}
	same := LanguageLayout{Default: "en", Locales: []string{"en", "ja", "zh-Hans"}, Codes: map[string]string{"zh-Hans": "zh"}}
	japanese := LanguageLayout{Default: "ja", Locales: []string{"ja", "en"}}
	former := LanguageLayout{Default: "en", Locales: []string{"en", "zh-Hans"}, Codes: map[string]string{"zh-Hans": "cn"}, FormerCodes: map[string][]string{"zh-Hans": {"zh"}}}
	for _, test := range []struct {
		path   string
		garden LanguageLayout
		want   string
	}{
		{"/products", same, "/"},
		{"/products/pump/old", same, "/pump/old"},
		{"/ja/products", same, "/ja"},
		{"/ja/products/pump", same, "/ja/pump"},
		{"/zh-Hans/products/pump", same, "/zh-Hans/pump"},
		// The garden starts with Japanese, so its addresses have no code there.
		{"/ja/products/pump", japanese, "/pump"},
		{"/zh-Hans/products/pump", former, "/zh-Hans/pump"},
		// Refused: the rest reads as another language, the garden lacks the
		// language, or it writes the language differently in addresses.
		{"/products/ja/pump", same, ""},
		{"/zh-Hans/products/pump", japanese, ""},
		{"/zh-Hans/products/pump", LanguageLayout{Default: "en", Locales: []string{"en", "zh-Hans"}}, ""},
	} {
		got, ok := absorbedPath(test.path, "products", parent, test.garden)
		if got != test.want || ok != (test.want != "") {
			t.Errorf("%s in a garden of %s: %q %v, want %q", test.path, test.garden.Default, got, ok, test.want)
		}
	}
}

func TestAddressInUseError(t *testing.T) {
	conflicts := &AddressInUseError{Address: "/products"}
	for i := range 250 {
		conflicts.add("page /products/a-page-with-a-long-name-%d", i)
	}
	if len(conflicts.Conflicts) != maxAddressConflicts || conflicts.Total != 250 || !errors.Is(conflicts, ErrConflict) {
		t.Fatalf("%d of %d", len(conflicts.Conflicts), conflicts.Total)
	}
	reason := RefusalReason(fmt.Errorf("%w", conflicts))
	if !strings.HasPrefix(reason, "address /products is in use. Move or remove first: page /products/a-page-with-a-long-name-0; ") || !strings.Contains(reason, " more") {
		t.Fatalf("reason: %q", reason)
	}
	single := &AddressInUseError{Address: "/x"}
	single.add("page /%s", strings.Repeat("x", 500))
	if !strings.HasSuffix(single.Error(), "xxx") {
		t.Fatal("a single long address is not named")
	}
}

// TestGardenRedirectDowngradeContract keeps the columns while a rule or its
// history leads into another garden. Without them the rule would lead to an
// address of its own garden.
func TestGardenRedirectDowngradeContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := store.InstallSite(ctx, "garden-redirect-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	actor, err := store.CreateSiteUser(ctx, installed.SiteID, "garden-redirect-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	garden, err := store.CreateGarden(ctx, CreateGardenInput{SiteID: installed.SiteID, ActorID: actor, Key: "north", Name: "North", Address: "north", AllTypes: true})
	must(err)
	_, err = store.SetExternalRedirect(ctx, installed.SiteID, installed.HostID, uuid.Nil, 0, ExternalRedirect{Source: "/old", Target: "/new", TargetGardenID: &garden.GardenID, Status: 301})
	must(err)
	refused := func(from, to int, words string) {
		t.Helper()
		if err := runDownRange(ctx, engine, dsn, from, to); err == nil || !strings.Contains(err.Error(), words) {
			t.Fatalf("downgrade %d to %d: %v", from, to, err)
		}
	}
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 485))
	refused(485, 484, "history of redirect rules into other gardens")
	_, err = store.db.ExecContext(ctx, "UPDATE external_redirect_audit SET target_garden_id=NULL")
	must(err)
	must(runDownRange(ctx, engine, dsn, 485, 484))
	refused(484, 483, "replace redirect rules into other gardens")
	_, err = store.db.ExecContext(ctx, "UPDATE external_redirects SET target_garden_id=NULL")
	must(err)
	must(runDownRange(ctx, engine, dsn, 484, 483))
	must(Migrate(ctx, engine, dsn))
}
