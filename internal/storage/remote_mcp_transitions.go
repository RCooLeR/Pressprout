package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"pressprout/internal/machineops"
)

const (
	remoteMCPPendingLimit    = 1000
	remoteMCPGrantLimit      = 1000
	remoteMCPPendingLifetime = 5 * time.Minute
	remoteMCPCodeLifetime    = time.Minute
	remoteMCPGrantLifetime   = 15 * time.Minute
)

// RemoteMCPPending contains validated protocol data, never a user identity or bearer.
type RemoteMCPPending struct {
	Kind                                                        string
	RequestedOperations                                         []machineops.Entry
	Generation                                                  int64
	SiteID, ID                                                  uuid.UUID
	Configuration, BrowserDigest                                [32]byte
	ClientID, RedirectURI, Resource, Challenge, RequestedScopes string
	State                                                       *string
	CreatedAt, ExpiresAt                                        time.Time
}

// RemoteMCPApproval is constructed only from a live Desk session and explicit article selection.
type RemoteMCPApproval struct {
	Operations                                              []string
	ExpectedEpoch                                           uuid.UUID
	Generation                                              int64
	SiteID, PendingID, ActorID, ContentID                   uuid.UUID
	SessionDigest, BrowserDigest, Configuration, CodeDigest [32]byte
	ContentVersion, DraftRevision                           int64
	Scope                                                   EditorialMCPScope
}
type RemoteMCPExchange struct {
	Generation                                 int64
	SiteID                                     uuid.UUID
	Configuration, CodeDigest, TokenDigest     [32]byte
	ClientID, RedirectURI, Resource, Challenge string
}

func validRemotePending(p RemoteMCPPending) bool {
	if !utf8.ValidString(p.ClientID) || !utf8.ValidString(p.RedirectURI) || !utf8.ValidString(p.Resource) || !utf8.ValidString(p.RequestedScopes) {
		return false
	}
	for _, value := range []string{p.ClientID, p.RedirectURI, p.Resource} {
		for _, c := range value {
			if c < 0x21 || c > 0x7e {
				return false
			}
		}
	}
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(p.Challenge)
	if err != nil || len(challenge) != 32 || base64.RawURLEncoding.EncodeToString(challenge) != p.Challenge {
		return false
	}
	if p.State != nil {
		for _, c := range *p.State {
			if c < 0x20 || c > 0x7e {
				return false
			}
		}
	}
	scopes := map[string]bool{}
	siteRequest := strings.HasPrefix(p.RequestedScopes, "admin:")
	if siteRequest {
		if _, err := machineops.Requested(p.RequestedScopes); err != nil {
			return false
		}
	}
	for _, scope := range strings.Split(p.RequestedScopes, " ") {
		if siteRequest {
			continue
		}
		if (scope != "article:text" && scope != "article:seo" && scope != "article:media" && scope != "article:full-read" && scope != "article:save" && scope != "article:history") || scopes[scope] {
			return false
		}
		scopes[scope] = true
	}
	if (scopes["article:save"] || scopes["article:history"]) && !scopes["article:full-read"] {
		return false
	}
	return p.SiteID != uuid.Nil && p.ID != uuid.Nil && p.Configuration != ([32]byte{}) && p.Generation > 0 && p.BrowserDigest != ([32]byte{}) && len(p.ClientID) > 0 && len(p.ClientID) <= 128 && len(p.RedirectURI) > 0 && len(p.RedirectURI) <= 1024 && len(p.Resource) > 0 && len(p.Resource) <= 1024 && len(p.Challenge) == 43 && len(p.RequestedScopes) > 0 && len(p.RequestedScopes) <= 512 && (p.State == nil || len(*p.State) <= 512)
}
func (s *Store) lockRemoteMCPAdmission(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	if err := s.readyForRemoteMCPTx(ctx, tx); err != nil {
		return err
	}
	q := "INSERT INTO remote_mcp_admission(site_id,generation,enabled,config_digest) VALUES (?,0,FALSE,NULL)"
	if s.engine == PostgreSQL {
		q += " ON CONFLICT(site_id) DO NOTHING"
	} else {
		q += " ON DUPLICATE KEY UPDATE site_id=site_id"
	}
	if _, err := tx.ExecContext(ctx, s.bind(q), s.id(site)); err != nil {
		return err
	}
	var existing uuid.UUID
	return tx.QueryRowContext(ctx, s.bind("SELECT site_id FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site)).Scan(&existing)
}
func (s *Store) CreateRemoteMCPPending(ctx context.Context, p RemoteMCPPending) (RemoteMCPPending, error) {
	if !validRemotePending(p) {
		return RemoteMCPPending{}, ErrInvalid
	}
	var out RemoteMCPPending
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireRemoteMCPConfig(ctx, tx, p.SiteID, p.Generation, p.Configuration); err != nil {
			return err
		}
		// Reclaim expired public requests even when the background worker is offline.
		rows, err := tx.QueryContext(ctx, s.bind("SELECT pending_id FROM remote_mcp_pending WHERE site_id=? AND expires_at<=? ORDER BY expires_at,pending_id LIMIT 32"), s.id(p.SiteID), s.now().UTC())
		if err != nil {
			return err
		}
		var expired []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			expired = append(expired, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, id := range expired {
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_pending WHERE site_id=? AND pending_id=? AND expires_at<=?"), s.id(p.SiteID), s.id(id), s.now().UTC()); err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM remote_mcp_pending WHERE site_id=?"), s.id(p.SiteID)).Scan(&count); err != nil {
			return err
		}
		if count >= remoteMCPPendingLimit {
			return ErrConflict
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		p.CreatedAt, p.ExpiresAt = now, now.Add(remoteMCPPendingLifetime)
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO remote_mcp_pending(site_id,pending_id,config_digest,config_generation,browser_digest,client_id,redirect_uri,resource_uri,challenge,requested_scopes,client_state,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(p.SiteID), s.id(p.ID), p.Configuration[:], p.Generation, p.BrowserDigest[:], p.ClientID, p.RedirectURI, p.Resource, p.Challenge, p.RequestedScopes, p.State, p.CreatedAt, p.ExpiresAt)
		if err == nil && strings.HasPrefix(p.RequestedScopes, "admin:") {
			requested, setErr := machineops.Requested(p.RequestedScopes)
			if setErr != nil {
				return ErrInvalid
			}
			if err := s.writeRemoteMCPOperations(ctx, tx, "remote_mcp_pending_operations", p.SiteID, p.ID, requested); err != nil {
				return err
			}
			p.Kind = "site_operations"
			p.RequestedOperations = requested.Entries()
		}
		if err == nil {
			out = p
		}
		return err
	})
	return out, err
}
func scanRemotePending(row *sql.Row) (RemoteMCPPending, error) {
	var p RemoteMCPPending
	var configuration, browser []byte
	var state sql.NullString
	err := row.Scan(&p.SiteID, &p.ID, &configuration, &p.Generation, &browser, &p.ClientID, &p.RedirectURI, &p.Resource, &p.Challenge, &p.RequestedScopes, &state, &p.CreatedAt, &p.ExpiresAt)
	if err != nil {
		return p, err
	}
	if len(configuration) != 32 || len(browser) != 32 {
		return p, ErrInvalid
	}
	copy(p.Configuration[:], configuration)
	copy(p.BrowserDigest[:], browser)
	if state.Valid {
		p.State = &state.String
	}
	if !validRemotePending(p) {
		return p, ErrInvalid
	}
	return p, nil
}

const remotePendingColumns = `site_id,pending_id,config_digest,config_generation,browser_digest,client_id,redirect_uri,resource_uri,challenge,requested_scopes,client_state,created_at,expires_at`

func (s *Store) ReadRemoteMCPPending(ctx context.Context, site, id uuid.UUID, browser, config [32]byte, generation int64) (RemoteMCPPending, error) {
	var out RemoteMCPPending
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireRemoteMCPConfig(ctx, tx, site, generation, config); err != nil {
			return err
		}
		p, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(site), s.id(id)))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if browser == ([32]byte{}) || subtle.ConstantTimeCompare(browser[:], p.BrowserDigest[:]) != 1 || subtle.ConstantTimeCompare(config[:], p.Configuration[:]) != 1 || generation != p.Generation || !s.now().Before(p.ExpiresAt) {
			return ErrNotFound
		}
		if strings.HasPrefix(p.RequestedScopes, "admin:") {
			requested, err := s.readRemoteMCPOperations(ctx, tx, "remote_mcp_pending_operations", site, id)
			if err != nil {
				return err
			}
			if !remoteSiteScopesAllow(requested, p.RequestedScopes) {
				return ErrInvalid
			}
			p.Kind = "site_operations"
			p.RequestedOperations = requested.Entries()
		}
		out = p
		return nil
	})
	return out, err
}
func (s *Store) DenyRemoteMCPPending(ctx context.Context, site, id uuid.UUID, browser, config [32]byte, generation int64) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireRemoteMCPConfig(ctx, tx, site, generation, config); err != nil {
			return err
		}
		p, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=? FOR UPDATE"), s.id(site), s.id(id)))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if browser == ([32]byte{}) || subtle.ConstantTimeCompare(browser[:], p.BrowserDigest[:]) != 1 || subtle.ConstantTimeCompare(config[:], p.Configuration[:]) != 1 || generation != p.Generation || !s.now().Before(p.ExpiresAt) {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(site), s.id(id))
		return err
	})
}
func remoteScopeAllowed(scope EditorialMCPScope, requested string) bool {
	if scope.ShareArtwork || (scope.ShareSave || scope.ShareHistory) && !scope.ShareFullRead || (!scope.ShareText && !scope.ShareSEO && !scope.ShareMedia && !scope.ShareFullRead) {
		return false
	}
	fields := map[string]bool{}
	for _, field := range strings.Split(requested, " ") {
		fields[field] = true
	}
	return (!scope.ShareText || fields["article:text"]) && (!scope.ShareSEO || fields["article:seo"]) && (!scope.ShareMedia || fields["article:media"]) && (!scope.ShareFullRead || fields["article:full-read"]) && (!scope.ShareSave || fields["article:save"]) && (!scope.ShareHistory || fields["article:history"])
}

// ApproveRemoteMCP atomically consumes a browser-bound request and pins one saved article.
func (s *Store) ApproveRemoteMCP(ctx context.Context, a RemoteMCPApproval) (uuid.UUID, error) {
	if len(a.Operations) > 0 {
		return s.approveRemoteMCPSite(ctx, a)
	}
	if a.SiteID == uuid.Nil || a.PendingID == uuid.Nil || a.ActorID == uuid.Nil || a.ContentID == uuid.Nil || a.SessionDigest == ([32]byte{}) || a.BrowserDigest == ([32]byte{}) || a.Configuration == ([32]byte{}) || a.CodeDigest == ([32]byte{}) || a.Generation < 1 || a.ContentVersion < 1 || a.DraftRevision < 1 {
		return uuid.Nil, ErrInvalid
	}
	id := uuid.New()
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
			return err
		}
		article, err := s.lockEditorialMCPArticle(ctx, tx, EditorialMCPBinding{SiteID: a.SiteID, ActorID: a.ActorID, ContentID: a.ContentID, SessionDigest: a.SessionDigest})
		if err != nil {
			return err
		}
		if !remoteScopeAllowsArticle(a.Scope, current, article, a.ContentID) || article.version != a.ContentVersion || article.revision != a.DraftRevision {
			return ErrNotFound
		}
		p, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=? FOR UPDATE"), s.id(a.SiteID), s.id(a.PendingID)))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if subtle.ConstantTimeCompare(a.BrowserDigest[:], p.BrowserDigest[:]) != 1 || subtle.ConstantTimeCompare(a.Configuration[:], p.Configuration[:]) != 1 || a.Generation != p.Generation || !now.Before(p.ExpiresAt) || !now.Before(sessionExpiry) || !remoteScopeAllowed(a.Scope, p.RequestedScopes) {
			return ErrNotFound
		}
		if err := s.admitRemoteMCPGrant(ctx, tx, a.SiteID, now); err != nil {
			return err
		}
		if err := s.remoteMCPIdentityUnused(ctx, tx, a.SiteID, id, a.CodeDigest); err != nil {
			return err
		}
		expiry := now.Add(remoteMCPGrantLifetime)
		if sessionExpiry.Before(expiry) {
			expiry = sessionExpiry
		}
		codeExpiry := now.Add(remoteMCPCodeLifetime)
		if expiry.Before(codeExpiry) {
			codeExpiry = expiry
		}
		if !now.Before(codeExpiry) {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO remote_mcp_grants(site_id,config_digest,config_generation,grant_id,actor_id,session_digest,client_id,redirect_uri,resource_uri,challenge,content_id,content_version,draft_revision,share_text,share_seo,share_media,full_read,save_draft,read_history,grant_format,code_digest,code_expires_at,code_consumed,token_digest,approved_at,expires_at,revoked) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,FALSE,NULL,?,?,FALSE)`), s.id(a.SiteID), a.Configuration[:], a.Generation, s.id(id), s.id(a.ActorID), a.SessionDigest[:], p.ClientID, p.RedirectURI, p.Resource, p.Challenge, s.id(a.ContentID), a.ContentVersion, a.DraftRevision, a.Scope.ShareText, a.Scope.ShareSEO, a.Scope.ShareMedia, a.Scope.ShareFullRead, a.Scope.ShareSave, a.Scope.ShareHistory, remoteGrantFormat(a.Scope), a.CodeDigest[:], codeExpiry, now, expiry)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(a.SiteID), s.id(a.PendingID))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrConflict
		}
		if err := s.provisionPoint("remote-mcp:approve-before-commit"); err != nil {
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

// RemoteMCPExchangeResult contains the original grant deadline and actual approved fields.
type RemoteMCPExchangeResult struct {
	ExpiresAt  time.Time
	Scope      EditorialMCPScope
	Operations []machineops.Entry
}

// ExchangeRemoteMCP consumes the code and stores one token digest in the same transaction.
func (s *Store) ExchangeRemoteMCP(ctx context.Context, in RemoteMCPExchange) (RemoteMCPExchangeResult, error) {
	if in.SiteID == uuid.Nil || in.Configuration == ([32]byte{}) || in.Generation < 1 || in.CodeDigest == ([32]byte{}) || in.TokenDigest == ([32]byte{}) || len(in.Challenge) != 43 || len(in.ClientID) == 0 || len(in.ClientID) > 128 || len(in.RedirectURI) == 0 || len(in.RedirectURI) > 1024 || len(in.Resource) == 0 || len(in.Resource) > 1024 {
		return RemoteMCPExchangeResult{}, ErrInvalid
	}
	shape, shapeErr := s.remoteMCPGrantShape(ctx, s.db, in.SiteID, "code_digest", in.CodeDigest[:])
	if shapeErr != nil {
		return RemoteMCPExchangeResult{}, shapeErr
	}
	if shape == remoteMCPSiteGrantFormat {
		return s.exchangeRemoteMCPSite(ctx, in)
	}
	var result RemoteMCPExchangeResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var id, actor, articleID uuid.UUID
		shape, err := s.remoteMCPGrantShape(ctx, tx, in.SiteID, "code_digest", in.CodeDigest[:])
		if err != nil {
			return err
		}
		if shape != 1 {
			return ErrNotFound
		}
		var session []byte
		err = tx.QueryRowContext(ctx, s.bind("SELECT grant_id,actor_id,content_id,session_digest FROM remote_mcp_grants WHERE site_id=? AND code_digest=?"), s.id(in.SiteID), in.CodeDigest[:]).Scan(&id, &actor, &articleID, &session)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if len(session) != 32 {
			return ErrInvalid
		}
		var sessionDigest [32]byte
		copy(sessionDigest[:], session)
		grant, sessionExpiry, err := s.lockSessionGrant(ctx, tx, in.SiteID, actor, sessionDigest)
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
		if shape != 1 {
			return ErrNotFound
		}
		article, err := s.lockEditorialMCPArticle(ctx, tx, EditorialMCPBinding{SiteID: in.SiteID, ActorID: actor, ContentID: articleID, SessionDigest: sessionDigest})
		if err != nil {
			return err
		}
		var version, revision int64
		var format int
		var client, redirect, resource, challenge string
		var config []byte
		var codeExpiry time.Time
		var used, revoked bool
		var expires time.Time
		err = tx.QueryRowContext(ctx, s.bind(`SELECT content_version,draft_revision,client_id,redirect_uri,resource_uri,challenge,config_digest,code_expires_at,expires_at,code_consumed,revoked,share_text,share_seo,share_media,full_read,save_draft,read_history,grant_format FROM remote_mcp_grants WHERE site_id=? AND grant_id=? AND actor_id=? AND content_id=? AND session_digest=? AND code_digest=? AND config_generation=? FOR UPDATE`), s.id(in.SiteID), s.id(id), s.id(actor), s.id(articleID), sessionDigest[:], in.CodeDigest[:], in.Generation).Scan(&version, &revision, &client, &redirect, &resource, &challenge, &config, &codeExpiry, &expires, &used, &revoked, &result.Scope.ShareText, &result.Scope.ShareSEO, &result.Scope.ShareMedia, &result.Scope.ShareFullRead, &result.Scope.ShareSave, &result.Scope.ShareHistory, &format)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now()
		if used || revoked || len(config) != 32 || subtle.ConstantTimeCompare(config, in.Configuration[:]) != 1 || client != in.ClientID || redirect != in.RedirectURI || resource != in.Resource || subtle.ConstantTimeCompare([]byte(challenge), []byte(in.Challenge)) != 1 || !now.Before(codeExpiry) || !now.Add(time.Second).Before(expires) || !now.Before(sessionExpiry) || !validRemoteGrantScope(format, result.Scope) || !remoteScopeAllowsArticle(result.Scope, grant, article, articleID) || article.version != version || article.revision != revision {
			return ErrNotFound
		}
		result.ExpiresAt = expires
		if err := s.remoteMCPTokenUnused(ctx, tx, in.SiteID, in.TokenDigest); err != nil {
			return err
		}
		updated, err := tx.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET code_consumed=TRUE,token_digest=? WHERE site_id=? AND grant_id=? AND code_consumed=FALSE"), in.TokenDigest[:], s.id(in.SiteID), s.id(id))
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
		if err := s.provisionPoint("remote-mcp:exchange-before-commit"); err != nil {
			return err
		}
		if !s.now().Before(codeExpiry) || !remoteMCPCurrentTime(s.now(), expires, sessionExpiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return RemoteMCPExchangeResult{}, err
	}
	return result, nil
}

// RemoteMCPConnection contains only operator-safe metadata for the granting account.
type RemoteMCPConnection struct {
	Kind       string             `json:"kind,omitempty"`
	Operations []machineops.Entry `json:"operations,omitempty"`
	ID         uuid.UUID          `json:"id"`
	ContentID  uuid.UUID          `json:"content_id,omitzero"`
	ClientID   string             `json:"client_id"`
	Scope      EditorialMCPScope  `json:"scope,omitzero"`
	ApprovedAt time.Time          `json:"approved_at"`
	ExpiresAt  time.Time          `json:"expires_at"`
	Revoked    bool               `json:"revoked"`
}

func (s *Store) RevokeRemoteMCP(ctx context.Context, site, actor, id uuid.UUID, session [32]byte) error {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil || session == ([32]byte{}) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, expiry, err := s.lockSessionGrant(ctx, tx, site, actor, session)
		if err != nil {
			return err
		}
		if err := s.readyForRemoteMCPTx(ctx, tx); err != nil {
			return err
		}
		if _, err := scanRemoteMCPConfig(tx.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site))); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrNotFound
		}
		if err := s.verifyRemoteMCPCrossShapes(ctx, tx, &site); err != nil {
			return err
		}
		shape, err := s.remoteMCPGrantShape(ctx, tx, site, "grant_id", s.id(id))
		if err != nil {
			return err
		}
		table := "remote_mcp_grants"
		if shape == 4 {
			table = "remote_mcp_site_grants"
		}
		result, err := tx.ExecContext(ctx, s.bind("UPDATE "+table+" SET revoked=TRUE WHERE site_id=? AND actor_id=? AND grant_id=?"), s.id(site), s.id(actor), s.id(id))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		if !s.now().Before(expiry) {
			return ErrNotFound
		}
		return nil
	})
}
func (s *Store) ListRemoteMCPConnections(ctx context.Context, site, actor uuid.UUID, session [32]byte, after uuid.UUID, limit int) ([]RemoteMCPConnection, bool, error) {
	if site == uuid.Nil || actor == uuid.Nil || session == ([32]byte{}) || limit < 1 || limit > 50 {
		return nil, false, ErrInvalid
	}
	items := []RemoteMCPConnection{}
	more := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		_, expiry, err := s.lockSessionGrant(ctx, tx, site, actor, session)
		if err != nil {
			return err
		}
		if err := s.readyForRemoteMCPTx(ctx, tx); err != nil {
			return err
		}
		if _, err := scanRemoteMCPConfig(tx.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site))); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrNotFound
		}
		if err := s.verifyRemoteMCPCrossShapes(ctx, tx, &site); err != nil {
			return err
		}
		where := "site_id=? AND actor_id=?"
		partArgs := []any{s.id(site), s.id(actor)}
		if after != uuid.Nil {
			where += " AND grant_id>?"
			partArgs = append(partArgs, s.id(after))
		}
		q := "SELECT grant_id,content_id,client_id,share_text,share_seo,share_media,full_read,save_draft,read_history,approved_at,expires_at,revoked,1 AS kind FROM remote_mcp_grants WHERE " + where + " UNION ALL SELECT grant_id,NULL,client_id,FALSE,FALSE,FALSE,FALSE,FALSE,FALSE,approved_at,expires_at,revoked,4 AS kind FROM remote_mcp_site_grants WHERE " + where + " ORDER BY grant_id LIMIT ?"
		args := append(append([]any{}, partArgs...), partArgs...)
		args = append(args, limit+1)
		rows, err := tx.QueryContext(ctx, s.bind(q), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var row RemoteMCPConnection
			var content uuid.NullUUID
			var kind int
			if err := rows.Scan(&row.ID, &content, &row.ClientID, &row.Scope.ShareText, &row.Scope.ShareSEO, &row.Scope.ShareMedia, &row.Scope.ShareFullRead, &row.Scope.ShareSave, &row.Scope.ShareHistory, &row.ApprovedAt, &row.ExpiresAt, &row.Revoked, &kind); err != nil {
				rows.Close()
				return err
			}
			row.ContentID = content.UUID
			if kind == 4 {
				row.Kind = "site_operations"
			}
			if len(items) == limit {
				more = true
				break
			}
			items = append(items, row)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return rowsErr
		}
		for index := range items {
			if items[index].Kind == "site_operations" {
				operations, err := s.readRemoteMCPOperations(ctx, tx, "remote_mcp_site_grant_operations", site, items[index].ID)
				if err != nil {
					return err
				}
				items[index].Operations = operations.Entries()
			}
		}
		if !s.now().Before(expiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return items, more, nil
}

// CleanupRemoteMCP removes a bounded batch; validity is checked independently of cleanup.
func (s *Store) CleanupRemoteMCP(ctx context.Context, site uuid.UUID, limit int) (int, error) {
	if site == uuid.Nil || limit < 2 || limit > 128 {
		return 0, ErrInvalid
	}
	removed := 0
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForRemoteMCPTx(ctx, tx); err != nil {
			return err
		}
		_, err := scanRemoteMCPConfig(tx.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site)))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		count, cleanupErr := s.cleanupRemoteMCPExpirations(ctx, tx, site, limit)
		removed = count
		return cleanupErr
	})
	return removed, err
}
