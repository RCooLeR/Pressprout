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

func TestSiteOptionPagesContract(t *testing.T) {
	ctx, first, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	site, foreign := uuid.New(), uuid.New()
	newOperator := func(name string, bootstrap bool) (uuid.UUID, [32]byte) {
		t.Helper()
		id, err := first.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: "admin"}, bootstrap)
		must(err)
		digest := sha256.Sum256([]byte(name))
		must(first.CreateUserSession(ctx, site, id, 1, digest, time.Now().Add(time.Hour)))
		return id, digest
	}
	operator, session := newOperator("options-operator", true)
	second, secondSession := newOperator("options-second", false)
	field, child, count := uuid.New(), uuid.New(), uuid.New()
	def := OptionPageDefinition{OptionPageSummary: OptionPageSummary{Key: "settings", Title: "Design settings"},
		Fields: []FieldDefinition{
			{ID: field, Key: "panels", Kind: "container", Layout: "repeater"},
			{ID: child, ParentID: field, Key: "caption", Kind: "text", Required: true},
			{ID: count, Key: "count", Kind: "integer"},
		}}
	def, err = first.DefineOptionPage(ctx, site, 0, def)
	must(err)
	if def.Version != 1 {
		t.Fatal("new page did not start at version one")
	}
	_, err = peer.DefineOptionPage(ctx, site, 0, def)
	wantErr(err, ErrConflict)
	_, err = peer.DefineOptionPage(ctx, foreign, 0, OptionPageDefinition{
		OptionPageSummary: OptionPageSummary{Key: def.Key, Title: "Other site"},
	})
	must(err)
	foreignEdition, err := peer.OptionEdition(ctx, foreign, def.Key, "uk")
	must(err)
	if foreignEdition.Version != 0 || foreignEdition.Page.Title != "Other site" || len(foreignEdition.Page.Fields) != 0 {
		t.Fatal("foreign tenant did not receive its own definition")
	}
	absent, err := peer.OptionEdition(ctx, site, def.Key, "en-us")
	must(err)
	if absent.Locale != "en-US" || absent.Version != 0 || absent.Values == nil || len(absent.Values) != 0 {
		t.Fatal("an absent locale did not return an editable empty edition")
	}
	row, identity, caption, countID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout, english, ukrainian := "repeater", "Panel", "Довга назва"
	large := int64(9007199254740997)
	values := func(title string) []FieldValue {
		return []FieldValue{
			{ID: row, FieldID: field, RowID: &identity, State: "container", Kind: "container", Layout: &layout},
			{ID: caption, FieldID: child, ParentID: &row, State: "scalar", Kind: "text", Text: &title},
			{ID: countID, FieldID: count, Ordinal: 1, State: "scalar", Kind: "integer", Integer: &large},
		}
	}
	en, err := first.SaveOptionEdition(ctx, site, operator, session, def.Key, "en", 0, 1, values(english))
	must(err)
	uk, err := peer.SaveOptionEdition(ctx, site, second, secondSession, def.Key, "uk", 0, 1, values(ukrainian))
	must(err)
	_, err = peer.SaveOptionEdition(ctx, foreign, second, secondSession, def.Key, "en", 0, 1, nil)
	wantErr(err, ErrForbidden)
	_, err = first.SaveOptionEdition(ctx, site, operator, session, def.Key, "uk", 0, 1, values(english))
	wantErr(err, ErrConflict)
	_, err = first.SaveOptionEdition(ctx, site, operator, session, def.Key, "en", 1, 1, values(english)[1:])
	wantErr(err, ErrInvalid)

	next := def
	next.Fields = append([]FieldDefinition{}, def.Fields...)
	next.Fields[1].Key = "renamed-caption"
	next, err = first.DefineOptionPage(ctx, site, 1, next)
	must(err)
	if next.Version != 2 {
		t.Fatal("renamed definition did not advance its version")
	}
	for _, original := range []OptionPageEdition{en, uk} {
		got, err := peer.OptionEdition(ctx, site, def.Key, original.Locale)
		must(err)
		if !reflect.DeepEqual(got.Values, original.Values) || got.Version != original.Version || got.Page.Version != 2 {
			t.Fatalf("field or row identity changed after compatible update in %s", original.Locale)
		}
	}
	_, err = peer.SaveOptionEdition(ctx, site, operator, session, def.Key, "en", 1, 1, values(english))
	wantErr(err, ErrConflict)
	_, err = first.DefineOptionPage(ctx, site, 2, next)
	must(err)
	bad := next
	bad.Fields = append([]FieldDefinition{}, next.Fields...)
	bad.Fields[1].MaxLength = 5
	_, err = first.DefineOptionPage(ctx, site, 2, bad)
	wantErr(err, ErrConflict)
	if !strings.Contains(err.Error(), `"uk"`) {
		t.Fatal("incompatible edition was not identified")
	}
	unchanged, err := peer.OptionEdition(ctx, site, def.Key, "uk")
	must(err)
	if unchanged.Page.Version != 2 || !reflect.DeepEqual(unchanged.Values, uk.Values) {
		t.Fatal("incompatible definition changed retained rows")
	}

	race, err := first.DefineOptionPage(ctx, site, 0, OptionPageDefinition{
		OptionPageSummary: OptionPageSummary{Key: "race", Title: "Competing writes"},
	})
	must(err)
	race.Fields = []FieldDefinition{{ID: uuid.New(), Key: "required", Kind: "text", Required: true}}
	start, outcomes := make(chan struct{}), make(chan error, 2)
	go func() {
		<-start
		_, err := peer.SaveOptionEdition(ctx, site, second, secondSession, race.Key, "en", 0, 1, nil)
		outcomes <- err
	}()
	go func() {
		<-start
		_, err := first.DefineOptionPage(ctx, site, 1, race)
		outcomes <- err
	}()
	close(start)
	a, b := <-outcomes, <-outcomes
	if !(a == nil && errors.Is(b, ErrConflict) || b == nil && errors.Is(a, ErrConflict)) {
		t.Fatalf("definition and edition race returned %v and %v", a, b)
	}
	pages, err := peer.ListOptionPages(ctx, site, "race", 1)
	must(err)
	if len(pages) != 1 || pages[0] != next.OptionPageSummary {
		t.Fatalf("unexpected site pagination: %+v", pages)
	}
	must(first.ChangeSiteUserGrant(ctx, site, "options-second", UserGrant{Role: "editor"}))
	_, err = peer.SaveOptionEdition(ctx, site, second, secondSession, def.Key, "uk", 1, 2, values(ukrainian))
	wantErr(err, ErrForbidden)
	must(first.RevokeUserSession(ctx, site, session))
	_, err = peer.SaveOptionEdition(ctx, site, operator, session, def.Key, "uk", 1, 2, values(ukrainian))
	wantErr(err, ErrForbidden)
	must(first.VerifySiteOptionPages(ctx))
	var saved []byte
	must(first.db.QueryRowContext(ctx, first.bind(`SELECT fields FROM site_option_editions WHERE site_id=? AND page_key=? AND locale=?`),
		first.id(site), def.Key, "en").Scan(&saved))
	replaceDocument := func(document string) {
		t.Helper()
		_, err := first.db.ExecContext(ctx, first.bind(`UPDATE site_option_editions SET fields=? WHERE site_id=? AND page_key=? AND locale=?`),
			document, first.id(site), def.Key, "en")
		must(err)
	}
	replaceDocument("{}")
	wantErr(first.VerifySiteOptionPages(ctx), ErrInvalid)
	replaceDocument(string(saved))
	must(first.VerifySiteOptionPages(ctx))

	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	// Check the exact native guards without leaving the migration journal dirty.
	for _, version := range []uint{201, 200} {
		down, _, err := source.ReadDown(version)
		must(err)
		err = driver.Run(down)
		must(down.Close())
		if err == nil || !strings.Contains(err.Error(), "retained site option pages or editions") {
			t.Fatalf("migration %d did not guard retained site options: %v", version, err)
		}
	}
	must(first.CheckSchema(ctx))
	must(first.VerifySiteOptionPages(ctx))
	t.Log("site and locale scope, schema and value races, role loss, retained JSON and guarded downgrades passed")
}

func TestOptionPageUnsupportedFieldPolicies(t *testing.T) {
	for _, field := range []FieldDefinition{
		{Kind: "reference"},
		{Kind: "reference", ReferenceEditor: "image"},
		{Kind: "text", TranslationPolicy: TranslationShared},
		{Kind: "text", TranslationPolicy: TranslationCopyOnce},
		{Kind: "text", TranslationPolicy: TranslationExcluded},
		{Kind: "text", EditRoles: "admin", HideWhenRestricted: true},
		{Kind: "text", Public: true},
		{Kind: "text", Filterable: true},
	} {
		field.ID, field.Key = uuid.New(), "fixture"
		if _, err := encodePrivateFieldDefinition([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsupported field policy accepted: %+v, %v", field, err)
		}
	}
}
