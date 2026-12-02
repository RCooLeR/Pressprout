package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
)

func TestPublicFieldSchemaVersionCeiling(t *testing.T) {
	for _, n := range []int{MaxPublicFieldSchemaVersions, MaxPublicFieldSchemaVersions + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			values := make([][]driver.Value, n)
			for i := range values {
				values[i] = []driver.Value{int64(i + 1)}
			}
			store := &Store{engine: PostgreSQL}
			store.db = sql.OpenDB(&hydrationConnector{query: func(_ string, args []driver.NamedValue) (driver.Rows, error) {
				if len(args) != 5 || args[4].Value != int64(MaxPublicFieldSchemaVersions+1) {
					t.Fatal("query did not request bounded lookahead")
				}
				return &publicationFixtureRows{hydrationRows: hydrationRows{values: values}, columns: 1}, nil
			}})
			defer store.db.Close()
			tx, err := store.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			versions, err := store.publicFieldSchemaVersions(context.Background(), tx, PublicContentQuery{SiteID: uuid.New(), HostID: uuid.New(), Locale: "en"}, uuid.New())
			if n > MaxPublicFieldSchemaVersions {
				if !errors.Is(err, ErrConflict) || versions != nil {
					t.Fatal("over-limit schema set did not fail closed")
				}
			} else if err != nil || len(versions) != n {
				t.Fatalf("allowed schema set: %d %v", len(versions), err)
			}
		})
	}
}
