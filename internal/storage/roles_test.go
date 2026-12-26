package storage

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
	grant := UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: bits}
	acc := grant.Access()
	g := uuid.New()
	uk := TargetFor(g, "uk", uuid.New(), uuid.New())
	en := TargetFor(g, "en", uuid.New(), uuid.New())
	if !acc.Item(CapReadDraft, uk) || !acc.Item(CapPublish, uk) ||
		!acc.Item(CapPreview, uk) || acc.Item(CapContent, uk) ||
		acc.Item(CapDiscussion, uk) || acc.Item(CapPublish, en) {
		t.Fatal("custom capability or scope drifted")
	}
	grant.Locale = ""
	if grant.Access().Site(CapSettings) || grant.Access().Site("site.operate") {
		t.Fatal("an unscoped custom role gained a capability it does not hold")
	}
	bits, err = parseRoleCapabilities([]string{"discussion"})
	if err != nil {
		t.Fatal(err)
	}
	moderator := UserGrant{Role: "custom:moderator", Locale: "uk", Capabilities: bits}.Access()
	if !moderator.Item(CapDiscussion, uk) || moderator.Item(CapDiscussion, en) || moderator.Item(CapPublish, uk) ||
		moderator.Item(CapContent, uk) || moderator.Item(CapReadDraft, uk) {
		t.Fatal("custom moderator grant leaked capability or scope")
	}
}

func TestFormReviewCapabilityScope(t *testing.T) {
	review, err := parseRoleCapabilities([]string{"forms"})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		grant  UserGrant
		locale string
		want   bool
	}{
		{UserGrant{Role: "admin"}, "uk", true},
		{UserGrant{Role: "editor", Locale: "uk"}, "uk", true},
		{UserGrant{Role: "editor", Locale: "uk"}, "", false},
		{UserGrant{Role: "publisher"}, "uk", false},
		{UserGrant{Role: "translator", Locale: "uk"}, "uk", false},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: review}, "uk", true},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: review}, "en", false},
		{UserGrant{Role: "custom:reviewer", Locale: "uk", Capabilities: capContent}, "uk", false},
	} {
		if got := check.grant.Access().Item(CapForms, TargetFor(uuid.New(), check.locale, uuid.New(), uuid.New())); got != check.want {
			t.Errorf("forms with %+v in %q = %t, want %t", check.grant, check.locale, got, check.want)
		}
	}
}

func TestBuiltInRoleCapabilities(t *testing.T) {
	for role, want := range map[string]string{
		"admin":        "content seo publish media menus taxonomy discussion forms themes analytics downloads users settings agents admin_bar debug_bar view own_content review trash",
		"editor":       "content seo media taxonomy discussion forms admin_bar",
		"publisher":    "publish admin_bar",
		"translator":   "content seo admin_bar",
		"viewer":       "admin_bar view",
		"author":       "media admin_bar own_content",
		"reviewer":     "admin_bar view review",
		"garden_admin": "content seo publish media menus taxonomy discussion forms themes analytics downloads users settings admin_bar view own_content review trash",
	} {
		if got := strings.Join(BuiltInRoleCapabilities(role), " "); got != want {
			t.Errorf("%s capabilities = %q, want %q", role, got, want)
		}
	}
	themes := UserGrant{Role: "custom:themes", Capabilities: capThemes}
	if !themes.Access().Site(CapThemes) || themes.Access().Site(CapReadDraft) || (UserGrant{Role: "editor"}).Access().Site(CapThemes) {
		t.Fatal("theme capability drifted")
	}
	themes.Locale = "uk"
	if themes.Access().Site(CapThemes) {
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
	user, err := store.CreateSiteUser(ctx, contractSite, "reviewer", "fixture-reviewer", UserGrant{Role: role, Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var rawRole sql.NullString
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT role FROM site_user_grants WHERE site_id=? AND user_id=? AND ordinal=0`),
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
	enContract := TargetFor(contractHost, "en", contractType, admin)
	if err != nil || active.Role != role || !active.Access().Item(CapPublish, enContract) || active.Access().Item("site.operate", enContract) {
		t.Fatalf("unexpected effective custom grant: %+v, %v", active, err)
	}
	rows, err := second.EditorialList(ctx, EditorialScope{SiteID: contractSite, Reach: LocaleReach(active.Locale)}, uuid.Nil, 10)
	if err != nil || len(rows) != 2 || rows[0].Locale != "en" || rows[1].Locale != "en" {
		t.Fatalf("custom language scope disclosed other languages: %+v, %v", rows, err)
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
	if page, err := second.PreviewPage(ctx, contractSite, contractHost, token, now); err != nil || !page.User.Access().Item(CapPreview, TargetFor(page.GardenID, page.Locale, page.TypeID, page.OwnerID)) {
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
	if err != nil || current.Access().Item(CapReadDraft, enContract) {
		t.Fatalf("fresh session inherited demoted capabilities: %+v, %v", current, err)
	}
	if _, err := second.PreviewTarget(ctx, contractSite, newSession, contractContent, 1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("role without preview capability could load target: %v", err)
	}
}
