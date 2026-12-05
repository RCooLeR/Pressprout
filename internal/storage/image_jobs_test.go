package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestImageJobInput(t *testing.T) {
	in := ImageJobInput{SiteID: uuid.New(), ActorID: uuid.New(), RequestID: uuid.New(), Model: "fixture-model", ProviderFingerprint: strings.Repeat("a", 64), Prompt: "  First\r\nSecond\tline  ", DailyLimit: 1}
	canonical, fingerprint, err := canonicalImageJob(in)
	if err != nil || canonical.Prompt != "First\nSecond\tline" {
		t.Fatalf("canonical prompt: %q, %v", canonical.Prompt, err)
	}
	_, again, err := canonicalImageJob(canonical)
	if err != nil || again != fingerprint {
		t.Fatal("canonical fingerprint was unstable")
	}
	for _, change := range []func(*ImageJobInput){func(in *ImageJobInput) { in.DailyLimit = 0 }, func(in *ImageJobInput) { in.DailyLimit = MaxImageJobsPerDay + 1 }, func(in *ImageJobInput) { in.Prompt = "\x00private" }, func(in *ImageJobInput) { in.Prompt = strings.Repeat("x", MaxImageJobPromptBytes+1) }, func(in *ImageJobInput) { in.ProviderFingerprint = "provider URL" }, func(in *ImageJobInput) { in.Model = "model\nprivate" }} {
		bad := in
		change(&bad)
		if _, _, err := canonicalImageJob(bad); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid image job input accepted")
		}
	}
}

func TestImageJobContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	// Preserve a populated identity registry while upgrading the predecessor.
	migrateUpgradeFixture(t, ctx, engine, dsn, 147)
	legacySite := uuid.New()
	if _, err := store.CreateSiteUser(ctx, legacySite, "pre-image-admin", "fixture-verifier", UserGrant{Role: "admin"}, true); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	provider := strings.Repeat("a", 64)
	newActor := func(site uuid.UUID, name, role string, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role}, bootstrap)
		must(err)
		return id
	}
	input := func(site, actor uuid.UUID) ImageJobInput {
		return ImageJobInput{SiteID: site, ActorID: actor, RequestID: uuid.New(), Model: "fixture-model", ProviderFingerprint: provider, Prompt: "Private fixture prompt", DailyLimit: 100}
	}
	create := func(in ImageJobInput) ImageJob {
		t.Helper()
		job, created, err := store.CreateImageJob(ctx, in)
		must(err)
		if !created || job.ID != in.RequestID || job.State != "queued" {
			t.Fatalf("new receipt: %+v, created=%v", job, created)
		}
		return job
	}
	claim := func(site uuid.UUID) ImageJobClaim {
		t.Helper()
		job, err := store.ClaimImageJob(ctx, site, uuid.New(), provider)
		must(err)
		return job
	}
	status := func(site, id uuid.UUID) ImageJob {
		t.Helper()
		job, err := store.ImageJob(ctx, site, id)
		must(err)
		return job
	}
	prompt := func(site, id uuid.UUID) string {
		t.Helper()
		var value string
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT prompt FROM image_jobs WHERE site_id=? AND job_id=?`), store.id(site), store.id(id)).Scan(&value))
		return value
	}
	expire := func(site, id uuid.UUID) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(`UPDATE image_jobs SET available_at=created_at WHERE site_id=? AND job_id=?`), store.id(site), store.id(id))
		must(err)
	}
	start := func(in ImageJobInput) ImageJobClaim {
		t.Helper()
		create(in)
		leased := claim(in.SiteID)
		_, err := store.BeginImageJobSubmission(ctx, leased)
		must(err)
		_, err = store.AcceptImageJobSubmission(ctx, leased, "provider-"+leased.ID.String())
		must(err)
		running := claim(in.SiteID)
		if running.State != "running" || running.ProviderID == "" || running.Prompt != "" {
			t.Fatalf("accepted job not immediately pollable: %+v", running.ImageJob)
		}
		return running
	}
	file := PrivateFileVersion{Checksum: strings.Repeat("b", 64), Size: 64, ContentType: "image/png", Name: "generated.png"}

	t.Run("daily reservation and replay", func(t *testing.T) {
		site := uuid.New()
		actor := newActor(site, "budget-admin", "admin", true)
		other := newActor(site, "other-admin", "admin", false)
		editor := newActor(site, "budget-editor", contentWriterRole(t, ctx, store, site), false)
		in := input(site, actor)
		in.DailyLimit = 1
		var wg sync.WaitGroup
		var mu sync.Mutex
		createdCount := 0
		var failures []error
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				pool := store
				if i%2 == 1 {
					pool = second
				}
				job, created, err := pool.CreateImageJob(ctx, in)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					failures = append(failures, err)
				} else if job.ID != in.RequestID {
					failures = append(failures, errors.New("retry returned different ID"))
				}
				if created {
					createdCount++
				}
			}(i)
		}
		wg.Wait()
		if len(failures) != 0 || createdCount != 1 {
			t.Fatalf("concurrent replay created=%d errors=%v", createdCount, failures)
		}
		for _, change := range []func(*ImageJobInput){func(in *ImageJobInput) { in.Prompt = "Different prompt" }, func(in *ImageJobInput) { in.ActorID = other }, func(in *ImageJobInput) { in.ProviderFingerprint = strings.Repeat("c", 64) }} {
			bad := in
			change(&bad)
			if _, _, err := store.CreateImageJob(ctx, bad); !errors.Is(err, ErrConflict) {
				t.Fatalf("conflicting replay: %v", err)
			}
		}
		more := in
		more.RequestID = uuid.New()
		if _, _, err := store.CreateImageJob(ctx, more); !errors.Is(err, ErrImageJobQuota) {
			t.Fatalf("quota: %v", err)
		}
		_, err := store.CancelImageJob(ctx, site, actor, in.RequestID)
		must(err)
		if _, _, err := store.CreateImageJob(ctx, more); !errors.Is(err, ErrImageJobQuota) {
			t.Fatal("cancellation refunded daily job count")
		}
		denied := input(site, editor)
		if _, _, err := store.CreateImageJob(ctx, denied); !errors.Is(err, ErrImageJobForbidden) {
			t.Fatalf("nonoperator creation: %v", err)
		}
		_, err = store.db.ExecContext(ctx, store.bind(`UPDATE image_job_daily_limits SET day_utc='2000-01-01' WHERE site_id=?`), store.id(site))
		must(err)
		create(more)
		var day string
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT day_utc FROM image_job_daily_limits WHERE site_id=?`), store.id(site)).Scan(&day))
		parsedDay, err := time.Parse("2006-01-02", day)
		must(err)
		futureDay := parsedDay.Add(48 * time.Hour).Format("2006-01-02")
		_, err = store.db.ExecContext(ctx, store.bind(`UPDATE image_job_daily_limits SET day_utc=? WHERE site_id=?`), futureDay, store.id(site))
		must(err)
		backward := more
		backward.RequestID = uuid.New()
		if _, _, err := store.CreateImageJob(ctx, backward); !errors.Is(err, ErrImageJobQuota) {
			t.Fatal("backward day reset reserved budget")
		}
		backward.DailyLimit = 2
		create(backward)
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT day_utc FROM image_job_daily_limits WHERE site_id=?`), store.id(site)).Scan(&day))
		if day != futureDay {
			t.Fatal("budget bucket moved backwards")
		}
		// Different request keys still contend on the first site/day row.
		raceSite := uuid.New()
		raceActor := newActor(raceSite, "race-admin", "admin", true)
		accepted := 0
		failures = nil
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				in := input(raceSite, raceActor)
				in.DailyLimit = 3
				pool := store
				if i%2 == 1 {
					pool = second
				}
				_, created, err := pool.CreateImageJob(ctx, in)
				mu.Lock()
				defer mu.Unlock()
				if err != nil && !errors.Is(err, ErrImageJobQuota) {
					failures = append(failures, err)
				}
				if created && err == nil {
					accepted++
				}
			}(i)
		}
		wg.Wait()
		if accepted != 3 || len(failures) != 0 {
			t.Fatalf("daily race accepted=%d errors=%v", accepted, failures)
		}
	})

	t.Run("submission fencing and provider scope", func(t *testing.T) {
		site := uuid.New()
		actor := newActor(site, "lease-admin", "admin", true)
		in := input(site, actor)
		job := create(in)
		leased := claim(site)
		expire(site, job.ID)
		reclaimed := claim(site)
		if reclaimed.Token == leased.Token {
			t.Fatal("lease was not fenced")
		}
		if _, err := store.BeginImageJobSubmission(ctx, leased); !errors.Is(err, ErrConflict) {
			t.Fatal("expired worker began submission")
		}
		_, err := store.BeginImageJobSubmission(ctx, reclaimed)
		must(err)
		if prompt(site, job.ID) == "" {
			t.Fatal("unaccepted submission lost prompt")
		}
		if _, err := store.RetryImageJob(ctx, reclaimed, "network_error", 0); !errors.Is(err, ErrConflict) {
			t.Fatal("unacknowledged submit was made retryable")
		}
		expire(site, job.ID)
		if _, err := store.ClaimImageJob(ctx, site, uuid.New(), strings.Repeat("c", 64)); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign provider claim: %v", err)
		}
		if status(site, job.ID).State != "submitting" {
			t.Fatal("other provider changed expired submission")
		}
		if _, err := store.ClaimImageJob(ctx, site, uuid.New(), provider); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expired submission dispatched: %v", err)
		}
		if current := status(site, job.ID); current.State != "uncertain" || current.Code != "submission_expired" || prompt(site, job.ID) != "" {
			t.Fatalf("expired submit: %+v", current)
		}
		if _, err := store.AcceptImageJobSubmission(ctx, reclaimed, "late-provider-id"); !errors.Is(err, ErrConflict) {
			t.Fatal("late submit overwrote quarantine")
		}
		cancelled, err := store.CancelImageJob(ctx, site, actor, job.ID)
		must(err)
		if cancelled.State != "cancelled" || cancelled.Code != "uncertain_abandoned" {
			t.Fatal("uncertain abandonment was not explicit")
		}
		forbidden := create(input(site, actor))
		lease := claim(site)
		must(store.ChangeSiteUserGrant(ctx, site, "lease-admin", UserGrant{Role: "publisher"}))
		failed, err := store.BeginImageJobSubmission(ctx, lease)
		if !errors.Is(err, ErrImageJobForbidden) || failed.State != "failed" || failed.Code != "actor_forbidden" || prompt(site, forbidden.ID) != "" {
			t.Fatalf("revoked actor begin: %+v %v", failed, err)
		}
	})

	t.Run("poll cancellation and atomic completion", func(t *testing.T) {
		site := uuid.New()
		actor := newActor(site, "completion-admin", "admin", true)
		in := input(site, actor)
		running := start(in)
		if _, err := store.RetryImageJob(ctx, running, "provider_pending", 0); err != nil {
			t.Fatal(err)
		}
		retry := claim(site)
		if retry.Token == running.Token || retry.ProviderID != running.ProviderID {
			t.Fatal("poll retry lost provider identity or fencing")
		}
		if _, err := store.CompleteImageJob(ctx, running, file); !errors.Is(err, ErrConflict) {
			t.Fatal("stale poll completed job")
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		var failures []error
		var version uuid.UUID
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				pool := store
				if i%2 == 1 {
					pool = second
				}
				job, err := pool.CompleteImageJob(ctx, retry, file)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					failures = append(failures, err)
					return
				}
				if job.VersionID == nil {
					failures = append(failures, errors.New("missing completed version"))
					return
				}
				if version != uuid.Nil && version != *job.VersionID {
					failures = append(failures, errors.New("multiple completed versions"))
				}
				version = *job.VersionID
			}(i)
		}
		wg.Wait()
		if len(failures) != 0 {
			t.Fatalf("completion replay: %v", failures)
		}
		var count int
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM private_file_versions WHERE site_id=?`), store.id(site)).Scan(&count))
		if count != 1 {
			t.Fatalf("completed receipt registered %d versions", count)
		}
		media, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 10)
		must(err)
		if len(media) != 1 || media[0].Editorial || media[0].FeaturedRendition || media[0].InlineRendition {
			t.Fatal("completion enabled editorial or public use")
		}
		changed := file
		changed.Checksum = strings.Repeat("d", 64)
		if _, err := store.CompleteImageJob(ctx, retry, changed); !errors.Is(err, ErrConflict) {
			t.Fatal("changed completion payload reused receipt")
		}
		forged := retry
		forged.WorkerID = uuid.New()
		if _, err := store.CompleteImageJob(ctx, forged, file); !errors.Is(err, ErrConflict) {
			t.Fatal("completion replay ignored worker fence")
		}
		expire(site, retry.ID)
		if _, err := store.CompleteImageJob(ctx, retry, file); !errors.Is(err, ErrConflict) {
			t.Fatal("completion replay ignored expired token")
		}
		replayed, created, err := store.CreateImageJob(ctx, in)
		must(err)
		if created || replayed.State != "completed" || replayed.VersionID == nil || *replayed.VersionID != version {
			t.Fatal("submission replay lost completed receipt")
		}
		raw, err := json.Marshal(retry)
		must(err)
		for _, secret := range []string{in.Prompt, retry.ProviderID, provider, "lease_token", "fingerprint"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("claim JSON exposed private fields")
			}
		}
		// Cancellation can race an irreversible submit before its checkpoint.
		cancelIn := input(site, actor)
		create(cancelIn)
		submitting := claim(site)
		_, err = store.BeginImageJobSubmission(ctx, submitting)
		must(err)
		requested, err := store.CancelImageJob(ctx, site, actor, cancelIn.RequestID)
		must(err)
		if requested.State != "cancel_requested" {
			t.Fatal("in-flight submit cancellation was hidden")
		}
		accepted, err := store.AcceptImageJobSubmission(ctx, submitting, "accepted-after-cancel")
		must(err)
		if accepted.State != "cancel_requested" {
			t.Fatal("accept erased cancellation")
		}
		cancelClaim := claim(site)
		if cancelClaim.State != "cancel_requested" || cancelClaim.ProviderID != "accepted-after-cancel" || cancelClaim.Prompt != "" {
			t.Fatal("provider cancellation was not recoverable")
		}
		_, err = store.FinishImageJob(ctx, cancelClaim, "uncertain", "provider_missing")
		must(err)
		_, err = store.CancelImageJob(ctx, site, actor, cancelIn.RequestID)
		must(err)
		known := start(input(site, actor))
		_, err = store.CancelImageJob(ctx, site, actor, known.ID)
		must(err)
		if _, err := store.CompleteImageJob(ctx, known, file); !errors.Is(err, ErrConflict) {
			t.Fatal("cancelled poll committed a private version")
		}
		cancelClaim = claim(site)
		_, err = store.RetryImageJob(ctx, cancelClaim, "cancel_pending", 0)
		must(err)
		cancelClaim = claim(site)
		_, err = store.FinishImageJob(ctx, cancelClaim, "cancelled", "provider_cancelled")
		must(err)
		direct := start(input(site, actor))
		_, err = store.FinishImageJob(ctx, direct, "cancelled", "provider_cancelled")
		must(err)
	})

	t.Run("scoped chronological pagination and restore quarantine", func(t *testing.T) {
		site := uuid.New()
		actor := newActor(site, "restore-admin", "admin", true)
		first := create(input(site, actor))
		secondJob := create(input(site, actor))
		third := create(input(site, actor))
		page, err := store.ImageJobs(ctx, site, uuid.Nil, 2)
		must(err)
		if len(page) != 2 || page[0].ID != third.ID || page[1].ID != secondJob.ID {
			t.Fatal("page ignored creation chronology")
		}
		page, err = store.ImageJobs(ctx, site, secondJob.ID, 101)
		must(err)
		if len(page) != 1 || page[0].ID != first.ID {
			t.Fatal("before cursor skipped or repeated jobs")
		}
		if _, err := store.ImageJobs(ctx, uuid.New(), secondJob.ID, 2); !errors.Is(err, ErrNotFound) {
			t.Fatal("cursor resolved across sites")
		}
		if _, err := store.ImageJob(ctx, uuid.New(), first.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("status crossed sites")
		}
		if err := store.HoldRestoredImageJobs(ctx); !errors.Is(err, ErrConflict) {
			t.Fatal("restore hold accepted original installation")
		}
		// Every active snapshot state loses dispatch authority on restoration.
		var active []ImageJobClaim
		for _, state := range []string{"leased", "submitting", "running", "cancel_requested"} {
			activeSite := uuid.New()
			activeActor := newActor(activeSite, "snapshot-admin", "admin", true)
			in := input(activeSite, activeActor)
			var saved ImageJobClaim
			if state == "running" || state == "cancel_requested" {
				saved = start(in)
				if state == "cancel_requested" {
					_, err := store.CancelImageJob(ctx, activeSite, activeActor, saved.ID)
					must(err)
					saved = claim(activeSite)
				}
			} else {
				create(in)
				saved = claim(activeSite)
				if state == "submitting" {
					_, err := store.BeginImageJobSubmission(ctx, saved)
					must(err)
				}
			}
			active = append(active, saved)
		}
		_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), site.String(), uuid.NewString(), strings.Repeat("0", 64))
		must(err)
		t.Cleanup(func() {
			_, err := store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable()+" WHERE singleton=1")
			if err != nil {
				t.Error(err)
			}
		})
		must(store.HoldRestoredImageJobs(ctx))
		must(store.HoldRestoredImageJobs(ctx))
		for _, saved := range active {
			job := status(saved.SiteID, saved.ID)
			if job.State != "uncertain" || job.Code != "restore_snapshot" || prompt(saved.SiteID, saved.ID) != "" {
				t.Fatalf("active restored state replayed: %+v", job)
			}
			if _, err := store.FinishImageJob(ctx, saved, "failed", "old_worker"); !errors.Is(err, ErrConflict) {
				t.Fatal("pre-restore worker retained authority")
			}
		}
		for _, id := range []uuid.UUID{first.ID, secondJob.ID, third.ID} {
			job := status(site, id)
			if job.State != "uncertain" || job.Code != "restore_snapshot" || prompt(site, id) != "" {
				t.Fatalf("restore replay not suppressed: %+v", job)
			}
		}
		if _, err := store.ClaimImageJob(ctx, site, uuid.New(), provider); !errors.Is(err, ErrNotFound) {
			t.Fatal("restored jobs were dispatched")
		}
	})
	// Leave a real queued snapshot row for the targeted native dump/restore
	// lane. This contract's managed database is discarded after verification.
	snapshotSite := uuid.New()
	snapshotActor := newActor(snapshotSite, "native-snapshot-admin", "admin", true)
	create(input(snapshotSite, snapshotActor))
}

func TestRestoredImageJobContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	var pending, completed int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_jobs WHERE state='queued'`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending == 0 {
		t.Skip("requires the image-job contract's native backup fixture")
	}
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_jobs j JOIN private_file_versions f ON f.site_id=j.site_id AND f.version_id=j.version_id WHERE j.state='completed'`).Scan(&completed); err != nil || completed != 1 {
		t.Fatalf("restored atomic media receipt count=%d: %v", completed, err)
	}
	var site uuid.UUID
	if err := store.db.QueryRowContext(ctx, `SELECT site_id FROM image_jobs WHERE state='queued' LIMIT 1`).Scan(&site); err != nil {
		t.Fatal(err)
	}
	_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), site.String(), uuid.NewString(), strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.HoldRestoredImageJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.HoldRestoredImageJobs(ctx); err != nil {
		t.Fatal(err)
	}
	var active, privatePrompts int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_jobs WHERE state IN ('queued','leased','submitting','running','cancel_requested')`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_jobs WHERE prompt<>''`).Scan(&privatePrompts); err != nil {
		t.Fatal(err)
	}
	if active != 0 || privatePrompts != 0 {
		t.Fatalf("restored job replay or private prompt survived quarantine: active=%d prompts=%d", active, privatePrompts)
	}
	if _, err := store.ClaimImageJob(ctx, site, uuid.New(), strings.Repeat("a", 64)); !errors.Is(err, ErrNotFound) {
		t.Fatal("native restored pending image was dispatched")
	}
}
