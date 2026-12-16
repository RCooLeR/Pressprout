package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// TestUserManagerScopeContract keeps an account with the users capability
// within its own capabilities: it writes roles and grants only from what it
// holds, never hands out or changes the Administrator role, and leaves
// administrators' accounts alone. An administrator manages every role.
func TestUserManagerScopeContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site := uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "owner", "verifier", UserGrant{Role: "admin"}, false)
	want(err, nil)
	_, err = store.SetSiteRole(ctx, site, "custom:people", "People", []string{"content", "users"}, 0)
	want(err, nil)
	manager, err := store.CreateSiteUser(ctx, site, "manager", "verifier", UserGrant{Role: "custom:people"}, false)
	want(err, nil)

	writer, err := store.CreateManagedSiteRole(ctx, site, manager, "custom:writer", "Writer", []string{"content"})
	want(err, nil)
	_, err = store.CreateManagedSiteRole(ctx, site, manager, "custom:boss", "Boss", []string{"content", "settings"})
	want(err, ErrForbidden)
	_, _, err = store.UpdateManagedSiteRole(ctx, site, manager, "custom:writer", "Writer", []string{"content", "publish"}, writer.Version)
	want(err, ErrRoleRestricted)
	want(err, ErrForbidden)
	boss, err := store.CreateManagedSiteRole(ctx, site, admin, "custom:boss", "Boss", []string{"settings"})
	want(err, nil)
	_, _, err = store.UpdateManagedSiteRole(ctx, site, manager, "custom:boss", "Chief", []string{"settings"}, boss.Version)
	want(err, ErrForbidden)
	want(store.DeleteManagedSiteRole(ctx, site, manager, "custom:boss", boss.Version), ErrForbidden)

	authority := managedTestSession(t, store, site, manager)
	member, err := store.CreateManagedSiteUser(ctx, authority, "writer", "verifier", UserGrant{Role: "custom:writer"})
	want(err, nil)
	for _, grant := range []UserGrant{{Role: "admin"}, {Role: "publisher"}, {Role: "translator", Locale: "uk"}, {Role: "custom:boss"}} {
		_, err = store.CreateManagedSiteUser(ctx, authority, "denied-"+uuid.NewString()[:8], "verifier", grant)
		want(err, ErrForbidden)
		_, err = store.SetManagedSiteUserGrant(ctx, site, manager, member.UserID, member.Version, grant)
		want(err, ErrForbidden)
	}
	_, err = store.SetManagedSiteUserGrant(ctx, site, manager, admin, 1, UserGrant{Role: "custom:writer"})
	want(err, ErrForbidden)
	if current, err := store.ReadManagedSiteUser(ctx, site, admin, admin); err != nil || current.Role != "admin" {
		t.Fatalf("a user manager changed an administrator: %+v, %v", current, err)
	}

	promoted, err := store.SetManagedSiteUserGrant(ctx, site, admin, member.UserID, member.Version, UserGrant{Role: "publisher"})
	want(err, nil)
	_, err = store.SetManagedSiteUserGrant(ctx, site, manager, member.UserID, promoted.Version, UserGrant{Role: "custom:writer"})
	want(err, ErrForbidden)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, member.UserID, promoted.Version, UserGrant{Role: "custom:writer"})
	want(err, nil)
}
