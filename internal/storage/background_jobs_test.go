package storage

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBackgroundJobsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	worker := uuid.New()

	job, created, err := store.EnqueueJob(ctx, BackgroundJobInput{
		SiteID:         site,
		Queue:          "default",
		JobType:        "acme.sync",
		UniqueKey:      "order-42",
		Payload:        json.RawMessage(`{"order":42}`),
		PayloadSummary: "Sync order 42",
		MaxAttempts:    2,
	})
	if err != nil || !created {
		t.Fatalf("EnqueueJob failed: created=%t err=%v", created, err)
	}
	dup, created2, err := store.EnqueueJob(ctx, BackgroundJobInput{
		SiteID:    site,
		Queue:     "default",
		JobType:   "acme.sync",
		UniqueKey: "order-42",
	})
	if err != nil || created2 || dup.JobID != job.JobID {
		t.Fatalf("expected unique_key dedupe, got created=%t id=%s want=%s err=%v", created2, dup.JobID, job.JobID, err)
	}

	// Pause queue blocks claiming.
	if err := store.SetQueuePaused(ctx, site, "default", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Minute); err != ErrNotFound {
		t.Fatalf("paused queue should return ErrNotFound, got %v", err)
	}
	if err := store.SetQueuePaused(ctx, site, "default", false); err != nil {
		t.Fatal(err)
	}

	claimed, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Minute)
	if err != nil || claimed.JobID != job.JobID || claimed.Attempts != 1 {
		t.Fatalf("ClaimBackgroundJob = %+v, err=%v", claimed, err)
	}
	if err := store.CompleteBackgroundJob(ctx, claimed, time.Now().UTC(), 12); err != nil {
		t.Fatalf("CompleteBackgroundJob: %v", err)
	}
	detail, err := store.GetBackgroundJobDetail(ctx, site, job.JobID)
	if err != nil || detail.Job.State != "completed" || len(detail.Attempts) != 1 {
		t.Fatalf("unexpected detail: %+v, err=%v", detail, err)
	}
}
