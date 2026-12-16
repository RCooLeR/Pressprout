package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

const (
	jobViewOwner    = "example.job-view"
	jobViewQueues   = jobViewOwner + ".queues"
	jobViewBlock    = jobViewOwner + ".chart"
	jobViewSync     = jobViewOwner + ".sync"
	jobViewSchedule = jobViewOwner + ".every-minute"
)

// jobViewRegistry registers a feed module whose scheduled job writes the
// public projection that its public aggregate block presents.
func jobViewRegistry(t *testing.T, collector *atomic.Int64, version string, schedules ...string) *extension.Registry {
	t.Helper()
	m := extension.Manifest{ID: jobViewOwner, Version: version, ExtensionAPI: "^1.4.0", Kind: "trusted-go", Dependencies: map[string]string{"core.content": "^1.0.0"},
		Capabilities: []string{extension.ModuleStorage, extension.ModuleManagement, extension.ModulePublicAggregate, extension.JobsEnqueue, extension.JobsSchedule},
		Migrations:   []string{"001-queues", "002-queue-receipts"},
		Aggregates:   []extension.AggregateSpec{{ID: jobViewQueues, Version: 1, Table: "queues", Receipts: "queue_receipts"}},
		Blocks:       []extension.BlockSpec{{ID: jobViewBlock, Version: 1, PublicAggregate: &extension.PublicAggregateTarget{Aggregate: jobViewQueues, Attribute: "queue_id"}}},
		Jobs:         []extension.JobSpec{{ID: jobViewSync, Queue: "feed", TimeoutSeconds: 60, Aggregates: []string{jobViewQueues}}},
	}
	for _, key := range schedules {
		m.Schedules = append(m.Schedules, extension.ScheduleSpec{ID: key, Job: jobViewSync, IntervalSeconds: 60})
	}
	raw, _ := json.Marshal(m)
	files := fstest.MapFS{"module.json": {Data: raw}}
	for _, family := range []string{"postgres", "mysql"} {
		idType, dataType, options := "UUID", "TEXT", ""
		if family == "mysql" {
			idType, dataType, options = "BINARY(16)", "MEDIUMTEXT", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
		files["migrations/001-queues/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}queues (site_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,version BIGINT NOT NULL,last_request_id " + idType + " NOT NULL,private_data " + dataType + ",public_data " + dataType + ",purged BOOLEAN NOT NULL,PRIMARY KEY (site_id,record_id))" + options + ";")}
		files["migrations/002-queue-receipts/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}queue_receipts (site_id " + idType + " NOT NULL,request_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,actor_id " + idType + " NOT NULL,fingerprint VARCHAR(64) NOT NULL,receipt " + dataType + " NOT NULL,PRIMARY KEY (site_id,request_id))" + options + ";")}
	}
	type queueState struct {
		ETag string `json:"etag"`
	}
	syncQueue := func(ctx context.Context, in extension.JobInput) error {
		if in.Aggregates == nil {
			return errors.New("declared job received no aggregate writer")
		}
		// The collector's revision stands in for its ETag; the record ID was
		// chosen by the site before the first sync.
		revision := strconv.FormatInt(collector.Load(), 10)
		record := jobViewRecord()
		current, err := in.Aggregates.Read(ctx, jobViewQueues, record)
		if err != nil {
			return err
		}
		var state queueState
		if current.Version > 0 {
			if err := extension.DecodeManagementData(current.PrivateData, &state); err != nil {
				return err
			}
			if state.ETag == revision {
				return nil // unchanged upstream: no new version
			}
		}
		view := extension.PublicAggregateView{ApprovedRevision: revision, SourceAggregateVersion: strconv.FormatInt(current.Version+1, 10),
			Rows: []extension.PublicAggregateRow{{ID: uuid.NewSHA1(record, []byte("00:00")), Text: "00:00-04:00 off, revision " + revision}}}
		public, _ := json.Marshal(view)
		private, _ := json.Marshal(queueState{ETag: revision})
		_, err = in.Aggregates.Apply(ctx, extension.JobAggregateChange{Aggregate: jobViewQueues, RecordID: record, RequestID: uuid.NewSHA1(record, []byte("etag:"+revision)), ExpectedVersion: current.Version,
			Change: extension.AggregateChange{PrivateData: private, PublicData: public}})
		return err
	}
	// A default installation has the bundled resource tools enabled.
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, extension.Handlers{
		Aggregates: map[string]extension.AggregateValidator{jobViewQueues: func(_ context.Context, in extension.AggregateSnapshot) error {
			var view extension.PublicAggregateView
			var state queueState
			return errors.Join(extension.DecodeManagementData(in.PublicData, &view), extension.DecodeManagementData(in.PrivateData, &state))
		}},
		PublicAggregates: map[string]extension.PublicAggregatePresenter{jobViewBlock: func(_ context.Context, in extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
			var view extension.PublicAggregateView
			err := extension.DecodeManagementData(in.PublicData, &view)
			return view, err
		}},
		Jobs: map[string]extension.JobHandler{jobViewSync: syncQueue},
	}); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func jobViewRecord() uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("https://collector.example/v1/queues/1.1"))
}

func TestModuleJobAggregatePublicViewContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	var collector atomic.Int64
	collector.Store(1)
	const paused = jobViewOwner + ".paused"
	old := jobViewRegistry(t, &collector, "1.0.0", jobViewOwner+".removed", jobViewOwner+".old", paused)
	must(store.UseModuleRegistry(old))
	must(store.MigrateModuleRegistry(ctx, old))
	for _, pkg := range old.Packages() {
		if pkg.ID == jobViewOwner {
			must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
		}
	}
	workerSite := uuid.New()
	oldPool := jobs.NewPool(store, workerSite, "old")
	must(modules.RegisterPoolJobs(ctx, old, store, workerSite, oldPool))
	site, host, kind, record := uuid.New(), uuid.New(), uuid.New(), jobViewRecord()
	for _, spec := range old.Schedules() {
		must(store.UpsertScheduledTask(ctx, storage.ScheduledTask{SiteID: site, ModuleOwner: jobViewOwner, TaskKey: spec.ID, JobType: spec.Job, IntervalSeconds: 60, Enabled: true, NextRunAt: time.Now().Add(-time.Minute)}))
	}
	must(store.SetScheduledTaskEnabled(ctx, site, paused, false))
	registry := jobViewRegistry(t, &collector, "1.1.0", jobViewSchedule, paused)
	must(store.UseModuleRegistry(registry))
	must(store.MigrateModuleRegistry(ctx, registry))
	enqueue := func() storage.BackgroundJob {
		job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{SiteID: workerSite, Queue: "feed", JobType: jobViewSync, ModuleOwner: jobViewOwner})
		must(err)
		return job
	}
	newJob := enqueue()
	must(oldPool.RunOnce(ctx))
	released, err := store.GetBackgroundJobDetail(ctx, workerSite, newJob.JobID)
	must(err)
	if released.Job.State != "ready" || released.Job.Attempts != 0 {
		t.Fatalf("obsolete worker consumed new job: %s", released.Job.State)
	}
	must(store.CancelBackgroundJob(ctx, workerSite, newJob.JobID))
	current := jobs.NewPool(store, workerSite, "current")
	for _, pkg := range registry.Packages() {
		if pkg.ID != jobViewOwner {
			continue
		}
		current.RegisterModule(jobViewSync, "feed", pkg, func(ctx context.Context, _ storage.BackgroundJob) error {
			if err := store.SetModulePackageEnabled(ctx, pkg, false, nil, nil); err != nil {
				return err
			}
			return store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil)
		})
	}
	interrupted := enqueue()
	must(current.RunOnce(ctx))
	held, err := store.GetBackgroundJobDetail(ctx, workerSite, interrupted.JobID)
	must(err)
	if held.Job.State != "exhausted" || held.Job.LastErrorCode != "module_activation_changed" {
		t.Fatalf("activation changed during run: %s %s", held.Job.State, held.Job.LastErrorCode)
	}
	actor, err := store.CreateSiteUser(ctx, site, "job-view-editor", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "test", Key: "queue", Label: "Queue"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	// The article refers to the queue record before any sync created it.
	block := uuid.New()
	body, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
		map[string]any{"id": uuid.New(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "Outage schedule"}},
		map[string]any{"id": block, "type": jobViewBlock, "version": 1, "attrs": map[string]any{"queue_id": record}},
	}})
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Queue 1.1", Slug: "queue", Body: body})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, Revision: draft.Revision, HostID: host, Path: "/en/queue", Visibility: "public"})
	must(err)
	present := func() (storage.PublicPage, extension.PublicAggregateView, error) {
		t.Helper()
		_, page, err := store.ReadPublicRender(ctx, site, host, "/en/queue")
		must(err)
		if page.PublicAggregates == nil {
			t.Fatal("published article prepared no aggregate snapshot")
		}
		view, err := page.PublicAggregates.Present(ctx, block)
		return page, view, err
	}
	if _, _, err := present(); !errors.Is(err, extension.ErrPublicAggregateUnavailable) {
		t.Fatalf("reference before the first sync = %v", err)
	}

	pool := jobs.NewPool(store, site, "job-view-test")
	must(modules.RegisterPoolJobs(ctx, registry, store, site, pool))
	overview, err := store.QueueOverview(ctx, site)
	must(err)
	if len(overview.Schedules) != 4 {
		t.Fatalf("after upgrade: %+v", overview.Schedules)
	}
	for _, task := range overview.Schedules {
		if task.Enabled != (task.TaskKey == jobViewSchedule) {
			t.Fatalf("after upgrade: %+v", task)
		}
	}
	path := filepath.Join(t.TempDir(), "worker.dsn")
	must(os.WriteFile(path, []byte(dsn), 0600))
	run := func(command string, flags ...string) error {
		startup, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		args := []string{"pressprout", "--engine", string(engine), "--dsn-file", path, command, "--auto-migrate=false", "--site-id", site.String()}
		return rootCommand(io.Discard, registry, nil).Run(startup, append(args, flags...))
	}
	runSchedule := func() storage.BackgroundJob {
		t.Helper()
		job, err := store.TriggerScheduledTaskNow(ctx, site, jobViewSchedule)
		must(err)
		must(run("worker", "--once"))
		detail, err := store.GetBackgroundJobDetail(ctx, site, job.JobID)
		must(err)
		if detail.Job.State != "completed" {
			t.Fatalf("scheduled job ended %s: %s %s", detail.Job.State, detail.Job.LastErrorCode, detail.Job.LastErrorDetail)
		}
		return detail.Job
	}
	if job := runSchedule(); job.ModuleOwner != jobViewOwner {
		t.Fatalf("scheduled job owner = %q", job.ModuleOwner)
	}
	page, view, err := present()
	must(err)
	if view.ApprovedRevision != "1" || view.SourceAggregateVersion != "1" || len(view.Rows) != 1 || !strings.Contains(view.Rows[0].Text, "revision 1") {
		t.Fatalf("first sync view = %+v", view)
	}
	if _, input, ok := page.PublicAggregates.Input(block); !ok || input.RecordID != record || strings.Contains(string(input.PublicData), "etag") {
		t.Fatal("presenter input carried private data or lost the chosen record identity")
	}
	must(store.RecheckPublicAggregates(ctx, page.PublicAggregates))

	// An unchanged upstream adds no version; a changed one does, and a page
	// prepared before the change no longer passes its freshness recheck.
	runSchedule()
	must(store.RecheckPublicAggregates(ctx, page.PublicAggregates))
	collector.Store(2)
	runSchedule()
	if err := store.RecheckPublicAggregates(ctx, page.PublicAggregates); err == nil {
		t.Fatal("a page prepared before the sync passed its freshness recheck")
	}
	_, view, err = present()
	must(err)
	if view.ApprovedRevision != "2" || view.SourceAggregateVersion != "2" || !strings.Contains(view.Rows[0].Text, "revision 2") {
		t.Fatalf("second sync view = %+v", view)
	}
	must(store.VerifyModuleAggregates(ctx, registry))
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	must(err)
	defer db.Close()
	// Make every schedule due, including the retired and operator-paused rows.
	_, err = db.ExecContext(ctx, "UPDATE scheduled_tasks SET next_run_at=CURRENT_TIMESTAMP WHERE module_owner='example.job-view'")
	must(err)
	count, err := store.DispatchDueScheduledTasks(ctx, site)
	must(err)
	if count != 1 {
		t.Fatalf("dispatched %d schedules after upgrade", count)
	}
	// Force a real upsert failure in both commands before they start serving or claiming.
	_, err = db.ExecContext(ctx, "ALTER TABLE scheduled_tasks RENAME COLUMN timeout_seconds TO unavailable_timeout")
	must(err)
	defer func() {
		_, err := db.ExecContext(ctx, "ALTER TABLE scheduled_tasks RENAME COLUMN unavailable_timeout TO timeout_seconds")
		must(err)
	}()
	for _, command := range []string{"worker", "serve"} {
		flags := []string{"--once"}
		if command == "serve" {
			flags = []string{"--host-id", host.String(), "--listen", "127.0.0.1:0", "--ops-listen", "127.0.0.1:0"}
		}
		err := run(command, flags...)
		if err == nil || !strings.Contains(err.Error(), "module "+jobViewOwner) || !strings.Contains(err.Error(), "schedule "+jobViewSchedule) {
			t.Errorf("%s registration failure = %v", command, err)
		}
	}
}
