package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestDownloadGardenMigrationContract gives existing downloads the garden of
// their page, or the main garden, and refuses a downgrade that would forget it.
func TestDownloadGardenMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := store.InstallSite(ctx, "download-garden-owner", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.Downloads, true))
	must(err)
	site, host := installed.SiteID, installed.HostID
	admin, err := store.CreateSiteUser(ctx, site, "download-garden-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	garden, err := store.CreateGarden(ctx, CreateGardenInput{SiteID: site, ActorID: admin, Key: "north", Name: "North", Address: "north", AllTypes: true})
	must(err)
	north := garden.GardenID
	page, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, GardenID: north, TypeID: installed.PageTypeID, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Report", Slug: "report", Body: []byte(`[]`)})
	must(err)
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: page.ContentID, ActorID: admin, ExpectedVersion: 1}, HostID: north, Revision: 1, Path: "/report", Visibility: "public"})
	must(err)
	file := func(garden uuid.UUID, name string) uuid.UUID {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{GardenID: garden, Checksum: strings.Repeat("a", 64), Size: 12, ContentType: "application/pdf", Name: name})
		must(err)
		return version.ID
	}
	northFile, mainFile := file(north, "north.pdf"), file(host, "main.pdf")
	create := func(want uuid.UUID, in DownloadPackageInput) uuid.UUID {
		t.Helper()
		in.SiteID, in.Label = site, "Report"
		pack, err := store.CreateDownloadPackage(ctx, in)
		must(err)
		got, err := store.DownloadPackageGarden(ctx, site, pack)
		must(err)
		if got != want {
			t.Fatalf("package in %s, want %s", got, want)
		}
		return pack
	}
	onPage := create(north, DownloadPackageInput{ContentID: page.ContentID, Versions: []uuid.UUID{northFile}})
	onSite := create(host, DownloadPackageInput{Versions: []uuid.UUID{mainFile}})
	alone := create(north, DownloadPackageInput{Versions: []uuid.UUID{northFile}})
	for name, in := range map[string]DownloadPackageInput{
		"files of two gardens":         {Versions: []uuid.UUID{northFile, mainFile}},
		"a file of another garden":     {Versions: []uuid.UUID{mainFile}, GardenID: north},
		"a page of another garden":     {Versions: []uuid.UUID{mainFile}, GardenID: host, ContentID: page.ContentID},
		"a garden that does not exist": {Versions: []uuid.UUID{mainFile}, GardenID: uuid.New()},
	} {
		in.SiteID, in.Label = site, name
		if _, err := store.CreateDownloadPackage(ctx, in); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 488); err == nil || !strings.Contains(err.Error(), "non-main garden downloads") {
		t.Fatalf("downgrade with a download that only its garden places: %v", err)
	}
	for _, table := range []string{"download_package_files", "download_packages"} {
		_, err = store.db.ExecContext(ctx, store.bind("DELETE FROM "+table+" WHERE site_id=? AND package_id=?"), store.id(site), store.id(alone))
		must(err)
	}
	// The refused downgrade stopped on its way, so the next one starts from the newest schema again.
	must(Migrate(ctx, engine, dsn))
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 485))
	must(Migrate(ctx, engine, dsn))
	for pack, want := range map[uuid.UUID]uuid.UUID{onPage: north, onSite: host} {
		if got, err := store.DownloadPackageGarden(ctx, site, pack); err != nil || got != want {
			t.Fatalf("after the upgrade %s is in %s, want %s: %v", pack, got, want, err)
		}
	}
}
