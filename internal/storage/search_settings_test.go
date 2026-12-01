package storage

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestValidateSearchSettings(t *testing.T) {
	profile := strings.Repeat("a", 64)
	for _, settings := range []SearchSettings{{Mode: "runtime"}, {Mode: "keyword"}, {Mode: "hybrid", ProfileID: profile}} {
		if err := ValidateSearchSettings(settings); err != nil {
			t.Fatal(err)
		}
	}
	for _, settings := range []SearchSettings{{}, {Mode: "unknown"}, {Mode: "keyword", ProfileID: profile}, {Mode: "runtime", ProfileID: profile},
		{Mode: "hybrid"}, {Mode: "hybrid", ProfileID: strings.Repeat("A", 64)}, {Mode: "hybrid", ProfileID: strings.Repeat("g", 64)}} {
		if !errors.Is(ValidateSearchSettings(settings), ErrInvalid) {
			t.Errorf("accepted invalid settings %+v", settings)
		}
	}
	if !(SearchSettings{Mode: "runtime"}).AllowsProfile(profile) || (SearchSettings{Mode: "runtime"}).AllowsProfile("") ||
		(SearchSettings{Mode: "keyword"}).AllowsProfile(profile) || !(SearchSettings{Mode: "hybrid", ProfileID: profile}).AllowsProfile(profile) ||
		(SearchSettings{Mode: "hybrid", ProfileID: profile}).AllowsProfile(strings.Repeat("b", 64)) {
		t.Fatal("saved policy did not constrain runtime profiles")
	}
}

func TestSearchSettingsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// An installation with no saved choice keeps its existing runtime behavior.
	migrateUpgradeFixture(t, ctx, engine, dsn, 262)
	must(Migrate(ctx, engine, dsn))
	site, host := contractSite, contractHost
	initial, err := store.SearchSettings(ctx, site, host)
	must(err)
	if initial != (SearchSettings{Mode: "runtime"}) {
		t.Fatalf("upgrade changed runtime policy: %+v", initial)
	}
	profile := strings.Repeat("a", 64)
	want := SearchSettings{Mode: "hybrid", ProfileID: profile}
	if _, err := store.SaveSearchSettings(ctx, site, host, 1, want); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale first save: %v", err)
	}
	saved, err := store.SaveSearchSettings(ctx, site, host, 0, want)
	must(err)
	if saved.Version != 1 || saved.Mode != "hybrid" || saved.ProfileID != profile {
		t.Fatalf("saved choice: %+v", saved)
	}
	other, err := Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	got, err := other.SearchSettings(ctx, site, host)
	must(err)
	if got != saved {
		t.Fatal("another instance did not observe the durable choice")
	}
	unchanged, err := other.SaveSearchSettings(ctx, site, host, 1, want)
	must(err)
	if unchanged != saved {
		t.Fatal("unchanged settings advanced the version")
	}
	for _, scope := range [][2]uuid.UUID{{uuid.New(), host}, {site, uuid.New()}} {
		got, err := other.SearchSettings(ctx, scope[0], scope[1])
		must(err)
		if got != initial {
			t.Fatal("search policy crossed its site or host")
		}
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, instance := range []*Store{store, other} {
		wg.Go(func() {
			_, err := instance.SaveSearchSettings(ctx, site, host, 1, SearchSettings{Mode: "keyword"})
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners, conflicts := 0, 0
	for err := range results {
		if err == nil {
			winners++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("save race winners=%d conflicts=%d", winners, conflicts)
	}
	// Leave a known pinned choice for native dump/restore verification.
	_, err = store.SaveSearchSettings(ctx, site, host, 2, want)
	must(err)
	must(store.VerifySearchSettings(ctx))
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	statement, err := coreMigrations.ReadFile("migrations/" + family + "/000263_search_settings.down.sql")
	must(err)
	if engine == PostgreSQL {
		_, err = store.db.ExecContext(ctx, string(statement))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
	}
	if err == nil || !strings.Contains(err.Error(), "retained search settings require a verified pre-update backup") {
		t.Fatalf("populated downgrade was not guarded: %v", err)
	}
	must(store.VerifySearchSettings(ctx))
}

func TestSearchSettingsRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifySearchSettings(ctx); err != nil {
		t.Fatal(err)
	}
	settings, err := store.SearchSettings(ctx, contractSite, contractHost)
	if err != nil || settings != (SearchSettings{Version: 3, Mode: "hybrid", ProfileID: strings.Repeat("a", 64)}) {
		t.Fatalf("native restore lost the approved profile: %+v %v", settings, err)
	}
}
