package storage

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestPublicModuleBlocksContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	foreignSite, foreignType := uuid.New(), uuid.New()
	for site, kind := range map[uuid.UUID]uuid.UUID{contractSite: contractType, foreignSite: foreignType} {
		must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "article", Label: "Article"}))
	}
	create := func(site, kind uuid.UUID, slug, locale string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: site, TypeID: kind, ContentID: uuid.New(), OwnerID: contractActor,
			EditorID: contractActor, Locale: locale, Title: slug, Slug: slug, Body: []byte("[]"),
		})
		must(err)
		return draft
	}
	change := func(site uuid.UUID, draft Snapshot) PublicationChange {
		return PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version}
	}
	publish := func(site, host uuid.UUID, draft Snapshot, path, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: change(site, draft), HostID: host,
			Revision: draft.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	visible := create(contractSite, contractType, "article", "en")
	private := create(contractSite, contractType, "private", "en")
	otherHost := create(contractSite, contractType, "other-host", "en")
	otherLocale := create(contractSite, contractType, "other-locale", "uk")
	otherSite := create(foreignSite, foreignType, "other-site", "en")
	publish(contractSite, contractHost, visible, "/en/caf%C3%A9", "public")
	publish(contractSite, contractHost, private, "/en/private", "private")
	publish(contractSite, uuid.New(), otherHost, "/en/other-host", "public")
	publish(contractSite, contractHost, otherLocale, "/uk/other-locale", "public")
	publish(foreignSite, contractHost, otherSite, "/en/other-site", "public")

	first := ModulePackage{ID: "contract.blocks", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	next := ModulePackage{ID: first.ID, Version: "1.1.0", Digest: strings.Repeat("b", 64)}
	const legacy = "contract.legacy"
	must(store.SetModuleEnabled(ctx, legacy, true, nil, nil))
	must(store.RegisterModulePackages(ctx, []ModulePackage{first}))

	owners := []string{first.ID, legacy, first.ID}
	targets := []uuid.UUID{visible.ContentID, private.ContentID, otherHost.ContentID, otherLocale.ContentID, otherSite.ContentID, visible.ContentID}
	for i := range moduleBlockBatchSize {
		owners = append(owners, fmt.Sprintf("contract.missing-%d", i))
		targets = append(targets, uuid.New())
	}
	traces := diagnostics.NewStore(1, 0)
	read := func(requestedOwners []string, wantPackages map[string]ModulePackage, wantTargets map[uuid.UUID]ModuleBlockTarget, wantCalls map[string]int) {
		t.Helper()
		traceCtx, capture := traces.Begin(ctx, contractSite, "GET", "/en/article")
		packages, articles, err := store.PublicModuleBlocks(traceCtx, contractSite, contractHost, "en", requestedOwners, targets)
		must(err)
		if !maps.Equal(packages, wantPackages) || !maps.Equal(articles, wantTargets) {
			t.Fatalf("public module data = %+v, %+v; want %+v, %+v", packages, articles, wantPackages, wantTargets)
		}
		traces.Finish(capture)
		trace := traces.Latest(contractSite, 1)[0]
		calls := make(map[string]int)
		for _, operation := range trace.Operations {
			calls[operation.Name]++
		}
		if !maps.Equal(calls, wantCalls) || trace.SQLCalls != len(trace.Operations) {
			t.Fatalf("public module SQL = %+v (%d calls); want %+v", calls, trace.SQLCalls, wantCalls)
		}
	}
	articles := map[uuid.UUID]ModuleBlockTarget{visible.ContentID: {Title: "article", Path: "/en/caf%C3%A9/", TypeKey: "article"}}
	packageCalls := map[string]int{"public_module_block_packages": 2}
	bothCalls := map[string]int{"public_module_block_packages": 2, "public_module_block_targets": 2, "language_layout": 1}
	read(nil, nil, nil, nil)
	read(owners, nil, nil, packageCalls)
	must(store.SetModulePackageEnabled(ctx, first, true, nil, nil))
	read(owners, map[string]ModulePackage{first.ID: first}, articles, bothCalls)
	must(store.RegisterModulePackages(ctx, []ModulePackage{next}))
	packages := map[string]ModulePackage{next.ID: next}

	draft, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: visible.ContentID, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: visible.Version + 1, Title: "Changed title", Slug: "changed", Body: []byte("[]")})
	must(err)
	read(owners, packages, articles, bothCalls)
	publish(contractSite, contractHost, draft, "/en/moved", "public")
	articles[visible.ContentID] = ModuleBlockTarget{Title: "Changed title", Path: "/en/moved/", TypeKey: "article"}
	read(owners, packages, articles, bothCalls)
	_, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: draft.ContentID,
		ActorID: contractActor, ExpectedVersion: draft.Version + 1})
	must(err)
	read(owners, packages, nil, bothCalls)
	must(store.SetModulePackageEnabled(ctx, next, false, nil, nil))
	read(owners, nil, nil, packageCalls)
}
