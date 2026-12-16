package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An outstanding connection in each native snapshot must be removed at restore
// time so the editor explicitly opts in again on the new installation.
func prepareEditorialMCPBackup(t *testing.T, ctx context.Context, source *storage.Store, site, operator, article uuid.UUID) func(*storage.Store) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	session := func(store *storage.Store) [32]byte {
		t.Helper()
		var secret [32]byte
		rand.Read(secret[:])
		digest := sha256.Sum256(secret[:])
		check(store.CreateUserSession(ctx, site, operator, 1, digest, time.Now().Add(time.Hour)))
		return digest
	}
	status, err := source.ContentStatus(ctx, site, article)
	check(err)
	binding := storage.EditorialMCPBinding{SiteID: site, ActorID: operator, ContentID: article,
		SessionDigest: session(source), Version: status.Version, DraftRevision: status.DraftRevision}
	brief := &storage.EditorialArtworkBrief{Brief: "An ink drawing of a native oak leaf", Placement: "inline"}
	approved, approvedToken, err := source.IssueEditorialMCP(ctx, binding, storage.EditorialMCPScope{ShareArtwork: true})
	check(err)
	_, err = source.SubmitEditorialMCP(ctx, site, approvedToken, storage.EditorialMCPProposal{ArtworkBrief: brief})
	check(err)
	request := storage.ImageJobInput{SiteID: site, ActorID: operator, RequestID: approved.ID,
		Model: "restore-artwork", ProviderFingerprint: strings.Repeat("c", 64), DailyLimit: 25}
	job, created, err := source.ApproveEditorialMCPArtwork(ctx, binding, approved.ID, request)
	check(err)
	if !created || job.ID != approved.ID || job.State != "queued" {
		t.Fatal("source approval did not reserve one queued artwork job")
	}
	// A replacement invitation can hold a second brief while the previously
	// approved request is still queued. Restoration handles them independently.
	scope := storage.EditorialMCPScope{ShareText: true, ShareArtwork: true}
	held, token, err := source.ReplaceEditorialMCP(ctx, binding, scope, approved.ID, true)
	check(err)
	proposal := storage.EditorialMCPProposal{Paragraph: new("Source-only editorial proposal"), ArtworkBrief: brief}
	_, err = source.SubmitEditorialMCP(ctx, site, token, proposal)
	check(err)
	return func(restored *storage.Store) {
		t.Helper()
		if _, err := restored.ReadEditorialMCP(ctx, site, token); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restore left a source connection usable: %v", err)
		}
		if _, err := restored.SubmitEditorialMCP(ctx, site, token, proposal); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restore accepted a source connection's proposal retry: %v", err)
		}
		// Verify row removal independently of whether restore kept the
		// original browser session.
		restoredBinding := binding
		restoredBinding.SessionDigest = session(restored)
		if _, err := restored.InspectEditorialMCP(ctx, restoredBinding); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restore retained a connection or proposal: %v", err)
		}
		pending, err := restored.ImageJob(ctx, site, approved.ID)
		check(err)
		if pending.State != "uncertain" || pending.Code != "restore_snapshot" || pending.VersionID != nil {
			t.Fatal("restore released or lost the previously approved artwork job")
		}
		if _, err := restored.ClaimImageJob(ctx, site, uuid.New(), request.ProviderFingerprint); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("worker could pick up an artwork job from a snapshot: %v", err)
		}
		retry := request
		retry.RequestID = held.ID
		if _, _, err := restored.ApproveEditorialMCPArtwork(ctx, restoredBinding, held.ID, retry); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restore allowed approval of a source invitation: %v", err)
		}
		if _, err := restored.ImageJob(ctx, site, held.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("a held brief acquired an image job: %v", err)
		}
		check(restored.RevokeUserSession(ctx, site, restoredBinding.SessionDigest))
	}
}
