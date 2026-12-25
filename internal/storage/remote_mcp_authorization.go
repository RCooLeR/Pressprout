package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// RemoteMCPAuthority is a hashed bearer and the resource it was issued for.
// It carries no session, roles, content or raw credential from an untrusted client.
type RemoteMCPAuthority struct {
	SiteID        uuid.UUID
	TokenDigest   [32]byte
	Configuration [32]byte
	Generation    int64
	Resource      string
}

func (a RemoteMCPAuthority) valid() bool {
	return a.SiteID != uuid.Nil && a.TokenDigest != [32]byte{} && a.Configuration != [32]byte{} && a.Generation > 0 && len(a.Resource) > 0 && len(a.Resource) <= 1024
}

type remoteMCPGrant struct {
	id, actor, content          uuid.UUID
	session                     [32]byte
	version, revision           int64
	text, seo, media            bool
	full, save, history         bool
	format                      int
	client, redirect, challenge string
	expires                     time.Time
	resource                    string
	revoked                     bool
}

func (s *Store) withRemoteMCP(ctx context.Context, a RemoteMCPAuthority, use func(*sql.Tx, remoteMCPGrant, editorialMCPArticle) error) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, sessionExpiry, g, err := s.lockRemoteMCPState(ctx, tx, a)
		if err != nil {
			return err
		}
		item, err := s.lockEditorialMCPArticle(ctx, tx, EditorialMCPBinding{SiteID: a.SiteID, ActorID: g.actor, ContentID: g.content, SessionDigest: g.session})
		if err != nil {
			return err
		}
		if !remoteScopeAllowsArticle(g.scope(), grant.Access(), item, g.content) || item.version != g.version || item.revision != g.revision {
			return ErrNotFound
		}
		if err := use(tx, g, item); err != nil {
			return err
		}
		if err := s.provisionPoint("remote-mcp:before-authority-commit"); err != nil {
			return err
		}
		if !remoteMCPCurrentTime(s.now(), g.expires, sessionExpiry) {
			return ErrNotFound
		}
		return nil
	})
}

// RemoteMCPPermissions rechecks current authority and may be used for private, zero-TTL discovery.
func (s *Store) RemoteMCPPermissions(ctx context.Context, a RemoteMCPAuthority) (EditorialMCPScope, error) {
	var scope EditorialMCPScope
	err := s.withRemoteMCP(ctx, a, func(_ *sql.Tx, g remoteMCPGrant, _ editorialMCPArticle) error {
		scope = g.scope()
		return nil
	})
	if err != nil {
		return EditorialMCPScope{}, err
	}
	return scope, nil
}

// ReadRemoteMCP returns only the saved fields selected by the approving editor.
func (s *Store) ReadRemoteMCP(ctx context.Context, a RemoteMCPAuthority) (EditorialMCPDraft, error) {
	var out EditorialMCPDraft
	err := s.withRemoteMCP(ctx, a, func(tx *sql.Tx, g remoteMCPGrant, item editorialMCPArticle) error {
		out = EditorialMCPDraft{EditorialMCPConnection: EditorialMCPConnection{ID: g.id, ContentID: g.content, Version: g.version, DraftRevision: g.revision, Scope: g.scope(), ExpiresAt: g.expires, Active: true}, Locale: item.locale}
		if !g.text && !g.seo {
			return nil
		}
		var body []byte
		columns := "body"
		dest := []any{&body}
		if g.text {
			columns += ",title"
			dest = append(dest, &out.Title)
		}
		err := tx.QueryRowContext(ctx, s.bind("SELECT "+columns+" FROM article_revisions WHERE content_id=? AND revision=?"), s.id(g.content), g.revision).Scan(dest...)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if g.text {
			out.Body = body
		}
		if g.seo {
			out.SEODescription = content.ReadSEO(body).Description
		}
		return nil
	})
	if err != nil {
		return EditorialMCPDraft{}, err
	}
	return out, nil
}
func (s *Store) ListRemoteMCPImages(ctx context.Context, a RemoteMCPAuthority, prefix string, limit int) ([]AssistantImage, error) {
	if limit < 1 || limit > 12 || (prefix != "" && (!fileText(prefix, 255) || strings.ContainsAny(prefix, "/\\"))) {
		return nil, ErrInvalid
	}
	var images []AssistantImage
	err := s.withRemoteMCP(ctx, a, func(tx *sql.Tx, g remoteMCPGrant, _ editorialMCPArticle) error {
		if !g.media {
			return ErrEditorialMCPScope
		}
		var err error
		images, err = s.assistantMediaCandidates(ctx, tx, a.SiteID, prefix, "featured", false, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return images, nil
}
