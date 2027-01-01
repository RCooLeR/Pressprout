package app

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWorkerOnceDurableJobsContract(t *testing.T) {
	engine, dsn, store, _ := nativeAppStores(t)
	ctx, site := t.Context(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "source.dsn")
	must(os.WriteFile(path, []byte(dsn), 0600))
	run := func() {
		must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", path, "worker", "--once", "--site-id", site.String()}, io.Discard))
	}
	job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{SiteID: site, Queue: "bulk", JobType: "core.jobs.purge_settled"})
	must(err)
	must(store.SetQueuePaused(ctx, site, job.Queue, true))
	run()
	detail, err := store.GetBackgroundJobDetail(ctx, site, job.JobID)
	must(err)
	if detail.Job.State != "ready" || len(detail.Attempts) != 0 {
		t.Fatal("a paused queue must be left alone")
	}
	must(store.SetQueuePaused(ctx, site, job.Queue, false))
	run()
	detail, err = store.GetBackgroundJobDetail(ctx, site, job.JobID)
	must(err)
	if detail.Job.State != "completed" || len(detail.Attempts) != 1 {
		t.Fatalf("worker --once left a ready job in state %s with %d attempts", detail.Job.State, len(detail.Attempts))
	}
}

func TestWorkerOncePrunesSiteRevisionsContract(t *testing.T) {
	engine, dsn, store, _ := nativeAppStores(t)
	ctx, site, typeID := t.Context(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: typeID, Namespace: "worker_prune", Key: "post", Label: "Post",
	}))
	ownerID, err := store.CreateSiteUser(ctx, site, "worker-prune-admin", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	digest := sha256.Sum256([]byte("worker-prune-admin" + site.String()))
	must(store.CreateUserSession(ctx, site, ownerID, 1, digest, time.Now().UTC().Add(4*time.Hour)))
	limits := storage.DefaultLimitsSettings()
	limits.RevisionKeepLatest = 2
	limits.RevisionKeepDays = 0
	_, err = store.SaveLimitsSettings(ctx, storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: ownerID, ExpectedEpoch: epoch,
		SessionDigest: digest,
	}, 0, limits)
	must(err)

	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: typeID, OwnerID: ownerID, EditorID: ownerID,
		Locale: "en", Title: "Rev 1", Slug: "worker-prune-post", Body: []byte("[]"),
	})
	must(err)
	for _, title := range []string{"Rev 2", "Rev 3", "Rev 4"} {
		draft, err = store.SaveDraft(ctx, storage.SaveDraftInput{
			ContentID: draft.ContentID, TypeID: typeID, EditorID: ownerID, ExpectedVersion: draft.Version,
			Title: title, Slug: "worker-prune-post", Body: []byte("[]"),
		})
		must(err)
	}
	// Ensure revision created_at timestamps are strictly before the worker's sweep clock
	// (including on 1-second timestamp resolutions in MySQL/MariaDB).
	time.Sleep(1100 * time.Millisecond)

	path := filepath.Join(t.TempDir(), "source.dsn")
	must(os.WriteFile(path, []byte(dsn), 0600))
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", path, "worker", "--once", "--site-id", site.String()}, io.Discard))

	revs, err := store.EditorialRevisions(ctx, storage.EditorialScope{
		SiteID: site,
		Reach:  storage.UserGrant{Role: "admin"}.Access().Reach(storage.CapReadDraft),
	}, draft.ContentID, 0, 10)
	must(err)
	if len(revs) != 2 {
		t.Fatalf("worker --once left %d revisions, want 2 (automatic site retention pruning)", len(revs))
	}
}
