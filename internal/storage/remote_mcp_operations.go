package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"pressprout/internal/machineops"
	"strings"
	"time"
)

const remoteMCPSiteGrantFormat = 4

type remoteMCPSiteGrant struct {
	id, actor, epoch                                 uuid.UUID
	session                                          [32]byte
	operations                                       machineops.Set
	requested, resource, client, redirect, challenge string
	expires                                          time.Time
}
type remoteMCPSiteProof struct{ grant remoteMCPSiteGrant }

func (s *Store) LookupRemoteMCPOperation(ctx context.Context, a RemoteMCPAuthority, operation string) (OperationAuthority, error) {
	set, err := s.RemoteMCPSitePermissions(ctx, a)
	if err != nil {
		return OperationAuthority{}, remoteMCPEditorialError(err)
	}
	if !set.Has(operation) {
		return OperationAuthority{}, ErrEditorialCredentials
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		return OperationAuthority{}, err
	}
	return OperationAuthority{Kind: EditorialOAuth, SiteID: a.SiteID, ExpectedEpoch: epoch, Operation: operation, OAuth: a}, nil
}

// Select a shape only when exactly one row matches across both grant tables.
// Site is part of every identity; equal UUIDs in different sites do not alias.
func (s *Store) remoteMCPGrantShape(ctx context.Context, q revisionReader, site uuid.UUID, column string, value any) (int, error) {
	if column != "grant_id" && column != "code_digest" && column != "token_digest" {
		return 0, ErrInvalid
	}
	rows, err := q.QueryContext(ctx, s.bind("SELECT 1 FROM remote_mcp_grants WHERE site_id=? AND "+column+"=? UNION ALL SELECT 4 FROM remote_mcp_site_grants WHERE site_id=? AND "+column+"=? LIMIT 2"), s.id(site), value, s.id(site), value)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	shape, count := 0, 0
	for rows.Next() {
		count++
		if err := rows.Scan(&shape); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if count != 1 {
		return 0, ErrNotFound
	}
	return shape, nil
}

func (s *Store) readRemoteMCPOperations(ctx context.Context, q revisionReader, table string, site, id uuid.UUID) (machineops.Set, error) {
	column := ""
	switch table {
	case "remote_mcp_pending_operations":
		column = "pending_id"
	case "remote_mcp_site_grant_operations":
		column = "grant_id"
	default:
		return machineops.Set{}, ErrInvalid
	}
	rows, err := q.QueryContext(ctx, s.bind("SELECT operation_id,semantic_version FROM "+table+" WHERE site_id=? AND "+column+"=? ORDER BY operation_id LIMIT ?"), s.id(site), s.id(id), machineops.MaxOperations+1)
	if err != nil {
		return machineops.Set{}, err
	}
	defer rows.Close()
	entries := []machineops.Entry{}
	for rows.Next() {
		var entry machineops.Entry
		if err := rows.Scan(&entry.ID, &entry.SemanticVersion); err != nil {
			return machineops.Set{}, err
		}
		entries = append(entries, entry)
		if len(entries) > machineops.MaxOperations {
			return machineops.Set{}, ErrInvalid
		}
	}
	if err := rows.Err(); err != nil {
		return machineops.Set{}, err
	}
	set, err := machineops.FromEntries(entries)
	if err != nil {
		return machineops.Set{}, ErrInvalid
	}
	for _, entry := range entries {
		definition, ok := machineops.Lookup(entry.ID)
		if !ok || definition.BindingKind != "per_call" {
			return machineops.Set{}, ErrInvalid
		}
	}
	return set, nil
}
func (s *Store) writeRemoteMCPOperations(ctx context.Context, tx *sql.Tx, table string, site, id uuid.UUID, set machineops.Set) error {
	column := ""
	switch table {
	case "remote_mcp_pending_operations":
		column = "pending_id"
	case "remote_mcp_site_grant_operations":
		column = "grant_id"
	default:
		return ErrInvalid
	}
	if set.Empty() {
		return ErrInvalid
	}
	for _, entry := range set.Entries() {
		if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO "+table+"(site_id,"+column+",operation_id,semantic_version) VALUES(?,?,?,?)"), s.id(site), s.id(id), entry.ID, entry.SemanticVersion); err != nil {
			return err
		}
	}
	return nil
}

func remoteSiteScopesAllow(set machineops.Set, requested string) bool {
	effects := map[string]bool{}
	for _, scope := range strings.Split(requested, " ") {
		var effect string
		switch scope {
		case "admin:read":
			effect = "read"
		case "admin:write":
			effect = "write"
		case "admin:transfer":
			effect = "transfer"
		default:
			return false
		}
		if effects[effect] {
			return false
		}
		effects[effect] = true
	}
	if set.Empty() {
		return false
	}
	for _, entry := range set.Entries() {
		definition, ok := machineops.Lookup(entry.ID)
		if !ok || definition.BindingKind != "per_call" || !effects[definition.Effect] {
			return false
		}
	}
	return true
}

// Admission serializes both tables together; moving a grant to another shape
// cannot double the quota or skip bounded expired-row reclamation.
func (s *Store) admitRemoteMCPGrant(ctx context.Context, tx *sql.Tx, site uuid.UUID, now time.Time) error {
	if err := s.verifyRemoteMCPCrossShapes(ctx, tx, &site); err != nil {
		return err
	}
	for _, table := range []string{"remote_mcp_grants", "remote_mcp_site_grants"} {
		rows, err := tx.QueryContext(ctx, s.bind("SELECT grant_id FROM "+table+" WHERE site_id=? AND expires_at<=? ORDER BY expires_at,grant_id LIMIT 32"), s.id(site), now)
		if err != nil {
			return err
		}
		ids := []uuid.UUID{}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=? AND grant_id=? AND expires_at<=?"), s.id(site), s.id(id), now); err != nil {
				return err
			}
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind("SELECT (SELECT COUNT(*) FROM remote_mcp_grants WHERE site_id=?)+(SELECT COUNT(*) FROM remote_mcp_site_grants WHERE site_id=?)"), s.id(site), s.id(site)).Scan(&count); err != nil {
		return err
	}
	if count >= remoteMCPGrantLimit {
		return ErrConflict
	}
	return nil
}
func (s *Store) remoteMCPIdentityUnused(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, code [32]byte) error {
	for _, table := range []string{"remote_mcp_grants", "remote_mcp_site_grants"} {
		var used bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM "+table+" WHERE site_id=? AND (grant_id=? OR code_digest=?))"), s.id(site), s.id(id), code[:]).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrConflict
		}
	}
	return nil
}

func (s *Store) lockRemoteMCPSiteState(ctx context.Context, tx *sql.Tx, a RemoteMCPAuthority) (UserGrant, time.Time, remoteMCPSiteGrant, error) {
	if !a.valid() {
		return UserGrant{}, time.Time{}, remoteMCPSiteGrant{}, ErrNotFound
	}
	shape, err := s.remoteMCPGrantShape(ctx, tx, a.SiteID, "token_digest", a.TokenDigest[:])
	if err != nil || shape != remoteMCPSiteGrantFormat {
		if err == nil {
			err = ErrNotFound
		}
		return UserGrant{}, time.Time{}, remoteMCPSiteGrant{}, err
	}
	var g remoteMCPSiteGrant
	var session []byte
	err = tx.QueryRowContext(ctx, s.bind("SELECT grant_id,actor_id,session_digest FROM remote_mcp_site_grants WHERE site_id=? AND token_digest=?"), s.id(a.SiteID), a.TokenDigest[:]).Scan(&g.id, &g.actor, &session)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	if len(session) != 32 {
		return UserGrant{}, time.Time{}, g, ErrInvalid
	}
	copy(g.session[:], session)
	grant, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, g.actor, g.session)
	if err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	shape, err = s.remoteMCPGrantShape(ctx, tx, a.SiteID, "token_digest", a.TokenDigest[:])
	if err != nil || shape != remoteMCPSiteGrantFormat {
		if err == nil {
			err = ErrNotFound
		}
		return UserGrant{}, time.Time{}, g, err
	}
	var epoch uuid.NullUUID
	var revoked bool
	var format int
	err = tx.QueryRowContext(ctx, s.bind("SELECT grant_format,restore_epoch,expires_at,resource_uri,revoked,client_id,redirect_uri,challenge,requested_scopes FROM remote_mcp_site_grants WHERE site_id=? AND grant_id=? AND actor_id=? AND session_digest=? AND token_digest=? AND config_digest=? AND config_generation=? AND code_consumed=TRUE"), s.id(a.SiteID), s.id(g.id), s.id(g.actor), g.session[:], a.TokenDigest[:], a.Configuration[:], a.Generation).Scan(&format, &epoch, &g.expires, &g.resource, &revoked, &g.client, &g.redirect, &g.challenge, &g.requested)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	g.epoch = epoch.UUID
	g.expires = g.expires.UTC()
	if format != remoteMCPSiteGrantFormat || epoch.Valid && epoch.UUID == uuid.Nil || revoked || g.resource != a.Resource || !remoteMCPCurrentTime(s.now(), g.expires, sessionExpiry) {
		return UserGrant{}, time.Time{}, g, ErrNotFound
	}
	g.operations, err = s.readRemoteMCPOperations(ctx, tx, "remote_mcp_site_grant_operations", a.SiteID, g.id)
	if err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	if !remoteSiteScopesAllow(g.operations, g.requested) {
		return UserGrant{}, time.Time{}, g, ErrInvalid
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return UserGrant{}, time.Time{}, g, err
	}
	if recovery.epoch != g.epoch {
		return UserGrant{}, time.Time{}, g, ErrRestoreMaintenance
	}
	return grant, sessionExpiry, g, nil
}

func (s *Store) RemoteMCPSitePermissions(ctx context.Context, a RemoteMCPAuthority) (machineops.Set, error) {
	var result machineops.Set
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, g, err := s.lockRemoteMCPSiteState(ctx, tx, a)
		if err != nil {
			return err
		}
		entries := []machineops.Entry{}
		for _, entry := range g.operations.Entries() {
			if g.operations.Has(entry.ID) && AllowsPerCallOperation(grant, entry.ID) {
				entries = append(entries, entry)
			}
		}
		result, err = machineops.FromEntries(entries)
		if err != nil {
			return ErrNotFound
		}
		if !remoteMCPCurrentTime(s.now(), g.expires, expiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return machineops.Set{}, err
	}
	return result, nil
}

func sameRemoteMCPDigest(a, b []byte) bool {
	return len(a) == 32 && len(b) == 32 && subtle.ConstantTimeCompare(a, b) == 1
}

func (s *Store) verifyRemoteMCPCrossShapes(ctx context.Context, q revisionReader, site *uuid.UUID) error {
	parts := []string{}
	args := []any{}
	for _, column := range []string{"grant_id", "code_digest", "token_digest"} {
		part := "EXISTS(SELECT 1 FROM remote_mcp_grants a JOIN remote_mcp_site_grants b ON b.site_id=a.site_id AND b." + column + "=a." + column + " WHERE a." + column + " IS NOT NULL"
		if site != nil {
			part += " AND a.site_id=?"
			args = append(args, s.id(*site))
		}
		parts = append(parts, part+")")
	}
	var ambiguous bool
	if err := q.QueryRowContext(ctx, s.bind("SELECT "+strings.Join(parts, " OR ")), args...).Scan(&ambiguous); err != nil {
		return err
	}
	if ambiguous {
		return ErrInvalid
	}
	return nil
}

type RemoteMCPSiteConsentOperations struct {
	Requested []machineops.Entry
	Eligible  []machineops.Entry
}

func (s *Store) ReadRemoteMCPSiteConsentOperations(ctx context.Context, a EditorialAuthority, p RemoteMCPPending) (RemoteMCPSiteConsentOperations, error) {
	if a.Kind != EditorialSession || !a.valid() || p.SiteID != a.SiteID {
		return RemoteMCPSiteConsentOperations{}, ErrEditorialCredentials
	}
	var result RemoteMCPSiteConsentOperations
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		owner, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, p.Generation, p.Configuration); err != nil {
			return err
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		if recovery.epoch != a.ExpectedEpoch {
			return ErrRestoreMaintenance
		}
		current, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(a.SiteID), s.id(p.ID)))
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(current.BrowserDigest[:], p.BrowserDigest[:]) != 1 || current.Configuration != p.Configuration || current.Generation != p.Generation || !s.now().Before(current.ExpiresAt) {
			return ErrNotFound
		}
		set, err := s.readRemoteMCPOperations(ctx, tx, "remote_mcp_pending_operations", a.SiteID, p.ID)
		if err != nil {
			return err
		}
		if !remoteSiteScopesAllow(set, current.RequestedScopes) {
			return ErrInvalid
		}
		result = RemoteMCPSiteConsentOperations{Requested: set.Entries(), Eligible: []machineops.Entry{}}
		for _, entry := range set.Entries() {
			if set.Has(entry.ID) && AllowsPerCallOperation(owner, entry.ID) {
				result.Eligible = append(result.Eligible, entry)
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return RemoteMCPSiteConsentOperations{}, err
	}
	return result, nil
}
