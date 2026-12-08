package app

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareDownloadBundleBackup(t *testing.T, ctx context.Context, source *storage.Store, engine storage.Engine,
	site uuid.UUID, dsnFile, dir string, guide storage.PrivateFileVersion, guideBody string) func(*storage.Store, string) {
	t.Helper()
	const detailsName, detailsBody = "press-notes.txt", "Notes for the media.\n"
	details, err := downloads.Import(ctx, dir, source, site, uuid.Nil, detailsName, "", strings.NewReader(detailsBody))
	if err != nil {
		t.Fatal(err)
	}
	build := bundleCLI(ctx, engine, dsnFile, dir, site)
	bundle, err := build("press-kit.zip", guide.ID, details.ID)
	if err != nil {
		t.Fatal(err)
	}
	original := readDownloadBundle(t, dir, bundle)
	grant, token, digest := issueBundleGrant(t, ctx, source, site, bundle)
	if _, err := source.AcceptDownloadTerms(ctx, site, grant.ID, digest, 1); err != nil {
		t.Fatal(err)
	}
	return func(restored *storage.Store, restoredDir string) {
		t.Helper()
		raw := readDownloadBundle(t, restoredDir, bundle)
		if !bytes.Equal(original, raw) {
			t.Fatal("native restore changed the private ZIP bytes")
		}
		assertDownloadBundle(t, raw, []string{guide.Name, detailsName}, []string{guideBody, detailsBody})
		verifyBundleTransfer(t, ctx, restored, site, restoredDir, grant, token, raw, http.StatusPartialContent)
	}
}
