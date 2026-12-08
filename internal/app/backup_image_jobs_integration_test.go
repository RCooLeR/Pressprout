package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise both native restore iterations against a pending provider request
// and an already completed immutable private image in the same backup bundle.
func prepareImageJobsBackup(t *testing.T, ctx context.Context, source *storage.Store, site uuid.UUID, privateDir string) func(*storage.Store, string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	operator, err := access.New(source).CreateUser(ctx, site, "backup-image-operator", uuid.NewString(), access.Admin, "", false)
	must(err)
	provider := strings.Repeat("a", 64)
	create := func() storage.ImageJob {
		t.Helper()
		job, created, err := source.CreateImageJob(ctx, storage.ImageJobInput{SiteID: site, ActorID: operator,
			RequestID: uuid.New(), Model: "backup-image-fixture", ProviderFingerprint: provider, Prompt: "Synthetic restore fixture", DailyLimit: 4})
		must(err)
		if !created || job.State != "queued" {
			t.Fatal("image backup fixture did not create a queued request")
		}
		return job
	}
	completed := create()
	worker := uuid.New()
	claim, err := source.ClaimImageJob(ctx, site, worker, provider)
	must(err)
	_, err = source.BeginImageJobSubmission(ctx, claim)
	must(err)
	_, err = source.AcceptImageJobSubmission(ctx, claim, "backup-provider-receipt")
	must(err)
	claim, err = source.ClaimImageJob(ctx, site, worker, provider)
	must(err)
	var pixels bytes.Buffer
	must(png.Encode(&pixels, image.NewGray(image.Rect(0, 0, 512, 512))))
	staged, err := downloads.StageGeneratedImage(ctx, privateDir, pixels.Bytes())
	must(err)
	staged.Name = "backup-generated-image.jpg"
	completed, err = source.CompleteImageJob(ctx, claim, staged)
	must(err)
	if completed.State != "completed" || completed.VersionID == nil {
		t.Fatal("image backup fixture did not retain its completed private version")
	}
	imageSource, err := source.FeaturedImageSource(ctx, site, *completed.VersionID)
	must(err)
	versions, err := source.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 10)
	must(err)
	var generated storage.MediaVersion
	for _, version := range versions {
		if version.ID == *completed.VersionID {
			generated = version
			break
		}
	}
	if generated.FileID == uuid.Nil {
		t.Fatal("image backup fixture is missing its logical file")
	}
	sourceBytes, err := os.ReadFile(filepath.Join(privateDir, imageSource.Checksum))
	must(err)
	queued := create()
	return func(restored *storage.Store, assets string) {
		t.Helper()
		pending, err := restored.ImageJob(ctx, site, queued.ID)
		must(err)
		if pending.State != "uncertain" || pending.Code != "restore_snapshot" || pending.VersionID != nil {
			t.Fatal("restore released or changed the pending image-generation snapshot")
		}
		if _, err := restored.ClaimImageJob(ctx, site, uuid.New(), provider); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("a worker could claim a quarantined image-generation snapshot: %v", err)
		}
		done, err := restored.ImageJob(ctx, site, completed.ID)
		must(err)
		if done.State != "completed" || done.VersionID == nil || *done.VersionID != *completed.VersionID {
			t.Fatal("restore lost or replaced the completed image-generation receipt")
		}
		result, err := restored.FeaturedImageSource(ctx, site, *done.VersionID)
		must(err)
		if result != imageSource {
			t.Fatal("restore changed the generated private image metadata")
		}
		restoredBytes, err := os.ReadFile(filepath.Join(assets, "private", result.Checksum))
		must(err)
		config, format, err := image.DecodeConfig(bytes.NewReader(restoredBytes))
		must(err)
		if !bytes.Equal(restoredBytes, sourceBytes) || format != "jpeg" || config.Width != 512 || config.Height != 512 {
			t.Fatal("restore lost or corrupted the generated private image bytes")
		}
		versions, err := restored.MediaVersions(ctx, site, generated.FileID, uuid.Nil, 10)
		must(err)
		if len(versions) != 1 || versions[0].PrivateFileVersion != generated.PrivateFileVersion || versions[0].Editorial || versions[0].FeaturedRendition || versions[0].InlineRendition {
			t.Fatal("restore duplicated or publicly approved the generated private image")
		}
	}
}
