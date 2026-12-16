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
	DCRClientIDPrefix       = "dcr1_"
	MaxSiteDCRClients       = 128
	MaxDCRRedirectURIs      = 8
	DCRClientLifetime       = 30 * 24 * time.Hour
	dcrRegistrationLifetime = 10 * time.Minute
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

// lockDCRSettings serializes admission, replacement and approval across replicas.
func (s *Store) lockDCRSettings(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	var allowed bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT allow_loopback_dcr FROM agent_settings WHERE site_id=? FOR UPDATE"), s.id(site)).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !allowed) {
		return ErrAgentClient
	}
	return err
}

// Consent is the only operation that can retain a registration for 30 days.
func (s *Store) approveDCRClient(ctx context.Context, tx *sql.Tx, site uuid.UUID, client string) error {
	if err := s.lockDCRSettings(ctx, tx, site); err != nil {
		return err
	}
	var expiry time.Time
	err := tx.QueryRowContext(ctx, s.bind("SELECT expires_at FROM agent_dcr_clients WHERE site_id=? AND client_id=? FOR UPDATE"), s.id(site), client).Scan(&expiry)
	now := s.now().UTC().Truncate(time.Microsecond)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !now.Before(expiry)) {
		return ErrAgentClient
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind("UPDATE agent_dcr_clients SET expires_at=? WHERE site_id=? AND client_id=?"), now.Add(DCRClientLifetime), s.id(site), client)
	return err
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
		if on, err := s.moduleOnTx(ctx, tx, builtinmodules.Agents); err != nil {
			return err
		} else if !on {
			return ErrAgentsDisabled
		}
		if err := s.lockDCRSettings(ctx, tx, site); err != nil {
			return err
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
			// Include old unapproved registrations issued with a 30-day TTL.
			// Prefer replacing a client that has not begun a consent flow.
			var oldest string
			err := tx.QueryRowContext(ctx, s.bind(`SELECT d.client_id FROM agent_dcr_clients d
				WHERE d.site_id=? AND NOT EXISTS (SELECT 1 FROM agent_connections c
					WHERE c.site_id=d.site_id AND c.client_id=d.client_id)
				ORDER BY CASE WHEN EXISTS (SELECT 1 FROM remote_mcp_pending p
					WHERE p.site_id=d.site_id AND p.client_id=d.client_id AND p.expires_at>?) THEN 1 ELSE 0 END,
					d.created_at,d.client_id LIMIT 1`), s.id(site), now).Scan(&oldest)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM agent_dcr_clients WHERE site_id=? AND client_id=?"), s.id(site), oldest); err != nil {
				return err
			}
		}
		var rawID [16]byte
		if _, err := rand.Read(rawID[:]); err != nil {
			return err
		}
		clientID := DCRClientIDPrefix + hex.EncodeToString(rawID[:])
		expires := now.Add(dcrRegistrationLifetime)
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
