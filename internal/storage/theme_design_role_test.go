package storage

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestThemeDesignCapabilityScope(t *testing.T) {
	design, err := parseRoleCapabilities([]string{"content.read_draft", "site.design_themes"})
	if err != nil {
		t.Fatal(err)
	}
	manage, err := parseRoleCapabilities([]string{"content.read_draft", "site.manage_themes"})
	if err != nil {
		t.Fatal(err)
	}
	if names := capabilityNames(design); len(names) != 2 || names[1] != "site.design_themes" {
		t.Fatalf("design capability names: %v", names)
	}
	object := uuid.New()
	for _, check := range []struct {
		grant        UserGrant
		design, edit bool
	}{
		{UserGrant{Role: "admin"}, true, true},
		{UserGrant{Role: "editor"}, false, false},
		{UserGrant{Role: "custom:designer", Capabilities: design}, true, false},
		{UserGrant{Role: "custom:themes", Capabilities: manage}, true, true},
		{UserGrant{Role: "custom:designer", Locale: "uk", Capabilities: design}, false, false},
		{UserGrant{Role: "custom:designer", ObjectID: object, Capabilities: design}, false, false},
		{UserGrant{Role: "custom:designer", Capabilities: roleDesignThemes}, false, false},
	} {
		if got := check.grant.Allows("site.design_themes", "", uuid.Nil); got != check.design {
			t.Errorf("site.design_themes with %+v = %t, want %t", check.grant, got, check.design)
		}
		if got := check.grant.Allows("site.manage_themes", "", uuid.Nil); got != check.edit {
			t.Errorf("site.manage_themes with %+v = %t, want %t", check.grant, got, check.edit)
		}
	}
}

// TestThemeDesignRoleContract stores the design capability in a custom role
// on schema 249, keeps a designer from activating releases, and refuses the
// downgrade while a role still carries the capability.
func TestThemeDesignRoleContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	const role = "custom:designer"
	definition, err := store.SetSiteRole(ctx, contractSite, role, "Designer", []string{"content.read_draft", "site.design_themes"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(definition.Capabilities) != 2 || definition.Capabilities[1] != "site.design_themes" {
		t.Fatalf("stored design role: %+v", definition)
	}
	if _, err := store.CreateSiteUser(ctx, contractSite, "admin", "fixture-admin", UserGrant{Role: "admin"}, true); err != nil {
		t.Fatal(err)
	}
	designer, err := store.CreateSiteUser(ctx, contractSite, "designer", "fixture-designer", UserGrant{Role: role}, false)
	if err != nil {
		t.Fatal(err)
	}
	session := [32]byte{7}
	if err := store.CreateUserSession(ctx, contractSite, designer, 1, session, store.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	active, err := store.UserForSession(ctx, contractSite, session, store.now())
	if err != nil || !active.Allows("site.design_themes", "", uuid.Nil) || active.Allows("site.manage_themes", "", uuid.Nil) {
		t.Fatalf("designer grant: %+v, %v", active, err)
	}
	if _, err := store.SetThemeForUser(ctx, contractSite, designer, session, 0, &ThemeReference{ID: "studio.tokens", Version: "1.0.0", Digest: strings.Repeat("a", 64)}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("designer activated a theme: %v", err)
	}

	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(249)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	if err := run(source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 249 while a role carries site.design_themes")
	}
	if current, err := store.SiteRole(ctx, contractSite, role); err != nil || len(current.Capabilities) != 2 {
		t.Fatalf("design role after the refused downgrade: %+v, %v", current, err)
	}
	if _, err := store.SetSiteRole(ctx, contractSite, role, "Designer", []string{"content.read_draft"}, definition.Version); err != nil {
		t.Fatal(err)
	}
	if err := run(source.ReadDown); err != nil {
		t.Fatalf("downgrade without design grants: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=129 WHERE site_id=?"), store.id(contractSite)); err == nil {
		t.Fatal("schema 248 stored the design capability bit")
	}
	if err := run(source.ReadUp); err != nil {
		t.Fatalf("upgrade after the downgrade: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=129 WHERE site_id=?"), store.id(contractSite)); err != nil {
		t.Fatalf("schema 249 refused the design capability bit: %v", err)
	}
}
