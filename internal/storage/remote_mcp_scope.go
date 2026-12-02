package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

const remoteMCPLegacyGrantFormat = 1
const remoteMCPNativeGrantFormat = 2
const remoteMCPHistoryGrantFormat = 3

func remoteGrantFormat(scope EditorialMCPScope) int {
	if scope.ShareHistory {
		return remoteMCPHistoryGrantFormat
	}
	if scope.ShareFullRead {
		return remoteMCPNativeGrantFormat
	}
	return remoteMCPLegacyGrantFormat
}
func validRemoteGrantScope(format int, scope EditorialMCPScope) bool {
	if scope.ShareArtwork || (scope.ShareSave || scope.ShareHistory) && !scope.ShareFullRead {
		return false
	}
	if format == remoteMCPLegacyGrantFormat {
		return !scope.ShareFullRead && !scope.ShareSave && !scope.ShareHistory && (scope.ShareText || scope.ShareSEO || scope.ShareMedia)
	}
	return scope.ShareFullRead && (format == remoteMCPNativeGrantFormat && !scope.ShareHistory || format == remoteMCPHistoryGrantFormat && scope.ShareHistory)
}
func remoteScopeAllowsArticle(scope EditorialMCPScope, grant UserGrant, item editorialMCPArticle, id uuid.UUID) bool {
	if item.trashed || item.revision < 1 || !grant.Allows("content.read_draft", item.locale, id) {
		return false
	}
	return !(scope.ShareSave || scope.ShareText || scope.ShareSEO || scope.ShareMedia) || grant.Allows("content.edit", item.locale, id)
}

type RemoteMCPConsentPermissions struct {
	CanShareLegacy bool
	CanFullRead    bool
	CanSave        bool
	CanHistory     bool
}

// ReadRemoteMCPConsentPermissions is UI eligibility, never consent or a bearer.
// Approval separately pins the selected article and rechecks the live session.
func (s *Store) ReadRemoteMCPConsentPermissions(ctx context.Context, a EditorialAuthority, configuration [32]byte, generation int64) (RemoteMCPConsentPermissions, error) {
	if a.Kind != EditorialSession || !a.valid() {
		return RemoteMCPConsentPermissions{}, ErrEditorialCredentials
	}
	var out RemoteMCPConsentPermissions
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, generation, configuration); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		read := grant.Allows("content.read_draft", grant.Locale, grant.ObjectID)
		edit := grant.Allows("content.edit", grant.Locale, grant.ObjectID)
		out = RemoteMCPConsentPermissions{CanFullRead: read, CanHistory: read, CanSave: read && edit, CanShareLegacy: read && edit}
		return nil
	})
	if err != nil {
		return RemoteMCPConsentPermissions{}, err
	}
	return out, nil
}

func remoteMCPCurrentTime(now, expiry, sessionExpiry time.Time) bool {
	return now.Before(expiry) && now.Before(sessionExpiry)
}
