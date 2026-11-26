package storage

import (
	"crypto/sha256"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTaxonomyFieldsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	site, otherSite, host := uuid.New(), uuid.New(), uuid.New()
	operator := func(name string, bootstrap bool) (uuid.UUID, [32]byte) {
		t.Helper()
		user, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: "admin"}, bootstrap)
		must(err)
		session := sha256.Sum256([]byte(name))
		must(store.CreateUserSession(ctx, site, user, 1, session, time.Now().Add(time.Hour)))
		return user, session
	}
	alice, aliceSession := operator("taxonomy-alice", true)
	bob, bobSession := operator("taxonomy-bob", false)
	term := func(site uuid.UUID, id uuid.UUID, kind, locale, slug string) TaxonomyTerm {
		t.Helper()
		result, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: id, Kind: kind, Locale: locale, Label: slug, Slug: slug})
		must(err)
		return result
	}
	category := term(site, uuid.Nil, "category", "en", "local-category")
	term(site, category.ID, "category", "uk", "категорія")
	tag := term(site, uuid.Nil, "tag", "en", "local-tag")
	foreign := term(otherSite, uuid.Nil, "category", "en", "foreign-category")
	other := term(site, uuid.Nil, "category", "en", "other-category")
	// The preexisting terms survive an empty rollback and incremental upgrade.
	migrateUpgradeFixture(t, ctx, engine, dsn, 207)
	must(Migrate(ctx, engine, dsn))

	textID, countID := uuid.New(), uuid.New()
	def := TaxonomyFieldGroupDefinition{
		TaxonomyFieldGroupSummary: TaxonomyFieldGroupSummary{Key: "private-notes", Title: "Private notes"},
		Fields: []FieldDefinition{
			{ID: textID, Key: "caption", Kind: "text", Required: true},
			{ID: countID, Key: "count", Kind: "integer"},
		},
	}
	original := def
	def, err = store.DefineTaxonomyFieldGroup(ctx, site, "category", 0, def)
	must(err)
	if def.Kind != "category" || def.Version != 1 {
		t.Fatalf("unexpected initial group: %+v", def)
	}
	_, err = store.DefineTaxonomyFieldGroup(ctx, site, "category", 0, def)
	want(err, ErrConflict)
	_, err = store.DefineTaxonomyFieldGroup(ctx, site, "tag", 0, original)
	must(err)
	_, err = store.DefineTaxonomyFieldGroup(ctx, otherSite, "category", 0, original)
	must(err)
	_, err = store.DefineTaxonomyFieldGroup(ctx, site, "custom", 0, original)
	want(err, ErrInvalid)
	checkGroup := func(kind string, id uuid.UUID, locale string, expected error) {
		t.Helper()
		_, err := peer.TaxonomyFieldEdition(ctx, site, kind, id, def.Key, locale)
		want(err, expected)
	}
	checkGroup("tag", category.ID, "en", ErrNotFound)
	checkGroup("category", tag.ID, "en", ErrNotFound)
	checkGroup("category", foreign.ID, "en", ErrNotFound)
	checkGroup("category", category.ID, "en-GB", ErrNotFound)
	absent, err := peer.TaxonomyFieldEdition(ctx, site, "category", category.ID, def.Key, "en")
	must(err)
	if absent.Group.Version != 1 || absent.Version != 0 || absent.Values == nil || len(absent.Values) != 0 {
		t.Fatalf("first edition did not use an empty version zero: %+v", absent)
	}
	valueID, numberID := uuid.New(), uuid.New()
	large := int64(9007199254740997)
	values := func(caption string) []FieldValue {
		return []FieldValue{
			{ID: valueID, FieldID: textID, State: "scalar", Kind: "text", Text: &caption},
			{ID: numberID, FieldID: countID, State: "scalar", Kind: "integer", Ordinal: 1, Integer: &large},
		}
	}
	english, err := store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", category.ID, def.Key, "en", 0, 1, values("Internal English value"))
	must(err)
	ukrainian, err := peer.SaveTaxonomyFieldEdition(ctx, site, bob, bobSession, "category", category.ID, def.Key, "uk", 0, 1, values("Внутрішнє значення"))
	must(err)
	_, err = store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", foreign.ID, def.Key, "en", 0, 1, values("Foreign"))
	want(err, ErrNotFound)
	_, err = store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "tag", category.ID, def.Key, "en", 0, 1, values("Wrong kind"))
	want(err, ErrNotFound)
	_, err = store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", category.ID, def.Key, "de", 0, 1, values("Missing locale"))
	want(err, ErrNotFound)
	_, err = store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", category.ID, def.Key, "en", 0, 1, values("Stale value"))
	want(err, ErrConflict)
	publicTerm, _, err := store.PublicTaxonomy(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 1}, "category", category.Slug)
	must(err)
	if publicTerm != category {
		t.Fatalf("private fields changed the public taxonomy response: %+v", publicTerm)
	}
	term(site, category.ID, "category", "en", "renamed-category")
	next := def
	next.Fields = append([]FieldDefinition{}, def.Fields...)
	next.Fields[0].Key = "renamed-caption"
	next, err = store.DefineTaxonomyFieldGroup(ctx, site, "category", 1, next)
	must(err)
	for _, edition := range []TaxonomyFieldEdition{english, ukrainian} {
		retained, err := peer.TaxonomyFieldEdition(ctx, site, "category", category.ID, def.Key, edition.Locale)
		must(err)
		if retained.Group.Version != 2 || retained.Version != edition.Version || !reflect.DeepEqual(retained.Values, edition.Values) {
			t.Fatalf("compatible renames changed the saved edition for %s", edition.Locale)
		}
	}
	destructive := next
	destructive.Fields = next.Fields[1:]
	_, err = store.DefineTaxonomyFieldGroup(ctx, site, "category", 2, destructive)
	want(err, ErrConflict)
	_, err = store.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", category.ID, def.Key, "en", 1, 1, values("Stale schema"))
	want(err, ErrConflict)

	race, err := store.DefineTaxonomyFieldGroup(ctx, site, "category", 0, TaxonomyFieldGroupDefinition{
		TaxonomyFieldGroupSummary: TaxonomyFieldGroupSummary{Key: "race", Title: "Concurrent operations"},
	})
	must(err)
	race.Fields = []FieldDefinition{{ID: uuid.New(), Key: "required", Kind: "text", Required: true}}
	start, outcomes := make(chan struct{}), make(chan error, 2)
	go func() {
		<-start
		_, err := peer.SaveTaxonomyFieldEdition(ctx, site, bob, bobSession, "category", other.ID, race.Key, "en", 0, 1, nil)
		outcomes <- err
	}()
	go func() {
		<-start
		_, err := store.DefineTaxonomyFieldGroup(ctx, site, "category", 1, race)
		outcomes <- err
	}()
	close(start)
	first, second := <-outcomes, <-outcomes
	if !(first == nil && errors.Is(second, ErrConflict) || second == nil && errors.Is(first, ErrConflict)) {
		t.Fatalf("schema and term save race returned %v and %v", first, second)
	}
	groups, err := peer.ListTaxonomyFieldGroups(ctx, site, "category", "", 1)
	must(err)
	if len(groups) != 1 || groups[0] != next.TaxonomyFieldGroupSummary {
		t.Fatalf("unexpected first group page: %+v", groups)
	}
	groups, err = peer.ListTaxonomyFieldGroups(ctx, site, "category", def.Key, 101)
	must(err)
	if len(groups) != 1 || groups[0].Key != race.Key {
		t.Fatalf("unexpected keyset continuation: %+v", groups)
	}
	must(store.ChangeSiteUserGrant(ctx, site, "taxonomy-bob", UserGrant{Role: "editor"}))
	_, err = peer.SaveTaxonomyFieldEdition(ctx, site, bob, bobSession, "category", category.ID, def.Key, "en", 1, 2, values("Lost capability"))
	want(err, ErrForbidden)
	must(store.RevokeUserSession(ctx, site, aliceSession))
	_, err = peer.SaveTaxonomyFieldEdition(ctx, site, alice, aliceSession, "category", category.ID, def.Key, "en", 1, 2, values("Revoked session"))
	want(err, ErrForbidden)
	must(store.VerifyTaxonomyFields(ctx))
	verifyTaxonomyFieldsRecoveryGuards(t, store, engine, dsn, site, category, def.Key)
}

func verifyTaxonomyFieldsRecoveryGuards(t *testing.T, store *Store, engine Engine, dsn string, site uuid.UUID, term TaxonomyTerm, key string) {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	args := []any{store.id(site), term.Kind, key, store.id(term.ID), term.Locale}
	const predicate = ` WHERE site_id=? AND kind=? AND group_key=? AND term_id=? AND locale=?`
	var saved []byte
	must(store.db.QueryRowContext(ctx, store.bind("SELECT fields FROM taxonomy_field_editions"+predicate), args...).Scan(&saved))
	replace := func(fields string) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE taxonomy_field_editions SET fields=?"+predicate),
			append([]any{fields}, args...)...)
		must(err)
	}
	replace("{}")
	if err := store.VerifyTaxonomyFields(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restore verifier accepted invalid typed values: %v", err)
	}
	replace(string(saved))
	must(store.VerifyTaxonomyFields(ctx))
	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	for _, version := range []uint{209, 208} {
		down, _, err := source.ReadDown(version)
		must(err)
		blocked := driver.Run(down)
		must(down.Close())
		if blocked == nil || !strings.Contains(blocked.Error(), "retained taxonomy fields") {
			t.Fatalf("migration %d accepted loss of retained taxonomy fields: %v", version, blocked)
		}
	}
	must(store.CheckSchema(ctx))
}
