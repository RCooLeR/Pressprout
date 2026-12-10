package storage

import (
	"database/sql"
	"errors"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBackgroundJobUniqueKeysUpgradeContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	source, err := newCoreMigrationSource(engine)
	must(t, err)
	defer source.Close()
	predecessor := func(t *testing.T, version int) {
		t.Helper()
		for v := uint(coreSchemaVersion); v > uint(version); v-- {
			body, _, err := source.ReadDown(v)
			must(t, err)
			script, err := io.ReadAll(body)
			body.Close()
			must(t, err)
			_, err = store.db.ExecContext(ctx, string(script))
			must(t, err)
		}
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE schema_migrations SET version=?,dirty=?"), version, false)
		must(t, err)
	}
	legacy := func(t *testing.T, site uuid.UUID, key string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		now := time.Now().UTC().Truncate(time.Microsecond)
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO background_jobs
   (site_id,job_id,queue,job_type,state,unique_key,payload_json,available_at,created_at)
   VALUES (?,?,'default','legacy.sync','ready',?,'{}',?,?)`), store.id(site), store.id(id), key, now, now)
		must(t, err)
		return id
	}
	reserve := func(t *testing.T, site, id uuid.UUID, key string) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO background_job_unique_keys(site_id,queue,job_type,unique_key,job_id)
   VALUES (?,'default','legacy.sync',?,?)`), store.id(site), key, store.id(id))
		must(t, err)
	}
	for _, version := range []int{355, 357} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			predecessor(t, version)
			site := uuid.New()
			missing := legacy(t, site, "missing")
			first, second := legacy(t, site, "conflict"), legacy(t, site, "conflict")
			if version == 357 {
				reserve(t, site, first, "conflict")
			}
			if err := Migrate(ctx, engine, dsn); err == nil {
				t.Fatal("upgrade accepted conflicting active unique-key owners")
			}
			journal, dirty, count, err := readCoreJournal(ctx, store.db)
			must(t, err)
			if journal != 357 || dirty || count != 1 {
				t.Fatalf("failed atomic backfill changed journal: version=%d dirty=%t rows=%d", journal, dirty, count)
			}
			var jobs int
			must(t, store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM background_jobs WHERE site_id=? AND state='ready'"), store.id(site)).Scan(&jobs))
			if jobs != 3 {
				t.Fatal("failed upgrade changed historical jobs")
			}
			var kept uuid.UUID
			err = store.db.QueryRowContext(ctx, store.bind("SELECT job_id FROM background_job_unique_keys WHERE site_id=? AND unique_key='conflict'"), store.id(site)).Scan(&kept)
			if errors.Is(err, sql.ErrNoRows) {
				kept = first
			} else {
				must(t, err)
			}
			if version == 357 && kept != first {
				t.Fatal("failed backfill changed an existing reservation")
			}
			canceled := second
			if kept == second {
				canceled = first
			}
			// Model an operator explicitly canceling the duplicate, retaining its history.
			_, err = store.db.ExecContext(ctx, store.bind("UPDATE background_jobs SET state='canceled' WHERE site_id=? AND job_id=?"), store.id(site), store.id(canceled))
			must(t, err)
			if engine != PostgreSQL {
				// Existing dirty post-baseline journals retry the same atomic statement.
				_, err = store.db.ExecContext(ctx, store.bind("UPDATE schema_migrations SET version=358,dirty=?"), true)
				must(t, err)
			}
			must(t, Migrate(ctx, engine, dsn))
			for key, id := range map[string]uuid.UUID{"missing": missing, "conflict": kept} {
				job, created, err := store.EnqueueJob(ctx, BackgroundJobInput{SiteID: site, Queue: "default", JobType: "legacy.sync", UniqueKey: key})
				must(t, err)
				if created || job.JobID != id {
					t.Fatalf("upgrade did not preserve %s active ownership", key)
				}
			}
			must(t, store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM background_jobs WHERE site_id=?"), store.id(site)).Scan(&jobs))
			if jobs != 3 {
				t.Fatal("upgrade lost or duplicated historical jobs")
			}
			// A 358→357 rollback retains valid reservations for the 357 binary.
			predecessor(t, 357)
			var reservations int
			must(t, store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM background_job_unique_keys WHERE site_id=?"), store.id(site)).Scan(&reservations))
			if reservations != 2 {
				t.Fatal("rollback removed valid reservations")
			}
			must(t, Migrate(ctx, engine, dsn))
		})
	}
}
