package extension

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
)

func TestModuleJobsAndSchedulesContract(t *testing.T) {
	files := fstest.MapFS{
		"module.json": &fstest.MapFile{Data: []byte(`{
			"id": "acme.sync",
			"version": "1.0.0",
			"extension_api": "^1.3.0",
			"kind": "trusted-go",
			"capabilities": ["jobs.enqueue", "jobs.schedule"],
			"jobs": [{"id": "acme.sync.push", "queue": "default", "max_attempts": 3, "timeout_seconds": 30}],
			"schedules": [{"id": "acme.sync.hourly", "job": "acme.sync.push", "queue": "bulk", "interval_seconds": 3600}]
		}`)},
	}
	called := false
	b := NewBuilder()
	if err := b.ModuleWithHandlers(files, Handlers{
		Jobs: map[string]JobHandler{
			"acme.sync.push": func(ctx context.Context, in JobInput) error {
				called = in.JobType == "acme.sync.push"
				return nil
			},
		},
	}); err != nil {
		t.Fatalf("register jobs module: %v", err)
	}
	reg, err := b.Build()
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}
	if len(reg.Jobs()) != 1 || len(reg.Schedules()) != 1 {
		t.Fatalf("unexpected jobs=%d schedules=%d", len(reg.Jobs()), len(reg.Schedules()))
	}
	if err := reg.RunJob(context.Background(), "acme.sync.push", JobInput{
		SiteID: uuid.New(), JobID: uuid.New(), JobType: "acme.sync.push", Queue: "default", Attempt: 1,
	}); err != nil || !called {
		t.Fatalf("RunJob failed: called=%t err=%v", called, err)
	}
}
