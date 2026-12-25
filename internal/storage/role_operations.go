package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type OperationRoleWriteResult struct {
	Role      RoleDefinition
	SignedOut int64
	Release   OperationRelease
}

// WriteOperationRole uses the native role transaction under the current exact
// operation grant. The access-generation lock precedes credential and grant locks.
func (s *Store) WriteOperationRole(ctx context.Context, a OperationAuthority, operation, id, label string, capabilities []string, expected int64) (OperationRoleWriteResult, error) {
	var result OperationRoleWriteResult
	var release OperationRelease
	var expiry time.Time
	authorize := func(tx *sql.Tx) (uuid.UUID, UserGrant, error) {
		if err := s.lockManagedAccessGeneration(ctx, tx, a.SiteID); err != nil {
			return uuid.Nil, UserGrant{}, err
		}
		grant, deadline, key, oauth, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return uuid.Nil, UserGrant{}, err
		}
		expiry = deadline
		release = OperationRelease{store: s, authority: a, operation: operation, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		actor := a.ActorID
		if oauth.grant.id != uuid.Nil {
			actor = oauth.grant.actor
		}
		return actor, grant, nil
	}
	run := func(apply func(*sql.Tx) error) error {
		return s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
			release = OperationRelease{}
			if err := apply(tx); err != nil {
				return err
			}
			changed := true
			if operation == "updateManagedUserRole" {
				var version int64
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_roles WHERE site_id=? AND role_id=?`), s.id(a.SiteID), id).Scan(&version); err != nil {
					return err
				}
				changed = version != expected
			}
			release.committed = changed
			if changed {
				if err := s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
					return err
				}
			} else {
				if err := s.siteOperationEvent(ctx, tx, release, "operation_prepared", "prepared"); err != nil {
					return err
				}
			}
			if err := s.provisionPoint("role-operation:before-commit"); err != nil {
				return err
			}
			if !s.now().Before(expiry) {
				return ErrEditorialCredentials
			}
			return nil
		})
	}
	var err error
	switch operation {
	case "createManagedUserRole":
		result.Role, err = s.createManagedSiteRole(ctx, a.SiteID, id, label, capabilities, run, authorize)
	case "updateManagedUserRole":
		result.Role, result.SignedOut, err = s.updateManagedSiteRole(ctx, a.SiteID, id, label, capabilities, expected, run, authorize)
	case "deleteManagedUserRole":
		err = s.deleteManagedSiteRole(ctx, a.SiteID, id, expected, run, authorize)
	default:
		return OperationRoleWriteResult{}, ErrInvalid
	}
	if err != nil {
		if errors.Is(err, ErrWriteOutcomeUnknown) {
			return OperationRoleWriteResult{}, err
		}
		if release.store == s {
			if fence := s.checkRoleWriteRelease(ctx, release); fence != nil {
				return OperationRoleWriteResult{}, fence
			}
		}
		return OperationRoleWriteResult{}, err
	}
	if release.committed {
		if err = s.provisionPoint("role-operation:committed"); err != nil {
			return OperationRoleWriteResult{}, fmt.Errorf("%w: %w", ErrWriteOutcomeUnknown, err)
		}
	}
	result.Release = release
	return result, nil
}

// checkRoleWriteRelease compares the exact authority after a rollback without
// writing a release event for a transaction that did not commit.
func (s *Store) checkRoleWriteRelease(ctx context.Context, release OperationRelease) error {
	if release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, release.authority, release.operation)
		if err != nil {
			return err
		}
		if !grant.Access().Equal(release.access) || key != release.key || oauth != release.oauth || !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
