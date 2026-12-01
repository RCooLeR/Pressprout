package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/content"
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
type remoteMCPGrant struct {
	id, actor, content uuid.UUID
	session            [32]byte
	version, revision  int64
	text, seo, media   bool
	expires            time.Time
	resource           string
	revoked            bool
}

func (s *Store) withRemoteMCP(ctx context.Context, a RemoteMCPAuthority, use func(*sql.Tx, remoteMCPGrant, editorialMCPArticle) error) error {
	if a.SiteID == uuid.Nil || a.TokenDigest == ([32]byte{}) || a.Configuration == ([32]byte{}) || a.Generation < 1 || len(a.Resource) == 0 || len(a.Resource) > 1024 {
		return ErrNotFound
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireRemoteMCPConfig(ctx, tx, a.SiteID, a.Generation, a.Configuration); err != nil {
			return err
		}
		var g remoteMCPGrant
		var session []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT grant_id,actor_id,content_id,session_digest FROM remote_mcp_grants WHERE site_id=? AND token_digest=?`), s.id(a.SiteID), a.TokenDigest[:]).Scan(&g.id, &g.actor, &g.content, &session)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if len(session) != len(g.session) {
			return ErrInvalid
		}
		copy(g.session[:], session)
		grant, sessionExpiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, g.actor, g.session)
		if err != nil {
			return err
		}
		article, err := s.lockEditorialMCPArticle(ctx, tx, EditorialMCPBinding{SiteID: a.SiteID, ActorID: g.actor, ContentID: g.content, SessionDigest: g.session})
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, s.bind(`SELECT content_version,draft_revision,share_text,share_seo,share_media,expires_at,resource_uri,revoked FROM remote_mcp_grants WHERE site_id=? AND grant_id=? AND actor_id=? AND content_id=? AND session_digest=? AND token_digest=? AND config_digest=? AND config_generation=? AND code_consumed=TRUE FOR UPDATE`), s.id(a.SiteID), s.id(g.id), s.id(g.actor), s.id(g.content), g.session[:], a.TokenDigest[:], a.Configuration[:], a.Generation).Scan(&g.version, &g.revision, &g.text, &g.seo, &g.media, &g.expires, &g.resource, &g.revoked)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now()
		if g.revoked || g.resource != a.Resource || !now.Before(g.expires) || !now.Before(sessionExpiry) || !article.allowed(grant, g.content) || article.version != g.version || article.revision != g.revision {
			return ErrNotFound
		}
		return use(tx, g, article)
	})
}

// RemoteMCPPermissions rechecks current authority and may be used for private, zero-TTL discovery.
func (s *Store) RemoteMCPPermissions(ctx context.Context, a RemoteMCPAuthority) (EditorialMCPScope, error) {
	var scope EditorialMCPScope
	err := s.withRemoteMCP(ctx, a, func(_ *sql.Tx, g remoteMCPGrant, _ editorialMCPArticle) error {
		scope = EditorialMCPScope{ShareText: g.text, ShareSEO: g.seo, ShareMedia: g.media}
		return nil
	})
	return scope, err
}

// ReadRemoteMCP returns only the saved fields selected by the approving editor.
func (s *Store) ReadRemoteMCP(ctx context.Context, a RemoteMCPAuthority) (EditorialMCPDraft, error) {
	var out EditorialMCPDraft
	err := s.withRemoteMCP(ctx, a, func(tx *sql.Tx, g remoteMCPGrant, item editorialMCPArticle) error {
		out = EditorialMCPDraft{EditorialMCPConnection: EditorialMCPConnection{ID: g.id, ContentID: g.content, Version: g.version, DraftRevision: g.revision, Scope: EditorialMCPScope{ShareText: g.text, ShareSEO: g.seo, ShareMedia: g.media}, ExpiresAt: g.expires, Active: true}, Locale: item.locale}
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
	return images, err
}
