package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

type OperationMeasurementResult struct {
	Setting  MeasurementSetting
	Conflict bool
	Release  OperationRelease
}

// WriteOperationMeasurement shares the native CAS and consent-policy transaction.
// It never retries an unacknowledged commit.
func (s *Store) WriteOperationMeasurement(ctx context.Context, a OperationAuthority, expected int64, enabled bool, id string) (OperationMeasurementResult, error) {
	if !validMeasurementChange(a.SiteID, expected, enabled, id) {
		return OperationMeasurementResult{}, ErrInvalid
	}
	var result OperationMeasurementResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationMeasurementResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setMeasurementSettings")
		if err != nil {
			return err
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "setMeasurementSettings", access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		result.Setting, err = s.setMeasurementSettingTx(ctx, tx, a.SiteID, expected, enabled, id)
		if errors.Is(err, ErrConflict) {
			result.Conflict = true
			result.Setting, err = s.measurementSetting(ctx, tx, a.SiteID)
		}
		if err != nil {
			return err
		}
		if !result.Conflict {
			result.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err = s.provisionPoint("measurement-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationMeasurementResult{}, err
	}
	return result, nil
}
