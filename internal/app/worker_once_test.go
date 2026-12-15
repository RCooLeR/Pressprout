package app

import (
	"io"
	"os"
	"path/filepath"
	"testing"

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
