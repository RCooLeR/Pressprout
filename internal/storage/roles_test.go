package storage

import (
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRoleMigrationPreservesEngineBuiltinCheck(t *testing.T) {
	for _, variant := range []struct {
		engine Engine
		change string
	}{{MySQL, "DROP CONSTRAINT site_users_chk_2"}, {MariaDB, "MODIFY COLUMN role VARCHAR(16) NULL CHECK"}} {
		source, err := newCoreMigrationSource(variant.engine)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		file, _, err := source.ReadUp(65)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(file)
		file.Close()
		if err != nil || !strings.Contains(string(body), variant.change) || !strings.Contains(string(body), "site_users_distinct_roles") {
			t.Fatalf("%s did not preserve its legacy role check: %v", variant.engine, err)
		}
	}
}

func TestCustomRoleCapabilitiesAreExplicit(t *testing.T) {
	for _, names := range [][]string{
		{"site.operate"}, {"content.read_draft"}, {"content.preview"}, {"content", "content"}, {"unknown"},
	} {
		if _, err := parseRoleCapabilities(names); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid role capabilities %v", names)
		}
	}
	bits, err := parseRoleCapabilities([]string{"publish"})
	if err != nil {
		t.Fatal(err)
	}
	item := uuid.New()
	grant := UserGrant{Role: "custom:reviewer", Locale: "uk", ObjectID: item, Capabilities: bits}
	if !grant.Allows("content.read_draft", "uk", item) || !grant.AllowsPublication("uk", item) ||
		!grant.Allows("content.preview", "uk", item) || grant.Allows("content", "uk", item) ||
		grant.Allows("discussion", "uk", item) || grant.AllowsPublication("en", item) || grant.AllowsPublication("uk", uuid.New()) {
		t.Fatal("custom capability or scope drifted")
	}
	grant.Locale, grant.ObjectID = "", uuid.Nil
	if grant.Allows("settings", "", uuid.Nil) || grant.Allows("site.operate", "", uuid.Nil) {
		t.Fatal("an unscoped custom role gained a capability it does not hold")
	}
	bits, err = parseRoleCapabilities([]string{"discussion"})
	if err != nil {
		t.Fatal(err)
	}
	moderator := UserGrant{Role: "custom:moderator", Locale: "uk", ObjectID: item, Capabilities: bits}
	if !moderator.Allows("discussion", "uk", item) || moderator.Allows("discussion", "en", item) ||
		moderator.Allows("discussion", "uk", uuid.New()) || moderator.AllowsPublication("uk", item) ||
		moderator.Allows("content", "uk", item) || moderator.Allows("content.read_draft", "uk", item) {
		t.Fatal("custom moderator grant leaked capability or scope")
	}
}

func TestFormReviewCapabilityScope(t *testing.T) {
	review, err := parseRoleCapabilities([]string{"forms"})
	if err != nil {
		t.Fatal(err)
	}
	object := uuid.New()
	for _, check := range []struct {
		grant  UserGrant
		locale string
		target uuid.UUID
		want   bool
	}{
		{UserGrant{Role: "admin"}, "uk", uuid.Nil, true},
		{UserGrant{Role: "editor", Locale: "uk"}, "uk", uuid.Nil, true},
		{UserGrant{Role: "editor", Locale: "uk"}, "", uuid.Nil, false},
		{UserGrant{Role: "editor", ObjectID: object}, "uk", uuid.Nil, false},
		{UserGrant{Role: "publisher"}, "uk", uuid.Nil, false},
		{UserGrant{Role: "translator", Locale: "uk"}, "uk", uuid.Nil, false},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: review}, "uk", uuid.Nil, true},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: review}, "en", uuid.Nil, false},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", ObjectID: object, Capabilities: review}, "uk", uuid.Nil, false},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: capContent}, "uk", uuid.Nil, false},
	} {
		if got := check.grant.Allows("forms", check.locale, check.target); got != check.want {
			t.Errorf("forms with %+v in %q = %t, want %t", check.grant, check.locale, got, check.want)
		}
	}
}

func TestBuiltInRoleCapabilities(t *testing.T) {
	for role, want := range map[string]string{
		"admin":      "content seo publish media menus taxonomy discussion forms themes analytics downloads users settings",
		"editor":     "content seo media taxonomy discussion forms",
		"publisher":  "publish",
		"translator": "content seo",
	} {
		if got := strings.Join(BuiltInRoleCapabilities(role), " "); got != want {
			t.Errorf("%s capabilities = %q, want %q", role, got, want)
		}
	}
	themes := UserGrant{Role: "custom:themes", Capabilities: capThemes}
	if !themes.Allows("themes", "", uuid.Nil) || themes.Allows("content.read_draft", "", uuid.Nil) || (UserGrant{Role: "editor"}).Allows("themes", "", uuid.Nil) {
		t.Fatal("theme capability drifted")
	}
	themes.Locale = "uk"
	if themes.Allows("themes", "", uuid.Nil) {
		t.Fatal("a language-scoped grant reached a site-wide area")
	}
}

func TestCustomRolesContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	second, err := Open(ctx, engine, dsn, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	const role = "custom:reviewer"
	capabilities := []string{"publish"}
	if _, err := store.SetSiteRole(ctx, contractSite, role, "Reviewer", capabilities, 0); err != nil {
		t.Fatal(err)
	}
	admin, err := store.CreateSiteUser(ctx, contractSite, "admin", "fixture-admin", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatalf("role definition blocked bootstrap: %v", err)
	}
	user, err := store.CreateSiteUser(ctx, contractSite, "reviewer", "fixture-reviewer", UserGrant{
		Role: role, Locale: "en", ObjectID: contractContent,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	var rawRole sql.NullString
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT role FROM site_users WHERE site_id=? AND user_id=?`),
		store.id(contractSite), store.id(user)).Scan(&rawRole); err != nil || rawRole.Valid {
		t.Fatalf("custom role must not read as a built-in: %+v, %v", rawRole, err)
	}
	foreignSite := uuid.New()
	if _, err := store.CreateSiteUser(ctx, foreignSite, "reviewer", "fixture-foreign", UserGrant{Role: role}, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("attached a role defined in another site: %v", err)
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "library", Key: "resource", Label: "Resource"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		id     uuid.UUID
		locale string
	}{{contractContent, "en"}, {uuid.New(), "en"}, {uuid.New(), "uk"}} {
		if _, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, ContentID: item.id, OwnerID: admin, EditorID: admin,
			Locale: item.locale, Title: "Role scope fixture", Slug: "guide", Body: []byte(`[]`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	session, token := [32]byte{1}, [32]byte{2}
	if err := store.CreateUserSession(ctx, contractSite, user, 1, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	active, err := second.UserForSession(ctx, contractSite, session, now)
	if err != nil || active.Role != role || !active.AllowsPublication("en", contractContent) || active.Allows("site.operate", "en", contractContent) {
		t.Fatalf("unexpected effective custom grant: %+v, %v", active, err)
	}
	rows, err := second.EditorialList(ctx, EditorialScope{SiteID: contractSite, Locale: active.Locale, ContentID: active.ObjectID}, uuid.Nil, 10)
	if err != nil || len(rows) != 1 || rows[0].ContentID != contractContent {
		t.Fatalf("custom scope disclosed other objects: %+v, %v", rows, err)
	}
	schedule := ScheduleInput{
		PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: user, ExpectedVersion: 1},
			HostID:            contractHost, Revision: 1, Path: "/en/guide", Visibility: "public",
		},
		DueAt: now.Add(time.Minute), Timezone: "UTC",
	}
	if _, err := store.SchedulePublication(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	preview := PreviewGrant{
		ID: uuid.New(), SiteID: contractSite, ContentID: contractContent, SessionDigest: session, TokenDigest: token,
		Revision: 1, ExpiresAt: now.Add(time.Hour),
	}
	if err := store.CreatePreview(ctx, preview, now); err != nil {
		t.Fatal(err)
	}
	if page, err := second.PreviewPage(ctx, contractSite, contractHost, token, now); err != nil || !page.User.Allows("content.preview", "en", contractContent) {
		t.Fatalf("custom preview permission lost: %+v, %v", page, err)
	}

	if _, err := second.SetSiteRole(ctx, contractSite, role, "Local reviewer", capabilities, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UserForSession(ctx, contractSite, session, now); err != nil {
		t.Fatalf("label-only change expired an unchanged grant: %v", err)
	}
	if _, err := second.SetSiteRole(ctx, contractSite, role, "Read disabled", nil, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("lost optimistic role version: %v", err)
	}
	if _, err := second.SetSiteRole(ctx, contractSite, role, "Read disabled", nil, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UserForSession(ctx, contractSite, session, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second instance left demoted session active: %v", err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, token, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second instance left demoted preview active: %v", err)
	}
	now = now.Add(2 * time.Minute)
	job, err := store.RunSchedule(ctx, contractSite)
	if err != nil || job.State != "failed" || job.FailureReason != "grant_revoked" {
		t.Fatalf("held schedule published after role demotion: %+v, %v", job, err)
	}
	if _, err := second.LookupPublicPage(ctx, contractSite, contractHost, "/en/guide"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked schedule exposed draft: %v", err)
	}
	newSession := [32]byte{3}
	if err := second.CreateUserSession(ctx, contractSite, user, 2, newSession, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	current, err := store.UserForSession(ctx, contractSite, newSession, now)
	if err != nil || current.Allows("content.read_draft", "en", contractContent) {
		t.Fatalf("fresh session inherited demoted capabilities: %+v, %v", current, err)
	}
	if _, err := second.PreviewTarget(ctx, contractSite, newSession, contractContent, 1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("role without preview capability could load target: %v", err)
	}
}
