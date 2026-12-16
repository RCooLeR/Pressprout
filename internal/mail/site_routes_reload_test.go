package mail

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type routesSnapshotFixture struct {
	mu       sync.Mutex
	snapshot storage.MailRoutesSnapshot
	err      error
	first    chan struct{}
	release  chan struct{}
}

func (f *routesSnapshotFixture) MailRoutesSnapshot(context.Context, uuid.UUID) (storage.MailRoutesSnapshot, error) {
	f.mu.Lock()
	snapshot, err, first, release := f.snapshot, f.err, f.first, f.release
	f.first = nil
	f.mu.Unlock()
	if first != nil {
		close(first)
		<-release
	}
	return snapshot, err
}

func (f *routesSnapshotFixture) set(snapshot storage.MailRoutesSnapshot) {
	f.mu.Lock()
	f.snapshot = snapshot
	f.mu.Unlock()
}

func TestSiteRoutesReloadCredentialsAndRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	document, err := json.Marshal(map[string]any{"version": 1, "default": "primary", "connections": map[string]any{
		"primary": map[string]any{"transport": "postmark", "token_file": path, "message_stream": "outbound"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &routesSnapshotFixture{snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: document}}
	worker := &SiteRoutes{store: fixture, siteID: uuid.New(), secretsDir: filepath.Dir(path)}
	if changed, err := worker.Refresh(t.Context()); err != nil || !changed {
		t.Fatalf("first load: %v %v", changed, err)
	}
	report := Describe(worker, false)
	if report.Generation != 0 || report.AttemptedGeneration != 1 || report.Problem == "" || strings.Contains(report.Problem, path) {
		t.Fatalf("failure report: %+v", report)
	}
	if err := os.WriteFile(path, []byte("first-token"), 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := worker.Refresh(t.Context()); err != nil || !changed {
		t.Fatalf("recovery: %v %v", changed, err)
	}
	routes, version, problem := worker.state()
	if version != 1 || problem != "" || routes.connections["primary"].transport.(*postmarkTransport).token != "first-token" {
		t.Fatal("worker did not recover the credentials")
	}
	if err := os.WriteFile(path, []byte("second-token"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.set(storage.MailRoutesSnapshot{Version: 2, Generation: 2, Document: document})
	if changed, err := worker.Refresh(t.Context()); err != nil || !changed {
		t.Fatalf("rotation: %v %v", changed, err)
	}
	routes, version, problem = worker.state()
	if version != 2 || problem != "" || routes.connections["primary"].transport.(*postmarkTransport).token != "second-token" {
		t.Fatal("worker did not load rotated credentials")
	}
	raw, _ := json.Marshal(Describe(worker, false))
	if strings.Contains(string(raw), "token") || strings.Contains(string(raw), path) {
		t.Fatalf("report leaked credentials: %s", raw)
	}
	fixture.mu.Lock()
	fixture.err = errors.New("private database detail")
	fixture.mu.Unlock()
	if changed, err := worker.Refresh(t.Context()); err == nil || !changed {
		t.Fatalf("failed snapshot: %v %v", changed, err)
	}
	routes, _, problem = worker.state()
	if routes != nil || problem != "could not read mail routes" {
		t.Fatal("worker retained routes when it could not check their version")
	}
}

func TestSiteRoutesSerializesRefresh(t *testing.T) {
	doc := []byte(`{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.test:587"}}}`)
	fixture := &routesSnapshotFixture{snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: doc}, first: make(chan struct{}), release: make(chan struct{})}
	worker := &SiteRoutes{store: fixture, siteID: uuid.New()}
	done := make(chan error, 2)
	started := fixture.first
	go func() { _, err := worker.Refresh(t.Context()); done <- err }()
	<-started
	fixture.set(storage.MailRoutesSnapshot{Version: 1, Generation: 3, Document: doc})
	go func() { _, err := worker.Refresh(t.Context()); done <- err }()
	close(fixture.release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	worker.mu.Lock()
	change := worker.change
	worker.mu.Unlock()
	if change != 3 {
		t.Fatalf("old refresh replaced newer snapshot: %d", change)
	}
}
