package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTrashRestartsWhenFirstScheduleAppears(t *testing.T) {
	site, item, typ, group, actor, schedule := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Unix(1_000_000_000, 0).UTC()
	currentTransaction := 0
	scheduleReads := 0
	canceled := false
	rows := func(columns int, data ...driver.Value) driver.Rows {
		result := &publicationFixtureRows{columns: columns}
		if len(data) != 0 {
			result.values = [][]driver.Value{data}
		}
		return result
	}
	s := &Store{engine: PostgreSQL, now: func() time.Time { return now }, newID: uuid.NewV7}
	s.db = sql.OpenDB(&hydrationConnector{
		begin: func(opts driver.TxOptions) {
			currentTransaction++
			if opts.Isolation != driver.IsolationLevel(sql.LevelReadCommitted) {
				t.Errorf("trash needs READ COMMITTED, got %+v", opts)
			}
		},
		query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
			switch {
			case strings.Contains(query, "FROM publication_schedules") && strings.HasSuffix(query, "FOR UPDATE"):
				scheduleReads++
				if currentTransaction == 1 {
					return rows(22), nil
				}
				return rows(22, schedule.String(), site.String(), item.String(), actor.String(), contractHost.String(), "en",
					int64(1), "/en/race", "public", now, "UTC", int64(1), "pending", "", int64(0),
					"publish", int64(0), int64(0), nil, nil, nil, false), nil
			case strings.HasPrefix(query, "SELECT type_id FROM content_items"):
				return rows(1, typ.String()), nil
			case strings.Contains(query, "FROM content_types"):
				return rows(3, "article", int64(1), "fixture"), nil
			case strings.HasPrefix(query, "SELECT translation_group_id"):
				return rows(9, group.String(), contractHost.String(), actor.String(), "en", int64(1), int64(0), int64(1), false, nil), nil
			case strings.HasPrefix(query, "SELECT 1 FROM publication_schedules"):
				if currentTransaction != 1 {
					t.Error("retry did not claim the first schedule")
				}
				return rows(1, int64(1)), nil
			case strings.HasPrefix(query, "SELECT revision FROM published_items"):
				return rows(1), nil
			case strings.Contains(query, "FROM content_items i"):
				return rows(14, item.String(), typ.String(), contractHost.String(), actor.String(), "en", int64(2), int64(1), int64(1), true, nil, nil, nil, nil, int64(0)), nil
			case strings.Contains(query, "FROM routes"):
				return rows(1, false), nil
			default:
				t.Fatalf("unexpected trash query %s", query)
				return nil, nil
			}
		},
		exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
			if currentTransaction != 2 {
				t.Fatal("initial lock-order retry attempted to mutate state")
			}
			if strings.HasPrefix(query, "UPDATE publication_schedules") {
				canceled = len(args) == 12 && args[0].Value == int64(2) && args[1].Value == "canceled" && args[4].Value == "publish"
			}
			return driver.RowsAffected(1), nil
		},
	})
	defer s.db.Close()
	result, err := s.Trash(context.Background(), PublicationChange{SiteID: site, ContentID: item, ActorID: actor, ExpectedVersion: 1})
	if err != nil || !result.Trashed || result.Version != 2 || currentTransaction != 2 || scheduleReads != 2 || !canceled {
		t.Fatalf("trash retry did not re-lock and cancel the new schedule: %+v %v, tx=%d reads=%d canceled=%t",
			result, err, currentTransaction, scheduleReads, canceled)
	}
}
