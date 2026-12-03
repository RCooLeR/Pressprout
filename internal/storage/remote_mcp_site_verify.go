package storage

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"strings"
	"time"
)

// Child hydration happens after each bounded parent cursor is closed. This is
// also valid for restore's single-connection MySQL transaction/reader setup.
func (s *Store) verifyRemoteMCPOperationState(ctx context.Context) error {
	if err := s.verifyRemoteMCPCrossShapes(ctx, s.db, nil); err != nil {
		return err
	}
	var bad bool
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM (SELECT site_id FROM remote_mcp_grants UNION ALL SELECT site_id FROM remote_mcp_site_grants) g GROUP BY site_id HAVING COUNT(*)>?)"), remoteMCPGrantLimit).Scan(&bad); err != nil {
		return err
	}
	if bad {
		return errors.New("remote MCP authorization quota exceeded")
	}
	for _, pair := range []struct{ child, parent, column string }{{"remote_mcp_pending_operations", "remote_mcp_pending", "pending_id"}, {"remote_mcp_site_grant_operations", "remote_mcp_site_grants", "grant_id"}} {
		q := "SELECT EXISTS(SELECT 1 FROM " + pair.child + " o LEFT JOIN " + pair.parent + " p ON p.site_id=o.site_id AND p." + pair.column + "=o." + pair.column + " WHERE p." + pair.column + " IS NULL)"
		if err := s.db.QueryRowContext(ctx, q).Scan(&bad); err != nil {
			return err
		}
		if bad {
			return errors.New("orphaned remote MCP operation")
		}
	}
	for _, table := range []string{"remote_mcp_pending", "remote_mcp_site_grants"} {
		column, child := "pending_id", "remote_mcp_pending_operations"
		if table == "remote_mcp_site_grants" {
			column, child = "grant_id", "remote_mcp_site_grant_operations"
		}
		var afterSite, afterID uuid.UUID
		have := false
		for {
			q := "SELECT site_id," + column + ",requested_scopes FROM " + table
			args := []any{}
			if have {
				q += " WHERE (site_id>? OR (site_id=? AND " + column + ">?))"
				args = []any{s.id(afterSite), s.id(afterSite), s.id(afterID)}
			}
			q += " ORDER BY site_id," + column + " LIMIT 128"
			rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
			if err != nil {
				return err
			}
			type parent struct {
				site, id  uuid.UUID
				requested string
			}
			batch := []parent{}
			for rows.Next() {
				var p parent
				if err := rows.Scan(&p.site, &p.id, &p.requested); err != nil {
					rows.Close()
					return err
				}
				batch = append(batch, p)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			for _, p := range batch {
				if strings.HasPrefix(p.requested, "admin:") {
					set, err := s.readRemoteMCPOperations(ctx, s.db, child, p.site, p.id)
					if err != nil || !remoteSiteScopesAllow(set, p.requested) {
						return errors.New("invalid remote MCP exact operations")
					}
				} else {
					if table != "remote_mcp_pending" {
						return errors.New("invalid remote MCP site scopes")
					}
					if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM "+child+" WHERE site_id=? AND "+column+"=?)"), s.id(p.site), s.id(p.id)).Scan(&bad); err != nil {
						return err
					}
					if bad {
						return errors.New("article pending has site operations")
					}
				}
				afterSite, afterID = p.site, p.id
				have = true
			}
			if len(batch) < 128 {
				break
			}
		}
	}
	var site, id uuid.UUID
	have := false
	for {
		q := `SELECT site_id,grant_id,actor_id,restore_epoch,grant_format,config_generation,config_digest,session_digest,code_digest,token_digest,code_consumed,approved_at,code_expires_at,expires_at,client_id,redirect_uri,resource_uri,challenge,requested_scopes FROM remote_mcp_site_grants`
		args := []any{}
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
			var actor uuid.UUID
			var epoch *uuid.UUID
			var format int
			var generation int64
			var config, session, code, token []byte
			var consumed bool
			var approved, codeExpiry, expiry time.Time
			var client, redirect, resource, challenge, requested string
			if err := rows.Scan(&site, &id, &actor, &epoch, &format, &generation, &config, &session, &code, &token, &consumed, &approved, &codeExpiry, &expiry, &client, &redirect, &resource, &challenge, &requested); err != nil {
				rows.Close()
				return err
			}
			var fingerprint [32]byte
			copy(fingerprint[:], config)
			protocol := RemoteMCPPending{SiteID: site, ID: id, Generation: generation, Configuration: fingerprint, BrowserDigest: [32]byte{1}, ClientID: client, RedirectURI: redirect, Resource: resource, Challenge: challenge, RequestedScopes: requested}
			if site == uuid.Nil || id == uuid.Nil || actor == uuid.Nil || epoch != nil && *epoch == uuid.Nil || format != remoteMCPSiteGrantFormat || !nonzeroRemoteDigest(config) || !nonzeroRemoteDigest(session) || !nonzeroRemoteDigest(code) || consumed && !nonzeroRemoteDigest(token) || !consumed && token != nil || !validRemotePending(protocol) || !strings.HasPrefix(requested, "admin:") || !codeExpiry.After(approved) || codeExpiry.After(approved.Add(remoteMCPCodeLifetime)) || expiry.Before(codeExpiry) || expiry.After(approved.Add(remoteMCPGrantLifetime)) || approved.Year() < 1000 || expiry.Year() > 9998 {
				rows.Close()
				return errors.New("invalid remote MCP site grant state")
			}
			have = true
			n++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if n < 128 {
			break
		}
	}
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM remote_mcp_site_grants r LEFT JOIN remote_mcp_admission c ON c.site_id=r.site_id WHERE c.site_id IS NULL OR r.config_generation>c.generation)").Scan(&bad); err != nil {
		return err
	}
	if bad {
		return errors.New("invalid remote MCP site configuration binding")
	}
	return nil
}
