package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/password"
)

// TestSharedRestoreEpochContract simulates the persisted singleton state at
// two completed restores. It does not itself perform backup/restore.
func TestSharedRestoreEpochContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := func(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:]) }
	site, primary := contractSite, uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: contractType, Namespace: "contract", Key: "article", Label: "Article"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Epoch article", Slug: "epoch-article", Body: []byte(`[]`)})
	must(err)
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/epoch-article", Visibility: "public"})
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, 0, true, "G-TEST123")
	must(err)
	file, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{Checksum: digest("file"), Size: 7, ContentType: "text/plain", Name: "test.txt"})
	must(err)
	pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Label: "Epoch package", Versions: []uuid.UUID{file.ID}})
	must(err)
	token := digest("token")
	grant, err := store.IssueDownloadGrant(ctx, site, pack, file.ID, digest("request"), token, time.Hour)
	must(err)
	verifier, err := password.NewVerifier("fixture package password")
	must(err)
	_, err = store.SetDownloadPackagePassword(ctx, site, pack, 0, verifier)
	must(err)
	issue := func() DownloadPasswordProof {
		t.Helper()
		gate, err := store.DownloadGrantPassword(ctx, site, grant.ID, token)
		must(err)
		value, _, err := gate.Proof("https://example.test", time.Now())
		must(err)
		return DownloadPasswordProof{Origin: "https://example.test", Cookie: value}
	}
	checkProof := func(proof DownloadPasswordProof, want error) {
		t.Helper()
		_, err := store.AuthorizeDownloadWithPassword(ctx, site, grant.ID, token, "HEAD", false, proof)
		if !errors.Is(err, want) {
			t.Fatalf("proof got %v, want %v", err, want)
		}
	}
	old := issue()
	checkProof(old, nil)
	epoch1, epoch2 := uuid.New(), uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), primary.String(), epoch1.String(), strings.Repeat("0", 64))
	must(err)
	t.Cleanup(func() { _, _ = store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable()+" WHERE singleton=1") })
	// A restore disarms measurement; reproduce the re-enable transition.
	_, err = store.SetMeasurementSetting(ctx, site, 1, false, "G-TEST123")
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, 2, true, "G-TEST123")
	must(err)
	setting, _, err := store.MeasurementPublicSetting(ctx, site, contractHost, "/en/epoch-article")
	must(err)
	if setting.Epoch != epoch1 {
		t.Fatalf("measurement epoch %s", setting.Epoch)
	}
	_, _, err = store.MeasurementPublicSetting(ctx, site, uuid.New(), "/en/epoch-article")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-host measurement: %v", err)
	}
	checkProof(old, ErrDownloadPasswordRequired)
	fresh := issue()
	checkProof(fresh, nil)
	_, err = store.DownloadGrantPassword(ctx, primary, grant.ID, token)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site grant lookup: %v", err)
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+store.restoreTable()+" SET cache_epoch=? WHERE singleton=1"), epoch2.String())
	must(err)
	checkProof(fresh, ErrDownloadPasswordRequired)
	newer := issue()
	checkProof(newer, nil)
	setting, _, err = store.MeasurementPublicSetting(ctx, site, contractHost, "/en/epoch-article")
	must(err)
	if setting.Epoch != epoch2 {
		t.Fatal("second epoch not reflected")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+store.restoreTable()+" SET cache_epoch=? WHERE singleton=1"), uuid.Nil.String())
	must(err)
	_, err = store.DownloadGrantPassword(ctx, site, grant.ID, token)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("zero epoch password: %v", err)
	}
	_, _, err = store.MeasurementPublicSetting(ctx, site, contractHost, "/en/epoch-article")
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("zero epoch measurement: %v", err)
	}
	_, err = store.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='restoring' WHERE singleton=1")
	must(err)
	_, err = store.DownloadGrantPassword(ctx, site, grant.ID, token)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("maintenance password: %v", err)
	}
	_, _, err = store.MeasurementPublicSetting(ctx, site, contractHost, "/en/epoch-article")
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("maintenance measurement: %v", err)
	}
}
