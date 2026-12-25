package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

type OperationConsentResult struct {
	Setting  ConsentSetting
	Policy   consent.Policy
	Conflict bool
	Release  OperationRelease
}

// WriteOperationConsent holds the issuing authority through the native CAS and policy snapshot.
func (s *Store) WriteOperationConsent(ctx context.Context, a OperationAuthority, expected int64, input ConsentSetting) (OperationConsentResult, error) {
	prepared, err := prepareConsentSetting(a.SiteID, expected, input)
	if err != nil {
		return OperationConsentResult{}, err
	}
	var result OperationConsentResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationConsentResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setConsentSettings")
		if err != nil {
			return err
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "setConsentSettings", access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		result.Setting, result.Policy, err = s.setConsentSettingTx(ctx, tx, a.SiteID, expected, prepared)
		if errors.Is(err, ErrConflict) {
			result.Conflict = true
			result.Setting, result.Policy, err = s.consentPolicyTx(ctx, tx, a.SiteID, true)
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
		if err = s.provisionPoint("consent-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationConsentResult{}, err
	}
	return result, nil
}
