package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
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
func jobViewRegistry(t *testing.T, collector *atomic.Int64) *extension.Registry {
	t.Helper()
	m := extension.Manifest{ID: jobViewOwner, Version: "1.0.0", ExtensionAPI: "^1.4.0", Kind: "trusted-go", Dependencies: map[string]string{"core.content": "^1.0.0"},
		Capabilities: []string{extension.ModuleStorage, extension.ModuleManagement, extension.ModulePublicAggregate, extension.JobsEnqueue, extension.JobsSchedule},
		Migrations:   []string{"001-queues", "002-queue-receipts"},
		Aggregates:   []extension.AggregateSpec{{ID: jobViewQueues, Version: 1, Table: "queues", Receipts: "queue_receipts"}},
		Blocks:       []extension.BlockSpec{{ID: jobViewBlock, Version: 1, PublicAggregate: &extension.PublicAggregateTarget{Aggregate: jobViewQueues, Attribute: "queue_id"}}},
		Jobs:         []extension.JobSpec{{ID: jobViewSync, Queue: "feed", TimeoutSeconds: 60, Aggregates: []string{jobViewQueues}}},
		Schedules:    []extension.ScheduleSpec{{ID: jobViewSchedule, Job: jobViewSync, IntervalSeconds: 60}}}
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
	registry := jobViewRegistry(t, &collector)
	must(store.UseModuleRegistry(registry))
	must(store.MigrateModuleRegistry(ctx, registry))
	for _, pkg := range registry.Packages() {
		if pkg.ID == jobViewOwner {
			must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
		}
	}
	site, host, kind, record := uuid.New(), uuid.New(), uuid.New(), jobViewRecord()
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
	modules.RegisterPoolJobs(ctx, registry, store, site, pool)
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		pool.Run(runCtx)
	}()
	defer func() {
		stop()
		<-stopped
	}()
	// Run the schedule as its dispatcher does and wait for the worker.
	runSchedule := func() storage.BackgroundJob {
		t.Helper()
		job, err := store.TriggerScheduledTaskNow(ctx, site, jobViewSchedule)
		must(err)
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			detail, err := store.GetBackgroundJobDetail(ctx, site, job.JobID)
			must(err)
			switch detail.Job.State {
			case "completed":
				return detail.Job
			case "ready", "leased":
				time.Sleep(100 * time.Millisecond)
				continue
			}
			t.Fatalf("scheduled job ended %s: %s %s", detail.Job.State, detail.Job.LastErrorCode, detail.Job.LastErrorDetail)
		}
		t.Fatal("scheduled job did not complete")
		return storage.BackgroundJob{}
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
}
