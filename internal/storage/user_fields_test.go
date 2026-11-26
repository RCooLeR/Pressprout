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

func TestUserFieldsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	peer, err := Open(ctx, engine, dsn)
	check(err)
	defer peer.Close()
	site, foreign := uuid.New(), uuid.New()
	account := func(site uuid.UUID, name, role string, bootstrap bool) (uuid.UUID, [32]byte) {
		t.Helper()
		user, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role}, bootstrap)
		check(err)
		digest := sha256.Sum256([]byte(name))
		check(store.CreateUserSession(ctx, site, user, 1, digest, time.Now().Add(time.Hour)))
		return user, digest
	}
	operator, operatorSession := account(site, "fields-admin", "admin", true)
	second, secondSession := account(site, "fields-second", "admin", false)
	subject, subjectSession := account(site, "fields-member", "editor", false)
	other, otherSession := account(site, "fields-other", "editor", false)
	outsider, foreignSession := account(foreign, "fields-foreigner", "admin", true)
	migrateUpgradeFixture(t, ctx, engine, dsn, 209)
	check(Migrate(ctx, engine, dsn))

	parent, count := uuid.New(), uuid.New()
	const key = "profile-details"
	def, err := store.DefineUserFieldGroup(ctx, site, 0, UserFieldGroupDefinition{
		UserFieldGroupSummary: UserFieldGroupSummary{Key: key, Title: "Profile details"},
		Fields: []FieldDefinition{
			{ID: parent, Key: "locations", Kind: "container", Layout: "repeater"},
			{ID: count, ParentID: parent, Key: "record-number", Kind: "integer", Required: true},
		},
	})
	check(err)
	if def.Version != 1 {
		t.Fatalf("new schema used version %d", def.Version)
	}
	_, err = store.DefineUserFieldGroup(ctx, site, 0, def)
	wantErr(err, ErrConflict)
	_, err = store.DefineUserFieldGroup(ctx, foreign, 0, def)
	check(err)
	empty, err := peer.UserFieldEdition(ctx, site, subject, key)
	check(err)
	if empty.Version != 0 || empty.Values == nil || len(empty.Values) != 0 {
		t.Fatalf("new account edition not empty: %+v", empty)
	}
	_, err = peer.UserFieldEdition(ctx, site, outsider, key)
	wantErr(err, ErrNotFound)
	row, rowIdentity, number := uuid.New(), uuid.New(), uuid.New()
	layout, large := "repeater", int64(9007199254740997)
	values := []FieldValue{
		{ID: row, FieldID: parent, RowID: &rowIdentity, State: "container", Kind: "container", Layout: &layout},
		{ID: number, FieldID: count, ParentID: &row, State: "scalar", Kind: "integer", Integer: &large},
	}
	_, err = store.SaveUserFieldEdition(ctx, site, subject, subjectSession, subject, key, 0, 1, values)
	wantErr(err, ErrForbidden)
	_, err = store.SaveUserFieldEdition(ctx, site, operator, operatorSession, outsider, key, 0, 1, values)
	wantErr(err, ErrNotFound)
	saved, err := store.SaveUserFieldEdition(ctx, site, operator, operatorSession, subject, key, 0, 1, values)
	check(err)
	if saved.Version != 1 {
		t.Fatalf("first value write used version %d", saved.Version)
	}
	_, err = peer.AccountFieldEdition(ctx, site, otherSession, key)
	wantErr(err, ErrNotFound)
	_, err = peer.AccountFieldEdition(ctx, site, foreignSession, key)
	wantErr(err, ErrNotFound)
	_, err = peer.AccountFieldEdition(ctx, foreign, subjectSession, key)
	wantErr(err, ErrNotFound)
	emptyList, err := peer.ListAccountFieldGroups(ctx, site, otherSession, "", 101)
	check(err)
	if emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("an account without values returned %+v", emptyList)
	}
	visible, err := peer.ListAccountFieldGroups(ctx, site, subjectSession, "", 1)
	check(err)
	if len(visible) != 1 || visible[0] != def.UserFieldGroupSummary {
		t.Fatalf("own export list does not identify the saved group: %+v", visible)
	}
	visible, err = peer.ListAccountFieldGroups(ctx, site, subjectSession, key, 1)
	check(err)
	if visible == nil || len(visible) != 0 {
		t.Fatalf("export continued past its own values: %+v", visible)
	}
	rename := def
	rename.Fields = append([]FieldDefinition{}, def.Fields...)
	rename.Fields[1].Key = "renamed-number"
	renamed, err := store.DefineUserFieldGroup(ctx, site, 1, rename)
	check(err)
	exported, err := peer.AccountFieldEdition(ctx, site, subjectSession, key)
	check(err)
	if !reflect.DeepEqual(exported.Values, saved.Values) || exported.Group.Version != 2 ||
		exported.Version != 1 || exported.UserID != subject || exported.Group.Fields[1].ID != count {
		t.Fatal("compatible rename changed IDs, versions or an exact integer")
	}
	_, err = store.SaveUserFieldEdition(ctx, site, operator, operatorSession, subject, key, 1, 1, values)
	wantErr(err, ErrConflict)
	destructive := renamed
	destructive.Fields = []FieldDefinition{}
	_, err = store.DefineUserFieldGroup(ctx, site, 2, destructive)
	wantErr(err, ErrConflict)

	raceKey, err := store.DefineUserFieldGroup(ctx, site, 0, UserFieldGroupDefinition{
		UserFieldGroupSummary: UserFieldGroupSummary{Key: "schema-race", Title: "Schema race"},
	})
	check(err)
	raceKey.Fields = []FieldDefinition{{ID: uuid.New(), Key: "required", Kind: "text", Required: true}}
	start, results := make(chan struct{}), make(chan error, 2)
	go func() {
		<-start
		_, err := peer.SaveUserFieldEdition(ctx, site, second, secondSession, other, raceKey.Key, 0, 1, nil)
		results <- err
	}()
	go func() {
		<-start
		_, err := store.DefineUserFieldGroup(ctx, site, 1, raceKey)
		results <- err
	}()
	close(start)
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrConflict) || b == nil && errors.Is(a, ErrConflict)) {
		t.Fatalf("schema update racing with first save returned %v and %v", a, b)
	}
	page, err := peer.ListUserFieldGroups(ctx, site, key, 1)
	check(err)
	if len(page) != 1 || page[0].Key != raceKey.Key {
		t.Fatalf("definition keyset continued to %+v", page)
	}
	check(store.ChangeSiteUserGrant(ctx, site, "fields-second", UserGrant{Role: "editor"}))
	_, err = peer.SaveUserFieldEdition(ctx, site, second, secondSession, subject, key, 1, 2, values)
	wantErr(err, ErrForbidden)
	check(store.RevokeUserSession(ctx, site, otherSession))
	_, err = peer.ListAccountFieldGroups(ctx, site, otherSession, "", 1)
	wantErr(err, ErrNotFound)

	eraseStart, erased, wrote := make(chan struct{}), make(chan error, 1), make(chan error, 1)
	go func() {
		<-eraseStart
		_, err := store.EraseSiteAccount(ctx, site, subject)
		erased <- err
	}()
	go func() {
		<-eraseStart
		_, err := peer.SaveUserFieldEdition(ctx, site, operator, operatorSession, subject, key, 1, 2, values)
		wrote <- err
	}()
	close(eraseStart)
	check(<-erased)
	if err := <-wrote; err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatalf("erasure/write ordering returned %v", err)
	}
	_, err = store.UserFieldEdition(ctx, site, subject, key)
	wantErr(err, ErrNotFound)
	_, err = peer.AccountFieldEdition(ctx, site, subjectSession, key)
	wantErr(err, ErrNotFound)
	var retained int
	check(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM user_field_editions WHERE site_id=? AND user_id=?`),
		store.id(site), store.id(subject)).Scan(&retained))
	if retained != 0 {
		t.Fatal("erasure left user edition rows")
	}
	_, err = store.SaveUserFieldEdition(ctx, site, operator, operatorSession, other, key, 0, 2, values)
	check(err)
	check(store.VerifyUserFields(ctx))
	verifyUserFieldsRecoveryGuards(t, store, engine, dsn, site, subject, other, key)
}

func verifyUserFieldsRecoveryGuards(t *testing.T, store *Store, engine Engine, dsn string, site, erased, live uuid.UUID, key string) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	siteID, liveID, erasedID := store.id(site), store.id(live), store.id(erased)
	var saved []byte
	const where = ` WHERE site_id=? AND user_id=? AND group_key=?`
	check(store.db.QueryRowContext(ctx, store.bind(`SELECT fields FROM user_field_editions`+where), siteID, liveID, key).Scan(&saved))
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	exec(`UPDATE user_field_editions SET fields=?`+where, "{}", siteID, liveID, key)
	if err := store.VerifyUserFields(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restore verifier accepted malformed values: %v", err)
	}
	exec(`UPDATE user_field_editions SET fields=?`+where, string(saved), siteID, liveID, key)
	exec(`INSERT INTO user_field_editions(site_id,user_id,group_key,version,fields) VALUES (?,?,?,1,?)`, siteID, erasedID, key, string(saved))
	if _, err := store.UserFieldEdition(ctx, site, erased, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("operator read exposed an erased account's orphan edition: %v", err)
	}
	if err := store.VerifyUserFields(ctx); err == nil || !strings.Contains(err.Error(), "live account") {
		t.Fatalf("restore verifier accepted data for an erased account: %v", err)
	}
	exec(`DELETE FROM user_field_editions`+where, siteID, erasedID, key)
	check(store.VerifyUserFields(ctx))

	db, err := openPool(engine, dsn, true)
	check(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	for _, version := range []uint{211, 210} {
		down, _, err := source.ReadDown(version)
		check(err)
		blocked := driver.Run(down)
		check(down.Close())
		if blocked == nil || !strings.Contains(blocked.Error(), "retained user fields") {
			t.Fatalf("migration %d allowed the loss of user fields: %v", version, blocked)
		}
	}
	check(store.CheckSchema(ctx))
}
