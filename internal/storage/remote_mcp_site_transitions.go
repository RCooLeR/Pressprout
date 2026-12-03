package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"pressprout/internal/machineops"
	"time"
)

func (s *Store) approveRemoteMCPSite(ctx context.Context, a RemoteMCPApproval) (uuid.UUID, error) {
	if a.SiteID == uuid.Nil || a.PendingID == uuid.Nil || a.ActorID == uuid.Nil || a.ContentID != uuid.Nil || a.ContentVersion != 0 || a.DraftRevision != 0 || a.Scope != (EditorialMCPScope{}) || a.SessionDigest == [32]byte{} || a.BrowserDigest == [32]byte{} || a.Configuration == [32]byte{} || a.CodeDigest == [32]byte{} || a.Generation < 1 {
		return uuid.Nil, ErrInvalid
	}
	if _, err := machineops.New(a.Operations); err != nil {
		return uuid.Nil, ErrInvalid
	}
	id := uuid.New()
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		owner, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
			return err
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		if recovery.epoch != a.ExpectedEpoch {
			return ErrRestoreMaintenance
		}
		p, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=? FOR UPDATE"), s.id(a.SiteID), s.id(a.PendingID)))
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if subtle.ConstantTimeCompare(a.BrowserDigest[:], p.BrowserDigest[:]) != 1 || subtle.ConstantTimeCompare(a.Configuration[:], p.Configuration[:]) != 1 || a.Generation != p.Generation || !now.Before(p.ExpiresAt) || !now.Before(sessionExpiry) {
			return ErrNotFound
		}
		requested, err := s.readRemoteMCPOperations(ctx, tx, "remote_mcp_pending_operations", a.SiteID, p.ID)
		if err != nil {
			return err
		}
		if !remoteSiteScopesAllow(requested, p.RequestedScopes) {
			return ErrInvalid
		}
		selected, err := requested.Retain(a.Operations)
		if err != nil {
			return ErrForbidden
		}
		for _, entry := range selected.Entries() {
			if !selected.Has(entry.ID) || !AllowsPerCallOperation(owner, entry.ID) {
				return ErrForbidden
			}
		}
		if err := s.admitRemoteMCPGrant(ctx, tx, a.SiteID, now); err != nil {
			return err
		}
		if err := s.remoteMCPIdentityUnused(ctx, tx, a.SiteID, id, a.CodeDigest); err != nil {
			return err
		}
		expiry := minRemoteDeadline(now.Add(remoteMCPGrantLifetime), sessionExpiry)
		codeExpiry := minRemoteDeadline(now.Add(remoteMCPCodeLifetime), expiry)
		if !now.Before(codeExpiry) {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO remote_mcp_site_grants(site_id,grant_id,grant_format,config_digest,config_generation,actor_id,session_digest,restore_epoch,client_id,redirect_uri,resource_uri,challenge,requested_scopes,code_digest,code_expires_at,code_consumed,token_digest,approved_at,expires_at,revoked) VALUES(?,?,4,?,?,?,?,?,?,?,?,?,?,?,?,FALSE,NULL,?,?,FALSE)"), s.id(a.SiteID), s.id(id), a.Configuration[:], a.Generation, s.id(a.ActorID), a.SessionDigest[:], s.nullableID(a.ExpectedEpoch), p.ClientID, p.RedirectURI, p.Resource, p.Challenge, p.RequestedScopes, a.CodeDigest[:], codeExpiry, now, expiry)
		if err != nil {
			return err
		}
		if err := s.writeRemoteMCPOperations(ctx, tx, "remote_mcp_site_grant_operations", a.SiteID, id, selected); err != nil {
			return err
		}
		deleted, err := tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(a.SiteID), s.id(p.ID))
		if err != nil {
			return err
		}
		n, err := deleted.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrConflict
		}
		if err := s.provisionPoint("remote-mcp:site-approve-before-commit"); err != nil {
			return err
		}
		if !remoteMCPCurrentTime(s.now(), expiry, sessionExpiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}
func minRemoteDeadline(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (s *Store) exchangeRemoteMCPSite(ctx context.Context, in RemoteMCPExchange) (RemoteMCPExchangeResult, error) {
	var result RemoteMCPExchangeResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		shape, err := s.remoteMCPGrantShape(ctx, tx, in.SiteID, "code_digest", in.CodeDigest[:])
		if err != nil {
			return err
		}
		if shape != remoteMCPSiteGrantFormat {
			return ErrNotFound
		}
		var id, actor uuid.UUID
		var session []byte
		err = tx.QueryRowContext(ctx, s.bind("SELECT grant_id,actor_id,session_digest FROM remote_mcp_site_grants WHERE site_id=? AND code_digest=?"), s.id(in.SiteID), in.CodeDigest[:]).Scan(&id, &actor, &session)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return err
		}
		if len(session) != 32 {
			return ErrInvalid
		}
		var sessionDigest [32]byte
		copy(sessionDigest[:], session)
		owner, sessionExpiry, err := s.lockSessionGrant(ctx, tx, in.SiteID, actor, sessionDigest)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, in.SiteID, in.Generation, in.Configuration); err != nil {
			return err
		}
		shape, err = s.remoteMCPGrantShape(ctx, tx, in.SiteID, "code_digest", in.CodeDigest[:])
		if err != nil {
			return err
		}
		if shape != remoteMCPSiteGrantFormat {
			return ErrNotFound
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		var epoch uuid.NullUUID
		var configuration []byte
		var format int
		var client, redirect, resource, challenge, requested string
		var codeExpiry, expiry time.Time
		var consumed, revoked bool
		err = tx.QueryRowContext(ctx, s.bind("SELECT grant_format,restore_epoch,config_digest,client_id,redirect_uri,resource_uri,challenge,requested_scopes,code_expires_at,expires_at,code_consumed,revoked FROM remote_mcp_site_grants WHERE site_id=? AND grant_id=? AND actor_id=? AND session_digest=? AND code_digest=? AND config_generation=? FOR UPDATE"), s.id(in.SiteID), s.id(id), s.id(actor), sessionDigest[:], in.CodeDigest[:], in.Generation).Scan(&format, &epoch, &configuration, &client, &redirect, &resource, &challenge, &requested, &codeExpiry, &expiry, &consumed, &revoked)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now()
		if format != 4 || consumed || revoked || epoch.Valid && epoch.UUID == uuid.Nil || epoch.UUID != recovery.epoch || !sameRemoteMCPDigest(configuration, in.Configuration[:]) || client != in.ClientID || redirect != in.RedirectURI || resource != in.Resource || subtle.ConstantTimeCompare([]byte(challenge), []byte(in.Challenge)) != 1 || !now.Before(codeExpiry) || !now.Add(time.Second).Before(expiry) || !now.Before(sessionExpiry) {
			return ErrNotFound
		}
		operations, err := s.readRemoteMCPOperations(ctx, tx, "remote_mcp_site_grant_operations", in.SiteID, id)
		if err != nil {
			return err
		}
		if !remoteSiteScopesAllow(operations, requested) {
			return ErrInvalid
		}
		for _, entry := range operations.Entries() {
			if !operations.Has(entry.ID) || !AllowsPerCallOperation(owner, entry.ID) {
				return ErrNotFound
			}
		}
		if err := s.remoteMCPTokenUnused(ctx, tx, in.SiteID, in.TokenDigest); err != nil {
			return err
		}
		updated, err := tx.ExecContext(ctx, s.bind("UPDATE remote_mcp_site_grants SET code_consumed=TRUE,token_digest=? WHERE site_id=? AND grant_id=? AND code_consumed=FALSE"), in.TokenDigest[:], s.id(in.SiteID), s.id(id))
		if err != nil {
			return err
		}
		n, err := updated.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrConflict
		}
		result = RemoteMCPExchangeResult{ExpiresAt: expiry.UTC(), Operations: operations.Entries()}
		if err := s.provisionPoint("remote-mcp:site-exchange-before-commit"); err != nil {
			return err
		}
		if !remoteMCPCurrentTime(s.now(), expiry, sessionExpiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return RemoteMCPExchangeResult{}, err
	}
	return result, nil
}
func (s *Store) remoteMCPTokenUnused(ctx context.Context, tx *sql.Tx, site uuid.UUID, token [32]byte) error {
	for _, table := range []string{"remote_mcp_grants", "remote_mcp_site_grants"} {
		var exists bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM "+table+" WHERE site_id=? AND token_digest=?)"), s.id(site), token[:]).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrConflict
		}
	}
	return nil
}
