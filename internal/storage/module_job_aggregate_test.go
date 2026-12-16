package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

const (
	jobFeedModule   = "test.job-feed"
	jobFeedQueues   = jobFeedModule + ".queues"
	jobFeedNotes    = jobFeedModule + ".notes"
	jobFeedSync     = jobFeedModule + ".sync"
	jobFeedBackfill = jobFeedModule + ".backfill"
	jobFeedSave     = jobFeedModule + ".save"
	jobOtherModule  = "test.job-other"
	jobOtherRecords = jobOtherModule + ".records"
)

// jobFixtureFiles embeds the exact owned record and receipt shapes.
func jobFixtureFiles(m extension.Manifest) fstest.MapFS {
	raw, _ := json.Marshal(m)
	files := fstest.MapFS{"module.json": {Data: raw}}
	for _, family := range []string{"postgres", "mysql"} {
		idType, dataType, options := "UUID", "TEXT", ""
		if family == "mysql" {
			idType, dataType, options = "BINARY(16)", "MEDIUMTEXT", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
		for index, aggregate := range m.Aggregates {
			files["migrations/"+m.Migrations[index*2]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Table + " (site_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,version BIGINT NOT NULL,last_request_id " + idType + " NOT NULL,private_data " + dataType + ",public_data " + dataType + ",purged BOOLEAN NOT NULL,PRIMARY KEY (site_id,record_id))" + options + ";")}
			files["migrations/"+m.Migrations[index*2+1]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Receipts + " (site_id " + idType + " NOT NULL,request_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,actor_id " + idType + " NOT NULL,fingerprint VARCHAR(64) NOT NULL,receipt " + dataType + " NOT NULL,PRIMARY KEY (site_id,request_id))" + options + ";")}
		}
	}
	return files
}

func jobFeedRegistry(t *testing.T) *extension.Registry {
	t.Helper()
	feed := extension.Manifest{ID: jobFeedModule, Version: "1.0.0", ExtensionAPI: "^1.4.0", Kind: "trusted-go", Dependencies: map[string]string{"core.content": "^1.0.0"},
		Capabilities: []string{extension.ModuleStorage, extension.ModuleManagement, extension.JobsEnqueue, extension.JobsSchedule},
		Migrations:   []string{"001-queues", "002-queue-receipts", "003-notes", "004-note-receipts"},
		Aggregates:   []extension.AggregateSpec{{ID: jobFeedQueues, Version: 1, Table: "queues", Receipts: "queue_receipts"}, {ID: jobFeedNotes, Version: 1, Table: "notes", Receipts: "note_receipts"}},
		Management:   []extension.ManagementSpec{{ID: jobFeedSave, Version: 1, Aggregate: jobFeedQueues, Permission: extension.Operate}},
		Jobs:         []extension.JobSpec{{ID: jobFeedSync, Queue: "feed", Aggregates: []string{jobFeedQueues}}, {ID: jobFeedBackfill, Queue: "feed", Aggregates: []string{jobFeedQueues}}},
		Schedules:    []extension.ScheduleSpec{{ID: jobFeedModule + ".every-minute", Job: jobFeedSync, IntervalSeconds: 60}}}
	other := extension.Manifest{ID: jobOtherModule, Version: "1.0.0", ExtensionAPI: "^1.1.0", Kind: "trusted-go", Dependencies: map[string]string{"core.content": "^1.0.0"},
		Capabilities: []string{extension.ModuleStorage, extension.ModuleManagement}, Migrations: []string{"001-records", "002-receipts"},
		Aggregates: []extension.AggregateSpec{{ID: jobOtherRecords, Version: 1, Table: "records", Receipts: "receipts"}}}
	// The typed validator rejects a marked private payload.
	validate := func(_ context.Context, in extension.AggregateSnapshot) error {
		if bytes.Contains(in.PrivateData, []byte("reject")) {
			return errors.New("rejected")
		}
		return nil
	}
	idle := func(context.Context, extension.JobInput) error { return nil }
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(jobFixtureFiles(feed), extension.Handlers{
		Aggregates: map[string]extension.AggregateValidator{jobFeedQueues: validate, jobFeedNotes: validate},
		Management: map[string]extension.ManagementCommand{jobFeedSave: func(_ context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
			return extension.AggregateChange{PrivateData: json.RawMessage(`{"operator":true}`), PublicData: in.Current.PublicData}, nil
		}},
		Jobs: map[string]extension.JobHandler{jobFeedSync: idle, jobFeedBackfill: idle},
	}); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(jobFixtureFiles(other), extension.Handlers{Aggregates: map[string]extension.AggregateValidator{jobOtherRecords: validate}}); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestModuleJobAggregateContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	registry := jobFeedRegistry(t)
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	feed, _ := registry.Aggregate(jobFeedQueues)
	other, _ := registry.Aggregate(jobOtherRecords)
	must(store.SetModulePackageEnabled(ctx, feed.Package, true, []string{"core.content"}, nil))
	must(store.SetModulePackageEnabled(ctx, other.Package, true, []string{"core.content"}, nil))
	lease := func(job string) (BackgroundJob, ModuleJobAuthority) {
		t.Helper()
		_, _, err := store.EnqueueJob(ctx, BackgroundJobInput{SiteID: contractSite, Queue: "feed", JobType: job, ModuleOwner: jobFeedModule, UniqueKey: uuid.NewString()})
		must(err)
		claimed, err := store.ClaimBackgroundJob(ctx, contractSite, uuid.New(), "feed", time.Minute)
		must(err)
		return claimed, ModuleJobAuthority{SiteID: contractSite, JobID: claimed.JobID, LeaseToken: claimed.LeaseToken, Job: job}
	}
	// An old worker cannot dispatch a new release's job. A handler that
	// survives an activation change cannot settle successfully, even if it
	// never uses an aggregate.
	stale, _ := lease(jobFeedSync)
	old := feed.Package
	old.Version = "0.9.0"
	want(store.PinModuleJob(ctx, &stale, old), ErrModuleDisabled)
	must(store.PinModuleJob(ctx, &stale, feed.Package))
	must(store.SetModulePackageEnabled(ctx, feed.Package, false, nil, nil))
	must(store.SetModulePackageEnabled(ctx, feed.Package, true, []string{"core.content"}, nil))
	must(store.CompleteBackgroundJob(ctx, stale, time.Now(), 1))
	detail, err := store.GetBackgroundJobDetail(ctx, contractSite, stale.JobID)
	must(err)
	if detail.Job.State != "exhausted" || detail.Job.LastErrorCode != "module_activation_changed" {
		t.Fatalf("stale settlement: %s %s", detail.Job.State, detail.Job.LastErrorCode)
	}
	// The consumer chooses a stable record identity before the first sync.
	record := uuid.NewSHA1(uuid.NameSpaceURL, []byte("https://collector.example/v1/queues/1.1"))
	change := func(version int64, request uuid.UUID, revision int) extension.JobAggregateChange {
		return extension.JobAggregateChange{Aggregate: jobFeedQueues, RecordID: record, RequestID: request, ExpectedVersion: version, Change: extension.AggregateChange{
			PrivateData: json.RawMessage(fmt.Sprintf(`{"etag": "v%d"}`, revision)),
			PublicData:  json.RawMessage(fmt.Sprintf(`{"revision": "%d", "hours": [0, 1]}`, revision)),
		}}
	}
	_, authority := lease(jobFeedSync)
	absent, err := store.ReadModuleJobAggregate(ctx, &authority, jobFeedQueues, record)
	must(err)
	if absent.RecordID != record || absent.Version != 0 || absent.PrivateData != nil || absent.PublicData != nil {
		t.Fatalf("absent record = %+v", absent)
	}

	first := uuid.New()
	receipt, err := store.ApplyModuleJobAggregate(ctx, &authority, change(0, first, 1))
	must(err)
	if receipt.Version != 1 || receipt.RecordID != record || receipt.RequestID != first || receipt.Purged || receipt.Command != jobFeedSync || receipt.Package != feed.Package {
		t.Fatalf("create receipt = %+v", receipt)
	}
	var actor uuid.UUID
	var stored string
	must(store.db.QueryRowContext(ctx, store.bind("SELECT actor_id,receipt FROM "+aggregateTable(feed, true)+" WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(first)).Scan(&actor, &stored))
	if actor != extension.JobActorID(jobFeedSync) || strings.Contains(stored, "etag") || strings.Contains(stored, "hours") {
		t.Fatalf("receipt actor %s or data leak: %s", actor, stored)
	}
	again, err := store.ApplyModuleJobAggregate(ctx, &authority, change(0, first, 1))
	must(err)
	if again != receipt {
		t.Fatalf("replay = %+v, want %+v", again, receipt)
	}
	_, err = store.ApplyModuleJobAggregate(ctx, &authority, change(0, first, 2))
	want(err, ErrConflict) // the request ID belongs to another change
	_, err = store.ApplyModuleJobAggregate(ctx, &authority, change(0, uuid.New(), 2))
	want(err, ErrConflict) // stale expected version
	second, err := store.ApplyModuleJobAggregate(ctx, &authority, change(1, uuid.New(), 2))
	must(err)
	current, err := store.ReadModuleJobAggregate(ctx, &authority, jobFeedQueues, record)
	must(err)
	if second.Version != 2 || current.Version != 2 || string(current.PublicData) != `{"hours":[0,1],"revision":"2"}` || string(current.PrivateData) != `{"etag":"v2"}` {
		t.Fatalf("updated record = %+v (%+v)", current, second)
	}

	// Management size limits, the typed validator and purge rules apply.
	for name, mutate := range map[string]func(*extension.JobAggregateChange){
		"public too large": func(c *extension.JobAggregateChange) {
			c.Change.PublicData = json.RawMessage(`{"pad":"` + strings.Repeat("x", extension.MaxAggregatePublicBytes) + `"}`)
		},
		"private too large": func(c *extension.JobAggregateChange) {
			c.Change.PrivateData = json.RawMessage(`{"pad":"` + strings.Repeat("x", extension.MaxAggregateBytes) + `"}`)
		},
		"public array":     func(c *extension.JobAggregateChange) { c.Change.PublicData = json.RawMessage(`[]`) },
		"duplicate member": func(c *extension.JobAggregateChange) { c.Change.PublicData = json.RawMessage(`{"a":1,"a":2}`) },
		"validator":        func(c *extension.JobAggregateChange) { c.Change.PrivateData = json.RawMessage(`{"reject":true}`) },
		"purge with data":  func(c *extension.JobAggregateChange) { c.Change.Purge = true },
		"no request":       func(c *extension.JobAggregateChange) { c.RequestID = uuid.Nil },
		"no record":        func(c *extension.JobAggregateChange) { c.RecordID = uuid.Nil },
		"negative version": func(c *extension.JobAggregateChange) { c.ExpectedVersion = -1 },
	} {
		invalid := change(2, uuid.New(), 3)
		mutate(&invalid)
		if _, err := store.ApplyModuleJobAggregate(ctx, &authority, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: got %v want %v", name, err, ErrInvalid)
		}
	}
	_, err = store.ApplyModuleJobAggregate(ctx, &authority, extension.JobAggregateChange{Aggregate: jobFeedQueues, RecordID: uuid.New(), RequestID: uuid.New(), Change: extension.AggregateChange{Purge: true}})
	want(err, ErrInvalid) // nothing to purge

	// Only aggregates the job declares are in scope.
	for _, aggregate := range []string{jobFeedNotes, jobOtherRecords, "test.job-feed.missing"} {
		scoped := change(2, uuid.New(), 3)
		scoped.Aggregate = aggregate
		_, err = store.ApplyModuleJobAggregate(ctx, &authority, scoped)
		want(err, ErrModuleJobRefused)
		_, err = store.ReadModuleJobAggregate(ctx, &authority, aggregate, record)
		want(err, ErrModuleJobRefused)
	}
	forged := authority
	forged.Job = jobFeedModule + ".missing"
	_, err = store.ApplyModuleJobAggregate(ctx, &forged, change(2, uuid.New(), 3))
	want(err, ErrModuleJobRefused)
	// The lease names the job type: another declared job cannot borrow it.
	forged = authority
	forged.Job = jobFeedBackfill
	_, err = store.ApplyModuleJobAggregate(ctx, &forged, change(2, uuid.New(), 3))
	want(err, ErrModuleJobRefused)
	forged = authority
	forged.LeaseToken = uuid.New()
	_, err = store.ApplyModuleJobAggregate(ctx, &forged, change(2, uuid.New(), 3))
	want(err, ErrModuleJobRefused)
	_, err = store.ReadModuleJobAggregate(ctx, &forged, jobFeedQueues, record)
	want(err, ErrModuleJobRefused)

	// A failure after the record write rolls back the record and its receipt.
	injected := errors.New("injected after record")
	failed := uuid.New()
	store.provisionHook = func(point string) error {
		if point == "module-management:after-record" {
			return injected
		}
		return nil
	}
	_, err = store.ApplyModuleJobAggregate(ctx, &authority, change(2, failed, 3))
	store.provisionHook = nil
	want(err, injected)
	var receipts int
	must(store.db.QueryRowContext(ctx, store.bind("SELECT count(*) FROM "+aggregateTable(feed, true)+" WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(failed)).Scan(&receipts))
	if current, err = store.ReadModuleJobAggregate(ctx, &authority, jobFeedQueues, record); err != nil || current.Version != 2 || receipts != 0 {
		t.Fatalf("partial job change survived: version %d receipts %d (%v)", current.Version, receipts, err)
	}

	// Operator management and job changes share one version sequence; the
	// request ID space is per actor, so reusing the job's request conflicts.
	operator, err := store.CreateSiteUser(ctx, contractSite, "job-feed-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	desk := ModuleManagementAuthority{SiteID: contractSite, ActorID: operator}
	_, err = runCatalogFixture(ctx, store, registry, desk, ModuleManagementRequest{Command: jobFeedSave, RecordID: record, ExpectedVersion: 2, RequestID: first, Payload: json.RawMessage(`{}`)})
	want(err, ErrConflict)
	manual, err := runCatalogFixture(ctx, store, registry, desk, ModuleManagementRequest{Command: jobFeedSave, RecordID: record, ExpectedVersion: 2, RequestID: uuid.New(), Payload: json.RawMessage(`{}`)})
	must(err)
	_, err = store.ApplyModuleJobAggregate(ctx, &authority, change(2, uuid.New(), 3))
	want(err, ErrConflict)
	if manual.Version != 3 {
		t.Fatalf("operator change = %+v", manual)
	}

	// Two runs of the same job that send the same request commit it once.
	_, left := lease(jobFeedSync)
	_, right := lease(jobFeedSync)
	shared := uuid.NewSHA1(record, []byte("shared"))
	concurrent := extension.JobAggregateChange{Aggregate: jobFeedQueues, RecordID: shared, RequestID: uuid.NewSHA1(shared, []byte("v1")), Change: extension.AggregateChange{PrivateData: json.RawMessage(`{}`), PublicData: json.RawMessage(`{}`)}}
	var wg sync.WaitGroup
	results := make([]ModuleManagementReceipt, 2)
	errs := make([]error, 2)
	for index, run := range []*ModuleJobAuthority{&left, &right} {
		wg.Go(func() { results[index], errs[index] = store.ApplyModuleJobAggregate(ctx, run, concurrent) })
	}
	wg.Wait()
	must(errors.Join(errs...))
	if results[0] != results[1] || results[0].Version != 1 {
		t.Fatalf("concurrent replay = %+v", results)
	}

	// The run pinned its activation: a disable and re-enable cycle refuses it.
	must(store.SetModulePackageEnabled(ctx, feed.Package, false, []string{"core.content"}, nil))
	freshJob, fresh := lease(jobFeedSync)
	_, err = store.ApplyModuleJobAggregate(ctx, &fresh, change(3, uuid.New(), 4))
	want(err, ErrModuleDisabled)
	must(store.SetModulePackageEnabled(ctx, feed.Package, true, []string{"core.content"}, nil))
	_, err = store.ReadModuleJobAggregate(ctx, &authority, jobFeedQueues, record)
	want(err, ErrModuleDisabled)
	purged, err := store.ApplyModuleJobAggregate(ctx, &fresh, extension.JobAggregateChange{Aggregate: jobFeedQueues, RecordID: record, RequestID: uuid.New(), ExpectedVersion: 3, Change: extension.AggregateChange{Purge: true}})
	must(err)
	if !purged.Purged || purged.Version != 4 {
		t.Fatalf("purge receipt = %+v", purged)
	}
	_, err = store.ReadModuleJobAggregate(ctx, &fresh, jobFeedQueues, record)
	want(err, ErrAggregatePurged)
	_, err = store.ApplyModuleJobAggregate(ctx, &fresh, change(0, uuid.New(), 5))
	want(err, ErrAggregatePurged) // a purged identity is never reused

	// Settling the job ends its authority.
	must(store.CompleteBackgroundJob(ctx, freshJob, time.Now().UTC(), 1))
	_, err = store.ReadModuleJobAggregate(ctx, &fresh, jobFeedQueues, shared)
	want(err, ErrModuleJobRefused)

	// Native verification accepts job receipts beside operator receipts.
	must(store.VerifyModuleAggregates(ctx, registry))
}
