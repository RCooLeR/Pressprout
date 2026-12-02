package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrPersonalKeyUnavailable = errors.New("personal integration key storage is unavailable")

// Driver details can include a failing row's secret digest. Public personal-key
// boundaries retain only domain errors or a safe database code, never row data.
func personalKeyError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrEditorialCredentials, ErrRestoreMaintenance, ErrMediaReferenceUnavailable, ErrArticleReferenceUnavailable, ErrInvalid, ErrForbidden, ErrNotFound, ErrConflict, ErrPersonalKeyQuota, ErrPersonalKeyExpired, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && len(pg.Code) == 5 {
		safe := true
		for _, c := range pg.Code {
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z') {
				safe = false
			}
		}
		if safe {
			return fmt.Errorf("%w (SQLSTATE %s)", ErrPersonalKeyUnavailable, pg.Code)
		}
	}
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		return fmt.Errorf("%w (database code %d)", ErrPersonalKeyUnavailable, my.Number)
	}
	return ErrPersonalKeyUnavailable
}
