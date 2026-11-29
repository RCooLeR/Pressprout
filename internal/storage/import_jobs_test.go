package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestImportJobsContract walks a desk import job through its states: queued, claimed with a
// lease, stopped and resumed, taken over after its server vanished, completed with a report.
func TestImportJobsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	clock := time.Date(2026, time.November, 28, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return clock }
	admin, err := store.CreateSiteUser(ctx, contractSite, "import-admin", "import-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	first, second := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{first, second} {
		job, err := store.CreateImportJob(ctx, contractSite, ImportJob{JobID: id, ActorID: admin, HostID: contractHost, Publish: true,
			PathTemplates: true, HasUploads: id == first, SourceName: "export.xml"})
		if err != nil || job.State != ImportQueued || job.Actor != "import-admin" || job.Phase != "waiting" {
			t.Fatalf("create: %+v %v", job, err)
		}
		clock = clock.Add(time.Second)
	}
	if _, err := store.CreateImportJob(ctx, contractSite, ImportJob{JobID: first, ActorID: admin, HostID: contractHost, SourceName: "x"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate job: %v", err)
	}
	workerA, workerB := uuid.New(), uuid.New()
	claimed, err := store.ClaimImportJob(ctx, contractSite, workerA, time.Minute)
	if err != nil || claimed.JobID != first || claimed.State != ImportRunning || claimed.Attempts != 1 || claimed.StartedAt == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if _, err := store.ClaimImportJob(ctx, contractSite, workerB, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second worker while a lease is live: %v", err)
	}
	if stop, err := store.RenewImportJob(ctx, contractSite, first, workerA, time.Minute, "unpacking", 3, 10); err != nil || stop {
		t.Fatalf("renew: %v %v", stop, err)
	}
	if _, err := store.RenewImportJob(ctx, contractSite, first, workerB, time.Minute, "importing", 1, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("renew by a stranger: %v", err)
	}
	if job, err := store.StopImportJob(ctx, contractSite, first); err != nil || job.State != ImportStopping {
		t.Fatalf("stop running: %+v %v", job, err)
	}
	if stop, err := store.RenewImportJob(ctx, contractSite, first, workerA, time.Minute, "importing", 4, 10); err != nil || !stop {
		t.Fatalf("renew after stop: %v %v", stop, err)
	}
	if err := store.FinishImportJob(ctx, contractSite, first, workerA, ImportStopped, nil, ""); err != nil {
		t.Fatal(err)
	}
	if job, _ := store.ImportJob(ctx, contractSite, first); job.State != ImportStopped || job.ItemsDone != 4 || job.FinishedAt == nil {
		t.Fatalf("stopped job: %+v", job)
	}
	if _, err := store.StopImportJob(ctx, contractSite, first); !errors.Is(err, ErrConflict) {
		t.Fatalf("stop a stopped job: %v", err)
	}
	if job, err := store.ResumeImportJob(ctx, contractSite, first); err != nil || job.State != ImportQueued || job.FinishedAt != nil {
		t.Fatalf("resume: %+v %v", job, err)
	}

	// The oldest queued job runs first; a worker that vanishes leaves an expired lease behind.
	claimed, err = store.ClaimImportJob(ctx, contractSite, workerA, time.Minute)
	if err != nil || claimed.JobID != first || claimed.Attempts != 2 {
		t.Fatalf("claim resumed: %+v %v", claimed, err)
	}
	clock = clock.Add(2 * time.Minute)
	claimed, err = store.ClaimImportJob(ctx, contractSite, workerB, time.Minute)
	if err != nil || claimed.JobID != first || claimed.Attempts != 3 {
		t.Fatalf("take over an expired lease: %+v %v", claimed, err)
	}
	if err := store.FinishImportJob(ctx, contractSite, first, workerA, ImportCompleted, []byte(`{}`), ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("finish by the former worker: %v", err)
	}
	report := []byte(`{"source_key":"fixture","complete":true}`)
	if err := store.FinishImportJob(ctx, contractSite, first, workerB, ImportCompleted, report, ""); err != nil {
		t.Fatal(err)
	}
	if raw, err := store.ImportJobReport(ctx, contractSite, first); err != nil || string(raw) != string(report) {
		t.Fatalf("report: %s %v", raw, err)
	}
	if _, err := store.ResumeImportJob(ctx, contractSite, first); !errors.Is(err, ErrConflict) {
		t.Fatalf("resume a completed job: %v", err)
	}

	claimed, err = store.ClaimImportJob(ctx, contractSite, workerA, time.Minute)
	if err != nil || claimed.JobID != second {
		t.Fatalf("claim the second job: %+v %v", claimed, err)
	}
	if err := store.FinishImportJob(ctx, contractSite, second, workerA, ImportFailed, nil, "line\nbreak "+string(make([]byte, 2000))); err != nil {
		t.Fatal(err)
	}
	if job, err := store.DiscardImportJob(ctx, contractSite, second); err != nil || job.State != ImportDiscarded || len(job.Problem) > 1024 {
		t.Fatalf("discard: %+v %v", job, err)
	}
	if _, err := store.ClaimImportJob(ctx, contractSite, workerA, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing left: %v", err)
	}
	jobs, err := store.ImportJobs(ctx, contractSite, 20)
	if err != nil || len(jobs) != 2 || jobs[0].JobID != second || jobs[1].State != ImportCompleted {
		t.Fatalf("history: %+v %v", jobs, err)
	}
	if queued, err := store.CreateImportJob(ctx, contractSite, ImportJob{JobID: uuid.New(), ActorID: admin, HostID: contractHost, SourceName: "next.xml"}); err != nil {
		t.Fatal(err)
	} else if job, err := store.StopImportJob(ctx, contractSite, queued.JobID); err != nil || job.State != ImportStopped {
		t.Fatalf("stop a queued job: %+v %v", job, err)
	}
	if other, err := store.ImportJobs(ctx, uuid.New(), 20); err != nil || len(other) != 0 {
		t.Fatalf("another site: %+v %v", other, err)
	}
}
