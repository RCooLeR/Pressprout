package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestAccountIdentityContract covers the desk's account identity writes: custom
// role editing, the first grant history entry, an operator's authenticator
// reset, a holder's provider link and recovery address, and their audit.
func TestAccountIdentityContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site := uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "operator", "verifier", UserGrant{Role: "admin"}, false)
	want(err, nil)
	editor, err := store.CreateSiteUser(ctx, site, "editor", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	expiry := time.Now().UTC().Add(time.Hour)
	version := func(user uuid.UUID) int64 {
		t.Helper()
		var v int64
		want(store.db.QueryRowContext(ctx, store.bind(`SELECT credential_version FROM site_users WHERE site_id=? AND user_id=?`),
			store.id(site), store.id(user)).Scan(&v), nil)
		return v
	}
	live := func(digest [32]byte) bool {
		t.Helper()
		_, err := store.UserForSession(ctx, site, digest, time.Now().UTC())
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	audit := func(filter AccountAuditQuery) []AccountAuditEntry {
		t.Helper()
		entries, err := store.AccountAudit(ctx, site, admin, filter, 100)
		want(err, nil)
		return entries
	}
	mailCount := func(action string) int {
		t.Helper()
		var count int
		want(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND initiating_action=?`),
			store.id(site), action).Scan(&count), nil)
		return count
	}

	t.Run("custom roles", func(t *testing.T) {
		const role = "custom:reviewer"
		_, err := store.CreateManagedSiteRole(ctx, site, editor, role, "Reviewer", []string{"content.read_draft"})
		want(err, ErrForbidden)
		_, err = store.CreateManagedSiteRole(ctx, site, admin, role, "Reviewer", []string{"content.read_draft", "site.operate"})
		want(err, ErrInvalid)
		_, err = store.CreateManagedSiteRole(ctx, site, admin, "admin", "Administrator", nil)
		want(err, ErrInvalid)
		_, err = store.CreateManagedSiteRole(ctx, site, admin, role, "Reviewer", []string{"content.preview"})
		want(err, ErrInvalid)
		created, err := store.CreateManagedSiteRole(ctx, site, admin, role, "Reviewer", []string{"content.read_draft"})
		want(err, nil)
		if created.Version != 1 || !slices.Equal(created.Capabilities, []string{"content.read_draft"}) {
			t.Fatalf("created role: %+v", created)
		}
		_, err = store.CreateManagedSiteRole(ctx, site, admin, role, "Again", nil)
		want(err, ErrConflict)

		holder, err := store.CreateSiteUser(ctx, site, "holder", "verifier", UserGrant{Role: role}, false)
		want(err, nil)
		want(store.CreateUserSession(ctx, site, holder, 1, [32]byte{31}, expiry), nil)
		renamed, signedOut, err := store.UpdateManagedSiteRole(ctx, site, admin, role, "Proofreader", []string{"content.read_draft"}, 1)
		want(err, nil)
		if renamed.Version != 2 || signedOut != 0 || !live([32]byte{31}) {
			t.Fatalf("label change: %+v signed out %d, session live %v", renamed, signedOut, live([32]byte{31}))
		}
		_, _, err = store.UpdateManagedSiteRole(ctx, site, admin, role, "Proofreader", []string{"content.read_draft", "content.preview"}, 1)
		want(err, ErrConflict)
		_, _, err = store.UpdateManagedSiteRole(ctx, site, editor, role, "Proofreader", []string{"content.read_draft", "content.preview"}, 2)
		want(err, ErrForbidden)
		widened, signedOut, err := store.UpdateManagedSiteRole(ctx, site, admin, role, "Proofreader", []string{"content.read_draft", "content.preview"}, 2)
		want(err, nil)
		if widened.Version != 3 || signedOut != 1 || live([32]byte{31}) {
			t.Fatalf("capability change: %+v signed out %d, session live %v", widened, signedOut, live([32]byte{31}))
		}
		unchanged, signedOut, err := store.UpdateManagedSiteRole(ctx, site, admin, role, "Proofreader", []string{"content.read_draft", "content.preview"}, 3)
		want(err, nil)
		if unchanged.Version != 3 || signedOut != 0 {
			t.Fatalf("unchanged save: %+v signed out %d", unchanged, signedOut)
		}
		_, _, err = store.UpdateManagedSiteRole(ctx, site, admin, "custom:missing", "Missing", nil, 1)
		want(err, ErrNotFound)

		want(store.DeleteManagedSiteRole(ctx, site, admin, role, 3), ErrRoleInUse)
		_, err = store.SetManagedSiteUserGrant(ctx, site, admin, holder, version(holder), UserGrant{Role: "editor"})
		want(err, nil)
		want(store.DeleteManagedSiteRole(ctx, site, admin, role, 2), ErrConflict)
		want(store.DeleteManagedSiteRole(ctx, site, editor, role, 3), ErrForbidden)
		want(store.DeleteManagedSiteRole(ctx, site, admin, role, 3), nil)
		_, err = store.SiteRole(ctx, site, role)
		want(err, ErrNotFound)

		entries := audit(AccountAuditQuery{RoleID: role})
		var actions []string
		for _, entry := range entries {
			actions = append(actions, entry.Action)
			if entry.ActorID != admin || entry.ActorUsername != "operator" {
				t.Fatalf("role audit actor: %+v", entry)
			}
		}
		if !slices.Equal(actions, []string{AuditRoleDeleted, AuditRoleUpdated, AuditRoleUpdated, AuditRoleCreated}) {
			t.Fatalf("role audit actions: %v", actions)
		}
		var widenedDetails RoleAuditDetails
		want(json.Unmarshal(entries[1].Details, &widenedDetails), nil)
		if widenedDetails.SignedOut != 1 || !slices.Equal(widenedDetails.PreviousCapabilities, []string{"content.read_draft"}) {
			t.Fatalf("capability change details: %+v", widenedDetails)
		}
		var renamedDetails RoleAuditDetails
		want(json.Unmarshal(entries[2].Details, &renamedDetails), nil)
		if renamedDetails.PreviousLabel != "Reviewer" || renamedDetails.Label != "Proofreader" || renamedDetails.SignedOut != 0 {
			t.Fatalf("label change details: %+v", renamedDetails)
		}
	})

	t.Run("first grant history", func(t *testing.T) {
		added, err := store.CreateManagedSiteUser(ctx, site, admin, "translator", "verifier", UserGrant{Role: "translator", Locale: "uk"})
		want(err, nil)
		history, err := store.ManagedUserGrantHistory(ctx, site, admin, added.UserID, 0, 10)
		want(err, nil)
		if len(history) != 1 || history[0].Version != added.Version || history[0].ActorID != admin ||
			history[0].Before != (UserGrant{}) || history[0].After.Role != "translator" || history[0].After.Locale != "uk" {
			t.Fatalf("first grant history: %+v", history)
		}
		changed, err := store.SetManagedSiteUserGrant(ctx, site, admin, added.UserID, added.Version, UserGrant{Role: "editor"})
		want(err, nil)
		history, err = store.ManagedUserGrantHistory(ctx, site, admin, added.UserID, 0, 10)
		want(err, nil)
		if len(history) != 2 || history[0].Version != changed.Version || history[0].Before.Role != "translator" || history[1].Before.Role != "" {
			t.Fatalf("grant history after a change: %+v", history)
		}
		// The relaxed check still refuses a later entry without a previous grant.
		_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO site_user_grant_changes
			(site_id,user_id,version,actor_id,changed_at,before_role,before_locale,before_object_id,after_role,after_locale,after_object_id)
			VALUES (?,?,9,?,?,'','',NULL,'editor','',NULL)`), store.id(site), store.id(added.UserID), store.id(admin), time.Now().UTC())
		if err == nil {
			t.Fatal("a later grant history entry without a previous grant was accepted")
		}
	})

	t.Run("operator authenticator reset", func(t *testing.T) {
		sealed := []byte("sealed fixture")
		member, err := store.CreateSiteUser(ctx, site, "member", "verifier", UserGrant{Role: "editor"}, false)
		want(err, nil)
		want(store.EnableUserTOTP(ctx, site, member, 1, sealed, 5, testRecoveryCodes(1)), nil)
		want(store.CreateUserSessionWithTOTP(ctx, site, member, 2, [32]byte{41}, expiry, 6), nil)
		want(store.SetRecoveryEmail(ctx, site, "member", "member@example.org"), nil)
		notice := func(email string) (MailIntent, error) {
			return MailIntent{SiteID: site, Key: uuid.NewString(), From: "desk@example.org", To: email, Subject: "Reset",
				Body: "Your authenticator was turned off.", Locale: "en", Template: "account.authenticator_reset.v1", Action: "account.authenticator_reset"}, nil
		}
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, version(admin), 20, member, notice)
		want(err, ErrStaleCredential) // the operator has no authenticator
		want(store.EnableUserTOTP(ctx, site, admin, version(admin), sealed, 10, testRecoveryCodes(1)), nil)
		operator := version(admin)
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 20, admin, notice)
		want(err, ErrInvalid)
		_, err = store.ResetManagedUserTOTP(ctx, site, editor, version(editor), 20, member, notice)
		want(err, ErrForbidden)
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator-1, 20, member, notice)
		want(err, ErrStaleCredential)
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 10, member, notice)
		want(err, ErrStaleCredential)
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 20, uuid.New(), notice)
		want(err, ErrNotFound)
		notified, err := store.ResetManagedUserTOTP(ctx, site, admin, operator, 21, member, notice)
		want(err, nil)
		if !notified || live([32]byte{41}) || mailCount("account.authenticator_reset") != 1 {
			t.Fatalf("reset: notified %v, session live %v, notices %d", notified, live([32]byte{41}), mailCount("account.authenticator_reset"))
		}
		_, err = store.UserTOTP(ctx, site, member)
		want(err, ErrNotFound)
		// The operator's code is spent and the factor is gone.
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 21, member, notice)
		want(err, ErrStaleCredential)
		_, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 22, member, notice)
		want(err, ErrConflict)
		// An account without a recovery address is reset without a notice.
		quiet, err := store.CreateSiteUser(ctx, site, "quiet", "verifier", UserGrant{Role: "editor"}, false)
		want(err, nil)
		want(store.EnableUserTOTP(ctx, site, quiet, 1, sealed, 1, testRecoveryCodes(1)), nil)
		notified, err = store.ResetManagedUserTOTP(ctx, site, admin, operator, 23, quiet, notice)
		want(err, nil)
		if notified || mailCount("account.authenticator_reset") != 1 {
			t.Fatalf("reset without a recovery address: notified %v", notified)
		}
		// Newest first: the reset, then the command-line enrollment of the
		// recovery address, audited with a nil actor.
		entries := audit(AccountAuditQuery{UserID: member})
		if len(entries) != 2 || entries[0].Action != AuditAuthenticatorReset || entries[0].ActorID != admin || entries[0].Username != "member" ||
			string(entries[0].Details) == "" || entries[1].Action != AuditRecoveryEmailConfirmed || entries[1].ActorID != uuid.Nil {
			t.Fatalf("reset audit: %+v", entries)
		}
		var details AuthenticatorResetDetails
		want(json.Unmarshal(entries[0].Details, &details), nil)
		if !details.Notified {
			t.Fatalf("reset audit details: %s", entries[0].Details)
		}
	})

	t.Run("holder provider link", func(t *testing.T) {
		const issuer = "https://accounts.example.org"
		linker, err := store.CreateSiteUser(ctx, site, "linker", "verifier", UserGrant{Role: "editor"}, false)
		want(err, nil)
		other, err := store.CreateSiteUser(ctx, site, "other", "verifier", UserGrant{Role: "editor"}, false)
		want(err, nil)
		want(store.CreateUserSession(ctx, site, linker, 1, [32]byte{51}, expiry), nil)
		want(store.CreateUserSession(ctx, site, linker, 1, [32]byte{52}, expiry), nil)
		want(store.CreateUserSession(ctx, site, other, 1, [32]byte{53}, expiry), nil)
		want(store.LinkHolderFederatedIdentity(ctx, site, linker, 1, [32]byte{59}, issuer, "linker-subject"), ErrNotFound)
		want(store.LinkHolderFederatedIdentity(ctx, site, linker, 2, [32]byte{51}, issuer, "linker-subject"), ErrNotFound)
		want(store.LinkHolderFederatedIdentity(ctx, site, linker, 1, [32]byte{53}, issuer, "linker-subject"), ErrNotFound)
		want(store.LinkHolderFederatedIdentity(ctx, site, linker, 1, [32]byte{51}, issuer, "linker-subject"), nil)
		if live([32]byte{51}) || live([32]byte{52}) || version(linker) != 2 {
			t.Fatal("linking did not end the holder's sessions")
		}
		linked, err := store.FederatedIdentityLinked(ctx, site, linker)
		if err != nil || !linked {
			t.Fatalf("linked = %v, %v", linked, err)
		}
		want(store.CreateFederatedSession(ctx, site, issuer, "linker-subject", [32]byte{54}, expiry), nil)
		want(store.LinkHolderFederatedIdentity(ctx, site, other, 1, [32]byte{53}, issuer, "linker-subject"), ErrIdentityTaken)
		want(store.LinkHolderFederatedIdentity(ctx, site, linker, 2, [32]byte{54}, issuer, "another-subject"), ErrConflict)
		if !live([32]byte{53}) || !live([32]byte{54}) {
			t.Fatal("a refused link ended sessions")
		}
		want(store.UnlinkUserFederatedIdentity(ctx, site, linker, 2), nil)
		var actions []string
		for _, entry := range audit(AccountAuditQuery{UserID: linker}) {
			actions = append(actions, entry.Action)
			if entry.ActorID != linker {
				t.Fatalf("link audit actor: %+v", entry)
			}
		}
		if !slices.Equal(actions, []string{AuditFederationUnlinked, AuditFederationLinked}) {
			t.Fatalf("link audit actions: %v", actions)
		}
	})

	t.Run("holder recovery address", func(t *testing.T) {
		holder, err := store.CreateSiteUser(ctx, site, "recovering", "verifier", UserGrant{Role: "editor"}, false)
		want(err, nil)
		var mails []uuid.UUID
		makeMail := func(email string) (MailIntent, error) {
			return MailIntent{SiteID: site, Key: uuid.NewString(), From: "desk@example.org", To: email, Subject: "Confirm",
				Body: "sealed link", Locale: "en", Template: "account.recovery_email_confirm.v1", Action: "account.recovery_email_confirm"}, nil
		}
		lastMail := func() uuid.UUID {
			t.Helper()
			var id uuid.UUID
			want(store.db.QueryRowContext(ctx, store.bind(`SELECT mail_id FROM site_user_recovery_confirmations WHERE site_id=? AND user_id=?`),
				store.id(site), store.id(holder)).Scan(&id), nil)
			return id
		}
		first, second := sha256.Sum256([]byte("first link")), sha256.Sum256([]byte("second link"))
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 2, "first@example.org", first, makeMail)
		want(err, ErrNotFound)
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 1, "not an address", first, makeMail)
		want(err, ErrInvalid)
		expires, err := store.RequestRecoveryEmailChange(ctx, site, holder, 1, "first@example.org", first, makeMail)
		want(err, nil)
		if until := time.Until(expires); until < 23*time.Hour || until > 25*time.Hour {
			t.Fatalf("confirmation expires in %v", until)
		}
		mails = append(mails, lastMail())
		status, err := store.RecoveryEmailStatus(ctx, site, holder)
		want(err, nil)
		if status.Email != "" || status.Pending != "first@example.org" || status.PendingExpiresAt.IsZero() {
			t.Fatalf("pending status: %+v", status)
		}
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 1, "second@example.org", second, makeMail)
		want(err, nil)
		mails = append(mails, lastMail())
		if current, err := store.RecoveryEmailMailCurrent(ctx, site, mails[0]); err != nil || current {
			t.Fatalf("replaced confirmation mail current = %v, %v", current, err)
		}
		if current, err := store.RecoveryEmailMailCurrent(ctx, site, mails[1]); err != nil || !current {
			t.Fatalf("pending confirmation mail current = %v, %v", current, err)
		}
		want(store.ConfirmRecoveryEmail(ctx, site, first), ErrNotFound)
		if valid, err := store.RecoveryEmailConfirmationValid(ctx, site, second); err != nil || !valid {
			t.Fatalf("pending link valid = %v, %v", valid, err)
		}
		want(store.ConfirmRecoveryEmail(ctx, site, second), nil)
		want(store.ConfirmRecoveryEmail(ctx, site, second), ErrNotFound)
		status, err = store.RecoveryEmailStatus(ctx, site, holder)
		want(err, nil)
		if status.Email != "second@example.org" || status.Pending != "" || !status.PendingExpiresAt.IsZero() {
			t.Fatalf("confirmed status: %+v", status)
		}
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 1, "second@example.org", first, makeMail)
		want(err, ErrConflict)

		// A credential change cancels a pending address.
		third := sha256.Sum256([]byte("third link"))
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 1, "third@example.org", third, makeMail)
		want(err, nil)
		want(store.ReplaceSiteUserPassword(ctx, site, holder, 1, "new verifier"), nil)
		want(store.ConfirmRecoveryEmail(ctx, site, third), ErrNotFound)
		status, err = store.RecoveryEmailStatus(ctx, site, holder)
		want(err, nil)
		if status.Email != "second@example.org" || status.Pending != "" {
			t.Fatalf("status after a credential change: %+v", status)
		}
		want(store.VerifyPasswordRecovery(ctx), nil)

		want(store.RemoveRecoveryEmail(ctx, site, holder, 1), ErrNotFound)
		want(store.RemoveRecoveryEmail(ctx, site, holder, 2), nil)
		want(store.RemoveRecoveryEmail(ctx, site, holder, 2), ErrConflict)

		// Erasure removes a pending address with the rest of the account.
		fourth := sha256.Sum256([]byte("fourth link"))
		_, err = store.RequestRecoveryEmailChange(ctx, site, holder, 2, "fourth@example.org", fourth, makeMail)
		want(err, nil)
		_, err = store.EraseSiteAccount(ctx, site, holder)
		want(err, nil)
		var pending int
		want(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_user_recovery_confirmations WHERE site_id=? AND user_id=?`),
			store.id(site), store.id(holder)).Scan(&pending), nil)
		if pending != 0 {
			t.Fatal("erasure kept a pending recovery address")
		}
		var actions []string
		for _, entry := range audit(AccountAuditQuery{UserID: holder}) {
			actions = append(actions, entry.Action)
			if entry.Username != "" || entry.ActorUsername != "" {
				t.Fatalf("audit kept an erased username: %+v", entry)
			}
		}
		if !slices.Equal(actions, []string{AuditRecoveryEmailRequested, AuditRecoveryEmailRemoved, AuditRecoveryEmailRequested,
			AuditRecoveryEmailConfirmed, AuditRecoveryEmailRequested, AuditRecoveryEmailRequested}) {
			t.Fatalf("recovery audit actions: %v", actions)
		}
	})

	t.Run("audit pages", func(t *testing.T) {
		_, err := store.AccountAudit(ctx, site, editor, AccountAuditQuery{}, 10)
		want(err, ErrForbidden)
		_, err = store.AccountAudit(ctx, site, admin, AccountAuditQuery{RoleID: "admin"}, 10)
		want(err, ErrInvalid)
		_, err = store.AccountAudit(ctx, site, admin, AccountAuditQuery{Kind: "session"}, 10)
		want(err, ErrInvalid)
		for _, entry := range audit(AccountAuditQuery{Kind: "role"}) {
			if entry.RoleID == "" || entry.UserID != uuid.Nil {
				t.Fatalf("role kind entry: %+v", entry)
			}
		}
		accountEntries := audit(AccountAuditQuery{Kind: "account"})
		for _, entry := range accountEntries {
			if entry.UserID == uuid.Nil {
				t.Fatalf("account kind entry: %+v", entry)
			}
		}
		if len(accountEntries) == 0 || len(accountEntries)+4 != len(audit(AccountAuditQuery{})) {
			t.Fatalf("account kind entries: %d", len(accountEntries))
		}
		all := audit(AccountAuditQuery{})
		page, err := store.AccountAudit(ctx, site, admin, AccountAuditQuery{}, 2)
		want(err, nil)
		rest, err := store.AccountAudit(ctx, site, admin, AccountAuditQuery{Before: page[1].ID}, 100)
		want(err, nil)
		if len(all) < 4 || len(page) != 2 || len(rest) != len(all)-2 || page[0].ID != all[0].ID || rest[0].ID != all[2].ID {
			t.Fatalf("audit pages: %d all, %d + %d", len(all), len(page), len(rest))
		}
		other, err := store.AccountAudit(ctx, uuid.New(), admin, AccountAuditQuery{}, 10)
		if !errors.Is(err, ErrForbidden) || len(other) != 0 {
			t.Fatalf("another site's audit: %v, %v", other, err)
		}
	})

	t.Run("guarded downgrades", func(t *testing.T) {
		source, err := newCoreMigrationSource(engine)
		want(err, nil)
		defer source.Close()
		pool, err := openPool(engine, dsn, true)
		want(err, nil)
		defer pool.Close()
		driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
		want(err, nil)
		defer driver.Close()
		run := func(version uint, up bool) error {
			t.Helper()
			var script io.ReadCloser
			if up {
				script, _, err = source.ReadUp(version)
			} else {
				script, _, err = source.ReadDown(version)
			}
			want(err, nil)
			defer script.Close()
			return driver.Run(script)
		}
		// Run each barrier without moving the journal: retained rows refuse it.
		for _, check := range []struct {
			version uint
			reason  string
		}{
			{239, "retained first grant history requires a verified pre-update backup"},
			{237, "retained account audit entries require a verified pre-update backup"},
		} {
			if err := run(check.version, false); err == nil || !strings.Contains(err.Error(), check.reason) {
				t.Fatalf("schema downgrade %d did not guard retained rows: %v", check.version, err)
			}
		}
		for _, statement := range []string{"DELETE FROM site_account_audit", "DELETE FROM site_user_grant_changes WHERE version=1"} {
			_, err := store.db.ExecContext(ctx, statement)
			want(err, nil)
		}
		for _, version := range []uint{239, 238, 237} {
			want(run(version, false), nil)
		}
		for _, version := range []uint{237, 238, 239} {
			want(run(version, true), nil)
		}
		added, err := store.CreateManagedSiteUser(ctx, site, admin, "returning", "verifier", UserGrant{Role: "editor"})
		want(err, nil)
		history, err := store.ManagedUserGrantHistory(ctx, site, admin, added.UserID, 0, 10)
		if err != nil || len(history) != 1 {
			t.Fatalf("first grant history after a downgrade and upgrade: %+v, %v", history, err)
		}
	})
}
