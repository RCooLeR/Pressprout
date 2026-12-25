package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressExportVisibilityContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "export-actor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "core", Key: "post", Label: "Post",
	}))
	file, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{
		Checksum:    strings.Repeat("b", 64),
		Size:        1024,
		ContentType: "image/jpeg",
		Name:        "cover.jpg",
	})
	must(err)
	must(store.SetFeaturedRendition(ctx, contractSite, file.ID, &FeaturedRendition{
		Checksum: strings.Repeat("c", 64), Size: 512, Width: 800, Height: 600,
	}))
	must(store.SetInlineRendition(ctx, contractSite, file.ID, &FeaturedRendition{
		Checksum: strings.Repeat("d", 64), Size: 256, Width: 640, Height: 480,
	}))
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000031","type":"core.image","version":1,"attrs":{"version_id":"` + file.ID.String() + `","alt":"Photo","caption":""}}]}`)

	create := func(slug string) Snapshot {
		t.Helper()
		d, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Article " + slug, Slug: slug, Body: body,
			FeaturedImageVersionID: &file.ID, CanSelectPrivateMedia: true,
		})
		must(err)
		return d
	}

	pubDraft := create("public-post")
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: pubDraft.ContentID, ActorID: actor, ExpectedVersion: pubDraft.Version},
		HostID: contractHost, Revision: pubDraft.Revision, Path: "/en/public-post", Visibility: "public",
	})
	must(err)

	privDraft := create("private-post")
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: privDraft.ContentID, ActorID: actor, ExpectedVersion: privDraft.Version},
		HostID: contractHost, Revision: privDraft.Revision, Path: "/en/private-post", Visibility: "private",
	})
	must(err)

	unpublished := create("draft-post")

	exported := map[uuid.UUID]WordPressExportItem{}
	must(store.WordPressExport(ctx, WordPressExportQuery{SiteID: contractSite, Status: WordPressExportAll}, func(item WordPressExportItem) error {
		exported[item.ContentID] = item
		return nil
	}))
	if len(exported) != 3 {
		t.Fatalf("exported %d items, want 3", len(exported))
	}
	if pub := exported[pubDraft.ContentID]; pub.FeaturedImage == nil || pub.FeaturedImage.VersionID != file.ID || len(pub.InlineImages) != 1 {
		t.Fatalf("public item missing expected approved media: %+v", pub)
	}
	if priv := exported[privDraft.ContentID]; priv.FeaturedImage != nil || len(priv.InlineImages) != 0 {
		t.Fatalf("private published item leaked public media: featured=%+v inline=%+v", priv.FeaturedImage, priv.InlineImages)
	}
	if dr := exported[unpublished.ContentID]; dr.FeaturedImage != nil || len(dr.InlineImages) != 0 {
		t.Fatalf("draft item leaked public media: featured=%+v inline=%+v", dr.FeaturedImage, dr.InlineImages)
	}
}
