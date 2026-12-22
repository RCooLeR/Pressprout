package app

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The full and the changed-only sweep read pinned sections as readers do.
func TestQualitySweepPinnedSectionContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") == "" || dsn == "" || engine == "" {
		t.Skip("requires an explicitly disposable quality sweep database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	site, typ := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "quality", Key: "article", Label: "Article"}))
	must(store.EnableReusableSections(ctx, site))
	actor, err := store.CreateSiteUser(ctx, site, "section-sweep", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	create := func(typeID uuid.UUID, title, block string) storage.Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Title: title, Locale: "en",
			Body: fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[%s]}`, block)})
		must(err)
		return snap
	}
	section := create(storage.SectionTypeID(site), "Hours", fmt.Sprintf(`{"id":%q,"type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read more","marks":[{"type":"link","attrs":{"href":"/retired-local-path"}}]}]}]}}}`, uuid.New()))
	article := create(typ, "Visit", fmt.Sprintf(`{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}`, uuid.New(), section.ContentID, section.Revision))
	findings := func() []storage.QualityFinding {
		t.Helper()
		items, err := store.ContentQualityFindings(ctx, storage.QualityQuery{SiteID: site, ActorID: actor, ContentID: article.ContentID, State: "open", Rule: "broken_local_link", Limit: 5})
		must(err)
		return items
	}
	origin, err := url.Parse("https://quality.example")
	must(err)
	status := http.StatusNotFound
	check := func(context.Context, *url.URL) (int, error) { return status, nil }

	queued, err := changedQualityBatch(ctx, store, site, actor, origin, check, 5)
	must(err)
	first := findings()
	if queued != (qualityWorkReceipt{Claimed: 2, Checked: 2, ReadyDrained: true}) || len(first) != 1 || first[0].Path != "/retired-local-path" {
		t.Fatalf("the change queue missed a pinned section: %+v, %+v", queued, first)
	}
	cursor := qualityCursor{Site: site, Actor: actor, Origin: origin.String()}
	full, err := fullQualityBatch(ctx, store, origin, check, 5, &cursor)
	must(err)
	if again := findings(); full != (qualityPassReceipt{Checked: 2, Complete: true}) || len(again) != 1 || again[0].ID != first[0].ID {
		t.Fatalf("the full sweep disagreed with the change queue: %+v, %+v", full, again)
	}
	status = http.StatusOK
	_, err = fullQualityBatch(ctx, store, origin, check, 5, &cursor)
	must(err)
	if left := findings(); len(left) != 0 {
		t.Fatalf("a restored target left a finding open: %+v", left)
	}
}
