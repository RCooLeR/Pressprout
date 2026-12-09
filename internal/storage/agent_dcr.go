package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

const (
	// DCRClientIDPrefix distinguishes loopback-only dynamically registered clients
	// from pre-registered static clients and HTTPS Client ID Metadata Document URLs.
	DCRClientIDPrefix  = "dcr1_"
	MaxSiteDCRClients  = 128
	MaxDCRRedirectURIs = 8
	DCRClientLifetime  = 30 * 24 * time.Hour
)

// AgentDCRClient is a bounded, public PKCE-only native client registered via
// POST /oauth/register with strictly loopback redirect URIs.
type AgentDCRClient struct {
	ClientID     string    `json:"client_id"`
	ClientName   string    `json:"client_name"`
	RedirectURIs []string  `json:"redirect_uris"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// IsDCRClientID reports whether id has the bounded loopback DCR client prefix.
func IsDCRClientID(id string) bool {
	if !strings.HasPrefix(id, DCRClientIDPrefix) || len(id) != len(DCRClientIDPrefix)+32 {
		return false
	}
	for _, r := range id[len(DCRClientIDPrefix):] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

// ValidateLoopbackRedirectURI accepts only plain http loopback redirect URIs
// (127.0.0.1, ::1, or localhost) without userinfo or fragments.
func ValidateLoopbackRedirectURI(raw string) (string, error) {
	if raw == "" || len(raw) > 512 || !utf8.ValidString(raw) {
		return "", ErrInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", ErrInvalid
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return "", ErrInvalid
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func cleanDCRClientName(name string) string {
	name = strings.TrimSpace(strings.ToValidUTF8(name, ""))
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 100 {
			break
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return "Local MCP client"
	}
	return cleaned
}

// RegisterAgentDCRClient registers a loopback-only public client when the site
// has both the Agents module and allow_loopback_dcr turned on.
func (s *Store) RegisterAgentDCRClient(ctx context.Context, site uuid.UUID, name string, redirectURIs []string) (AgentDCRClient, error) {
	if site == uuid.Nil || len(redirectURIs) == 0 || len(redirectURIs) > MaxDCRRedirectURIs {
		return AgentDCRClient{}, ErrInvalid
	}
	validated := make([]string, 0, len(redirectURIs))
	for _, raw := range redirectURIs {
		norm, err := ValidateLoopbackRedirectURI(raw)
		if err != nil {
			return AgentDCRClient{}, ErrInvalid
		}
		if !slices.Contains(validated, norm) {
			validated = append(validated, norm)
		}
	}
	encodedURIs, err := json.Marshal(validated)
	if err != nil {
		return AgentDCRClient{}, ErrInvalid
	}
	clientName := cleanDCRClientName(name)
	var out AgentDCRClient
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if !s.ModuleOn(ctx, builtinmodules.Agents) {
			return ErrAgentsDisabled
		}
		settings, err := s.agentSettings(ctx, tx, site)
		if err != nil {
			return err
		}
		if !settings.AllowLoopbackDCR {
			return ErrAgentClient
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM agent_dcr_clients WHERE site_id=? AND expires_at<=?"), s.id(site), now); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM agent_dcr_clients WHERE site_id=?"), s.id(site)).Scan(&count); err != nil {
			return err
		}
		if count >= MaxSiteDCRClients {
			return ErrConflict
		}
		var rawID [16]byte
		if _, err := rand.Read(rawID[:]); err != nil {
			return err
		}
		clientID := DCRClientIDPrefix + hex.EncodeToString(rawID[:])
		expires := now.Add(DCRClientLifetime)
		if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO agent_dcr_clients(site_id,client_id,client_name,redirect_uris,created_at,expires_at) VALUES(?,?,?,?,?,?)"),
			s.id(site), clientID, clientName, string(encodedURIs), now, expires); err != nil {
			return err
		}
		out = AgentDCRClient{
			ClientID:     clientID,
			ClientName:   clientName,
			RedirectURIs: validated,
			CreatedAt:    now,
			ExpiresAt:    expires,
		}
		return nil
	})
	if err != nil {
		return AgentDCRClient{}, err
	}
	return out, nil
}

// LookupAgentDCRClient returns an active loopback DCR client for the site.
func (s *Store) LookupAgentDCRClient(ctx context.Context, site uuid.UUID, clientID string) (AgentDCRClient, error) {
	if site == uuid.Nil || !IsDCRClientID(clientID) {
		return AgentDCRClient{}, ErrNotFound
	}
	var out AgentDCRClient
	var rawURIs string
	now := s.now().UTC()
	err := s.db.QueryRowContext(ctx, s.bind("SELECT client_id,client_name,redirect_uris,created_at,expires_at FROM agent_dcr_clients WHERE site_id=? AND client_id=? AND expires_at>?"),
		s.id(site), clientID, now).Scan(&out.ClientID, &out.ClientName, &rawURIs, &out.CreatedAt, &out.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentDCRClient{}, ErrNotFound
	}
	if err != nil {
		return AgentDCRClient{}, err
	}
	if err := json.Unmarshal([]byte(rawURIs), &out.RedirectURIs); err != nil || len(out.RedirectURIs) == 0 {
		return AgentDCRClient{}, ErrInvalid
	}
	out.CreatedAt, out.ExpiresAt = out.CreatedAt.UTC(), out.ExpiresAt.UTC()
	return out, nil
}
