package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicationWorkerRestart struct {
	t      *testing.T
	ctx    context.Context
	store  *storage.Store
	db     *sql.DB
	engine storage.Engine
	site   uuid.UUID
	cli    string
	args   []string
}

func newPublicationWorkerRestart(t *testing.T, ctx context.Context, cli string, store *storage.Store, site uuid.UUID) *publicationWorkerRestart {
	t.Helper()
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, dsn, "pressprout_restore")
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal("could not open restart fixture database")
	}
	t.Cleanup(func() { _ = db.Close() })
	dsnFile := filepath.Join(t.TempDir(), "worker.dsn")
	if err := os.WriteFile(dsnFile, []byte(dsn), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := &publicationWorkerRestart{t: t, ctx: ctx, store: store, db: db, engine: engine, site: site, cli: cli,
		args: []string{"--engine", string(engine), "--dsn-file", dsnFile}}
	const owner = "library.resource-tools"
	enabled, err := store.ModuleEnabled(ctx, owner)
	fixture.check(err)
	if !enabled {
		fixture.run("module", "enable", "--module", owner)
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := fixture.command(cleanup, "module", "disable", "--module", owner).Run(); err != nil {
				t.Errorf("restore module activation: %v", err)
			}
		})
	}
	return fixture
}

func (r *publicationWorkerRestart) check(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *publicationWorkerRestart) command(ctx context.Context, args ...string) *exec.Cmd {
	r.t.Helper()
	if expected := os.Getenv("PRESSPROUT_TEST_WORKER_CLI_SHA256"); args[0] == "worker" && expected != "" {
		digest := fixtureBinarySHA256(r.t, r.cli)
		if digest != expected {
			r.t.Fatal("staged worker CLI SHA-256 differs from the supplied release executable")
		}
		r.t.Logf("verified candidate worker CLI SHA-256 %s", digest)
	}
	return exec.CommandContext(ctx, r.cli, append(r.args, args...)...)
}

func (r *publicationWorkerRestart) run(args ...string) []byte {
	r.t.Helper()
	output, err := r.command(r.ctx, args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("fixture CLI %s: %v, %s", args[0], err, output)
	}
	return output
}

func (r *publicationWorkerRestart) poll(check func() (bool, error)) {
	r.t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready, err := check()
		r.check(err)
		if ready {
			return
		}
		select {
		case <-ticker.C:
		case <-r.ctx.Done():
			r.t.Fatal(r.ctx.Err())
		}
	}
}

func (r *publicationWorkerRestart) holdJournal() *sql.Tx {
	r.t.Helper()
	tx, err := r.db.BeginTx(r.ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	r.check(err)
	r.t.Cleanup(func() { _ = tx.Rollback() })
	if r.engine == storage.PostgreSQL {
		_, err = tx.ExecContext(r.ctx, "LOCK TABLE publication_event_journal IN ACCESS EXCLUSIVE MODE")
		r.check(err)
	} else {
		// InnoDB locks the site's index range, including the gap for its
		// next journal row. The event and delivery tables remain writable.
		rows, err := tx.QueryContext(r.ctx, "SELECT event_id FROM publication_event_journal WHERE site_id=? FOR UPDATE", r.id(r.site))
		r.check(err)
		r.check(rows.Close())
	}
	return tx
}

func (r *publicationWorkerRestart) id(value uuid.UUID) any {
	if r.engine == storage.PostgreSQL {
		return value.String()
	}
	return value[:]
}

func (r *publicationWorkerRestart) interruptAndResume(content uuid.UUID, changePermission func()) {
	r.t.Helper()
	workerArgs := []string{"worker", "--site-id", r.site.String(), "--once"}
	// Allow the worker to commit its lease but hold its attempt to write the
	// journal, so the test can prove where the process was interrupted.
	tx := r.holdJournal()
	var output bytes.Buffer
	child := r.command(r.ctx, workerArgs...)
	child.Stdout, child.Stderr = &output, &output
	r.check(child.Start())
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()

	var lease storage.OutboxDelivery
	r.poll(func() (bool, error) {
		schedule, err := r.store.PublicationSchedule(r.ctx, r.site, content)
		if err != nil || schedule.PublicationEventID == nil {
			return false, err
		}
		lease, err = r.store.OutboxDeliveryStatus(r.ctx, r.site, *schedule.PublicationEventID, storage.PublicationJournalConsumer)
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		return err == nil && lease.State == "leased", err
	})
	if lease.Attempts != 1 || lease.LeaseOwner == uuid.Nil || lease.LeaseToken == uuid.Nil {
		r.t.Fatalf("worker did not commit the expected first lease: state=%s attempts=%d", lease.State, lease.Attempts)
	}
	r.check(child.Process.Kill())
	if err := child.Wait(); err == nil {
		r.t.Fatalf("worker exited successfully before the planned interruption: %s", output.Bytes())
	}
	r.check(tx.Rollback())

	journal, err := r.store.PublicationJournal(r.ctx, r.site, 10)
	r.check(err)
	for _, entry := range journal {
		if entry.EventID == lease.EventID {
			r.t.Fatal("interrupted worker completed its journal write")
		}
	}
	persisted, err := r.store.OutboxDeliveryStatus(r.ctx, r.site, lease.EventID, storage.PublicationJournalConsumer)
	r.check(err)
	if persisted.State != "leased" || persisted.LeaseToken != lease.LeaseToken || persisted.Attempts != 1 {
		r.t.Fatalf("interrupted worker did not leave the committed lease: state=%s attempts=%d", persisted.State, persisted.Attempts)
	}
	r.t.Logf("interrupted worker after committed lease for publication %s, before its journal write", lease.EventID)
	changePermission()
	r.resumeWorker(lease.EventID)
	r.run(workerArgs...)
	r.verifyRecovery(content, lease.EventID)
}

func (r *publicationWorkerRestart) resumeWorker(event uuid.UUID) {
	r.t.Helper()
	// Start the replacement as production would. Its normal polling loop
	// waits for the stored lease to expire and the database to release locks.
	child := r.command(r.ctx, "worker", "--site-id", r.site.String())
	r.check(child.Start())
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	finished, recovered := false, false
	defer func() {
		if !finished {
			_ = child.Process.Kill()
			<-exited
		}
		if !recovered {
			r.logRestartState(event)
		}
	}()
	r.poll(func() (bool, error) {
		select {
		case err := <-exited:
			finished = true
			return false, fmt.Errorf("replacement worker exited before durable completion: %v", err)
		default:
		}
		for _, consumer := range []string{storage.PublicationJournalConsumer, resourcetools.Projection} {
			delivery, err := r.store.OutboxDeliveryStatus(r.ctx, r.site, event, consumer)
			if errors.Is(err, storage.ErrNotFound) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if delivery.State == "failed" {
				return false, fmt.Errorf("replacement worker exhausted %s after %d attempts", consumer, delivery.Attempts)
			}
			if delivery.State != "completed" {
				return false, nil
			}
		}
		return true, nil
	})
	r.check(child.Process.Signal(os.Interrupt))
	err := <-exited
	finished = true
	r.check(err)
	recovered = true
	r.t.Log("replacement worker completed the durable deliveries and stopped cleanly")
}

func (r *publicationWorkerRestart) logRestartState(event uuid.UUID) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), time.Second)
	defer cancel()
	for _, consumer := range []string{storage.PublicationJournalConsumer, resourcetools.Projection} {
		delivery, err := r.store.OutboxDeliveryStatus(ctx, r.site, event, consumer)
		if err == nil {
			r.t.Logf("%s after restart failure: state=%s attempts=%d available_at=%s",
				consumer, delivery.State, delivery.Attempts, delivery.AvailableAt.UTC().Format(time.RFC3339Nano))
		}
	}
	query := "SELECT CAST(UTC_TIMESTAMP(6) AS CHAR)"
	if r.engine == storage.PostgreSQL {
		query = "SELECT CAST(clock_timestamp() AT TIME ZONE 'UTC' AS text)"
	}
	var now string
	if err := r.db.QueryRowContext(ctx, query).Scan(&now); err == nil {
		r.t.Logf("database clock in UTC after restart failure: %s", now)
	}
}

func (r *publicationWorkerRestart) verifyRecovery(content, event uuid.UUID) {
	r.t.Helper()
	schedule, err := r.store.PublicationSchedule(r.ctx, r.site, content)
	r.check(err)
	if schedule.State != "completed" || schedule.PublicationEventID == nil || *schedule.PublicationEventID != event || schedule.Revision != 4 {
		r.t.Fatalf("worker restart changed the committed schedule: %+v", schedule)
	}
	for consumer, attempts := range map[string]int{storage.PublicationJournalConsumer: 2, resourcetools.Projection: 1} {
		delivery, err := r.store.OutboxDeliveryStatus(r.ctx, r.site, event, consumer)
		r.check(err)
		if delivery.State != "completed" || delivery.Attempts != attempts || delivery.LeaseToken != uuid.Nil {
			r.t.Fatalf("unexpected %s delivery after restart: state=%s attempts=%d expected_attempts=%d",
				consumer, delivery.State, delivery.Attempts, attempts)
		}
	}
	var eventCount, journalCount int
	const countJoins = `SELECT COUNT(*),COUNT(j.event_id) FROM outbox e
		LEFT JOIN publication_event_journal j ON e.site_id=j.site_id AND e.event_id=j.event_id`
	countQuery := countJoins + " WHERE e.site_id=? AND e.content_id=?"
	if r.engine == storage.PostgreSQL {
		countQuery = countJoins + " WHERE e.site_id=$1 AND e.content_id=$2"
	}
	countQuery += " AND e.event_name='content.published' AND e.revision=4"
	r.check(r.db.QueryRowContext(r.ctx, countQuery, r.id(r.site), r.id(content)).Scan(&eventCount, &journalCount))
	if eventCount != 1 || journalCount != 1 {
		r.t.Fatalf("expected one revision four event and one journal entry, got %d and %d", eventCount, journalCount)
	}
	var projection storage.ModuleProjection
	r.check(json.Unmarshal(r.run("module", "projection", "--site-id", r.site.String(), "--content-id", content.String(),
		"--consumer", resourcetools.Projection), &projection))
	if projection.Revision != 4 || projection.PublicationGeneration != 2 || projection.ContentID != content || !json.Valid(projection.Data) {
		r.t.Fatalf("restart did not materialize the revision four projection: %+v", projection)
	}
	r.t.Logf("publication %s retained one event and one journal row; journal recovered in two claims and projection completed in one", event)
}

func fixtureBinarySHA256(t *testing.T, path string) string {
	t.Helper()
	input, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, input); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(hash.Sum(nil))
}
