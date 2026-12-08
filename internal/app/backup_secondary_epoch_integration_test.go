package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/password"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// prepareSecondaryEpochBackup puts a separate site's live data into the actual
// backup; its returned check is called after each of two native restores.
func prepareSecondaryEpochBackup(t *testing.T, ctx context.Context, source *storage.Store, privateDir string) func(*storage.Store) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hash := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	actor, err := source.CreateSiteUser(ctx, site, "secondary-epoch-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "fixture", Key: "article", Label: "Article"}))
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Secondary site", Slug: "secondary-epoch", Body: []byte(`[]`)})
	must(err)
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/en/secondary-epoch", Visibility: "public"})
	must(err)
	_, err = source.SetMeasurementSetting(ctx, site, 0, true, "G-TEST123")
	must(err)
	file, err := downloads.Import(ctx, privateDir, source, site, uuid.Nil, "secondary.txt", "", strings.NewReader("secondary private fixture"))
	must(err)
	pack, err := source.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Secondary package", Versions: []uuid.UUID{file.ID}})
	must(err)
	token := hash("secondary bearer")
	grant, err := source.IssueDownloadGrant(ctx, site, pack, file.ID, hash("secondary request"), token, time.Hour)
	must(err)
	verifier, err := password.NewVerifier("secondary fixture password")
	must(err)
	_, err = source.SetDownloadPackagePassword(ctx, site, pack, 0, verifier)
	must(err)
	issue := func(store *storage.Store) storage.DownloadPasswordProof {
		t.Helper()
		gate, err := store.DownloadGrantPassword(ctx, site, grant.ID, token)
		must(err)
		value, _, err := gate.Proof("https://example.test", time.Now())
		must(err)
		return storage.DownloadPasswordProof{Origin: "https://example.test", Cookie: value}
	}
	previous := issue(source)
	return func(restored *storage.Store) {
		t.Helper()
		setting, err := restored.GetMeasurementSetting(ctx, site)
		must(err)
		if setting.Enabled {
			t.Fatal("secondary measurement was not disarmed")
		}
		_, err = restored.SetMeasurementSetting(ctx, site, setting.Version, true, setting.ID)
		must(err)
		current, _, err := restored.MeasurementPublicSetting(ctx, site, host, "/en/secondary-epoch")
		must(err)
		if current.Epoch == uuid.Nil {
			t.Fatal("secondary measurement missing restore epoch")
		}
		_, err = restored.AuthorizeDownloadWithPassword(ctx, site, grant.ID, token, "HEAD", false, previous)
		if !errors.Is(err, storage.ErrDownloadPasswordRequired) {
			t.Fatalf("old proof after restore: %v", err)
		}
		previous = issue(restored)
		_, err = restored.AuthorizeDownloadWithPassword(ctx, site, grant.ID, token, "HEAD", false, previous)
		must(err)
	}
}
