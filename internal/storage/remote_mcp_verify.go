package storage

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

func nonzeroRemoteDigest(value []byte) bool {
	if len(value) != 32 {
		return false
	}
	var combined byte
	for _, b := range value {
		combined |= b
	}
	return combined != 0
}

// VerifyRemoteMCPState checks bounded persisted authorization facts before restore release.
func (s *Store) VerifyRemoteMCPState(ctx context.Context) error {
	var bad bool
	// Validate each configuration row, including disabled rows retained after restore.
	var after uuid.UUID
	haveConfig := false
	for {
		q := "SELECT site_id,generation,enabled,config_digest FROM remote_mcp_admission"
		var args []any
		if haveConfig {
			q += " WHERE site_id>?"
			args = []any{s.id(after)}
		}
		q += " ORDER BY site_id LIMIT 128"
		rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var site uuid.UUID
			var generation int64
			var enabled bool
			var digest []byte
			if err := rows.Scan(&site, &generation, &enabled, &digest); err != nil {
				rows.Close()
				return err
			}
			if site == uuid.Nil || generation < 0 || (enabled && (generation < 1 || !nonzeroRemoteDigest(digest))) || (!enabled && digest != nil) {
				rows.Close()
				return errors.New("invalid remote MCP configuration")
			}
			after = site
			haveConfig = true
			n++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if n < 128 {
			break
		}
	}
	for _, table := range []string{"remote_mcp_pending", "remote_mcp_grants"} {
		q := "SELECT EXISTS (SELECT 1 FROM " + table + " GROUP BY site_id HAVING COUNT(*)>?)"
		cap := remoteMCPPendingLimit
		if table == "remote_mcp_grants" {
			cap = remoteMCPGrantLimit
		}
		if err := s.db.QueryRowContext(ctx, s.bind(q), cap).Scan(&bad); err != nil {
			return err
		}
		if bad {
			return errors.New("remote MCP authorization quota exceeded")
		}
	}
	var site, id uuid.UUID
	have := false
	for {
		q := `SELECT ` + remotePendingColumns + ` FROM remote_mcp_pending`
		var args []any
		if have {
			q += ` WHERE (site_id>? OR (site_id=? AND pending_id>?))`
			args = []any{s.id(site), s.id(site), s.id(id)}
		}
		q += ` ORDER BY site_id,pending_id LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var p RemoteMCPPending
			var config, browser []byte
			var state *string
			if err := rows.Scan(&p.SiteID, &p.ID, &config, &p.Generation, &browser, &p.ClientID, &p.RedirectURI, &p.Resource, &p.Challenge, &p.RequestedScopes, &state, &p.CreatedAt, &p.ExpiresAt); err != nil {
				rows.Close()
				return err
			}
			if !nonzeroRemoteDigest(config) || !nonzeroRemoteDigest(browser) {
				rows.Close()
				return errors.New("invalid remote MCP pending digest")
			}
			copy(p.Configuration[:], config)
			copy(p.BrowserDigest[:], browser)
			p.State = state
			if !validRemotePending(p) || !p.ExpiresAt.After(p.CreatedAt) || p.ExpiresAt.After(p.CreatedAt.Add(remoteMCPPendingLifetime)) || p.CreatedAt.Year() < 1000 || p.ExpiresAt.Year() > 9998 {
				rows.Close()
				return errors.New("invalid remote MCP pending state")
			}
			site, id = p.SiteID, p.ID
			have = true
			n++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if n < 128 {
			break
		}
	}
	site, id = uuid.Nil, uuid.Nil
	have = false
	for {
		q := `SELECT site_id,grant_id,actor_id,content_id,config_generation,config_digest,session_digest,code_digest,token_digest,code_consumed,approved_at,code_expires_at,expires_at,content_version,draft_revision,share_text,share_seo,share_media,full_read,save_draft,read_history,grant_format,client_id,redirect_uri,resource_uri,challenge FROM remote_mcp_grants`
		var args []any
		if have {
			q += ` WHERE (site_id>? OR (site_id=? AND grant_id>?))`
			args = []any{s.id(site), s.id(site), s.id(id)}
		}
		q += ` ORDER BY site_id,grant_id LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var rowSite, rowID, actor, contentID uuid.UUID
			var generation, version, revision int64
			var config, session, code, token []byte
			var consumed, text, seo, media, full, save, history bool
			var format int
			var client, redirect, resource, challenge string
			var approved, codeExpiry, expiry time.Time
			if err := rows.Scan(&rowSite, &rowID, &actor, &contentID, &generation, &config, &session, &code, &token, &consumed, &approved, &codeExpiry, &expiry, &version, &revision, &text, &seo, &media, &full, &save, &history, &format, &client, &redirect, &resource, &challenge); err != nil {
				rows.Close()
				return err
			}
			var scopes []string
			if text {
				scopes = append(scopes, "article:text")
			}
			if seo {
				scopes = append(scopes, "article:seo")
			}
			if media {
				scopes = append(scopes, "article:media")
			}
			if full {
				scopes = append(scopes, "article:full-read")
			}
			if save {
				scopes = append(scopes, "article:save")
			}
			if history {
				scopes = append(scopes, "article:history")
			}
			if !validRemoteGrantScope(format, EditorialMCPScope{ShareText: text, ShareSEO: seo, ShareMedia: media, ShareFullRead: full, ShareSave: save, ShareHistory: history}) {
				rows.Close()
				return errors.New("invalid remote MCP grant format or scope")
			}
			var fingerprint [32]byte
			if len(config) == 32 {
				copy(fingerprint[:], config)
			}
			protocol := RemoteMCPPending{SiteID: rowSite, ID: rowID, Generation: generation, Configuration: fingerprint, BrowserDigest: [32]byte{1}, ClientID: client, RedirectURI: redirect, Resource: resource, Challenge: challenge, RequestedScopes: strings.Join(scopes, " ")}
			if !validRemotePending(protocol) {
				rows.Close()
				return errors.New("invalid remote MCP grant protocol state")
			}
			if rowSite == uuid.Nil || rowID == uuid.Nil || actor == uuid.Nil || contentID == uuid.Nil || generation < 1 || version < 1 || revision < 1 || !nonzeroRemoteDigest(config) || !nonzeroRemoteDigest(session) || !nonzeroRemoteDigest(code) || (consumed && !nonzeroRemoteDigest(token)) || (!consumed && token != nil) || (!text && !seo && !media && !full) || !codeExpiry.After(approved) || codeExpiry.After(approved.Add(remoteMCPCodeLifetime)) || expiry.Before(codeExpiry) || expiry.After(approved.Add(remoteMCPGrantLifetime)) || approved.Year() < 1000 || expiry.Year() > 9998 {
				rows.Close()
				return errors.New("invalid remote MCP grant state")
			}
			site, id = rowSite, rowID
			have = true
			n++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if n < 128 {
			break
		}
	}
	for _, table := range []string{"remote_mcp_pending", "remote_mcp_grants"} {
		q := "SELECT EXISTS (SELECT 1 FROM " + table + " r LEFT JOIN remote_mcp_admission c ON c.site_id=r.site_id WHERE c.site_id IS NULL OR r.config_generation>c.generation)"
		if err := s.db.QueryRowContext(ctx, q).Scan(&bad); err != nil {
			return err
		}
		if bad {
			return errors.New("invalid remote MCP configuration binding")
		}
	}
	return s.verifyAgentState(ctx)
}

// verifyAgentState checks agent connections before restore release: each is
// bound to an existing configuration generation.
func (s *Store) verifyAgentState(ctx context.Context) error {
	var bad bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_connections r LEFT JOIN remote_mcp_admission c ON c.site_id=r.site_id WHERE c.site_id IS NULL OR r.config_generation>c.generation)").Scan(&bad); err != nil {
		return err
	}
	if bad {
		return errors.New("invalid agent connection configuration binding")
	}
	return nil
}
