package storage

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/google/uuid"
)

const (
	// DefaultAgentConnectionHours is the absolute life of an agent connection,
	// refreshes included, until an operator sets another in the agent settings.
	DefaultAgentConnectionHours = 8
	// MaxAgentConnectionHours caps that setting at 1 year (8760 hours).
	MaxAgentConnectionHours = 8760
	// AgentAccessLifetime bounds one access token.
	AgentAccessLifetime = 15 * time.Minute
	// AgentUserConnectionLimit bounds the live connections of one user.
	AgentUserConnectionLimit = 25
	agentCodeLifetime        = time.Minute
	agentSiteConnectionLimit = 1000
	// Ended connections stay listed for a week, then cleanup removes them.
	agentRetention = 7 * 24 * time.Hour
)

// Revocation reasons stored with an ended connection.
const (
	AgentRevokedByUser     = "user"
	AgentRevokedByOperator = "operator"
	AgentRevokedSignOut    = "sign_out"
	AgentRevokedRefreshUse = "refresh_reused"
	AgentRevokedRestore    = "restore"
	AgentRevokedCodeReplay = "code_replayed"
	AgentRevokedSettings   = "settings"
)

// agentSiteApprovalOperations are site-wide high-impact mutations (no single
// article) that route through the approval inbox unless direct execution is on.
var agentSiteApprovalOperations = map[string]string{
	"purgeCache":              "settings",
	"saveSiteDesign":          "themes",
	"createContentType":       "settings",
	"updateContentTypeSchema": "settings",
}

// agentApprovalOperations change what the public sees and need a person's
// approval unless an operator lets the connection run them directly (D4).
var agentApprovalOperations = map[string]bool{
	"publish": true, "unpublish": true, "schedule": true, "cancelSchedule": true, "trashArticle": true,
	"purgeCache": true, "saveSiteDesign": true, "createContentType": true, "updateContentTypeSchema": true,
}

// AgentSiteApprovalOperation reports whether operation is a site-wide approval
// request (stored with a nil content_id and empty locale).
func AgentSiteApprovalOperation(operation string) bool {
	return agentSiteApprovalOperations[operation] != ""
}

// AgentNeedsApproval reports whether an agent's call to the operation becomes
// an approval request instead of running.
func AgentNeedsApproval(operation string) bool { return agentApprovalOperations[operation] }

// agentScopeRequest reports whether requested OAuth scopes name capabilities
// rather than the shared-article scopes, which all contain a colon.
func agentScopeRequest(scopes string) bool {
	return scopes != "" && !strings.Contains(scopes, ":")
}

// ParseAgentScopes accepts a non-empty set of area capabilities.
func ParseAgentScopes(names []string) (RoleCapabilities, error) {
	bits, err := parseRoleCapabilities(names)
	if err != nil || bits == 0 || bits&^areaCapabilities != 0 {
		return 0, ErrInvalid
	}
	return bits, nil
}

// agentGrantsOf filters a user's grants to those carrying the agents
// capability (or unrestricted admin), plus any strictly read-only view grants
// narrowed to the gardens covered by those agent-bearing grants. Non-agent
// grants with write/management rights or in unrelated gardens are never
// delegated to an OAuth agent connection.
func agentGrantsOf(grant UserGrant) UserGrant {
	if grant.Grants == nil {
		if grant.Held()&capAgents == 0 {
			return UserGrant{UserID: grant.UserID}
		}
		return grant
	}
	var filtered []Grant
	agentAllGardens := false
	agentGardens := map[uuid.UUID]bool{}
	for _, g := range grant.Grants {
		if !g.nonEmpty() {
			continue
		}
		if g.isUnrestrictedAdmin() || effectiveCapabilities(g.Held())&capAgents != 0 {
			filtered = append(filtered, g)
			if g.AllGardens {
				agentAllGardens = true
			} else {
				for _, id := range g.EffectiveGardens() {
					agentGardens[id] = true
				}
			}
		}
	}
	if len(filtered) == 0 {
		return UserGrant{UserID: grant.UserID, Grants: []Grant{}}
	}
	for _, g := range grant.Grants {
		if !g.nonEmpty() || g.isUnrestrictedAdmin() || effectiveCapabilities(g.Held())&capAgents != 0 {
			continue
		}
		held := g.Held()
		if held&capView == 0 || held&^(capView|capAdminBar) != 0 {
			continue
		}
		if agentAllGardens {
			filtered = append(filtered, g)
			continue
		}
		var common []uuid.UUID
		if g.AllGardens {
			for id := range agentGardens {
				common = append(common, id)
			}
		} else {
			for _, id := range g.EffectiveGardens() {
				if agentGardens[id] {
					common = append(common, id)
				}
			}
		}
		if len(common) == 0 {
			continue
		}
		slices.SortFunc(common, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		narrowed := g
		narrowed.AllGardens = false
		narrowed.Gardens = common
		narrowed.effectiveGardens = common
		filtered = append(filtered, narrowed)
	}
	return buildUserGrant(grant.UserID, filtered, grant.NextExpiry)
}

// agentEligible is what a grant can give an agent: its areas from grants that
// hold CapAgents, and for a grant narrowed to one language its language areas
// plus media (scoped by garden and language/ownership limits on each media operation).
func agentEligible(grant UserGrant) RoleCapabilities {
	ag := agentGrantsOf(grant)
	if ag.Grants == nil {
		held := delegableAreas(ag.Held())
		if ag.Locale != "" {
			held &= languageCapabilities | capMedia
		}
		return held
	}
	var union RoleCapabilities
	for _, g := range ag.Grants {
		if !g.nonEmpty() {
			continue
		}
		h := delegableAreas(g.Held())
		if !g.AllLocales {
			h &= languageCapabilities | capMedia
		}
		union |= h
	}
	return union
}

// AgentEligibleScopes names the scopes a grant may give an agent, or nothing
// when no active grant holds the agents capability.
func AgentEligibleScopes(grant UserGrant) []string {
	ag := agentGrantsOf(grant)
	if ag.Held()&capAgents == 0 {
		return []string{}
	}
	return capabilityNames(agentEligible(ag))
}

func validAgentClientName(name string) bool {
	return name != "" && len(name) <= 128 && utf8.ValidString(name) && strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) < 0
}

// AgentConnection is desk metadata for one connection. It holds no secret.
type AgentConnection struct {
	ID                uuid.UUID  `json:"id"`
	ActorID           uuid.UUID  `json:"actor_id"`
	Account           string     `json:"account,omitempty"`
	ClientID          string     `json:"client_id"`
	ClientName        string     `json:"client_name"`
	RedirectURI       string     `json:"redirect_uri"`
	Scopes            []string   `json:"scopes"`
	DirectPublication bool       `json:"direct_publication"`
	Status            string     `json:"status"`
	ApprovedAt        time.Time  `json:"approved_at"`
	ExpiresAt         time.Time  `json:"expires_at"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	RevokedReason     string     `json:"revoked_reason,omitempty"`
}

// agentGrant is the request-local proof of one locked connection. It is
// comparable and holds no secret.
type agentGrant struct {
	id, actor, epoch uuid.UUID
	client           string
	scopes           RoleCapabilities
	direct           bool
	expires          time.Time
}

// AgentApproval comes only from a live desk session and the browser-bound
// pending request it reviewed.
type AgentApproval struct {
	SiteID, PendingID, ActorID                              uuid.UUID
	SessionDigest, BrowserDigest, Configuration, CodeDigest [32]byte
	Generation                                              int64
	ClientName                                              string
	Scopes                                                  []string
}

// AgentExchange is a validated authorization-code token request.
type AgentExchange struct {
	SiteID                                               uuid.UUID
	Generation                                           int64
	Configuration, CodeDigest, AccessDigest, RefreshHash [32]byte
	ClientID, RedirectURI, Resource, Challenge           string
}

// AgentRefresh is a validated refresh-token request. Scopes, when given,
// narrow the connection for good.
type AgentRefresh struct {
	SiteID                                                   uuid.UUID
	Generation                                               int64
	Configuration, RefreshHash, NewRefreshHash, AccessDigest [32]byte
	ClientID, Resource                                       string
	Scopes                                                   []string
}

// AgentTokens describes the tokens a token request stored.
type AgentTokens struct {
	ConnectionID    uuid.UUID
	AccessExpiresAt time.Time
	Scopes          []string
}

func (s *Store) shareLock() string {
	if s.engine == PostgreSQL {
		return " FOR SHARE"
	}
	return " LOCK IN SHARE MODE"
}

func (s *Store) credentialVersion(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) (int64, error) {
	var version int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT credential_version FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL"), s.id(site), s.id(actor)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return version, err
}

// admitAgentConnection reclaims a bounded batch of ended connections, then
// applies the per-user and per-site limits on live ones.
func (s *Store) admitAgentConnection(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, now time.Time) error {
	if _, err := s.cleanupAgentConnections(ctx, tx, site, now, 32); err != nil {
		return err
	}
	var user, total int
	err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(CASE WHEN actor_id=? THEN 1 END),COUNT(*) FROM agent_connections WHERE site_id=? AND revoked_at IS NULL AND expires_at>?"), s.id(actor), s.id(site), now).Scan(&user, &total)
	if err != nil {
		return err
	}
	maxPerUser := s.Limits().AgentConnectionsPerUser
	if user >= maxPerUser || total >= max(agentSiteConnectionLimit, maxPerUser) {
		return ErrConflict
	}
	return nil
}

func (s *Store) cleanupAgentConnections(ctx context.Context, tx *sql.Tx, site uuid.UUID, now time.Time, limit int) (int, error) {
	cutoff := now.Add(-agentRetention)
	rows, err := tx.QueryContext(ctx, s.bind("SELECT connection_id FROM agent_connections WHERE site_id=? AND (expires_at<=? OR revoked_at<=? OR (revoked_at IS NULL AND code_consumed=FALSE AND code_expires_at<=?)) ORDER BY expires_at,connection_id LIMIT ?"), s.id(site), cutoff, cutoff, now, limit)
	if err != nil {
		return 0, err
	}
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, s.bind("DELETE FROM agent_connections WHERE site_id=? AND connection_id=?"), s.id(site), s.id(id))
		if err != nil {
			return removed, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return removed, err
		}
		removed += int(n)
	}
	return removed, nil
}

// CleanupAgentConnections removes a bounded batch of ended connections.
func (s *Store) CleanupAgentConnections(ctx context.Context, site uuid.UUID, limit int) (int, error) {
	if site == uuid.Nil || limit < 1 || limit > 128 {
		return 0, ErrInvalid
	}
	removed := 0
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		removed, err = s.cleanupAgentConnections(ctx, tx, site, s.now().UTC(), limit)
		return err
	})
	return removed, err
}

// ApproveAgentConnection consumes the reviewed pending request and stores one
// authorization code digest for the selected scopes. The user must hold the
// agents capability and every selected area, and the site switch must be on.
func (s *Store) ApproveAgentConnection(ctx context.Context, a AgentApproval) (uuid.UUID, error) {
	if a.SiteID == uuid.Nil || a.PendingID == uuid.Nil || a.ActorID == uuid.Nil || a.SessionDigest == ([32]byte{}) || a.BrowserDigest == ([32]byte{}) ||
		a.Configuration == ([32]byte{}) || a.CodeDigest == ([32]byte{}) || a.Generation < 1 || !validAgentClientName(a.ClientName) {
		return uuid.Nil, ErrInvalid
	}
	selected, err := ParseAgentScopes(a.Scopes)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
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
		p, err := scanRemotePending(tx.QueryRowContext(ctx, s.bind("SELECT "+remotePendingColumns+" FROM remote_mcp_pending WHERE site_id=? AND pending_id=? FOR UPDATE"), s.id(a.SiteID), s.id(a.PendingID)))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if subtle.ConstantTimeCompare(a.BrowserDigest[:], p.BrowserDigest[:]) != 1 || subtle.ConstantTimeCompare(a.Configuration[:], p.Configuration[:]) != 1 ||
			a.Generation != p.Generation || !now.Before(p.ExpiresAt) || !now.Before(sessionExpiry) || !agentScopeRequest(p.RequestedScopes) {
			return ErrNotFound
		}
		requested, err := ParseAgentScopes(strings.Split(p.RequestedScopes, " "))
		if err != nil {
			return err
		}
		settings, err := s.agentSettings(ctx, tx, a.SiteID)
		if err != nil {
			return err
		}
		if on, err := s.moduleOnTx(ctx, tx, builtinmodules.Agents); err != nil {
			return err
		} else if !on {
			return ErrAgentsDisabled
		}
		if !settings.allowsClient(p.ClientID) {
			return ErrAgentClient
		}
		if grant.Held()&capAgents == 0 || selected&^requested != 0 || selected&^agentEligible(grant) != 0 {
			return ErrForbidden
		}
		if IsDCRClientID(p.ClientID) {
			if err := s.approveDCRClient(ctx, tx, a.SiteID, p.ClientID); err != nil {
				return err
			}
		}
		version, err := s.credentialVersion(ctx, tx, a.SiteID, a.ActorID)
		if err != nil {
			return err
		}
		if err := s.admitAgentConnection(ctx, tx, a.SiteID, a.ActorID, now); err != nil {
			return err
		}
		codeExpiry := now.Add(agentCodeLifetime)
		expiry := now.Add(settings.ConnectionLifetime())
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO agent_connections(site_id,connection_id,actor_id,credential_version,restore_epoch,config_digest,config_generation,
			client_id,client_name,redirect_uri,resource_uri,challenge,capabilities,direct_publication,code_digest,code_expires_at,code_consumed,approved_at,expires_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,FALSE,?,?,FALSE,?,?)`), s.id(a.SiteID), s.id(id), s.id(a.ActorID), version, s.nullableID(recovery.epoch), a.Configuration[:], a.Generation,
			p.ClientID, a.ClientName, p.RedirectURI, p.Resource, p.Challenge, int64(selected), a.CodeDigest[:], codeExpiry, now, expiry)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		deleted, err := tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_pending WHERE site_id=? AND pending_id=?"), s.id(a.SiteID), s.id(p.ID))
		if err != nil {
			return err
		}
		if n, err := deleted.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrConflict, err)
		}
		if !s.now().Before(sessionExpiry) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

type agentRow struct {
	id, actor                        uuid.UUID
	version                          int64
	epoch                            uuid.NullUUID
	config                           []byte
	generation                       int64
	client, name, redirect, resource string
	challenge                        string
	scopes                           RoleCapabilities
	direct, consumed                 bool
	codeExpires, approved, expires   time.Time
	accessExpires, revoked           sql.NullTime
}

const agentRowColumns = "connection_id,actor_id,credential_version,restore_epoch,config_digest,config_generation,client_id,client_name,redirect_uri,resource_uri,challenge,capabilities,direct_publication,code_consumed,code_expires_at,approved_at,expires_at,access_expires_at,revoked_at"

func scanAgentRow(row *sql.Row) (agentRow, error) {
	var r agentRow
	err := row.Scan(&r.id, &r.actor, &r.version, &r.epoch, &r.config, &r.generation, &r.client, &r.name, &r.redirect, &r.resource, &r.challenge, &r.scopes, &r.direct, &r.consumed, &r.codeExpires, &r.approved, &r.expires, &r.accessExpires, &r.revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if r.scopes <= 0 || r.scopes&^areaCapabilities != 0 || len(r.config) != 32 || r.epoch.Valid && r.epoch.UUID == uuid.Nil {
		return r, ErrInvalid
	}
	r.codeExpires, r.approved, r.expires = r.codeExpires.UTC(), r.approved.UTC(), r.expires.UTC()
	return r, nil
}

// checkAgentRow applies every rule that ends a connection without a write:
// revocation, the absolute deadline, configuration, restore epoch, the user's
// credential version and agents capability, and the site's agent settings,
// including a lifetime shortened after the connection was approved.
func (s *Store) checkAgentRow(ctx context.Context, tx *sql.Tx, site uuid.UUID, r agentRow, grant UserGrant, generation int64, configuration [32]byte, now time.Time) error {
	version, err := s.credentialVersion(ctx, tx, site, r.actor)
	if err != nil {
		return err
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return err
	}
	settings, err := s.agentSettings(ctx, tx, site)
	if err != nil {
		return err
	}
	agentsOn, err := s.moduleOnTx(ctx, tx, builtinmodules.Agents)
	if err != nil {
		return err
	}
	if r.revoked.Valid || !now.Before(r.expires) || !now.Before(r.approved.Add(settings.ConnectionLifetime())) || r.generation != generation || !sameRemoteMCPDigest(r.config, configuration[:]) ||
		r.epoch.UUID != recovery.epoch || r.version != version || grant.Held()&capAgents == 0 || !agentsOn || !settings.allowsClient(r.client) {
		return ErrNotFound
	}
	return nil
}

func (s *Store) insertAgentRefresh(ctx context.Context, tx *sql.Tx, site, connection uuid.UUID, digest [32]byte, now time.Time) error {
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO agent_refresh_tokens(site_id,token_digest,connection_id,issued_at) VALUES(?,?,?,?)"), s.id(site), digest[:], s.id(connection), now)
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func agentAccessDeadline(now, expires time.Time) time.Time {
	return minRemoteDeadline(now.Add(AgentAccessLifetime), expires)
}

// ExchangeAgentCode consumes an authorization code and stores the first
// access and refresh token digests in the same transaction.
func (s *Store) ExchangeAgentCode(ctx context.Context, in AgentExchange) (AgentTokens, error) {
	if in.SiteID == uuid.Nil || in.Configuration == ([32]byte{}) || in.Generation < 1 || in.CodeDigest == ([32]byte{}) || in.AccessDigest == ([32]byte{}) ||
		in.RefreshHash == ([32]byte{}) || in.AccessDigest == in.RefreshHash || len(in.Challenge) != 43 || len(in.ClientID) == 0 || len(in.ClientID) > 1024 {
		return AgentTokens{}, ErrInvalid
	}
	var id, actor uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind("SELECT connection_id,actor_id FROM agent_connections WHERE site_id=? AND code_digest=?"), s.id(in.SiteID), in.CodeDigest[:]).Scan(&id, &actor)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentTokens{}, ErrNotFound
	}
	if err != nil {
		return AgentTokens{}, err
	}
	var result AgentTokens
	replayed := false
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		replayed = false
		grant, err := s.lockSiteUserGrant(ctx, tx, in.SiteID, actor)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, in.SiteID, in.Generation, in.Configuration); err != nil {
			return err
		}
		r, err := scanAgentRow(tx.QueryRowContext(ctx, s.bind("SELECT "+agentRowColumns+" FROM agent_connections WHERE site_id=? AND connection_id=? AND actor_id=? AND code_digest=? FOR UPDATE"), s.id(in.SiteID), s.id(id), s.id(actor), in.CodeDigest[:]))
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if r.consumed && !r.revoked.Valid {
			replayed = true
			return s.revokeAgentConnections(ctx, tx, in.SiteID, "connection_id=?", s.id(id), AgentRevokedCodeReplay)
		}
		if r.consumed || !now.Before(r.codeExpires) || !now.Add(time.Second).Before(r.expires) || r.client != in.ClientID || r.redirect != in.RedirectURI ||
			r.resource != in.Resource || subtle.ConstantTimeCompare([]byte(r.challenge), []byte(in.Challenge)) != 1 {
			return ErrNotFound
		}
		if err := s.checkAgentRow(ctx, tx, in.SiteID, r, grant, in.Generation, in.Configuration, now); err != nil {
			return err
		}
		effective := r.scopes & agentEligible(grant)
		if effective == 0 {
			return ErrNotFound
		}
		access := agentAccessDeadline(now, r.expires)
		updated, err := tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET code_consumed=TRUE,access_digest=?,access_expires_at=?,last_used_at=? WHERE site_id=? AND connection_id=? AND code_consumed=FALSE"), in.AccessDigest[:], access, now, s.id(in.SiteID), s.id(id))
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if n, err := updated.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrConflict, err)
		}
		if err := s.insertAgentRefresh(ctx, tx, in.SiteID, id, in.RefreshHash, now); err != nil {
			return err
		}
		result = AgentTokens{ConnectionID: id, AccessExpiresAt: access, Scopes: capabilityNames(effective)}
		return nil
	})
	if err != nil {
		return AgentTokens{}, err
	}
	if replayed {
		return AgentTokens{}, ErrConflict
	}
	return result, nil
}

// RefreshAgentConnection rotates the refresh token and replaces the access
// token. A refresh token presented again after its rotation ends the whole
// connection: someone else holds a copy. Nothing extends the absolute life.
func (s *Store) RefreshAgentConnection(ctx context.Context, in AgentRefresh) (AgentTokens, error) {
	if in.SiteID == uuid.Nil || in.Configuration == ([32]byte{}) || in.Generation < 1 || in.RefreshHash == ([32]byte{}) || in.NewRefreshHash == ([32]byte{}) ||
		in.AccessDigest == ([32]byte{}) || in.NewRefreshHash == in.AccessDigest || in.NewRefreshHash == in.RefreshHash || len(in.ClientID) == 0 || len(in.ClientID) > 1024 {
		return AgentTokens{}, ErrInvalid
	}
	var narrowed RoleCapabilities
	if len(in.Scopes) > 0 {
		var err error
		if narrowed, err = ParseAgentScopes(in.Scopes); err != nil {
			return AgentTokens{}, err
		}
	}
	var id, actor uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind("SELECT t.connection_id,c.actor_id FROM agent_refresh_tokens t JOIN agent_connections c ON c.site_id=t.site_id AND c.connection_id=t.connection_id WHERE t.site_id=? AND t.token_digest=?"), s.id(in.SiteID), in.RefreshHash[:]).Scan(&id, &actor)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentTokens{}, ErrNotFound
	}
	if err != nil {
		return AgentTokens{}, err
	}
	var result AgentTokens
	reused := false
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		reused = false
		grant, err := s.lockSiteUserGrant(ctx, tx, in.SiteID, actor)
		if err != nil {
			return err
		}
		if err := s.requireRemoteMCPConfig(ctx, tx, in.SiteID, in.Generation, in.Configuration); err != nil {
			return err
		}
		r, err := scanAgentRow(tx.QueryRowContext(ctx, s.bind("SELECT "+agentRowColumns+" FROM agent_connections WHERE site_id=? AND connection_id=? AND actor_id=? FOR UPDATE"), s.id(in.SiteID), s.id(id), s.id(actor)))
		if err != nil {
			return err
		}
		var used sql.NullTime
		err = tx.QueryRowContext(ctx, s.bind("SELECT used_at FROM agent_refresh_tokens WHERE site_id=? AND token_digest=? AND connection_id=? FOR UPDATE"), s.id(in.SiteID), in.RefreshHash[:], s.id(id)).Scan(&used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if used.Valid {
			reused = true
			if r.revoked.Valid {
				return nil
			}
			return s.revokeAgentConnections(ctx, tx, in.SiteID, "connection_id=?", s.id(id), AgentRevokedRefreshUse)
		}
		if !r.consumed || !now.Add(time.Second).Before(r.expires) || r.client != in.ClientID || r.resource != in.Resource || narrowed&^r.scopes != 0 {
			return ErrNotFound
		}
		if err := s.checkAgentRow(ctx, tx, in.SiteID, r, grant, in.Generation, in.Configuration, now); err != nil {
			return err
		}
		scopes := r.scopes
		if narrowed != 0 {
			scopes = narrowed
		}
		effective := scopes & agentEligible(grant)
		if effective == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE agent_refresh_tokens SET used_at=? WHERE site_id=? AND token_digest=? AND used_at IS NULL"), now, s.id(in.SiteID), in.RefreshHash[:]); err != nil {
			return err
		}
		if err := s.insertAgentRefresh(ctx, tx, in.SiteID, id, in.NewRefreshHash, now); err != nil {
			return err
		}
		access := agentAccessDeadline(now, r.expires)
		updated, err := tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET access_digest=?,access_expires_at=?,capabilities=?,last_used_at=? WHERE site_id=? AND connection_id=? AND revoked_at IS NULL"), in.AccessDigest[:], access, int64(scopes), now, s.id(in.SiteID), s.id(id))
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if n, err := updated.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrConflict, err)
		}
		result = AgentTokens{ConnectionID: id, AccessExpiresAt: access, Scopes: capabilityNames(effective)}
		return nil
	})
	if err != nil {
		return AgentTokens{}, err
	}
	if reused {
		return AgentTokens{}, ErrNotFound
	}
	return result, nil
}

// IsAgentToken reports whether a bearer digest names an agent connection's
// current access token. It authorizes nothing.
func (s *Store) IsAgentToken(ctx context.Context, a RemoteMCPAuthority) (bool, error) {
	if !a.valid() {
		return false, nil
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM agent_connections WHERE site_id=? AND access_digest=?)"), s.id(a.SiteID), a.TokenDigest[:]).Scan(&exists)
	return exists, err
}

// lockAgentConnection resolves an access token to its live connection and
// returns the user's current access narrowed to the granted scopes.
func (s *Store) lockAgentConnection(ctx context.Context, tx *sql.Tx, a RemoteMCPAuthority) (Access, time.Time, agentGrant, error) {
	if !a.valid() {
		return Access{}, time.Time{}, agentGrant{}, ErrNotFound
	}
	var id, actor uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT connection_id,actor_id FROM agent_connections WHERE site_id=? AND access_digest=?"), s.id(a.SiteID), a.TokenDigest[:]).Scan(&id, &actor)
	if errors.Is(err, sql.ErrNoRows) {
		return Access{}, time.Time{}, agentGrant{}, ErrNotFound
	}
	if err != nil {
		return Access{}, time.Time{}, agentGrant{}, err
	}
	grant, err := s.lockSiteUserGrant(ctx, tx, a.SiteID, actor)
	if err != nil {
		return Access{}, time.Time{}, agentGrant{}, err
	}
	if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
		return Access{}, time.Time{}, agentGrant{}, err
	}
	r, err := scanAgentRow(tx.QueryRowContext(ctx, s.bind("SELECT "+agentRowColumns+" FROM agent_connections WHERE site_id=? AND connection_id=? AND actor_id=? AND access_digest=?"+s.shareLock()), s.id(a.SiteID), s.id(id), s.id(actor), a.TokenDigest[:]))
	if err != nil {
		return Access{}, time.Time{}, agentGrant{}, err
	}
	now := s.now().UTC()
	if !r.consumed || !r.accessExpires.Valid || !now.Before(r.accessExpires.Time) || r.resource != a.Resource {
		return Access{}, time.Time{}, agentGrant{}, ErrNotFound
	}
	if err := s.checkAgentRow(ctx, tx, a.SiteID, r, grant, a.Generation, a.Configuration, now); err != nil {
		return Access{}, time.Time{}, agentGrant{}, err
	}
	acc := agentGrantsOf(grant).Access().narrowCapabilities(r.scopes)
	deadline := minExpiry(minRemoteDeadline(r.accessExpires.Time.UTC(), r.expires), grant.NextExpiry)
	s.noteIssuerAgentProof(ctx, tx, a, acc, deadline, r.epoch.UUID)
	return acc, deadline, agentGrant{id: r.id, actor: r.actor, epoch: r.epoch.UUID, client: r.name, scopes: r.scopes, direct: r.direct, expires: deadline}, nil
}

// AgentSession is what one MCP request may do through an agent connection.
type AgentSession struct {
	ConnectionID, ActorID uuid.UUID
	ClientName            string
	Account               string
	Locale                string
	DirectPublication     bool
	Scopes                []string
	Access                Access
	Epoch                 uuid.UUID
	Operations            machineops.Set
	ExpiresAt             time.Time
}

// ReadAgentSession checks the connection now and derives the operations it
// may run: those whose capability both the user's current role and the
// granted scopes hold. Publication operations stay listed; without direct
// execution the MCP layer turns them into approval requests.
func (s *Store) ReadAgentSession(ctx context.Context, a RemoteMCPAuthority) (AgentSession, error) {
	var out AgentSession
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		acc, deadline, g, err := s.lockAgentConnection(ctx, tx, a)
		if err != nil {
			return err
		}
		entries := []machineops.Entry{}
		for _, definition := range machineops.Definitions() {
			if definition.BindingKind == "per_call" && allowsOperationAccess(acc, definition.ID) {
				entries = append(entries, machineops.Entry{ID: definition.ID, SemanticVersion: definition.SemanticVersion})
			}
		}
		set, err := operationSet(entries)
		if err != nil {
			return err
		}
		var account string
		if err := tx.QueryRowContext(ctx, s.bind("SELECT username FROM site_users WHERE site_id=? AND user_id=?"), s.id(a.SiteID), s.id(g.actor)).Scan(&account); err != nil {
			return err
		}
		out = AgentSession{ConnectionID: g.id, ActorID: g.actor, ClientName: g.client, Account: account, Locale: acc.locale(), DirectPublication: g.direct,
			Scopes: capabilityNames(delegableAreas(acc.held()) & g.scopes), Access: acc, Epoch: g.epoch, Operations: set, ExpiresAt: deadline}
		return nil
	})
	if err != nil {
		return AgentSession{}, err
	}
	s.noteAgentUse(ctx, a.SiteID, out.ConnectionID)
	return out, nil
}

// operationSet accepts a connection or key without any operation: themes and
// downloads have tools of their own and no entry in the registry.
func operationSet(entries []machineops.Entry) (machineops.Set, error) {
	if len(entries) == 0 {
		return machineops.Set{}, nil
	}
	set, err := machineops.FromEntries(entries)
	if err != nil {
		return machineops.Set{}, ErrInvalid
	}
	return set, nil
}

// RemoteMCPSitePermissions is the operation set of ReadAgentSession.
func (s *Store) RemoteMCPSitePermissions(ctx context.Context, a RemoteMCPAuthority) (machineops.Set, error) {
	session, err := s.ReadAgentSession(ctx, a)
	if err != nil {
		return machineops.Set{}, err
	}
	return session.Operations, nil
}

// noteAgentUse records the last use at most once a minute. It is best effort
// and never part of an authorization decision.
func (s *Store) noteAgentUse(ctx context.Context, site, id uuid.UUID) {
	now := s.now().UTC().Truncate(time.Microsecond)
	_, _ = s.db.ExecContext(ctx, s.bind("UPDATE agent_connections SET last_used_at=? WHERE site_id=? AND connection_id=? AND (last_used_at IS NULL OR last_used_at<?)"), now, s.id(site), s.id(id), now.Add(-time.Minute))
}

func (s *Store) lockDeskSession(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (UserGrant, time.Time, error) {
	if a.Kind != EditorialSession || !a.valid() {
		return UserGrant{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, time.Time{}, ErrEditorialCredentials
	}
	return grant, expiry, err
}

func agentStatus(row AgentConnection, consumed bool, codeExpires, now time.Time) string {
	switch {
	case row.RevokedAt != nil:
		return "revoked"
	case !now.Before(row.ExpiresAt):
		return "expired"
	case !consumed && !now.Before(codeExpires):
		return "expired"
	case !consumed:
		return "pending"
	}
	return "active"
}

// ListAgentConnections lists the session user's own connections, or with all
// set every site connection for a user manager. Newest first.
func (s *Store) ListAgentConnections(ctx context.Context, a EditorialAuthority, all bool, before uuid.UUID, limit int) ([]AgentConnection, bool, error) {
	if limit < 1 || limit > 100 {
		return nil, false, ErrInvalid
	}
	items := []AgentConnection{}
	more := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if all && !grant.Access().Site(CapUsers) {
			return ErrForbidden
		}
		where := "c.site_id=?"
		args := []any{s.id(a.SiteID)}
		if !all {
			where += " AND c.actor_id=?"
			args = append(args, s.id(a.ActorID))
		}
		if before != uuid.Nil {
			where += " AND (c.approved_at<(SELECT approved_at FROM agent_connections WHERE site_id=? AND connection_id=?) OR (c.approved_at=(SELECT approved_at FROM agent_connections WHERE site_id=? AND connection_id=?) AND c.connection_id<?))"
			args = append(args, s.id(a.SiteID), s.id(before), s.id(a.SiteID), s.id(before), s.id(before))
		}
		args = append(args, limit+1)
		rows, err := tx.QueryContext(ctx, s.bind("SELECT c.connection_id,c.actor_id,u.username,c.client_id,c.client_name,c.redirect_uri,c.capabilities,c.direct_publication,c.code_consumed,c.code_expires_at,c.approved_at,c.expires_at,c.last_used_at,c.revoked_at,c.revoked_reason FROM agent_connections c JOIN site_users u ON u.site_id=c.site_id AND u.user_id=c.actor_id WHERE "+where+" ORDER BY c.approved_at DESC,c.connection_id DESC LIMIT ?"), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		now := s.now().UTC()
		for rows.Next() {
			var row AgentConnection
			var account sql.NullString
			var bits RoleCapabilities
			var consumed bool
			var codeExpires time.Time
			var used, revoked sql.NullTime
			var reason sql.NullString
			if err := rows.Scan(&row.ID, &row.ActorID, &account, &row.ClientID, &row.ClientName, &row.RedirectURI, &bits, &row.DirectPublication, &consumed, &codeExpires, &row.ApprovedAt, &row.ExpiresAt, &used, &revoked, &reason); err != nil {
				return err
			}
			if len(items) == limit {
				more = true
				break
			}
			if all {
				row.Account = account.String
			}
			row.Scopes = capabilityNames(bits & areaCapabilities)
			row.ApprovedAt, row.ExpiresAt = row.ApprovedAt.UTC(), row.ExpiresAt.UTC()
			if used.Valid {
				t := used.Time.UTC()
				row.LastUsedAt = &t
			}
			if revoked.Valid {
				t := revoked.Time.UTC()
				row.RevokedAt = &t
				row.RevokedReason = reason.String
			}
			row.Status = agentStatus(row, consumed, codeExpires.UTC(), now)
			items = append(items, row)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return items, more, nil
}

// RevokeAgentConnection ends one connection: the session user's own, or any
// for a site-wide user manager. Repeating it is safe.
func (s *Store) RevokeAgentConnection(ctx context.Context, a EditorialAuthority, id uuid.UUID) error {
	if id == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		var owner uuid.UUID
		var revoked sql.NullTime
		err = tx.QueryRowContext(ctx, s.bind("SELECT actor_id,revoked_at FROM agent_connections WHERE site_id=? AND connection_id=? FOR UPDATE"), s.id(a.SiteID), s.id(id)).Scan(&owner, &revoked)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		reason := AgentRevokedByUser
		if owner != a.ActorID {
			if !grant.Access().Site(CapUsers) {
				return ErrNotFound
			}
			if err := s.requireManagedAccount(ctx, tx, a.SiteID, grant, owner); err != nil {
				return ErrForbidden
			}
			reason = AgentRevokedByOperator
		}
		if !revoked.Valid {
			if err := s.revokeAgentConnections(ctx, tx, a.SiteID, "connection_id=?", s.id(id), reason); err != nil {
				return err
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// SetAgentDirectPublication toggles inbox review for all agentApprovalOperations.
// Only a site-wide user manager with publishing rights can change it.
// Each operation still requires its own capability and scope.
func (s *Store) SetAgentDirectPublication(ctx context.Context, a EditorialAuthority, id uuid.UUID, direct bool) error {
	if id == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapUsers) || !grant.Access().Site(CapPublish) {
			return ErrForbidden
		}
		var owner uuid.UUID
		var scopes RoleCapabilities
		err = tx.QueryRowContext(ctx, s.bind("SELECT actor_id,capabilities FROM agent_connections WHERE site_id=? AND connection_id=? AND revoked_at IS NULL AND expires_at>? FOR UPDATE"),
			s.id(a.SiteID), s.id(id), s.now().UTC()).Scan(&owner, &scopes)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := s.requireManagedAccount(ctx, tx, a.SiteID, grant, owner); err != nil {
			return ErrForbidden
		}
		if direct {
			if scopes&capSettings != 0 && !grant.Access().Site(CapSettings) {
				return ErrForbidden
			}
			if scopes&capThemes != 0 && !grant.Access().Site(CapThemes) {
				return ErrForbidden
			}
		}
		result, err := tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET direct_publication=? WHERE site_id=? AND connection_id=? AND revoked_at IS NULL AND expires_at>?"), direct, s.id(a.SiteID), s.id(id), s.now().UTC())
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrNotFound, err)
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// revokeAgentConnections ends the live connections matching a predicate and
// forgets their token digests. Their refresh tokens are kept, used or not, so
// a stolen copy presented later is still recognized and refused.
func (s *Store) revokeAgentConnections(ctx context.Context, tx *sql.Tx, site uuid.UUID, predicate string, value any, reason string) error {
	if err := s.expireConnectionRequests(ctx, tx, site, predicate, value); err != nil {
		return err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	_, err := tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET revoked_at=?,revoked_reason=?,access_digest=NULL,access_expires_at=NULL,code_consumed=FALSE WHERE site_id=? AND revoked_at IS NULL AND "+predicate), now, reason, s.id(site), value)
	return err
}

// revokeUserAgentConnections ends every live connection of a user when they
// sign out everywhere. A plain desk sign-out ends only that browser session:
// connections may last up to 30 days, and each has its own revoke.
func (s *Store) revokeUserAgentConnections(ctx context.Context, tx *sql.Tx, site, user uuid.UUID) error {
	return s.revokeAgentConnections(ctx, tx, site, "actor_id=?", s.id(user), AgentRevokedSignOut)
}
