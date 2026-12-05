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

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
)

// MaxAgentClientDomains bounds the operator's client host allowlist.
const MaxAgentClientDomains = 32

// AgentSettings is the site switch for agent connections and the hosts whose
// client ID metadata documents may register. Clients configured in the
// remote MCP file are the operator's own list and need no host entry.
type AgentSettings struct {
	ConnectionsEnabled bool     `json:"connections_enabled"`
	AnyClient          bool     `json:"any_client"`
	ClientDomains      []string `json:"client_domains"`
	Version            int64    `json:"version"`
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
	if len(in.ClientDomains) > MaxAgentClientDomains {
		return AgentSettings{}, ErrInvalid
	}
	out := AgentSettings{ConnectionsEnabled: in.ConnectionsEnabled, AnyClient: in.AnyClient, ClientDomains: []string{}}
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

func (s *Store) agentSettings(ctx context.Context, q revisionReader, site uuid.UUID) (AgentSettings, error) {
	var out AgentSettings
	var domains string
	err := q.QueryRowContext(ctx, s.bind("SELECT connections_enabled,any_client,client_domains,settings_version FROM agent_settings WHERE site_id=?"), s.id(site)).Scan(&out.ConnectionsEnabled, &out.AnyClient, &domains, &out.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentSettings{ClientDomains: []string{}}, nil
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
// them has connections turned off.
func (s *Store) AgentSettings(ctx context.Context, site uuid.UUID) (AgentSettings, error) {
	if site == uuid.Nil {
		return AgentSettings{}, ErrInvalid
	}
	return s.agentSettings(ctx, s.db, site)
}

// SetAgentSettings saves the agent settings for a desk session holding the
// settings capability site-wide. Turning connections off, or removing a host,
// ends the affected connections on their next call. No agent credential can
// reach this write.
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
		if !grant.Allows("settings", "") {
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
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO agent_settings(site_id,connections_enabled,any_client,client_domains,settings_version) VALUES(?,?,?,?,1)"), s.id(a.SiteID), normalized.ConnectionsEnabled, normalized.AnyClient, domains)
			if uniqueViolation(err) {
				return ErrConflict
			}
		} else {
			var result sql.Result
			result, err = tx.ExecContext(ctx, s.bind("UPDATE agent_settings SET connections_enabled=?,any_client=?,client_domains=?,settings_version=? WHERE site_id=? AND settings_version=?"), normalized.ConnectionsEnabled, normalized.AnyClient, domains, normalized.Version, s.id(a.SiteID), expected)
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

// revokeDisallowedAgents ends, for good, the live connections the new
// settings no longer allow: every one when connections are turned off, else
// those whose client ID metadata document host is no longer allowed. Turning
// the switch on again does not revive them.
func (s *Store) revokeDisallowedAgents(ctx context.Context, tx *sql.Tx, site uuid.UUID, settings AgentSettings) error {
	if !settings.ConnectionsEnabled {
		return s.revokeAgentConnections(ctx, tx, site, "1=?", 1, AgentRevokedSettings)
	}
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
