package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/google/uuid"
)

// PublicDocumentationIdentity identifies the bound software/topic only. Mutable
// import corrections and source hashes do not describe a selected publication.
type PublicDocumentationIdentity struct{ SoftwareRelease, TopicID string }
type PublicDocumentationRelease struct{ SoftwareRelease string }

func validPublicDocumentationFilter(q PublicContentQuery) bool {
	return q.SoftwareRelease == "" && q.TopicID == "" || docbundle.ValidSoftwareRelease(q.SoftwareRelease) && (q.TopicID == "" || docbundle.ValidTopicID(q.TopicID))
}

const publicDocumentationBinding = ` FROM documentation_import_editions de JOIN documentation_import_releases dr ON dr.site_id=de.site_id AND dr.software_release=de.software_release
 WHERE de.site_id=p.site_id AND de.content_id=p.content_id AND de.locale=p.locale AND de.purged=FALSE AND dr.type_id=p.type_id`
const publicDocumentationReleaseSQL = `COALESCE((SELECT de.software_release` + publicDocumentationBinding + `),'')`
const publicDocumentationTopicSQL = `COALESCE((SELECT de.topic_id` + publicDocumentationBinding + `),'')`

// ListPublicDocumentationReleases has stable lexical ascending order. It never
// treats that order as a semantic-version preference or an inferred latest alias.
func (s *Store) ListPublicDocumentationReleases(ctx context.Context, q PublicContentQuery, after string) ([]PublicDocumentationRelease, error) {
	if q.SoftwareRelease != "" || q.TopicID != "" || q.Namespace != "" || q.TypeKey != "" || q.After != nil || !q.UpdatedSince.IsZero() || after != "" && !docbundle.ValidSoftwareRelease(after) {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, err
	}
	query := `SELECT dr.software_release FROM documentation_import_releases dr WHERE dr.site_id=? AND dr.software_release>? AND EXISTS (SELECT 1` + publicContentSource + `
 AND p.type_id=dr.type_id AND EXISTS (SELECT 1 FROM documentation_import_editions de WHERE de.site_id=p.site_id AND de.content_id=p.content_id AND de.locale=p.locale
 AND de.software_release=dr.software_release AND de.purged=FALSE)) ORDER BY dr.software_release LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(q.SiteID), after, s.id(q.SiteID), q.Locale, s.id(q.HostID), q.Limit)
	if err != nil {
		return nil, err
	}
	items := make([]PublicDocumentationRelease, 0, q.Limit)
	for rows.Next() {
		var item PublicDocumentationRelease
		if err = rows.Scan(&item.SoftwareRelease); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

// ResolvePublicDocumentation resolves a binding and its current public route
// together. A route move changes canonical_url without changing this identity.
func (s *Store) ResolvePublicDocumentation(ctx context.Context, q PublicContentQuery) (PublicRenderGate, PublicPage, error) {
	if !validPublicContentQuery(q) || q.SoftwareRelease == "" || q.TopicID == "" || q.Namespace != "" || q.TypeKey != "" || q.After != nil || !q.UpdatedSince.IsZero() {
		return PublicRenderGate{}, PublicPage{}, ErrInvalid
	}
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	var path string
	query := `SELECT p.canonical_path` + publicContentSource + ` AND EXISTS (SELECT 1` + publicDocumentationBinding + ` AND de.software_release=? AND de.topic_id=?)`
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(q.SiteID), q.Locale, s.id(q.HostID), q.SoftwareRelease, q.TopicID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicRenderGate{}, PublicPage{}, ErrNotFound
	}
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	gate, page, err := s.readPublicContentSnapshot(ctx, tx, modules, q.SiteID, q.HostID, path)
	if err != nil {
		return gate, page, err
	}
	if page.Documentation == nil || page.Documentation.SoftwareRelease != q.SoftwareRelease || page.Documentation.TopicID != q.TopicID {
		return gate, PublicPage{}, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	return gate, page, nil
}

func (s *Store) publicDocumentationProjection(ctx context.Context, tx *sql.Tx, gate PublicRenderGate, page *PublicPage) error {
	var identity PublicDocumentationIdentity
	var locale string
	var kind uuid.UUID
	var purged bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT de.software_release,de.topic_id,de.locale,dr.type_id,de.purged FROM documentation_import_editions de
 JOIN documentation_import_releases dr ON dr.site_id=de.site_id AND dr.software_release=de.software_release WHERE de.site_id=? AND de.content_id=?`), s.id(gate.Item.SiteID), s.id(gate.Item.ContentID)).Scan(&identity.SoftwareRelease, &identity.TopicID, &locale, &kind, &purged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if purged || kind != gate.Item.TypeID || locale != gate.Item.Locale {
		return ErrNotFound
	}
	page.Documentation = &identity
	if len(page.Alternates) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT de.locale,p.canonical_path FROM documentation_import_editions de
 JOIN documentation_import_releases dr ON dr.site_id=de.site_id AND dr.software_release=de.software_release
 JOIN published_items p ON p.site_id=de.site_id AND p.content_id=de.content_id AND p.locale=de.locale AND p.type_id=dr.type_id
 WHERE de.site_id=? AND de.software_release=? AND de.topic_id=? AND de.purged=FALSE AND p.host_id=? AND p.visibility='public'`), s.id(gate.Item.SiteID), identity.SoftwareRelease, identity.TopicID, s.id(gate.Item.HostID))
	if err != nil {
		return err
	}
	allowed := map[LanguageAlternate]bool{}
	for rows.Next() {
		var alternate LanguageAlternate
		if err = rows.Scan(&alternate.Locale, &alternate.Path); err != nil {
			rows.Close()
			return err
		}
		allowed[alternate] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	page.Alternates = slices.DeleteFunc(page.Alternates, func(alternate LanguageAlternate) bool { return !allowed[alternate] })
	return nil
}
