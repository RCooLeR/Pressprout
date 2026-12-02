package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestPersonalKeyErrorsNeverExposeDriverRows(t *testing.T) {
	marker := "synthetic-sensitive-row-detail"
	for _, err := range []error{errors.New(marker), &pgconn.PgError{Code: "23514", Message: marker, Detail: marker}, &mysql.MySQLError{Number: 3819, Message: marker}} {
		safe := personalKeyError(err)
		if !errors.Is(safe, ErrPersonalKeyUnavailable) || strings.Contains(safe.Error(), marker) {
			t.Fatal("driver detail escaped safe key boundary")
		}
	}
	if !errors.Is(personalKeyError(ErrConflict), ErrConflict) {
		t.Fatal("native conflict identity lost")
	}
}
