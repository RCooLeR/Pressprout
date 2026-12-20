package storage

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestScheduledTaskInterval(t *testing.T) {
	for _, tc := range []struct {
		owner   string
		seconds int64
		valid   bool
	}{
		{"", 10, true}, {"", 9, false}, {"acme.sync", 59, false}, {"acme.sync", 60, true},
		{"acme.sync", math.MaxInt32, true}, {"acme.sync", math.MaxInt32 + 1, false}, {"", math.MaxInt64, false},
	} {
		task := ScheduledTask{ModuleOwner: tc.owner, IntervalSeconds: int(tc.seconds)}
		duration, err := task.interval()
		if tc.valid && (err != nil || duration != time.Duration(tc.seconds)*time.Second) || !tc.valid && (err == nil || duration != 0) {
			t.Fatalf("%q interval %d: got %v, %v", tc.owner, tc.seconds, duration, err)
		}
	}
}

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

	// Re-enqueue with same unique_key succeeds after prior job completed (P2-13).
	requeued, createdAfterComplete, err := store.EnqueueJob(ctx, BackgroundJobInput{
		SiteID:      site,
		Queue:       "default",
		JobType:     "acme.sync",
		UniqueKey:   "order-42",
		MaxAttempts: 1,
	})
	if err != nil || !createdAfterComplete || requeued.JobID == job.JobID {
		t.Fatalf("re-enqueue after complete failed: created=%t err=%v", createdAfterComplete, err)
	}

	filter := BackgroundJobFilter{Queue: "default", JobType: "acme.sync", Limit: 1}
	first, err := store.BackgroundJobsPage(ctx, site, filter, "")
	if err != nil || len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("job page %+v, %v", first, err)
	}
	last, err := store.BackgroundJobsPage(ctx, site, filter, first.Next)
	if err != nil || len(last.Items) != 1 || last.Next != "" || last.Items[0].JobID == first.Items[0].JobID {
		t.Fatalf("second job page %+v, %v", last, err)
	}
	if _, err := store.BackgroundJobsPage(ctx, site, filter, "invalid"); err != ErrInvalid {
		t.Fatalf("invalid jobs cursor returned %v", err)
	}

	// Exhaust, manually retry, and complete without attempt PK collision (P1-06).
	claimed2, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Minute)
	if err != nil || claimed2.JobID != requeued.JobID {
		t.Fatalf("claim2 = %+v, err=%v", claimed2, err)
	}
	if err := store.FailBackgroundJob(ctx, claimed2, time.Now().UTC(), 5, "boom", "temporary failure"); err != nil {
		t.Fatalf("FailBackgroundJob: %v", err)
	}
	if err := store.RetryBackgroundJob(ctx, site, requeued.JobID); err != nil {
		t.Fatalf("RetryBackgroundJob: %v", err)
	}
	claimed3, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Minute)
	if err != nil || claimed3.JobID != requeued.JobID {
		t.Fatalf("claim3 after manual retry = %+v, err=%v", claimed3, err)
	}
	if err := store.CompleteBackgroundJob(ctx, claimed3, time.Now().UTC(), 7); err != nil {
		t.Fatalf("CompleteBackgroundJob after manual retry collided: %v", err)
	}
	detail2, err := store.GetBackgroundJobDetail(ctx, site, requeued.JobID)
	if err != nil || detail2.Job.State != "completed" || len(detail2.Attempts) != 2 {
		t.Fatalf("expected 2 preserved attempts after manual retry, got %+v err=%v", detail2, err)
	}

	// Expired final lease must commit exhaustion and allow claiming the next ready job (P1-07).
	stuck, _, err := store.EnqueueJob(ctx, BackgroundJobInput{
		SiteID:      site,
		Queue:       "default",
		JobType:     "acme.stuck",
		Priority:    10,
		MaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	healthy, _, err := store.EnqueueJob(ctx, BackgroundJobInput{
		SiteID:      site,
		Queue:       "default",
		JobType:     "acme.healthy",
		Priority:    0,
		MaxAttempts: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	stuckClaimed, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Millisecond)
	if err != nil || stuckClaimed.JobID != stuck.JobID {
		t.Fatalf("expected stuck job first, got %+v err=%v", stuckClaimed, err)
	}
	// Force lease expiry into the past so the next claim sees an expired final attempt.
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE background_jobs SET lease_expires_at=? WHERE site_id=? AND job_id=?`),
		time.Now().UTC().Add(-time.Minute), store.id(site), store.id(stuck.JobID)); err != nil {
		t.Fatal(err)
	}
	nextClaimed, err := store.ClaimBackgroundJob(ctx, site, worker, "default", time.Minute)
	if err != nil || nextClaimed.JobID != healthy.JobID {
		t.Fatalf("expired final lease blocked healthy job: got %+v err=%v", nextClaimed, err)
	}
	stuckDetail, err := store.GetBackgroundJobDetail(ctx, site, stuck.JobID)
	if err != nil || stuckDetail.Job.State != "exhausted" {
		t.Fatalf("expected expired final lease to be persisted as exhausted, got %+v err=%v", stuckDetail, err)
	}

	// Reassignment records the abandoned lease before starting a new attempt.
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE background_jobs SET lease_expires_at=? WHERE site_id=? AND job_id=?`),
		time.Now().UTC().Add(-time.Minute), store.id(site), store.id(healthy.JobID)); err != nil {
		t.Fatal(err)
	}
	replacement := uuid.New()
	second, err := store.ClaimBackgroundJob(ctx, site, replacement, "default", time.Minute)
	if err != nil || second.Attempts != 2 || second.StartedAt == nil || !second.StartedAt.After(*nextClaimed.StartedAt) {
		t.Fatalf("replacement lease %+v, %v", second, err)
	}
	if err := store.CompleteBackgroundJob(ctx, second, *second.StartedAt, 1); err != nil {
		t.Fatal(err)
	}
	history, err := store.GetBackgroundJobDetail(ctx, site, healthy.JobID)
	if err != nil || len(history.Attempts) != 2 {
		t.Fatalf("lease history %+v, %v", history, err)
	}
	latest, expired := history.Attempts[0], history.Attempts[1]
	if latest.Attempt != 2 || latest.WorkerID != replacement || expired.Attempt != 1 || expired.WorkerID != worker || expired.ErrorCode != "lease_expired" || !expired.StartedAt.Equal(*nextClaimed.StartedAt) {
		t.Fatalf("incorrect workers or lease history %+v", history.Attempts)
	}

	// Scheduled tasks preserve MaxAttempts and TimeoutSeconds (P2-14).
	if err := store.UpsertScheduledTask(ctx, ScheduledTask{
		SiteID:          site,
		TaskKey:         "acme.nightly",
		JobType:         "acme.sync",
		Queue:           "custom_lane",
		IntervalSeconds: 60,
		MaxAttempts:     9,
		TimeoutSeconds:  180,
		Enabled:         true,
	}); err != nil {
		t.Fatal(err)
	}
	schedJob, err := store.TriggerScheduledTaskNow(ctx, site, "acme.nightly")
	if err != nil || schedJob.MaxAttempts != 9 || schedJob.TimeoutSeconds != 180 || schedJob.Queue != "custom_lane" {
		t.Fatalf("scheduled task dropped custom limits/queue: %+v err=%v", schedJob, err)
	}

	for i := range 100 {
		if err := store.UpsertScheduledTask(ctx, ScheduledTask{SiteID: site, TaskKey: fmt.Sprintf("task.%03d", i), JobType: "test.task", Queue: "bulk", IntervalSeconds: 60, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.QueueOverview(ctx, site)
	if err != nil || page.ScheduleCount != 101 || len(page.Schedules) != 100 || page.ScheduleNext == "" {
		t.Fatalf("schedule page: %d %v", page.ScheduleCount, err)
	}
	end, err := store.QueueOverviewPage(ctx, site, page.ScheduleNext)
	if err != nil || len(end.Schedules) != 1 || end.Schedules[0].TaskKey != "task.099" || end.ScheduleNext != "" {
		t.Fatalf("last page: %+v %v", end.Schedules, err)
	}
	if err := store.SetScheduledTaskEnabled(ctx, site, end.Schedules[0].TaskKey, false); err != nil {
		t.Fatal(err)
	}
	for _, delay := range []time.Duration{0, time.Hour} {
		if _, _, err := store.EnqueueJob(ctx, BackgroundJobInput{SiteID: site, Queue: "timing", JobType: "test.delay", AvailableAt: page.CheckedAt.Add(delay)}); err != nil {
			t.Fatal(err)
		}
	}
	checkTiming := func(ready, delayed int64) {
		t.Helper()
		page, err := store.QueueOverview(ctx, site)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range page.Queues {
			if q.Queue == "timing" && q.Ready == ready && q.Delayed == delayed {
				return
			}
		}
		t.Fatalf("queue eligibility: %+v", page.Queues)
	}
	checkTiming(1, 1)
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE background_jobs SET available_at=? WHERE site_id=? AND queue='timing'"), page.CheckedAt, store.id(site)); err != nil {
		t.Fatal(err)
	}
	checkTiming(2, 0)

	// Restore quarantine holds ready/leased jobs and pauses enabled schedules (P1-09).
	if err := store.HoldRestoredBackgroundJobs(ctx); err != nil {
		t.Fatalf("HoldRestoredBackgroundJobs: %v", err)
	}
	heldDetail, err := store.GetBackgroundJobDetail(ctx, site, schedJob.JobID)
	if err != nil || heldDetail.Job.State != "held_restore" {
		t.Fatalf("expected restored job in held_restore, got %+v err=%v", heldDetail, err)
	}
	ov, err := store.QueueOverview(ctx, site)
	if err != nil {
		t.Fatalf("QueueOverview: %v", err)
	}
	for _, s := range ov.Schedules {
		if s.TaskKey == "acme.nightly" && s.Enabled {
			t.Fatalf("expected schedule paused after HoldRestoredBackgroundJobs: %+v", s)
		}
	}
}
