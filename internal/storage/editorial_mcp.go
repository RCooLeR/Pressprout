package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	EditorialMCPLifetime             = 15 * time.Minute
	MaxEditorialMCPParagraphBytes    = 4096
	MaxEditorialMCPSEOBytes          = 512
	MaxEditorialMCPArtworkBriefBytes = MaxImageJobPromptBytes
)

var ErrEditorialMCPScope = errors.New("editorial MCP connection does not share that field")

type EditorialMCPScope struct {
	ShareText     bool `json:"share_text"`
	ShareSEO      bool `json:"share_seo"`
	ShareMedia    bool `json:"share_media"`
	ShareArtwork  bool `json:"share_artwork"`
	ShareFullRead bool `json:"share_full_read,omitempty"`
	ShareSave     bool `json:"share_save,omitempty"`
	ShareHistory  bool `json:"share_history,omitempty"`
}

type EditorialMCPBinding struct {
	SiteID, ActorID, ContentID uuid.UUID
	SessionDigest              [32]byte
	Version, DraftRevision     int64
}

type EditorialMCPProposal struct {
	Paragraph              *string                `json:"paragraph,omitempty"`
	SEODescription         *string                `json:"seo_description,omitempty"`
	FeaturedImageVersionID *uuid.UUID             `json:"featured_image_version_id,omitempty"`
	ArtworkBrief           *EditorialArtworkBrief `json:"artwork_brief,omitempty"`
}

type EditorialArtworkBrief struct {
	Brief     string `json:"brief"`
	Placement string `json:"placement"`
}

type EditorialMCPConnection struct {
	ID              uuid.UUID             `json:"id"`
	ContentID       uuid.UUID             `json:"content_id"`
	Version         int64                 `json:"version"`
	DraftRevision   int64                 `json:"draft_revision"`
	Scope           EditorialMCPScope     `json:"scope"`
	ExpiresAt       time.Time             `json:"expires_at"`
	Proposal        *EditorialMCPProposal `json:"proposal,omitempty"`
	Active          bool                  `json:"active"`
	ArtworkDecision string                `json:"artwork_decision,omitempty"`
	// CoverUnavailable describes the review view of an immutable proposal.
	CoverUnavailable bool `json:"cover_unavailable,omitempty"`
}

type EditorialMCPDraft struct {
	EditorialMCPConnection
	Title, Locale  string
	Body           json.RawMessage
	SEODescription string
}

type editorialMCPRecord struct {
	EditorialMCPConnection
	actorID       uuid.UUID
	sessionDigest [32]byte
}

type editorialMCPArticle struct {
	gardenID          uuid.UUID
	typeID            uuid.UUID
	ownerID           uuid.UUID
	locale            string
	version, revision int64
	trashed           bool
}

func (b EditorialMCPBinding) valid() bool {
	return b.SiteID != uuid.Nil && b.ActorID != uuid.Nil && b.ContentID != uuid.Nil && b.SessionDigest != [32]byte{}
}

// IssueEditorialMCP creates a connection only when none already exists.
// It checks the acting session, its live grant and the exact saved draft.
func (s *Store) IssueEditorialMCP(ctx context.Context, b EditorialMCPBinding, scope EditorialMCPScope) (EditorialMCPConnection, string, error) {
	return s.ReplaceEditorialMCP(ctx, b, scope, uuid.Nil, false)
}

// ReplaceEditorialMCP compares the last reviewed connection under the same
// locks used by submission. A grant can hold only one immutable proposal.
func (s *Store) ReplaceEditorialMCP(ctx context.Context, b EditorialMCPBinding, scope EditorialMCPScope, expected uuid.UUID, discard bool) (EditorialMCPConnection, string, error) {
	if !b.valid() || b.Version < 1 || b.DraftRevision < 1 || scope == (EditorialMCPScope{}) || scope.ShareFullRead || scope.ShareSave || scope.ShareHistory {
		return EditorialMCPConnection{}, "", ErrInvalid
	}
	var secret [32]byte
	rand.Read(secret[:])
	digest := sha256.Sum256(secret[:])
	var result EditorialMCPConnection
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, b.SessionDigest)
		if err != nil {
			return err
		}
		article, err := s.lockEditorialMCPArticle(ctx, tx, b)
		if err != nil {
			return err
		}
		if !article.allowed(grant, b.ContentID) {
			return ErrNotFound
		}
		if scope.ShareArtwork && !grant.Access().Place(CapMedia, WholeSite) {
			return ErrForbidden
		}
		if article.version != b.Version || article.revision != b.DraftRevision {
			return ErrConflict
		}
		previous, err := scanEditorialMCP(tx.QueryRowContext(ctx, s.bind(editorialMCPSelect+` AND actor_id=? AND content_id=? FOR UPDATE`), s.id(b.SiteID), s.id(b.ActorID), s.id(b.ContentID)))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if previous.ID != expected || (previous.Proposal != nil) != discard {
			return ErrConflict
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		deadline := now.Add(EditorialMCPLifetime)
		if expires.Before(deadline) {
			deadline = expires
		}
		if !now.Before(deadline) {
			return ErrNotFound
		}
		result = EditorialMCPConnection{ID: uuid.New(), ContentID: b.ContentID, Version: b.Version, DraftRevision: b.DraftRevision,
			Scope: scope, ExpiresAt: deadline, Active: true}
		if err := s.deleteEditorialMCP(ctx, tx, b, uuid.Nil); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_mcp_connections
			(site_id,actor_id,content_id,connection_id,token_digest,session_digest,content_version,draft_revision,share_text,share_seo,share_media,share_artwork,expires_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(b.SiteID), s.id(b.ActorID), s.id(b.ContentID),
			s.id(result.ID), digest[:], b.SessionDigest[:], b.Version, b.DraftRevision, scope.ShareText, scope.ShareSEO, scope.ShareMedia, scope.ShareArtwork, deadline)
		return err
	})
	if err != nil {
		return EditorialMCPConnection{}, "", err
	}
	return result, base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func (s *Store) lockEditorialMCPArticle(ctx context.Context, tx *sql.Tx, b EditorialMCPBinding) (editorialMCPArticle, error) {
	var item editorialMCPArticle
	err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,type_id,owner_id,locale,concurrency_version,draft_revision,trashed FROM content_items
		WHERE site_id=? AND content_id=? FOR UPDATE`), s.id(b.SiteID), s.id(b.ContentID)).
		Scan(&item.gardenID, &item.typeID, &item.ownerID, &item.locale, &item.version, &item.revision, &item.trashed)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return item, err
}

func (a editorialMCPArticle) allowed(grant UserGrant, id uuid.UUID) bool {
	t := TargetFor(a.gardenID, a.locale, a.typeID, a.ownerID)
	return !a.trashed && a.revision > 0 && grant.Access().Item(CapReadDraft, t) && grant.Access().Item(CapContent, t)
}

func (a editorialMCPArticle) matches(c EditorialMCPConnection) bool {
	return a.version == c.Version && a.revision == c.DraftRevision
}

const editorialMCPSelect = `SELECT connection_id,actor_id,content_id,content_version,draft_revision,session_digest,
	share_text,share_seo,share_media,share_artwork,expires_at,proposal,artwork_decision FROM editorial_mcp_connections WHERE site_id=?`

func scanEditorialMCP(row *sql.Row) (editorialMCPRecord, error) {
	var result editorialMCPRecord
	var digest, proposal []byte
	err := row.Scan(&result.ID, &result.actorID, &result.ContentID, &result.Version, &result.DraftRevision, &digest,
		&result.Scope.ShareText, &result.Scope.ShareSEO, &result.Scope.ShareMedia, &result.Scope.ShareArtwork, &result.ExpiresAt, &proposal, &result.ArtworkDecision)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return editorialMCPRecord{}, err
	}
	copy(result.sessionDigest[:], digest)
	if proposal != nil {
		if err := json.Unmarshal(proposal, &result.Proposal); err != nil {
			return editorialMCPRecord{}, err
		}
	}
	return result, nil
}

// InspectEditorialMCP returns the actor's connection, including stale proposals
// for display. A desk must check Active before staging a proposal.
func (s *Store) InspectEditorialMCP(ctx context.Context, b EditorialMCPBinding) (EditorialMCPConnection, error) {
	connection, _, err := s.inspectEditorialMCP(ctx, b)
	return connection, err
}

// EditorialMCPProposedCover authorizes the exact JPEG named by an active
// proposal. A saved URL cannot follow a replacement proposal or a later revision.
// The bearer used by the model cannot be used as an editorial session.
func (s *Store) EditorialMCPProposedCover(ctx context.Context, b EditorialMCPBinding, connectionID, versionID uuid.UUID) (FeaturedRendition, error) {
	if connectionID == uuid.Nil || versionID == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	connection, cover, err := s.inspectEditorialMCP(ctx, b)
	if err != nil {
		return FeaturedRendition{}, err
	}
	if !connection.Active || connection.ID != connectionID || !connection.Scope.ShareMedia ||
		connection.Version != b.Version || connection.DraftRevision != b.DraftRevision ||
		connection.Proposal == nil || connection.Proposal.FeaturedImageVersionID == nil ||
		*connection.Proposal.FeaturedImageVersionID != versionID {
		return FeaturedRendition{}, ErrNotFound
	}
	return cover, nil
}

// Inspect the proposal and any eligible cover in one transaction. Checking a
// connection and then loading an image in another transaction would allow an
// approval or the issuing session to be withdrawn between the two reads.
func (s *Store) inspectEditorialMCP(ctx context.Context, b EditorialMCPBinding) (EditorialMCPConnection, FeaturedRendition, error) {
	if !b.valid() {
		return EditorialMCPConnection{}, FeaturedRendition{}, ErrInvalid
	}
	var result EditorialMCPConnection
	var cover FeaturedRendition
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, reviewExpires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, b.SessionDigest)
		if err != nil {
			return err
		}
		item, err := s.lockEditorialMCPArticle(ctx, tx, b)
		if err != nil {
			return err
		}
		record, err := scanEditorialMCP(tx.QueryRowContext(ctx, s.bind(editorialMCPSelect+` AND actor_id=? AND content_id=? FOR UPDATE`),
			s.id(b.SiteID), s.id(b.ActorID), s.id(b.ContentID)))
		if err != nil {
			return err
		}
		result = record.EditorialMCPConnection
		if !item.allowed(grant, b.ContentID) {
			result.Proposal = nil
			result.ArtworkDecision = ""
			return nil
		}
		if result.Scope.ShareArtwork && !grant.Access().Place(CapMedia, WholeSite) {
			result.Scope.ShareArtwork = false
			result.ArtworkDecision = ""
			if result.Proposal != nil {
				proposal := *result.Proposal
				proposal.ArtworkBrief = nil
				result.Proposal = &proposal
			}
		}
		if result.Proposal != nil && result.Proposal.FeaturedImageVersionID != nil {
			cover, err = s.editorialMCPCover(ctx, tx, b.SiteID, *result.Proposal.FeaturedImageVersionID)
			if errors.Is(err, ErrNotFound) {
				// The review view omits a withdrawn image even for stale
				// connections. The original proposal remains the retry record.
				proposal := *result.Proposal
				proposal.FeaturedImageVersionID = nil
				result.Proposal = &proposal
				result.CoverUnavailable = true
			} else if err != nil {
				return err
			}
		}
		if !item.matches(result) || !s.now().Before(result.ExpiresAt) {
			return nil
		}
		_, expires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, record.sessionDigest)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := s.now()
		result.Active = now.Before(reviewExpires) && now.Before(expires) && now.Before(result.ExpiresAt)
		return nil
	})
	return result, cover, err
}

// RevokeEditorialMCP revokes only the named connection owned by the same
// authenticated desk actor. A delayed retry cannot revoke its replacement.
func (s *Store) RevokeEditorialMCP(ctx context.Context, b EditorialMCPBinding, id uuid.UUID) error {
	if !b.valid() || id == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, _, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, b.SessionDigest); err != nil {
			return err
		}
		return s.deleteEditorialMCP(ctx, tx, b, id)
	})
}

func (s *Store) deleteEditorialMCP(ctx context.Context, tx *sql.Tx, b EditorialMCPBinding, id uuid.UUID) error {
	query := `DELETE FROM editorial_mcp_connections WHERE site_id=? AND actor_id=? AND content_id=?`
	args := []any{s.id(b.SiteID), s.id(b.ActorID), s.id(b.ContentID)}
	if id != uuid.Nil {
		query += " AND connection_id=?"
		args = append(args, s.id(id))
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

// withEditorialMCP resolves the bearer without taking a row lock, then locks
// the live session and article before re-reading the connection. Replacement
// and revocation must therefore win or lose before any draft data is released.
func (s *Store) withEditorialMCP(ctx context.Context, site uuid.UUID, token string, use func(*sql.Tx, editorialMCPRecord, editorialMCPArticle) error) error {
	if site == uuid.Nil || len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return ErrNotFound
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(secret) != 32 {
		return ErrNotFound
	}
	digest := sha256.Sum256(secret)
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		b := EditorialMCPBinding{SiteID: site}
		var session []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT actor_id,content_id,session_digest FROM editorial_mcp_connections
			WHERE site_id=? AND token_digest=? AND expires_at>?`), s.id(site), digest[:], s.now().UTC()).
			Scan(&b.ActorID, &b.ContentID, &session)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		copy(b.SessionDigest[:], session)
		grant, expires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, b.SessionDigest)
		if err != nil {
			return err
		}
		item, err := s.lockEditorialMCPArticle(ctx, tx, b)
		if err != nil {
			return err
		}
		record, err := scanEditorialMCP(tx.QueryRowContext(ctx, s.bind(editorialMCPSelect+` AND token_digest=? FOR UPDATE`), s.id(site), digest[:]))
		if err != nil {
			return err
		}
		now := s.now()
		if !now.Before(expires) || !now.Before(record.ExpiresAt) || !item.allowed(grant, b.ContentID) || !item.matches(record.EditorialMCPConnection) {
			return ErrNotFound
		}
		record.Active = true
		if record.Scope.ShareArtwork && !grant.Access().Place(CapMedia, WholeSite) {
			record.Scope.ShareArtwork = false
		}
		return use(tx, record, item)
	})
}

// EditorialMCPPermissions uses the same revocable grant as the tools. Discovery
// needs only its current permissions, so it can skip loading the revision body.
func (s *Store) EditorialMCPPermissions(ctx context.Context, site uuid.UUID, token string) (EditorialMCPScope, error) {
	var scope EditorialMCPScope
	err := s.withEditorialMCP(ctx, site, token, func(_ *sql.Tx, record editorialMCPRecord, _ editorialMCPArticle) error {
		scope = record.Scope
		return nil
	})
	if err != nil {
		return EditorialMCPScope{}, err
	}
	return scope, nil
}

// ReadEditorialMCP exposes only draft columns needed by the selected scopes.
// The HTTP adapter projects Body to the permitted plain-text fields.
func (s *Store) ReadEditorialMCP(ctx context.Context, site uuid.UUID, token string) (EditorialMCPDraft, error) {
	var draft EditorialMCPDraft
	err := s.withEditorialMCP(ctx, site, token, func(tx *sql.Tx, record editorialMCPRecord, item editorialMCPArticle) error {
		// The desk proposal is separate from the tool's view of the saved draft.
		record.Proposal = nil
		record.ArtworkDecision = ""
		draft = EditorialMCPDraft{EditorialMCPConnection: record.EditorialMCPConnection, Locale: item.locale}
		if !record.Scope.ShareText && !record.Scope.ShareSEO {
			return nil
		}
		var body []byte
		columns := "body"
		dest := []any{&body}
		if record.Scope.ShareText {
			columns += ",title"
			dest = append(dest, &draft.Title)
		}
		err := tx.QueryRowContext(ctx, s.bind("SELECT "+columns+
			" FROM article_revisions WHERE content_id=? AND revision=?"), s.id(record.ContentID), record.DraftRevision).Scan(dest...)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if record.Scope.ShareText {
			draft.Body = body
		}
		if record.Scope.ShareSEO {
			draft.SEODescription = content.ReadSEO(body).Description
		}
		return nil
	})
	if err != nil {
		return EditorialMCPDraft{}, err
	}
	return draft, nil
}

// ListEditorialMCPImages returns the same placement-ready, editorial image
// candidates as the desk assistant, within the validated site and grant.
func (s *Store) ListEditorialMCPImages(ctx context.Context, site uuid.UUID, token, prefix string, limit int) ([]AssistantImage, error) {
	page, err := s.EditorialMCPImagePage(ctx, site, token, prefix, "", limit)
	return page.Items, err
}

type EditorialMCPImagePage struct {
	Items      []AssistantImage `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

func editorialImageCursor(grant, last uuid.UUID, prefix string) string {
	hash := sha256.Sum256([]byte(grant.String() + last.String() + prefix))
	return last.String() + "." + base64.RawURLEncoding.EncodeToString(hash[:])
}

func (s *Store) EditorialMCPImagePage(ctx context.Context, site uuid.UUID, token, prefix, cursor string, limit int) (EditorialMCPImagePage, error) {
	var page EditorialMCPImagePage
	if limit < 1 || limit > 12 || (prefix != "" && (!fileText(prefix, 255) || strings.ContainsAny(prefix, "/\\"))) {
		return page, ErrInvalid
	}
	err := s.withEditorialMCP(ctx, site, token, func(tx *sql.Tx, record editorialMCPRecord, _ editorialMCPArticle) error {
		if !record.Scope.ShareMedia {
			return ErrEditorialMCPScope
		}
		query, args, err := s.assistantMediaQuery(site, prefix, "", "featured", false)
		if err != nil {
			return err
		}
		if cursor != "" {
			raw, _, _ := strings.Cut(cursor, ".")
			last, err := uuid.Parse(raw)
			if err != nil || cursor != editorialImageCursor(record.ID, last, prefix) {
				return ErrInvalid
			}
			query += " AND r.version_id < ?"
			args = append(args, s.id(last))
		}
		items, err := s.readAssistantImages(ctx, tx, query, args, false, limit+1)
		if err != nil {
			return err
		}
		if len(items) > limit {
			page.NextCursor = editorialImageCursor(record.ID, items[limit-1].VersionID, prefix)
			items = items[:limit]
		}
		page.Items = items
		return nil
	})
	return page, err
}

func (s *Store) editorialMCPCover(ctx context.Context, tx *sql.Tx, site, id uuid.UUID) (FeaturedRendition, error) {
	from, err := assistantMediaFrom(site, "featured", false)
	if err != nil {
		return FeaturedRendition{}, err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var cover FeaturedRendition
	query := "SELECT r.checksum,r.byte_length,r.width,r.height,r.media_type" + from + " AND r.version_id=?" + lock
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(id)).Scan(&cover.Checksum, &cover.Size, &cover.Width, &cover.Height, &cover.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return cover, err
}

func (p EditorialMCPProposal) validate() error {
	if p.Paragraph == nil && p.SEODescription == nil && p.FeaturedImageVersionID == nil && p.ArtworkBrief == nil {
		return ErrInvalid
	}
	if p.Paragraph != nil && (strings.TrimSpace(*p.Paragraph) == "" ||
		!content.ValidSEOText(*p.Paragraph, MaxEditorialMCPParagraphBytes)) {
		return ErrInvalid
	}
	if p.SEODescription != nil && !content.ValidSEOText(*p.SEODescription, MaxEditorialMCPSEOBytes) {
		return ErrInvalid
	}
	if p.FeaturedImageVersionID != nil && *p.FeaturedImageVersionID == uuid.Nil {
		return ErrInvalid
	}
	if p.ArtworkBrief != nil && (p.ArtworkBrief.Placement != "featured" && p.ArtworkBrief.Placement != "inline" ||
		!validImageJobPrompt(p.ArtworkBrief.Brief)) {
		return ErrInvalid
	}
	return nil
}

// SubmitEditorialMCP stores one proposal outside all draft and publication
// tables. Exact retries return the same proposal without writing again.
func (s *Store) SubmitEditorialMCP(ctx context.Context, site uuid.UUID, token string, proposal EditorialMCPProposal) (EditorialMCPConnection, error) {
	if proposal.ArtworkBrief != nil {
		brief := *proposal.ArtworkBrief
		if len(brief.Brief) > MaxEditorialMCPArtworkBriefBytes {
			return EditorialMCPConnection{}, ErrInvalid
		}
		brief.Brief = normalizeImageJobLineBreaks(brief.Brief)
		if !validImageJobPrompt(brief.Brief) {
			return EditorialMCPConnection{}, ErrInvalid
		}
		// Hold the same prompt the operator will review and the worker will send.
		brief.Brief = strings.TrimSpace(brief.Brief)
		proposal.ArtworkBrief = &brief
	}
	if err := proposal.validate(); err != nil {
		return EditorialMCPConnection{}, err
	}
	payload, err := json.Marshal(proposal)
	if err != nil {
		return EditorialMCPConnection{}, err
	}
	var result EditorialMCPConnection
	err = s.withEditorialMCP(ctx, site, token, func(tx *sql.Tx, record editorialMCPRecord, _ editorialMCPArticle) error {
		if (proposal.Paragraph != nil && !record.Scope.ShareText) ||
			(proposal.SEODescription != nil && !record.Scope.ShareSEO) ||
			(proposal.FeaturedImageVersionID != nil && !record.Scope.ShareMedia) ||
			(proposal.ArtworkBrief != nil && !record.Scope.ShareArtwork) {
			return ErrEditorialMCPScope
		}
		result = record.EditorialMCPConnection
		result.ArtworkDecision = ""
		if result.Proposal != nil {
			prior, err := json.Marshal(result.Proposal)
			if err != nil {
				return err
			}
			if string(prior) != string(payload) {
				return ErrConflict
			}
			return nil
		}
		if proposal.FeaturedImageVersionID != nil {
			if _, err := s.editorialMCPCover(ctx, tx, site, *proposal.FeaturedImageVersionID); err != nil {
				if errors.Is(err, ErrNotFound) {
					return ErrInvalid
				}
				return err
			}
		}
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE editorial_mcp_connections SET proposal=? WHERE connection_id=?`), string(payload), s.id(record.ID))
		result.Proposal = &proposal
		return err
	})
	if err != nil {
		return EditorialMCPConnection{}, err
	}
	return result, nil
}

// CleanupEditorialMCP deletes an ordered, bounded batch of expired connections.
// Replacements use new IDs so a concurrent cleanup cannot remove a fresh grant.
func (s *Store) CleanupEditorialMCP(ctx context.Context, site uuid.UUID, limit int) (int64, error) {
	if site == uuid.Nil || limit < 1 || limit > 1000 {
		return 0, ErrInvalid
	}
	var deleted int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT connection_id FROM editorial_mcp_connections
			WHERE site_id=? AND expires_at<=? ORDER BY expires_at,connection_id LIMIT ? FOR UPDATE`), s.id(site), s.now().UTC(), limit)
		if err != nil {
			return err
		}
		ids := []any{}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, s.id(id))
		}
		rows.Close()
		if err := rows.Err(); err != nil || len(ids) == 0 {
			deleted = 0
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind("DELETE FROM editorial_mcp_connections WHERE connection_id IN ("+
			strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")"), ids...)
		if err != nil {
			return err
		}
		deleted, err = result.RowsAffected()
		return err
	})
	return deleted, err
}

// PurgeEditorialMCP removes outstanding connections from a restored backup.
func (s *Store) PurgeEditorialMCP(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM editorial_mcp_connections")
	return err
}
