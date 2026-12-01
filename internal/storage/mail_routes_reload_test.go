package storage

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMailRoutesReloadContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := contractSite
	doc := []byte(`{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.test:587"}}}`)
	first, err := store.SaveMailRoutes(ctx, site, uuid.Nil, 0, doc)
	if err != nil || first.Version != 1 {
		t.Fatalf("first save: %+v %v", first, err)
	}
	if _, err := store.SaveMailRoutes(ctx, site, uuid.Nil, first.Version, nil); err != nil {
		t.Fatal(err)
	}
	removed, err := store.MailRoutesSnapshot(ctx, site)
	if err != nil || removed.Version != 0 || removed.Generation <= first.Version {
		t.Fatalf("removed: %+v %v", removed, err)
	}
	second, err := store.SaveMailRoutes(ctx, site, uuid.Nil, 0, doc)
	if err != nil || second.Version <= removed.Generation {
		t.Fatalf("recreated: %+v %v", second, err)
	}
	if _, err := store.SaveMailRoutes(ctx, site, uuid.Nil, first.Version, doc); !errors.Is(err, ErrConflict) {
		t.Fatalf("ABA save: %v", err)
	}
	if _, err := store.ReloadMailRoutes(ctx, site, uuid.Nil, first.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("ABA reload: %v", err)
	}
	if same, err := store.SaveMailRoutes(ctx, site, uuid.Nil, second.Version, doc); err != nil || same.Version != second.Version {
		t.Fatalf("no-op: %+v %v", same, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.ReloadMailRoutes(ctx, site, uuid.Nil, second.Version)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var succeeded, conflicts int
	for err := range results {
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || conflicts != 1 {
		t.Fatalf("concurrent reload: %d success, %d conflict", succeeded, conflicts)
	}
	newSite := uuid.New()
	results = make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.SaveMailRoutes(ctx, newSite, uuid.Nil, 0, doc)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	succeeded, conflicts = 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || conflicts != 1 {
		t.Fatalf("concurrent first save: %d success, %d conflict", succeeded, conflicts)
	}
	current, err := store.MailRoutes(ctx, site)
	if err != nil || current.Version <= second.Version {
		t.Fatalf("reloaded: %+v %v", current, err)
	}
	if _, err := store.SaveMailRoutes(ctx, site, uuid.Nil, current.Version, nil); err != nil {
		t.Fatal(err)
	}
	legacy := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO mail_routes(site_id,version,document,updated_at,updated_by) VALUES (?,42,?,?,NULL)`),
		store.id(legacy), string(doc), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := store.SaveMailRoutes(ctx, legacy, uuid.Nil, 42, doc)
	if err != nil || unchanged.Version != 42 {
		t.Fatalf("legacy no-op: %+v %v", unchanged, err)
	}
	updated, err := store.ReloadMailRoutes(ctx, legacy, uuid.Nil, 42)
	if err != nil || updated.Version != 43 {
		t.Fatalf("legacy reload: %+v %v", updated, err)
	}
	foreign, err := store.MailRoutesSnapshot(ctx, uuid.New())
	if err != nil || foreign.Version != 0 || foreign.Generation != 0 {
		t.Fatalf("foreign: %+v %v", foreign, err)
	}
}

func TestMailRoutesReloadRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.MailRoutesSnapshot(ctx, contractSite)
	if err != nil || snapshot.Version != 0 || snapshot.Generation != 5 {
		t.Fatalf("restored removal: %+v %v", snapshot, err)
	}
	document := []byte(`{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.test:587"}}}`)
	saved, err := store.SaveMailRoutes(ctx, contractSite, uuid.Nil, 0, document)
	if err != nil || saved.Version != 6 {
		t.Fatalf("recreated after restore: %+v %v", saved, err)
	}
}
