package storage

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// An article keeps its addresses while it is offline or in the trash, also a long one. MySQL 9.7
// refused every address of more than 35 bytes under the primary key that step 483 replaces.
func TestLongAddressRetentionContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := store.InstallSite(ctx, "long-address-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, host := installed.SiteID, installed.HostID
	actor, err := store.CreateSiteUser(ctx, site, "long-address-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: installed.PostTypeID, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Long address", Slug: "long-address", Body: []byte("[]")})
	must(err)
	change := func() PublicationChange {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		return PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(path string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: change(), HostID: host, Revision: draft.Revision, Path: path, Visibility: "public"})
		must(err)
	}
	addresses := func(table string) []string {
		t.Helper()
		rows, err := store.db.QueryContext(ctx, store.bind("SELECT normalized_path, kind FROM "+table+" WHERE site_id=? AND content_id=?"), store.id(site), store.id(draft.ContentID))
		must(err)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var path, kind string
			must(rows.Scan(&path, &kind))
			out = append(out, kind+" "+path)
		}
		must(rows.Err())
		slices.Sort(out)
		return out
	}
	expect := func(when, table string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if got := addresses(table); !slices.Equal(got, want) {
			t.Fatalf("%s: %s holds %q, want %q", when, table, got, want)
		}
	}

	short, long, longest := "/"+strings.Repeat("a", 34), "/"+strings.Repeat("b", 35), "/"+strings.Repeat("c", 511)
	for _, path := range []string{short, long, longest} {
		publish(path)
	}
	online := []string{"redirect " + short, "redirect " + long, "canonical " + longest}
	expect("online", "routes", online...)
	must(store.Unpublish(ctx, change()))
	expect("offline", "retained_article_routes", online...)

	// The step and its way back keep the addresses that are already there.
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 482))
	expect("one step down", "retained_article_routes", online...)
	must(Migrate(ctx, engine, dsn))
	expect("up again", "retained_article_routes", online...)

	publish(long)
	expect("online again", "routes", "redirect "+short, "canonical "+long, "redirect "+longest)
	expect("online again", "retained_article_routes")
	status, err := store.Trash(ctx, change())
	must(err)
	expect("in the trash", "retained_article_routes", "redirect "+short, "canonical "+long, "redirect "+longest)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version})
	must(err)
	expect("deleted", "retained_article_routes")

	// The foreign key still refuses an address without an article.
	other, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: installed.PostTypeID, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Second", Slug: "second", Body: []byte("[]")})
	must(err)
	insert := store.bind(`INSERT INTO retained_article_routes (content_id,site_id,host_id,normalized_path,kind,redirect_status) VALUES (?,?,?,?,'canonical',308)`)
	if _, err := store.db.ExecContext(ctx, insert, store.id(uuid.New()), store.id(site), store.id(host), longest); err == nil {
		t.Fatal("an address without an article was accepted")
	}
	_, err = store.db.ExecContext(ctx, insert, store.id(other.ContentID), store.id(site), store.id(host), longest)
	must(err)
}
