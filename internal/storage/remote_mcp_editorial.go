package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// LookupRemoteMCPEditorial resolves only a candidate identity and trusted epoch.
// It does not authorize a read or save. Native editorial operations re-resolve
// and lock the full OAuth, session, grant, schema and article binding each time.
func (s *Store) LookupRemoteMCPEditorial(ctx context.Context, a RemoteMCPAuthority, operation string) (EditorialAuthority, uuid.UUID, error) {
	if !a.valid() || (operation != PersonalKeyArticle && operation != PersonalKeySave && operation != PersonalKeyHistory) {
		return EditorialAuthority{}, uuid.Nil, ErrEditorialCredentials
	}
	var content uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind("SELECT content_id FROM remote_mcp_grants WHERE site_id=? AND token_digest=?"), s.id(a.SiteID), a.TokenDigest[:]).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return EditorialAuthority{}, uuid.Nil, ErrEditorialCredentials
	}
	if err != nil {
		return EditorialAuthority{}, uuid.Nil, err
	}
	if content == uuid.Nil {
		return EditorialAuthority{}, uuid.Nil, ErrEditorialCredentials
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		return EditorialAuthority{}, uuid.Nil, err
	}
	return EditorialAuthority{Kind: EditorialOAuth, SiteID: a.SiteID, ExpectedEpoch: epoch, Operation: operation, OAuth: a}, content, nil
}

// remoteMCPEditorialProof is request-local and comparable. It never contains a
// raw bearer; changing any authority/projection binding invalidates release.
// agent is set instead of grant for an agent connection, which may read and
// save any article its user can.
type remoteMCPEditorialProof struct {
	grant remoteMCPGrant
	agent agentGrant
}

// actor is the user an OAuth proof acts for.
func (p remoteMCPEditorialProof) actor() uuid.UUID {
	if p.agent.id != uuid.Nil {
		return p.agent.actor
	}
	return p.grant.actor
}

// LookupAgentEditorial prepares an agent connection's authority to read, save
// or list the history of any article its user can. It authorizes nothing.
func (s *Store) LookupAgentEditorial(ctx context.Context, a RemoteMCPAuthority, operation string) (EditorialAuthority, error) {
	if !a.valid() || (operation != PersonalKeyArticle && operation != PersonalKeySave && operation != PersonalKeyHistory) {
		return EditorialAuthority{}, ErrEditorialCredentials
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		return EditorialAuthority{}, err
	}
	return EditorialAuthority{Kind: EditorialOAuth, SiteID: a.SiteID, ExpectedEpoch: epoch, Operation: operation, OAuth: a}, nil
}

func (g remoteMCPGrant) scope() EditorialMCPScope {
	return EditorialMCPScope{ShareText: g.text, ShareSEO: g.seo, ShareMedia: g.media, ShareFullRead: g.full, ShareSave: g.save, ShareHistory: g.history}
}
func (g remoteMCPGrant) matchesDraft(status ContentStatus) bool {
	return g.content == status.ContentID && g.version == status.Version && g.revision == status.DraftRevision
}

// A nonlocking candidate lookup precedes the live user/session locks. The
// configuration lock is then held until commit, so ordinary grant writers and
// disable/configure cannot change the row before its later item/row fence.
func (s *Store) lockRemoteMCPState(ctx context.Context, tx *sql.Tx, a RemoteMCPAuthority) (UserGrant, time.Time, remoteMCPGrant, error) {
	if !a.valid() {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, ErrNotFound
	}
	shape, err := s.remoteMCPGrantShape(ctx, tx, a.SiteID, "token_digest", a.TokenDigest[:])
	if err != nil || shape != 1 {
		if err == nil {
			err = ErrNotFound
		}
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	var g remoteMCPGrant
	var session []byte
	err = tx.QueryRowContext(ctx, s.bind("SELECT grant_id,actor_id,content_id,session_digest FROM remote_mcp_grants WHERE site_id=? AND token_digest=?"), s.id(a.SiteID), a.TokenDigest[:]).Scan(&g.id, &g.actor, &g.content, &session)
	if errors.Is(err, sql.ErrNoRows) {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, ErrNotFound
	}
	if err != nil {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	if g.id == uuid.Nil || g.actor == uuid.Nil || g.content == uuid.Nil || len(session) != 32 {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, ErrInvalid
	}
	copy(g.session[:], session)
	grant, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, g.actor, g.session)
	if err != nil {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	shape, err = s.remoteMCPGrantShape(ctx, tx, a.SiteID, "token_digest", a.TokenDigest[:])
	if err != nil || shape != 1 {
		if err == nil {
			err = ErrNotFound
		}
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	err = tx.QueryRowContext(ctx, s.bind("SELECT content_version,draft_revision,share_text,share_seo,share_media,full_read,save_draft,read_history,grant_format,expires_at,resource_uri,revoked,client_id,redirect_uri,challenge FROM remote_mcp_grants WHERE site_id=? AND grant_id=? AND actor_id=? AND content_id=? AND session_digest=? AND token_digest=? AND config_digest=? AND config_generation=? AND code_consumed=TRUE"), s.id(a.SiteID), s.id(g.id), s.id(g.actor), s.id(g.content), g.session[:], a.TokenDigest[:], a.Configuration[:], a.Generation).Scan(&g.version, &g.revision, &g.text, &g.seo, &g.media, &g.full, &g.save, &g.history, &g.format, &g.expires, &g.resource, &g.revoked, &g.client, &g.redirect, &g.challenge)
	if errors.Is(err, sql.ErrNoRows) {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, ErrNotFound
	}
	if err != nil {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, err
	}
	g.expires = g.expires.UTC()
	if g.revoked || g.resource != a.Resource || g.version < 1 || g.revision < 1 || !validRemoteGrantScope(g.format, g.scope()) || !remoteMCPCurrentTime(s.now(), g.expires, sessionExpiry) {
		return UserGrant{}, time.Time{}, remoteMCPGrant{}, ErrNotFound
	}
	return grant, sessionExpiry, g, nil
}

func remoteMCPEditorialError(err error) error {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrInvalid) {
		return ErrEditorialCredentials
	}
	return err
}
func (s *Store) lockRemoteMCPEditorial(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (UserGrant, time.Time, remoteMCPEditorialProof, error) {
	var agent bool
	if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM agent_connections WHERE site_id=? AND access_digest=?)"), s.id(a.SiteID), a.OAuth.TokenDigest[:]).Scan(&agent); err != nil {
		return UserGrant{}, time.Time{}, remoteMCPEditorialProof{}, err
	}
	if agent {
		grant, expiry, g, err := s.lockAgentConnection(ctx, tx, a.OAuth)
		if err != nil {
			return UserGrant{}, time.Time{}, remoteMCPEditorialProof{}, remoteMCPEditorialError(err)
		}
		definition, _ := machineops.Lookup(a.Operation)
		if !holdsOperation(grant.Held(), definition) || g.epoch != a.ExpectedEpoch {
			return UserGrant{}, time.Time{}, remoteMCPEditorialProof{}, ErrEditorialCredentials
		}
		return grant, expiry, remoteMCPEditorialProof{agent: g}, nil
	}
	grant, sessionExpiry, g, err := s.lockRemoteMCPState(ctx, tx, a.OAuth)
	if err != nil {
		return UserGrant{}, time.Time{}, remoteMCPEditorialProof{}, remoteMCPEditorialError(err)
	}
	if !g.full || (g.format != remoteMCPNativeGrantFormat && g.format != remoteMCPHistoryGrantFormat) || a.Operation == PersonalKeySave && !g.save || a.Operation == PersonalKeyHistory && !g.history {
		return UserGrant{}, time.Time{}, remoteMCPEditorialProof{}, ErrEditorialCredentials
	}
	expiry := g.expires
	if sessionExpiry.Before(expiry) {
		expiry = sessionExpiry
	}
	return grant, expiry, remoteMCPEditorialProof{grant: g}, nil
}

// Grant advancement occurs only after the native save has locked the complete
// sorted source/reference item set. No source body or caller identity can alter
// another grant or extend the original approval/session deadline.
func (s *Store) advanceRemoteMCPEditorial(ctx context.Context, tx *sql.Tx, a EditorialAuthority, proof remoteMCPEditorialProof, snapshot Snapshot) (remoteMCPEditorialProof, error) {
	g := proof.grant
	if !g.save || !g.full || snapshot.ContentID != g.content || snapshot.Version != g.version+1 || snapshot.Revision <= g.revision {
		return remoteMCPEditorialProof{}, ErrEditorialCredentials
	}
	result, err := tx.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET content_version=?,draft_revision=? WHERE site_id=? AND grant_id=? AND actor_id=? AND content_id=? AND session_digest=? AND token_digest=? AND config_digest=? AND config_generation=? AND grant_format=? AND full_read=TRUE AND save_draft=TRUE AND code_consumed=TRUE AND revoked=FALSE AND content_version=? AND draft_revision=? AND expires_at=?"), snapshot.Version, snapshot.Revision, s.id(a.SiteID), s.id(g.id), s.id(g.actor), s.id(g.content), g.session[:], a.OAuth.TokenDigest[:], a.OAuth.Configuration[:], a.OAuth.Generation, g.format, g.version, g.revision, g.expires)
	if err != nil {
		return remoteMCPEditorialProof{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return remoteMCPEditorialProof{}, err
	}
	if count != 1 {
		return remoteMCPEditorialProof{}, ErrEditorialCredentials
	}
	g.version, g.revision = snapshot.Version, snapshot.Revision
	if err := s.provisionPoint("remote-mcp:after-draft-advance"); err != nil {
		return remoteMCPEditorialProof{}, err
	}
	return remoteMCPEditorialProof{grant: g}, nil
}
