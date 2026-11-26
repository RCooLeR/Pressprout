package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/password"
)

func TestArticlePasswordContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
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

	site, kind, host, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err := store.CreateSiteUser(ctx, site, "password-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	publisher, err := store.CreateSiteUser(ctx, site, "password-publisher", "fixture-verifier",
		UserGrant{Role: "publisher", Locale: "en", ObjectID: id}, false)
	must(err)
	other, err := store.CreateSiteUser(ctx, site, "password-other", "fixture-verifier", UserGrant{Role: "publisher", Locale: "uk"}, false)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "password", Key: "article", Label: "Article"}))
	migrateUpgradeFixture(t, ctx, engine, dsn, 154)
	draft := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: id,
		OwnerID: publisher, EditorID: publisher, Locale: "en", Title: "Protected article", Slug: "protected", Body: json.RawMessage(`[]`)})
	current, err := store.ContentStatus(ctx, site, id)
	must(err)
	change := PublicationChange{SiteID: site, ContentID: id, ActorID: publisher, ExpectedVersion: current.Version}
	const path = "/en/protected"
	publish := PublishInput{PublicationChange: change, HostID: host, Path: path, Revision: draft.Revision, Visibility: "private"}
	edition := seedPreFeedPublication(t, ctx, store, publish)
	change.ExpectedVersion++
	must(Migrate(ctx, engine, dsn))
	verifier, err := password.NewVerifier("fixture article password")
	must(err)
	rotated, err := password.NewVerifier("rotated article password")
	must(err)

	status, err := store.ArticlePasswordStatus(ctx, site, id)
	must(err)
	if status {
		t.Fatal("legacy private article acquired a policy")
	}
	_, err = store.ArticlePasswordPolicy(ctx, site, host, path)
	want(err, ErrNotFound)
	unauthorized := change
	unauthorized.ActorID = other
	want(store.SetArticlePassword(ctx, unauthorized, verifier), ErrNotFound)
	want(store.SetArticlePassword(ctx, change, "fixture article password"), ErrInvalid)
	must(store.SetArticlePassword(ctx, change, verifier))
	want(store.SetArticlePassword(ctx, change, ""), ErrConflict)
	change.ExpectedVersion++

	first, err := store.ArticlePasswordPolicy(ctx, site, host, path)
	must(err)
	if first.ContentID != id || first.Generation != edition.Generation || first.Revision != edition.Revision ||
		first.Path != path || first.Locale != "en" || first.Verifier != verifier || first.Key == [32]byte{} {
		t.Fatal("gate did not match the selected edition")
	}
	encoded, err := json.Marshal(first)
	must(err)
	if strings.Contains(string(encoded), verifier) || strings.Contains(string(encoded), "\"Key\"") {
		t.Fatal("gate marshaled its secrets")
	}
	_, err = store.ArticlePasswordPolicy(ctx, uuid.New(), host, path)
	want(err, ErrNotFound)
	_, err = store.ArticlePasswordPolicy(ctx, site, uuid.New(), path)
	want(err, ErrNotFound)
	_, err = store.ArticlePasswordPolicy(ctx, site, host, "/en/other")
	want(err, ErrNotFound)
	_, _, err = store.ResolvePublic(ctx, site, host, path)
	want(err, ErrNotFound)

	const retained = "retained article password policies require a verified pre-update backup"
	if engine == PostgreSQL {
		statement, readErr := coreMigrations.ReadFile("migrations/postgres/000155_article_password_policies.down.sql")
		must(readErr)
		_, err = store.db.ExecContext(ctx, string(statement))
	} else {
		path := "migrations/mysql/000155_article_password_policies.down.sql"
		statement, readErr := coreMigrations.ReadFile(path)
		must(readErr)
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
	}
	if err == nil || !strings.Contains(err.Error(), retained) {
		t.Fatalf("populated downgrade guard returned %v", err)
	}

	must(store.SetArticlePassword(ctx, change, rotated))
	change.ExpectedVersion++
	second, err := store.ArticlePasswordPolicy(ctx, site, host, path)
	must(err)
	if second.Key == first.Key || second.Verifier != rotated || second.Generation != first.Generation {
		t.Fatal("rotation failed to replace the credential within its edition")
	}
	current, err = store.ContentStatus(ctx, site, id)
	must(err)
	if current.Version != change.ExpectedVersion || current.DraftRevision != draft.Revision || current.Generation != edition.Generation ||
		current.Visibility == nil || *current.Visibility != "private" {
		t.Fatal("password change modified the article beyond its concurrency version")
	}

	publish.PublicationChange = change
	publish.Path = "/en/moved"
	_, err = store.Publish(ctx, publish)
	must(err)
	change.ExpectedVersion++
	_, err = store.ArticlePasswordPolicy(ctx, site, host, path)
	want(err, ErrNotFound)
	_, err = store.ArticlePasswordPolicy(ctx, site, host, publish.Path)
	want(err, ErrNotFound)
	status, err = store.ArticlePasswordStatus(ctx, site, id)
	must(err)
	if status {
		t.Fatal("new edition inherited the previous password")
	}
	must(store.ChangeSiteUserGrant(ctx, site, "password-publisher", UserGrant{Role: "editor", Locale: "en", ObjectID: id}))
	want(store.SetArticlePassword(ctx, change, ""), ErrNotFound)
	must(store.ChangeSiteUserGrant(ctx, site, "password-publisher", UserGrant{Role: "publisher", Locale: "en", ObjectID: id}))
	must(store.SetArticlePassword(ctx, change, ""))
	migrateUpgradeFixture(t, ctx, engine, dsn, 154)
	must(Migrate(ctx, engine, dsn))

	resourceType, resourceID := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: resourceType, Namespace: "password", Key: "resource", Label: "Resource"}))
	resource, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: resourceType, ContentID: resourceID,
		OwnerID: other, EditorID: other, Locale: "uk", Title: "Protected resource", Slug: "resource", Body: json.RawMessage(`[]`)})
	must(err)
	resourceChange := PublicationChange{SiteID: site, ContentID: resourceID, ActorID: other, ExpectedVersion: resource.Version}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: resourceChange, HostID: host,
		Path: "/uk/resource", Revision: resource.Revision, Visibility: "private"})
	must(err)
	resourceChange.ExpectedVersion++
	must(store.SetArticlePassword(ctx, resourceChange, verifier))
	gate, err := store.ArticlePasswordPolicy(ctx, site, host, "/uk/resource")
	must(err)
	if gate.ContentID != resourceID {
		t.Fatal("custom post type did not acquire its password policy")
	}
}
