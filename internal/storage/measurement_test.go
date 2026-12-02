package storage

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestMeasurementSettingsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	initial, err := store.GetMeasurementSetting(ctx, contractSite)
	if err != nil || initial.Enabled || initial.Version != 0 {
		t.Fatalf("initial: %+v %v", initial, err)
	}
	for _, id := range []string{"G-", "G-abc", "G-AB?x", "G-ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567"} {
		if _, err := store.SetMeasurementSetting(ctx, contractSite, 0, true, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid ID %q: %v", id, err)
		}
	}
	saved, err := store.SetMeasurementSetting(ctx, contractSite, 0, true, "G-TEST123")
	if err != nil || !saved.Enabled || saved.Version != 1 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if _, err := store.SetMeasurementSetting(ctx, contractSite, 0, false, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.SetMeasurementSetting(ctx, contractSite, 1, false, "G-TEST123")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var success, conflict int
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("concurrent updates: %d success, %d conflict", success, conflict)
	}
	current, err := store.GetMeasurementSetting(ctx, contractSite)
	if err != nil || current.Enabled || current.Version != 2 {
		t.Fatalf("current: %+v %v", current, err)
	}
	if err := store.VerifyMeasurementSettings(ctx); err != nil {
		t.Fatal(err)
	}
	checkGuardedDowngrade(t, store, "000285_measurement_settings", "retained measurement settings")
	if _, err := store.db.ExecContext(ctx, store.bind("DELETE FROM measurement_settings WHERE site_id=?"), store.id(contractSite)); err != nil {
		t.Fatal(err)
	}
	family := "mysql"
	if store.engine == PostgreSQL {
		family = "postgres"
	}
	for _, direction := range []string{"down", "up"} {
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/000285_measurement_settings." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if store.engine == PostgreSQL || direction == "up" {
			_, err = store.db.ExecContext(ctx, string(statement))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx, engine: store.engine}).Run(strings.NewReader(string(statement)))
		}
		if err != nil {
			t.Fatalf("migration %s: %v", direction, err)
		}
	}
}
