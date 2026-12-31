package storage

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/google/uuid"
)

// TestOIDCGrantActorContract preserves automated attribution without releasing
// the composite same-site foreign key protecting every human audit actor.
func TestOIDCGrantActorContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := s.InstallSite(ctx, "oidc-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	owner, err := s.SiteUserCredential(ctx, site, "oidc-owner")
	must(err)
	_, err = s.SaveMailSettings(ctx, site, owner.UserID, 0, MailSettings{NotificationSender: "notice@example.test", DeskOrigin: "https://desk.example.test", Locale: "en"})
	must(err)
	general := DefaultSiteGeneralSettings()
	general.AdminEmail = "admin@example.test"
	_, err = s.SaveSiteGeneral(ctx, site, 0, general)
	must(err)
	input := FederatedProvisionInput{SiteID: site, Issuer: "https://idp.example.test", Subject: "synthetic-member", Email: "member@example.test", Roles: []string{"editor"}, AllowCreate: true}
	user, created, err := s.SyncFederatedAccount(ctx, input)
	must(err)
	if !created {
		t.Fatal("JIT account was not created")
	}
	stale := [32]byte{17}
	must(s.CreateUserSession(ctx, site, user, 1, stale, s.now().Add(time.Hour)))
	input.AllowCreate = false
	input.Roles = []string{"publisher"}
	linked, created, err := s.SyncFederatedAccount(ctx, input)
	must(err)
	if linked != user || created {
		t.Fatal("linked synchronization changed account identity")
	}
	check := func() {
		t.Helper()
		history, err := s.ManagedUserGrantHistory(ctx, site, owner.UserID, user, 0, 10)
		must(err)
		if len(history) != 1 || history[0].ActorSource != GrantActorOIDC || history[0].ActorID != uuid.Nil || history[0].Version != 2 || history[0].Before.Role != "editor" || history[0].After.Role != "publisher" {
			t.Fatalf("untruthful OIDC history: %+v", history)
		}
		notices := queuedNotices(t, ctx, s, site, templates.SiteRoleChanged)
		if len(notices) != 1 || !strings.Contains(notices[0].body, "OIDC identity provider") || strings.Contains(notices[0].body, templates.CommandLineActor) {
			t.Fatalf("untruthful OIDC notification: %+v", notices)
		}
	}
	check()
	if _, err := s.UserForSession(ctx, site, stale, s.now()); !errors.Is(err, ErrNotFound) {
		t.Fatal("sync did not revoke the old session", err)
	}
	current := [32]byte{18}
	must(s.CreateUserSession(ctx, site, user, 2, current, s.now().Add(time.Hour)))
	_, created, err = s.SyncFederatedAccount(ctx, input)
	must(err)
	if created {
		t.Fatal("no-op synchronization created an account")
	}
	check()
	var version int64
	must(s.db.QueryRowContext(ctx, s.bind("SELECT credential_version FROM site_users WHERE site_id=? AND user_id=?"), s.id(site), s.id(user)).Scan(&version))
	var sessions int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM user_sessions WHERE site_id=? AND user_id=?"), s.id(site), s.id(user)).Scan(&sessions))
	if sessions != 1 {
		t.Fatal("no-op synchronization revoked the current session")
	}
	if version != 2 {
		t.Fatal("no-op synchronization changed credentials", version)
	}
	foreign, err := s.CreateSiteUser(ctx, uuid.New(), "foreign-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	insert := func(actor any, source string) error {
		_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
   (site_id,user_id,version,actor_id,actor_source,changed_at,before_role,before_locale,after_role,after_locale)
   VALUES (?,?,?,?,?,?,'editor','','publisher','')`), s.id(site), s.id(user), 99, actor, source, s.now())
		return err
	}
	for _, bad := range []struct {
		actor  any
		source string
	}{
		{nil, GrantActorOperator}, {s.id(owner.UserID), GrantActorOIDC}, {nil, "unknown"}, {nil, "OIDC"}, {nil, "oidc "}, {s.id(uuid.New()), GrantActorOperator}, {s.id(foreign), GrantActorOperator},
	} {
		if err := insert(bad.actor, bad.source); err == nil {
			t.Fatal("invalid actor/source accepted", bad.source)
		}
	}
	// Old human writers omit the source and retain their original same-site FK.
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
  (site_id,user_id,version,actor_id,changed_at,before_role,before_locale,after_role,after_locale)
  VALUES (?,?,?,?,?,'editor','','publisher','')`), s.id(site), s.id(user), 99, s.id(owner.UserID), s.now())
	must(err)
	var source string
	must(s.db.QueryRowContext(ctx, s.bind("SELECT actor_source FROM site_user_grant_changes WHERE site_id=? AND user_id=? AND version=99"), s.id(site), s.id(user)).Scan(&source))
	if source != GrantActorOperator {
		t.Fatal("old writer lost operator attribution", source)
	}
	migrations, err := newCoreMigrationSource(engine)
	must(err)
	defer migrations.Close()
	down := func(v uint) error {
		body, _, err := migrations.ReadDown(v)
		if err != nil {
			return err
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		if engine != PostgreSQL {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(data)))
		}
		_, err = s.db.ExecContext(ctx, string(data))
		return err
	}
	if err := down(503); err == nil || !strings.Contains(err.Error(), "OIDC grant history") {
		t.Fatal("downgrade lost OIDC evidence", err)
	}
	if err := down(502); err == nil || !strings.Contains(err.Error(), "OIDC grant history") {
		t.Fatal("source downgrade lost OIDC evidence", err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind("UPDATE site_user_grant_changes SET actor_id=NULL WHERE site_id=? AND user_id=? AND version=99"), s.id(site), s.id(user)); err == nil {
		t.Fatal("refused downgrade changed actor constraint")
	}
	// Remove only this test's synthetic OIDC event to exercise an evidence-free downgrade.
	_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM site_user_grant_changes WHERE site_id=? AND user_id=? AND version=2"), s.id(site), s.id(user))
	must(err)
	must(down(503))
	must(down(502))
	_, err = s.db.ExecContext(ctx, "UPDATE schema_migrations SET version=501")
	must(err)
	must(Migrate(ctx, engine, dsn))
	history, err := s.ManagedUserGrantHistory(ctx, site, owner.UserID, user, 0, 10)
	must(err)
	if len(history) != 1 || history[0].Version != 99 || history[0].ActorID != owner.UserID || history[0].ActorSource != GrantActorOperator {
		t.Fatalf("upgrade changed historical human attribution: %+v", history)
	}
}

func TestOIDCGrantAlterShapes(t *testing.T) {
	source, err := newCoreMigrationSource(MySQL)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	body, _, err := source.ReadUp(503)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	table, want, replaced, err := alteredObjects(string(data))
	if err != nil || table != "site_user_grant_changes" || len(want) != 2 || want["column actor_id"] != "binary(16) default null" || !replaced["column actor_id"] || want["check site_user_grant_changes_actor_source"] == "" {
		t.Fatalf("dirty ALTER recovery cannot reconcile actor/source step: %s %+v %+v %v", table, want, replaced, err)
	}
}

// MySQL deparses OCTET_LENGTH as LENGTH and may repeat inherited column
// charset/collation. MariaDB retains OCTET_LENGTH and omits that annotation.
func TestOIDCGrantShownDefinitions(t *testing.T) {
	source, err := newCoreMigrationSource(MySQL)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	want := map[string]string{}
	for _, version := range []uint{502, 503} {
		body, _, err := source.ReadUp(version)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil {
			t.Fatal(err)
		}
		_, objects, _, err := alteredObjects(string(data))
		if err != nil {
			t.Fatal(err)
		}
		for name, definition := range objects {
			want[name] = definition
		}
	}
	const check = "(((`actor_source` = _utf8mb4'operator') and (length(`actor_source`) = 8) and (`actor_id` is not null)) or ((`actor_source` = _utf8mb4'oidc') and (length(`actor_source`) = 4) and (`actor_id` is null)))"
	ddl := func(qualifier, predicate string) string {
		return "CREATE TABLE `site_user_grant_changes` (\n `actor_id` binary(16) DEFAULT NULL,\n `actor_source` varchar(16) " + qualifier + "NOT NULL DEFAULT 'operator',\n CONSTRAINT `site_user_grant_changes_actor_source` CHECK " + predicate + "\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
	}
	equal := func(shown string) bool {
		objects, err := tableObjectsInCollation(shown, "utf8mb4_bin")
		if err != nil {
			return false
		}
		for name, definition := range want {
			if objects[name] != definition {
				return false
			}
		}
		return true
	}
	mysql := ddl("COLLATE utf8mb4_bin ", check)
	for name, shown := range map[string]string{
		"MySQL":              mysql,
		"MySQL with charset": ddl("CHARACTER SET utf8mb4 COLLATE utf8mb4_bin ", check),
		"MariaDB":            ddl("", "(`actor_source` = 'operator' and octet_length(`actor_source`) = 8 and `actor_id` is not null or `actor_source` = 'oidc' and octet_length(`actor_source`) = 4 and `actor_id` is null)"),
	} {
		if !equal(shown) {
			t.Errorf("equivalent %s definition was rejected", name)
		}
	}
	for name, shown := range map[string]string{
		"case-insensitive table":    strings.Replace(mysql, "COLLATE=utf8mb4_bin", "COLLATE=utf8mb4_general_ci", 1),
		"case-insensitive column":   strings.Replace(mysql, "COLLATE utf8mb4_bin", "COLLATE utf8mb4_general_ci", 1),
		"different charset":         ddl("CHARACTER SET latin1 COLLATE latin1_bin ", check),
		"character count":           strings.ReplaceAll(mysql, "length(", "char_length("),
		"different operator length": strings.Replace(mysql, "= 8", "= 9", 1),
		"different OIDC length":     strings.Replace(mysql, "= 4", "= 3", 1),
		"different source":          strings.Replace(mysql, "'oidc'", "'OIDC'", 1),
		"different coupling":        strings.Replace(mysql, "is not null", "is null", 1),
		"different default":         strings.Replace(mysql, "DEFAULT 'operator'", "DEFAULT 'Operator'", 1),
		"different boolean":         strings.Replace(mysql, " and ", " or ", 1),
	} {
		if equal(shown) {
			t.Errorf("changed %s definition was accepted", name)
		}
	}
	const literal = "length(actor_source) = 4 and note = 'length(actor_source), it''s literal'"
	normalized := tableCheck(literal)
	if normalized != "octet_length(actor_source) = 4 and note = 'length(actor_source), it''s literal'" {
		t.Fatal("byte-length normalization changed a literal", normalized)
	}
	const column = "varchar(64) collate utf8mb4_bin not null default ' collate utf8mb4_bin character set utf8mb4 length(x) '"
	if got := inheritedColumnDefinition(column, "utf8mb4_bin"); got != "varchar(64) not null default ' collate utf8mb4_bin character set utf8mb4 length(x) '" {
		t.Fatal("column normalization changed a quoted default", got)
	}
	if normalizedCheck("length(actor_source)=4") == normalizedCheck("octet_length(actor_source)=4") {
		t.Fatal("byte-length aliases escaped the ALTER comparison scope")
	}

}
