package extension

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
)

const (
	feedModule  = "example.feed"
	feedQueues  = feedModule + ".queues"
	feedNotes   = feedModule + ".notes"
	feedSync    = feedModule + ".sync"
	otherModule = "example.other"
	otherRecord = otherModule + ".records"
)

// ownedAggregateFiles returns a descriptor with the exact owned table shapes
// of each aggregate for both SQL families.
func ownedAggregateFiles(m Manifest) fstest.MapFS {
	data, _ := json.Marshal(m)
	files := fstest.MapFS{"module.json": {Data: data}}
	for _, family := range []string{"postgres", "mysql"} {
		idType, dataType, options := "UUID", "TEXT", ""
		if family == "mysql" {
			idType, dataType, options = "BINARY(16)", "MEDIUMTEXT", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
		for index, aggregate := range m.Aggregates {
			records := "CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Table + " (site_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,version BIGINT NOT NULL,last_request_id " + idType + " NOT NULL,private_data " + dataType + ",public_data " + dataType + ",purged BOOLEAN NOT NULL,PRIMARY KEY (site_id,record_id))" + options + ";"
			receipts := "CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Receipts + " (site_id " + idType + " NOT NULL,request_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,actor_id " + idType + " NOT NULL,fingerprint VARCHAR(64) NOT NULL,receipt " + dataType + " NOT NULL,PRIMARY KEY (site_id,request_id))" + options + ";"
			files["migrations/"+m.Migrations[index*2]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte(records)}
			files["migrations/"+m.Migrations[index*2+1]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte(receipts)}
		}
	}
	return files
}

func feedManifest() Manifest {
	return Manifest{ID: feedModule, Version: "1.0.0", ExtensionAPI: "^1.4.0", Kind: "trusted-go",
		Capabilities: []string{ModuleStorage, ModuleManagement, JobsEnqueue, JobsSchedule},
		Migrations:   []string{"001-queues", "002-queue-receipts", "003-notes", "004-note-receipts"},
		Aggregates:   []AggregateSpec{{ID: feedQueues, Version: 1, Table: "queues", Receipts: "queue_receipts"}, {ID: feedNotes, Version: 1, Table: "notes", Receipts: "note_receipts"}},
		Jobs:         []JobSpec{{ID: feedSync, TimeoutSeconds: 120, Aggregates: []string{feedQueues}}},
		Schedules:    []ScheduleSpec{{ID: feedModule + ".every-minute", Job: feedSync, IntervalSeconds: 60}}}
}

func feedHandlers(run JobHandler) Handlers {
	valid := func(context.Context, AggregateSnapshot) error { return nil }
	if run == nil {
		run = func(context.Context, JobInput) error { return nil }
	}
	return Handlers{Aggregates: map[string]AggregateValidator{feedQueues: valid, feedNotes: valid}, Jobs: map[string]JobHandler{feedSync: run}}
}

func feedRegistry(t *testing.T, run JobHandler) *Registry {
	t.Helper()
	builder := NewBuilder()
	if err := builder.ModuleWithHandlers(ownedAggregateFiles(feedManifest()), feedHandlers(run)); err != nil {
		t.Fatal(err)
	}
	other := Manifest{ID: otherModule, Version: "1.0.0", ExtensionAPI: "^1.1.0", Kind: "trusted-go", Capabilities: []string{ModuleStorage, ModuleManagement}, Migrations: []string{"001-records", "002-receipts"}, Aggregates: []AggregateSpec{{ID: otherRecord, Version: 1, Table: "records", Receipts: "receipts"}}}
	if err := builder.ModuleWithHandlers(ownedAggregateFiles(other), Handlers{Aggregates: map[string]AggregateValidator{otherRecord: func(context.Context, AggregateSnapshot) error { return nil }}}); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestJobAggregateDeclarations(t *testing.T) {
	registry := feedRegistry(t, nil)
	if binding, ok := registry.JobAggregate(feedSync, feedQueues); !ok || binding.Owner != feedModule || binding.Spec.Table != "queues" {
		t.Fatalf("declared aggregate scope = %+v, %t", binding, ok)
	}
	for _, scope := range [][2]string{{feedSync, feedNotes}, {feedSync, otherRecord}, {feedModule + ".missing", feedQueues}, {feedSync, ""}} {
		if _, ok := registry.JobAggregate(scope[0], scope[1]); ok {
			t.Fatalf("job %s reached undeclared aggregate %q", scope[0], scope[1])
		}
	}
	jobs := registry.Jobs()
	jobs[0].Aggregates[0] = feedNotes
	if _, ok := registry.JobAggregate(feedSync, feedNotes); ok || registry.Jobs()[0].Aggregates[0] != feedQueues {
		t.Fatal("caller mutated the registered job scope")
	}
	for name, change := range map[string]func(*Manifest){
		"API 1.3":      func(m *Manifest) { m.ExtensionAPI = "^1.3.0" },
		"other module": func(m *Manifest) { m.Jobs[0].Aggregates = []string{otherRecord} },
		"unknown":      func(m *Manifest) { m.Jobs[0].Aggregates = []string{feedModule + ".missing"} },
		"duplicate":    func(m *Manifest) { m.Jobs[0].Aggregates = []string{feedQueues, feedQueues} },
		"too many":     func(m *Manifest) { m.Jobs[0].Aggregates = slices.Repeat([]string{feedQueues}, MaxJobAggregates+1) },
		"no aggregates": func(m *Manifest) {
			m.Aggregates, m.Migrations, m.Capabilities = nil, nil, []string{JobsEnqueue, JobsSchedule}
		},
		"no management":    func(m *Manifest) { m.Capabilities = []string{ModuleStorage, JobsEnqueue, JobsSchedule} },
		"another job's ID": func(m *Manifest) { m.Jobs[0].Aggregates = []string{feedSync} },
	} {
		m := feedManifest()
		change(&m)
		handlers := feedHandlers(nil)
		if m.Aggregates == nil {
			handlers.Aggregates = nil
		}
		if err := NewBuilder().ModuleWithHandlers(ownedAggregateFiles(m), handlers); err == nil {
			t.Fatalf("%s: accepted an invalid job aggregate declaration", name)
		}
	}
	empty := ownedAggregateFiles(feedManifest())
	empty["module.json"] = &fstest.MapFile{Data: []byte(strings.Replace(string(empty["module.json"].Data), `"aggregates":["`+feedQueues+`"]`, `"aggregates":[]`, 1))}
	if !strings.Contains(string(empty["module.json"].Data), `"aggregates":[]`) || NewBuilder().ModuleWithHandlers(empty, feedHandlers(nil)) == nil {
		t.Fatal("accepted an empty job aggregate list")
	}
	// Existing job manifests keep their serialized form and package identity.
	legacy := NewBuilder()
	if err := legacy.ModuleWithHandlers(fstest.MapFS{"module.json": {Data: []byte(`{"id":"acme.sync","version":"1.0.0","extension_api":"^1.3.0","kind":"trusted-go","capabilities":["jobs.enqueue"],"jobs":[{"id":"acme.sync.push"}]}`)}}, Handlers{Jobs: map[string]JobHandler{"acme.sync.push": func(context.Context, JobInput) error { return nil }}}); err != nil {
		t.Fatal(err)
	}
	built, err := legacy.Build()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(built.Manifests()[1])
	if strings.Contains(string(raw), "aggregates") || HostVersion != "1.4.0" {
		t.Fatalf("legacy job manifest changed: %s on host %s", raw, HostVersion)
	}
}

type fakeJobAggregates struct{}

func (fakeJobAggregates) Read(context.Context, string, uuid.UUID) (AggregateSnapshot, error) {
	return AggregateSnapshot{}, nil
}
func (fakeJobAggregates) Apply(context.Context, JobAggregateChange) (JobAggregateReceipt, error) {
	return JobAggregateReceipt{}, nil
}

func TestRunJobDeadlineScopeAndErrors(t *testing.T) {
	var seen JobAggregates
	var deadline time.Time
	var outcome error
	var panics bool
	var block chan struct{}
	registry := feedRegistry(t, func(ctx context.Context, in JobInput) error {
		seen = in.Aggregates
		deadline, _ = ctx.Deadline()
		if block != nil {
			<-block // ignores cancellation on purpose
		}
		if panics {
			panic("module bug")
		}
		return outcome
	})
	input := JobInput{SiteID: uuid.New(), JobID: uuid.New(), JobType: feedSync, Aggregates: fakeJobAggregates{}}
	// The job's own deadline applies, not the three-second hook deadline,
	// and a job holds no hook admission slot.
	for range cap(registry.slots) {
		registry.slots <- struct{}{}
	}
	parent, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := parent.Deadline()
	if err := registry.RunJob(parent, feedSync, input); err != nil || !deadline.Equal(want) || seen != (fakeJobAggregates{}) {
		t.Fatalf("RunJob = %v, deadline %v want %v, writer %v", err, deadline, want, seen)
	}
	for range cap(registry.slots) {
		<-registry.slots
	}
	for _, tc := range []struct {
		err  error
		want error
	}{{errors.New("collector unreachable: secret detail"), ErrActionFailed}, {errors.Join(errors.New("wrapped"), ErrAggregateConflict), ErrAggregateConflict}, {ErrAggregatePurged, ErrAggregatePurged}, {ErrAggregateRefused, ErrAggregateRefused}} {
		outcome = tc.err
		if err := registry.RunJob(context.Background(), feedSync, input); err != tc.want {
			t.Fatalf("RunJob(%v) = %v, want %v", tc.err, err, tc.want)
		}
	}
	outcome, panics = nil, true
	if err := registry.RunJob(context.Background(), feedSync, input); err != ErrActionFailed {
		t.Fatalf("panic = %v", err)
	}
	panics, block = false, make(chan struct{})
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	started := time.Now()
	if err := registry.RunJob(short, feedSync, input); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
		t.Fatalf("uncooperative handler = %v after %v", err, time.Since(started))
	}
	close(block)
	if err := registry.RunJob(context.Background(), feedModule+".missing", input); err != ErrInvalidInput {
		t.Fatalf("unknown job = %v", err)
	}
}

func TestRunJobDropsWriterForUndeclaredJobs(t *testing.T) {
	var seen JobAggregates = fakeJobAggregates{}
	b := NewBuilder()
	if err := b.ModuleWithHandlers(fstest.MapFS{"module.json": {Data: []byte(`{"id":"acme.sync","version":"1.0.0","extension_api":"^1.4.0","kind":"trusted-go","capabilities":["jobs.enqueue"],"jobs":[{"id":"acme.sync.push"}]}`)}}, Handlers{Jobs: map[string]JobHandler{"acme.sync.push": func(_ context.Context, in JobInput) error {
		seen = in.Aggregates
		return nil
	}}}); err != nil {
		t.Fatal(err)
	}
	registry, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunJob(context.Background(), "acme.sync.push", JobInput{SiteID: uuid.New(), JobID: uuid.New(), Aggregates: fakeJobAggregates{}}); err != nil || seen != nil {
		t.Fatalf("undeclared job received a writer: %v, %v", seen, err)
	}
}

func TestJobActorID(t *testing.T) {
	first, again, other := JobActorID(feedSync), JobActorID(feedSync), JobActorID(feedModule+".other")
	if first != again || first == other || first == uuid.Nil || first.Version() != 5 {
		t.Fatalf("job identities %s %s %s", first, again, other)
	}
	// Published value: receipts already store it as their actor.
	if first.String() != uuid.NewSHA1(uuid.MustParse("6f1c2d9e-5b7a-4c3e-9a8d-2e4f6b1c0a57"), []byte(feedSync)).String() {
		t.Fatal("job actor namespace changed")
	}
}
