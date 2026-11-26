package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFederatedIdentityContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	site, secondSite := uuid.New(), uuid.New()
	create := func(siteID uuid.UUID, username, role string) uuid.UUID {
		t.Helper()
		user, err := store.CreateSiteUser(ctx, siteID, username, "fixture-verifier", UserGrant{Role: role}, false)
		must(err)
		return user
	}
	user, other := create(site, "bound-editor", "editor"), create(site, "other-editor", "editor")
	publisher := create(secondSite, "bound-publisher", "publisher")
	const issuer, subject = "https://identity.example/Realm", "CASE-sensitive-subject"
	const retained = "federated identities require a verified pre-update backup"
	link := func(siteID, userID uuid.UUID) error {
		return store.LinkFederatedIdentity(ctx, siteID, userID, issuer, subject)
	}
	unlink := func(siteID, userID uuid.UUID) error {
		return store.UnlinkFederatedIdentity(ctx, siteID, userID, issuer, subject)
	}
	now := time.Now().UTC()
	session := func(siteID uuid.UUID, issuer, subject string) ([sha256.Size]byte, error) {
		t.Helper()
		token := sha256.Sum256([]byte(uuid.NewString()))
		return token, store.CreateFederatedSession(ctx, siteID, issuer, subject, token, now.Add(time.Hour))
	}
	checkSession := func(siteID, userID uuid.UUID, token [sha256.Size]byte, role string) {
		t.Helper()
		principal, err := store.UserForSession(ctx, siteID, token, now)
		must(err)
		if principal.UserID != userID || principal.Role != role || principal.SiteID != siteID {
			t.Fatal("federated session did not use the local site grant")
		}
	}

	_, err := session(site, issuer, subject)
	expect(err, ErrNotFound)
	expect(link(site, uuid.New()), ErrNotFound)
	must(link(site, user))
	must(link(site, user))
	expect(link(site, other), ErrConflict)
	expect(store.LinkFederatedIdentity(ctx, site, user, issuer, "different-subject"), ErrConflict)
	expect(unlink(site, other), ErrConflict)
	expect(store.UnlinkFederatedIdentity(ctx, site, user, issuer, "different-subject"), ErrConflict)
	must(link(secondSite, publisher))
	for _, wrong := range [][2]string{{strings.ToLower(issuer), subject}, {issuer + "/", subject}, {issuer, strings.ToLower(subject)}, {issuer, "other-editor"}} {
		_, err := session(site, wrong[0], wrong[1])
		expect(err, ErrNotFound)
	}
	for _, id := range []uuid.UUID{site, secondSite} {
		digest, err := federatedIdentityDigest(id, issuer, subject)
		must(err)
		var stored []byte
		must(store.db.QueryRowContext(ctx, store.bind("SELECT identity_digest FROM federated_identities WHERE site_id=?"), store.id(id)).Scan(&stored))
		if len(stored) != sha256.Size || [sha256.Size]byte(stored) != digest {
			t.Fatal("binding did not store the site-scoped digest")
		}
	}
	var downErr error
	if engine == PostgreSQL {
		sql, err := coreMigrations.ReadFile("migrations/postgres/000195_federated_identities.down.sql")
		must(err)
		_, downErr = store.db.ExecContext(ctx, string(sql))
	} else {
		downErr = (mysqlMigrationDriver{db: store.db, ctx: ctx}).dropEmptyManagedTable("federated_identities", retained)
	}
	if downErr == nil || !strings.Contains(downErr.Error(), retained) {
		t.Fatal("downgrade did not protect retained bindings")
	}
	snapshot, err := session(secondSite, issuer, subject)
	must(err)
	checkSession(secondSite, publisher, snapshot, "publisher")
	_, err = store.UserForSession(ctx, site, snapshot, now)
	expect(err, ErrNotFound)

	existing, err := session(site, issuer, subject)
	must(err)
	checkSession(site, user, existing, "editor")
	account, err := store.SiteUserCredential(ctx, site, "bound-editor")
	must(err)
	stalePasswordDigest := sha256.Sum256([]byte("stale pre-unlink password proof"))
	must(store.CreateUserSession(ctx, site, user, account.Version, stalePasswordDigest, now.Add(time.Hour)))
	var wg sync.WaitGroup
	start := make(chan struct{})
	var outcomes [8]struct {
		token [sha256.Size]byte
		err   error
	}
	for i := range outcomes {
		wg.Go(func() {
			<-start
			outcomes[i].token, outcomes[i].err = session(site, issuer, subject)
		})
	}
	close(start)
	must(unlink(site, user))
	wg.Wait()
	for _, result := range outcomes {
		if result.err != nil {
			expect(result.err, ErrNotFound)
		}
		_, err := store.UserForSession(ctx, site, result.token, now)
		expect(err, ErrNotFound)
	}
	for _, token := range [][sha256.Size]byte{existing, stalePasswordDigest} {
		_, err := store.UserForSession(ctx, site, token, now)
		expect(err, ErrNotFound)
	}
	expect(store.CreateUserSession(ctx, site, user, account.Version, stalePasswordDigest, now.Add(time.Hour)), ErrNotFound)
	_, err = session(site, issuer, subject)
	expect(err, ErrNotFound)
	checkSession(secondSite, publisher, snapshot, "publisher")
	replacement, err := store.SiteUserCredential(ctx, site, "bound-editor")
	must(err)
	must(store.CreateUserSession(ctx, site, user, replacement.Version, stalePasswordDigest, now.Add(time.Hour)))
	must(unlink(site, user))
	checkSession(site, user, stalePasswordDigest, "editor")

	must(link(site, user))
	erasedToken, err := session(site, issuer, subject)
	must(err)
	_, err = store.EraseSiteAccount(ctx, site, user)
	must(err)
	expect(link(site, user), ErrNotFound)
	_, err = store.UserForSession(ctx, site, erasedToken, now)
	expect(err, ErrNotFound)
	_, err = session(site, issuer, subject)
	expect(err, ErrNotFound)
	must(store.VerifyContentSelections(ctx))
	digest, err := federatedIdentityDigest(site, issuer, subject)
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO federated_identities (site_id,user_id,identity_digest) VALUES (?,?,?)"),
		store.id(site), store.id(user), digest[:])
	must(err)
	if err := store.VerifyContentSelections(ctx); err == nil || !strings.Contains(err.Error(), "invalid federated account binding") {
		t.Fatal("backup accepted a restored binding for an erased account")
	}
	_, err = store.db.ExecContext(ctx, store.bind("DELETE FROM federated_identities WHERE site_id=?"), store.id(site))
	must(err)

	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+
		` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`),
		secondSite.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	must(store.ClearRestoredAccountAccess(ctx))
	_, err = store.UserForSession(ctx, secondSite, snapshot, now)
	expect(err, ErrNotFound)
	_, err = store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable()+" WHERE singleton=1")
	must(err)
	fresh, err := session(secondSite, issuer, subject)
	must(err)
	checkSession(secondSite, publisher, fresh, "publisher")
}
