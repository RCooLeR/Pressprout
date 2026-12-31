package storage

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestValidateTOTPPolicyRoles(t *testing.T) {
	got, err := ValidateTOTPPolicyRoles(nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("nil roles: got %v, %v", got, err)
	}
	got, err = ValidateTOTPPolicyRoles([]string{"editor", "admin", "custom:ops"})
	if err != nil || !slices.Equal(got, []string{"admin", "custom:ops", "editor"}) {
		t.Fatalf("sorted roles: got %v, %v", got, err)
	}
	got, err = ValidateTOTPPolicyRoles([]string{"*"})
	if err != nil || !slices.Equal(got, []string{"*"}) {
		t.Fatalf("wildcard: got %v, %v", got, err)
	}
	for _, invalid := range [][]string{
		{"*", "admin"},
		{"admin", "admin"},
		{"unknown"},
		{""},
		{"custom:INVALID"},
	} {
		if _, err := ValidateTOTPPolicyRoles(invalid); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateTOTPPolicyRoles(%v) = %v, want ErrInvalid", invalid, err)
		}
	}
}

func TestTOTPRequiredForAccess(t *testing.T) {
	admin := UserGrant{UserID: uuid.New(), Role: "admin"}.Access()
	editor := UserGrant{UserID: uuid.New(), Role: "editor"}.Access()
	viewer := UserGrant{UserID: uuid.New(), Role: "viewer"}.Access()
	multi := AccessFromGrants([]Grant{
		{Role: "viewer", AllGardens: true, AllLocales: true, AllTypes: true},
		{Role: "custom:ops", Capabilities: capSettings, AllGardens: true, AllLocales: true, AllTypes: true},
	})
	zeroGrants := AccessFromGrants(nil)

	if TOTPRequiredForAccess(TOTPPolicy{}, admin) {
		t.Fatal("empty policy must not require TOTP")
	}
	if !TOTPRequiredForAccess(TOTPPolicy{RequiredRoles: []string{"*"}}, viewer) {
		t.Fatal("wildcard policy must require TOTP for viewer")
	}
	if TOTPRequiredForAccess(TOTPPolicy{RequiredRoles: []string{"*"}}, zeroGrants) {
		t.Fatal("wildcard policy should not match empty Access")
	}
	if !TOTPRequiredForAccess(TOTPPolicy{RequiredRoles: []string{"admin"}}, admin) {
		t.Fatal("admin policy must match admin")
	}
	if TOTPRequiredForAccess(TOTPPolicy{RequiredRoles: []string{"admin"}}, editor) {
		t.Fatal("admin policy must not match editor")
	}
	if !TOTPRequiredForAccess(TOTPPolicy{RequiredRoles: []string{"custom:ops"}}, multi) {
		t.Fatal("policy naming custom:ops must match multi-grant holder")
	}
}

func TestTOTPPolicyContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	site := uuid.New()
	admin := analyticsOperationSession(t, store, site, "totp-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, store, site, "totp-editor", UserGrant{Role: "editor"}, false)

	// Unsaved site returns empty policy at version 0.
	initial, err := store.ReadTOTPPolicy(ctx, site)
	must(err)
	if initial.Version != 0 || len(initial.RequiredRoles) != 0 {
		t.Fatalf("unexpected initial TOTP policy: %+v", initial)
	}

	// Non-settings actor is forbidden.
	if _, err := store.SaveTOTPPolicy(ctx, editor, 0, []string{"admin"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor saved TOTP policy: %v", err)
	}

	// Invalid roles rejected before write.
	if _, err := store.SaveTOTPPolicy(ctx, admin, 0, []string{"not-a-role"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid role accepted: %v", err)
	}

	// First save at version 0 succeeds.
	v1, err := store.SaveTOTPPolicy(ctx, admin, 0, []string{"editor", "admin"})
	must(err)
	if v1.Version != 1 || !slices.Equal(v1.RequiredRoles, []string{"admin", "editor"}) || v1.UpdatedAt.IsZero() {
		t.Fatalf("unexpected v1 policy: %+v", v1)
	}

	// Stale version fails with ErrConflict.
	if _, err := store.SaveTOTPPolicy(ctx, admin, 0, []string{"*"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version 0 accepted: %v", err)
	}

	// Update to wildcard at version 1 succeeds.
	v2, err := store.SaveTOTPPolicy(ctx, admin, 1, []string{"*"})
	must(err)
	if v2.Version != 2 || !slices.Equal(v2.RequiredRoles, []string{"*"}) {
		t.Fatalf("unexpected v2 policy: %+v", v2)
	}

	// Read back persisted policy.
	readBack, err := store.ReadTOTPPolicy(ctx, site)
	must(err)
	if readBack.Version != 2 || !slices.Equal(readBack.RequiredRoles, []string{"*"}) {
		t.Fatalf("unexpected readBack policy: %+v", readBack)
	}
	must(store.VerifyTOTPPolicy(ctx))

	// Clear policy back to empty.
	v3, err := store.SaveTOTPPolicy(ctx, admin, 2, nil)
	must(err)
	if v3.Version != 3 || len(v3.RequiredRoles) != 0 {
		t.Fatalf("unexpected cleared policy: %+v", v3)
	}
	must(store.VerifyTOTPPolicy(ctx))

	// Corrupt stored JSON fails VerifyTOTPPolicy.
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE site_totp_policy SET required_roles = ? WHERE site_id = ?`), `["bogus"]`, store.id(site))
	must(err)
	if err := store.VerifyTOTPPolicy(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("VerifyTOTPPolicy accepted invalid role JSON: %v", err)
	}

	// Custom role with capComment blocks downgrade 504->503 until removed, then clean 505->503->505 round trip.
	_, err = store.SetSiteRole(ctx, site, "custom:commenter", "Commenter", []string{"view", "comment"}, 0)
	must(err)
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 503); err == nil {
		t.Fatalf("[%s] downgrade 505->503 succeeded while custom role holds comment capability", engine)
	}
	must(Migrate(ctx, engine, dsn))
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM site_roles WHERE site_id = ? AND role_id = ?`), store.id(site), "custom:commenter")
	must(err)
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 503))
	must(Migrate(ctx, engine, dsn))
	must(store.CheckSchema(ctx))
}
