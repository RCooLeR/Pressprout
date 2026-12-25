package storage

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
)

// MaxAgentClientDomains bounds the operator's client host allowlist.
const MaxAgentClientDomains = 32

// AgentSettings names the hosts whose client ID metadata documents may
// register while the agents module is on, and how long a connection lives.
// Clients configured in the remote MCP file are the operator's own list and
// need no host entry.
type AgentSettings struct {
	AnyClient        bool     `json:"any_client"`
	AllowLoopbackDCR bool     `json:"allow_loopback_dcr"`
	ClientDomains    []string `json:"client_domains"`
	// ConnectionLifetimeHours bounds a connection from approval, refreshes
	// included: 1 to MaxAgentConnectionHours.
	ConnectionLifetimeHours int   `json:"connection_lifetime_hours"`
	Version                 int64 `json:"version"`
}

var ErrAgentsDisabled = errors.New("agent connections are turned off")
var ErrAgentClient = errors.New("this agent client is not allowed")

var agentDomainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// CanonicalAgentDomain accepts a lowercase DNS host name with at least two
// labels, never an IP address or a loopback name.
func CanonicalAgentDomain(value string) (string, bool) {
	if len(value) == 0 || len(value) > 253 || net.ParseIP(value) != nil || value == "localhost" || strings.HasSuffix(value, ".localhost") {
		return "", false
	}
	labels := strings.Split(value, ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, label := range labels {
		if !agentDomainLabel.MatchString(label) {
			return "", false
		}
	}
	return value, true
}

func normalizeAgentSettings(in AgentSettings) (AgentSettings, error) {
	if len(in.ClientDomains) > MaxAgentClientDomains || in.ConnectionLifetimeHours < 1 || in.ConnectionLifetimeHours > MaxAgentConnectionHours {
		return AgentSettings{}, ErrInvalid
	}
	out := AgentSettings{AnyClient: in.AnyClient, AllowLoopbackDCR: in.AllowLoopbackDCR, ClientDomains: []string{}, ConnectionLifetimeHours: in.ConnectionLifetimeHours}
	for _, domain := range in.ClientDomains {
		canonical, ok := CanonicalAgentDomain(domain)
		if !ok || slices.Contains(out.ClientDomains, canonical) {
			return AgentSettings{}, ErrInvalid
		}
		out.ClientDomains = append(out.ClientDomains, canonical)
	}
	slices.Sort(out.ClientDomains)
	if len(strings.Join(out.ClientDomains, " ")) > 2048 {
		return AgentSettings{}, ErrInvalid
	}
	return out, nil
}

// allowsClient reports whether a client may connect: a configured client
// always, a client ID metadata document only from an allowed host.
func (st AgentSettings) allowsClient(clientID string) bool {
	if IsDCRClientID(clientID) {
		return st.AllowLoopbackDCR
	}
	if !oauthserver.IsClientIDMetadataURL(clientID) {
		return true
	}
	if st.AnyClient {
		return true
	}
	u, err := url.Parse(clientID)
	return err == nil && slices.Contains(st.ClientDomains, u.Hostname())
}

// AllowsClient is the same check for the authorization endpoint, before a
// document is fetched.
func (st AgentSettings) AllowsClient(clientID string) bool { return st.allowsClient(clientID) }

// ConnectionLifetime is how long a connection approved now may live.
func (st AgentSettings) ConnectionLifetime() time.Duration {
	return time.Duration(st.ConnectionLifetimeHours) * time.Hour
}

func (s *Store) agentSettings(ctx context.Context, q revisionReader, site uuid.UUID) (AgentSettings, error) {
	var out AgentSettings
	var domains string
	err := q.QueryRowContext(ctx, s.bind("SELECT any_client,allow_loopback_dcr,client_domains,connection_lifetime_hours,settings_version FROM agent_settings WHERE site_id=?"), s.id(site)).
		Scan(&out.AnyClient, &out.AllowLoopbackDCR, &domains, &out.ConnectionLifetimeHours, &out.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentSettings{ClientDomains: []string{}, ConnectionLifetimeHours: DefaultAgentConnectionHours}, nil
	}
	if err != nil {
		return AgentSettings{}, err
	}
	out.ClientDomains = []string{}
	if domains != "" {
		out.ClientDomains = strings.Split(domains, " ")
	}
	normalized, err := normalizeAgentSettings(out)
	if err != nil || out.Version < 1 {
		return AgentSettings{}, ErrInvalid
	}
	normalized.Version = out.Version
	return normalized, nil
}

// AgentSettings reads the site's agent settings; a site that never saved
// them allows only the clients of the remote MCP file, for eight hours.
func (s *Store) AgentSettings(ctx context.Context, site uuid.UUID) (AgentSettings, error) {
	if site == uuid.Nil {
		return AgentSettings{}, ErrInvalid
	}
	return s.agentSettings(ctx, s.db, site)
}

// SetAgentSettings saves the agent settings for a desk session holding the
// settings capability site-wide. Removing a host ends the affected
// connections on their next call, and a shorter lifetime shortens live
// connections too. No agent credential can reach this write.
func (s *Store) SetAgentSettings(ctx context.Context, a EditorialAuthority, expected int64, in AgentSettings) (AgentSettings, error) {
	if a.Kind != EditorialSession || !a.valid() || expected < 0 || expected >= 9007199254740991 {
		return AgentSettings{}, ErrEditorialCredentials
	}
	normalized, err := normalizeAgentSettings(in)
	if err != nil {
		return AgentSettings{}, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if errors.Is(err, ErrNotFound) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapSettings) {
			return ErrForbidden
		}
		current, err := s.agentSettings(ctx, tx, a.SiteID)
		if err != nil {
			return err
		}
		if current.Version != expected {
			return ErrConflict
		}
		normalized.Version = expected + 1
		domains := strings.Join(normalized.ClientDomains, " ")
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO agent_settings(site_id,any_client,allow_loopback_dcr,client_domains,connection_lifetime_hours,settings_version) VALUES(?,?,?,?,?,1)"),
				s.id(a.SiteID), normalized.AnyClient, normalized.AllowLoopbackDCR, domains, normalized.ConnectionLifetimeHours)
			if uniqueViolation(err) {
				return ErrConflict
			}
		} else {
			var result sql.Result
			result, err = tx.ExecContext(ctx, s.bind("UPDATE agent_settings SET any_client=?,allow_loopback_dcr=?,client_domains=?,connection_lifetime_hours=?,settings_version=? WHERE site_id=? AND settings_version=?"),
				normalized.AnyClient, normalized.AllowLoopbackDCR, domains, normalized.ConnectionLifetimeHours, normalized.Version, s.id(a.SiteID), expected)
			if err == nil {
				if n, rowsErr := result.RowsAffected(); rowsErr != nil || n != 1 {
					err = errors.Join(ErrConflict, rowsErr)
				}
			}
		}
		if err != nil {
			return err
		}
		if err := s.revokeDisallowedAgents(ctx, tx, a.SiteID, normalized); err != nil {
			return err
		}
		if normalized.ConnectionLifetimeHours < current.ConnectionLifetimeHours {
			if err := s.shortenAgentConnections(ctx, tx, a.SiteID, normalized.ConnectionLifetime()); err != nil {
				return err
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return AgentSettings{}, err
	}
	return normalized, nil
}

// revokeDisallowedAgents ends, for good, the live connections whose client ID
// metadata document host the new settings no longer allow. Allowing the host
// again does not revive them.
func (s *Store) revokeDisallowedAgents(ctx context.Context, tx *sql.Tx, site uuid.UUID, settings AgentSettings) error {
	rows, err := tx.QueryContext(ctx, s.bind("SELECT connection_id,client_id FROM agent_connections WHERE site_id=? AND revoked_at IS NULL"), s.id(site))
	if err != nil {
		return err
	}
	ended := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		var client string
		if err := rows.Scan(&id, &client); err != nil {
			rows.Close()
			return err
		}
		if !settings.allowsClient(client) {
			ended = append(ended, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ended {
		if err := s.revokeAgentConnections(ctx, tx, site, "connection_id=?", s.id(id), AgentRevokedSettings); err != nil {
			return err
		}
	}
	return nil
}

// shortenAgentConnections brings the live connections within a shorter
// lifetime, so the listed end is the real one. A longer lifetime applies only
// to connections approved afterwards.
func (s *Store) shortenAgentConnections(ctx context.Context, tx *sql.Tx, site uuid.UUID, lifetime time.Duration) error {
	now := s.now().UTC().Truncate(time.Microsecond)
	rows, err := tx.QueryContext(ctx, s.bind("SELECT connection_id,approved_at,expires_at FROM agent_connections WHERE site_id=? AND revoked_at IS NULL AND expires_at>?"), s.id(site), now)
	if err != nil {
		return err
	}
	type change struct {
		id     uuid.UUID
		expiry time.Time
	}
	changes := []change{}
	for rows.Next() {
		var id uuid.UUID
		var approved, expires time.Time
		if err := rows.Scan(&id, &approved, &expires); err != nil {
			rows.Close()
			return err
		}
		if limit := approved.UTC().Add(lifetime); expires.UTC().After(limit) {
			changes = append(changes, change{id, limit})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET expires_at=? WHERE site_id=? AND connection_id=? AND revoked_at IS NULL"), c.expiry, s.id(site), s.id(c.id)); err != nil {
			return err
		}
	}
	return nil
}
