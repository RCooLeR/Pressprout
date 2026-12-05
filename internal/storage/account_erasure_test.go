package storage

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAccountErasureContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 765432000).UTC()
	store.now = func() time.Time { return now }
	site, typ := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	createUser := func(name string, grant UserGrant, bootstrap bool) uuid.UUID {
		t.Helper()
		userID, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", grant, bootstrap)
		must(err)
		return userID
	}
	admin := createUser("erasure-admin", UserGrant{Role: "admin"}, true)
	scoped := createUser("erasure-scoped-admin", UserGrant{Role: "admin", Locale: "en"}, false)
	publisher := createUser("erasure-publisher", UserGrant{Role: "publisher", Locale: "en"}, false)
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	run := func(name, direction string) error {
		t.Helper()
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/" + name + "." + direction + ".sql")
		must(err)
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	// Schema 146 names the article column that schema 314 drops: step over it.
	const erasure, grants = "000146_site_user_erasure", "000314_drop_article_grants"
	migration := func(direction string) error {
		t.Helper()
		if direction == "up" {
			if err := run(erasure, "up"); err != nil {
				return err
			}
			return run(grants, "up")
		}
		must(run(grants, "down"))
		err := run(erasure, "down")
		if err != nil {
			must(run(grants, "up"))
		}
		return err
	}
	// An installation with active accounts can round-trip the schema change.
	must(migration("down"))
	prior, err := store.SiteUserCredential(ctx, site, "erasure-publisher")
	must(err)
	must(migration("up"))
	current, err := store.SiteUserCredential(ctx, site, "erasure-publisher")
	must(err)
	if current != prior || current.UserID != publisher {
		t.Fatal("migration changed an active account")
	}
	accountBucket := SignInBucket{Digest: SignInBucketDigest(site, "account", "erasure-publisher"), Limit: 1}
	sourceBucket := SignInBucket{Digest: SignInBucketDigest(site, "source", "192.0.2.1"), Limit: 1}
	_, err = store.ReserveSignIn(ctx, site, now, time.Hour, sourceBucket, accountBucket)
	must(err)
	generation := func() int64 {
		t.Helper()
		var value int64
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT generation FROM dependency_generations
			WHERE site_id=? AND scope='access' AND scope_key=''`), store.id(site)).Scan(&value))
		return value
	}
	before := generation()
	_, err = store.EraseSiteAccount(ctx, site, admin)
	want(err, ErrLastAdministrator)
	_, err = store.EraseSiteAccount(ctx, uuid.New(), publisher)
	want(err, ErrNotFound)
	if generation() != before {
		t.Fatal("a rejected request advanced access generation")
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "erasure", Label: "Erasure"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: publisher,
		EditorID: publisher, Locale: "en", Title: "Retained audit history", Body: []byte("[]")})
	must(err)
	session, token := [32]byte{41}, [32]byte{42}
	must(store.CreateUserSession(ctx, site, publisher, current.Version, session, now.Add(time.Hour)))
	must(store.CreatePreview(ctx, PreviewGrant{ID: uuid.New(), SiteID: site, ContentID: draft.ContentID, Revision: draft.Revision,
		SessionDigest: session, TokenDigest: token, ExpiresAt: now.Add(time.Minute)}, now))
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: publisher,
		ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/retained-erasure", Visibility: "public"}
	end := now.Add(2 * time.Minute)
	launch, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: now.Add(time.Minute), EndAt: &end})
	must(err)
	now = launch.DueAt
	armed, err := store.RunSchedule(ctx, site)
	must(err)
	if armed.State != "pending" || armed.Action != "withdraw" {
		t.Fatalf("window did not arm its protective withdrawal: %+v", armed)
	}
	_, err = store.EraseSiteAccount(ctx, site, publisher)
	want(err, ErrScheduledWithdrawal)
	_, err = store.UserForSession(ctx, site, session, now)
	must(err)
	if generation() != before {
		t.Fatal("withdrawal guard advanced access generation")
	}
	_, err = store.CancelSchedule(ctx, site, draft.ContentID, admin, armed.Generation)
	must(err)
	future, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: publisher,
		EditorID: publisher, Locale: "en", Title: "Unreleased article", Body: []byte("[]")})
	must(err)
	const futurePath = "/en/unreleased-erasure"
	pending, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: future.ContentID, ActorID: publisher, ExpectedVersion: future.Version},
		HostID:            contractHost, Revision: future.Revision, Path: futurePath, Visibility: "public",
	}, DueAt: now.Add(time.Minute)})
	must(err)
	if pending.State != "pending" || pending.Action != "publish" {
		t.Fatalf("standalone publication was not pending: %+v", pending)
	}
	_, _, err = store.ResolvePublic(ctx, site, contractHost, futurePath)
	want(err, ErrNotFound)
	receipt, err := store.EraseSiteAccount(ctx, site, publisher)
	must(err)
	if receipt.SiteID != site || receipt.UserID != publisher || !receipt.ErasedAt.Equal(now) || generation() != before+1 {
		t.Fatal("erasure did not record the expected minimal receipt and generation")
	}
	if err = migration("down"); err == nil {
		t.Fatal("downgraded a database containing an erased account")
	}
	var username, role, custom sql.NullString
	var verifier, locale string
	var credentialVersion int64
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT username,role,custom_role,password_verifier,locale,credential_version
		FROM site_users WHERE site_id=? AND user_id=?`), store.id(site), store.id(publisher)).
		Scan(&username, &role, &custom, &verifier, &locale, &credentialVersion))
	if username.Valid || role.Valid || custom.Valid || verifier != "" || locale != "" || credentialVersion != current.Version+1 {
		t.Fatal("tombstone retained account data or credential generation")
	}
	for _, table := range []string{"user_sessions", "preview_grants"} {
		var count int
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM "+table+" WHERE site_id=?"), store.id(site)).Scan(&count))
		if count != 0 {
			t.Fatalf("erasure retained rows in %s", table)
		}
	}
	for _, bucket := range []SignInBucket{sourceBucket, accountBucket} {
		wait, err := store.ReserveSignIn(ctx, site, now, time.Hour, bucket)
		must(err)
		if (wait > 0) != (bucket == sourceBucket) {
			t.Fatal("erasure should reset only the account-specific sign-in bucket")
		}
	}
	err = store.CreateUserSession(ctx, site, publisher, current.Version, session, now.Add(time.Hour))
	want(err, ErrNotFound)
	_, err = store.SiteUserCredential(ctx, site, "erasure-publisher")
	want(err, ErrNotFound)
	item, _, err := store.ResolvePublic(ctx, site, contractHost, publish.Path)
	must(err)
	if item.Revision != draft.Revision {
		t.Fatal("account erasure affected live publication")
	}
	now = pending.DueAt
	processed, err := store.RunSchedule(ctx, site)
	must(err)
	stored, err := store.PublicationSchedule(ctx, site, future.ContentID)
	must(err)
	for _, outcome := range []PublicationSchedule{processed, stored} {
		if outcome.ID != pending.ID || outcome.State != "failed" || outcome.FailureReason != "grant_revoked" || outcome.PublicationEventID != nil {
			t.Fatalf("erased publisher's schedule did not fail closed: %+v", outcome)
		}
	}
	_, _, err = store.ResolvePublic(ctx, site, contractHost, futurePath)
	want(err, ErrNotFound)
	status, err := store.ContentStatus(ctx, site, future.ContentID)
	must(err)
	if status.PublishedRevision != nil || status.DraftRevision != future.Revision {
		t.Fatal("failed schedule changed the draft or its publication status")
	}
	for _, query := range []string{
		"SELECT COUNT(*) FROM article_revisions WHERE content_id=? AND editor_id=?",
		"SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND actor_id=?",
	} {
		var count int
		must(store.db.QueryRowContext(ctx, store.bind(query), store.id(draft.ContentID), store.id(publisher)).Scan(&count))
		if count == 0 {
			t.Fatal("erasure removed a historical actor reference")
		}
	}
	newPublisher := createUser("erasure-publisher", UserGrant{Role: "publisher"}, false)
	before = generation()
	if newPublisher == publisher {
		t.Fatal("reused username revived the erased UUID")
	}
	retried, err := store.EraseSiteAccount(ctx, site, publisher)
	must(err)
	if retried.SiteID != receipt.SiteID || retried.UserID != receipt.UserID || !retried.ErasedAt.Equal(receipt.ErasedAt) || generation() != before {
		t.Fatal("retry did not return the same receipt without mutation")
	}
	_, err = store.EraseSiteAccount(ctx, site, scoped)
	must(err)
	secondAdmin := createUser("erasure-second-admin", UserGrant{Role: "admin"}, false)
	start, results := make(chan struct{}), make(chan error, 2)
	for _, actor := range []uuid.UUID{admin, secondAdmin} {
		go func() {
			<-start
			_, err := store.EraseSiteAccount(ctx, site, actor)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first == nil {
		want(second, ErrLastAdministrator)
	} else {
		want(first, ErrLastAdministrator)
		must(second)
	}
}
