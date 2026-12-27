package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const (
	MaxLanguageAlternates = 100
	MaxSitemapShards      = 50_000
	MaxSitemapRows        = 4096
)

// LanguageAlternate identifies another indexable published route in the group.
type LanguageAlternate struct {
	Locale string
	Path   string
}

// searchableType keeps out the articles of content types the site's SEO
// settings mark noindex; site_seo_noindex_types mirrors those type keys.
const searchableType = ` AND NOT EXISTS (SELECT 1 FROM site_seo_noindex_types nx
	JOIN content_types nt ON nt.site_id=nx.site_id AND nt.api_key=nx.type_key
	WHERE nx.site_id=p.site_id AND nt.type_id=p.type_id)`

const indexablePublication = `p.site_id=? AND p.host_id=? AND p.visibility='public' AND p.noindex=FALSE` + searchableType

const canonicalRouteMembership = `r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
	AND r.normalized_path=p.canonical_path AND r.kind='canonical'`

const activePublicationJoins = `
	JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision`

const canonicalPublicationJoins = `
	JOIN routes r ON ` + canonicalRouteMembership + activePublicationJoins

// CanonicalTarget identifies an eligible canonical publication and the garden
// host that owns its route so callers can build its public URL with the target
// garden's address policy.
type CanonicalTarget struct {
	HostID uuid.UUID
	Path   string
}

// PublicCanonicalTarget follows moves while the target is still indexable on this host.
func (s *Store) PublicCanonicalTarget(ctx context.Context, site, host, id uuid.UUID) (string, error) {
	return s.canonicalTarget(ctx, s.db, site, host, id)
}

// PublicCanonicalTargetInSite resolves an indexable canonical target on the
// same host or in any open same-host garden of the site. Closed gardens and
// separate-host gardens are not returned across hosts.
func (s *Store) PublicCanonicalTargetInSite(ctx context.Context, site, sourceHost, id uuid.UUID) (CanonicalTarget, error) {
	target, err := s.validateCanonicalTarget(ctx, s.db, site, sourceHost, uuid.Nil, id)
	if errors.Is(err, ErrInvalid) {
		return CanonicalTarget{}, nil
	}
	return target, err
}

func (s *Store) canonicalTarget(ctx context.Context, q rowQueryer, site, host, id uuid.UUID) (string, error) {
	const query = `SELECT p.canonical_path FROM published_items p` + canonicalPublicationJoins + ` WHERE ` + indexablePublication + ` AND p.content_id=?`
	var path string
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host), s.id(id)).Scan(&path)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return path, err
}

func (s *Store) gardenCanonicalState(ctx context.Context, q rowQueryer, site, gardenID uuid.UUID) (state string, effectiveOpen bool, found bool, err error) {
	var parentID uuid.NullUUID
	err = q.QueryRowContext(ctx, s.bind(`SELECT state, parent_garden_id FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(site), s.id(gardenID)).Scan(&state, &parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	if state != GardenStateOpen {
		return state, false, true, nil
	}
	if parentID.Valid && parentID.UUID != uuid.Nil {
		var parentState string
		err = q.QueryRowContext(ctx, s.bind(`SELECT state FROM gardens WHERE site_id=? AND garden_id=?`),
			s.id(site), s.id(parentID.UUID)).Scan(&parentState)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", false, false, err
		}
		if parentState != GardenStateOpen {
			return GardenStateClosed, false, true, nil
		}
	}
	return state, true, true, nil
}

func (s *Store) validateCanonicalTarget(ctx context.Context, q rowQueryer, site, sourceHost, selfID, targetID uuid.UUID) (CanonicalTarget, error) {
	if selfID != uuid.Nil && targetID == selfID {
		return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target cannot reference this article itself")
	}
	const query = `SELECT p.host_id, p.canonical_path, p.visibility, p.noindex,
		CASE WHEN EXISTS (SELECT 1 FROM site_seo_noindex_types nx
			JOIN content_types nt ON nt.site_id=nx.site_id AND nt.api_key=nx.type_key
			WHERE nx.site_id=p.site_id AND nt.type_id=p.type_id) THEN 1 ELSE 0 END
		FROM published_items p` + canonicalPublicationJoins + `
		WHERE p.site_id=? AND p.content_id=?`
	var targetHost uuid.UUID
	var path, visibility string
	var noindex bool
	var typeNoindex int
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(targetID)).Scan(&targetHost, &path, &visibility, &noindex, &typeNoindex)
	if errors.Is(err, sql.ErrNoRows) {
		return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target must be a published public page")
	}
	if err != nil {
		return CanonicalTarget{}, err
	}
	if visibility != "public" {
		return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target is private and cannot be used as a public canonical URL")
	}
	if noindex || typeNoindex != 0 {
		return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target is marked noindex")
	}
	if targetHost != sourceHost {
		targetState, targetOpen, targetFound, err := s.gardenCanonicalState(ctx, q, site, targetHost)
		if err != nil {
			return CanonicalTarget{}, err
		}
		if !targetFound || targetState == GardenStateSeparate {
			return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target is hosted on a separate origin")
		}
		if !targetOpen {
			return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target is in a closed garden")
		}
		sourceState, _, sourceFound, err := s.gardenCanonicalState(ctx, q, site, sourceHost)
		if err != nil {
			return CanonicalTarget{}, err
		}
		if sourceFound && sourceState == GardenStateSeparate {
			return CanonicalTarget{}, fieldValidationError(uuid.Nil, uuid.Nil, "seo.canonical_content_id", uuid.Nil, "canonical target must belong to the same host")
		}
	}
	return CanonicalTarget{HostID: targetHost, Path: path}, nil
}

const groupPublicationLocales = `SELECT p.locale,p.canonical_path FROM content_items i
		JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id` + canonicalPublicationJoins +
	` WHERE ` + indexablePublication + ` AND i.site_id=? AND i.translation_group_id=?`

func (s *Store) languageAlternates(ctx context.Context, tx *sql.Tx, siteID, hostID, groupID uuid.UUID) ([]LanguageAlternate, error) {
	const query = groupPublicationLocales + ` ORDER BY i.locale LIMIT ?`
	started := time.Now()
	defer diagnostics.SQL(ctx, "public_language_alternates", query, started)
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), s.id(siteID), s.id(groupID), MaxLanguageAlternates+1)
	if err != nil {
		return nil, err
	}
	alternates, err := scanLanguageAlternates(rows)
	if err != nil {
		return nil, err
	}
	if len(alternates) > MaxLanguageAlternates {
		// Partial lists could produce one-way links. Omit the group on every page.
		return nil, nil
	}
	return alternates, nil
}

func scanLanguageAlternates(rows *sql.Rows) ([]LanguageAlternate, error) {
	defer rows.Close()
	alternates := make([]LanguageAlternate, 0, 4)
	for rows.Next() {
		var link LanguageAlternate
		if err := rows.Scan(&link.Locale, &link.Path); err != nil {
			return nil, err
		}
		alternates = append(alternates, link)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return alternates, nil
}

// SitemapEntry is a canonical indexable publication at the selected host.
type SitemapEntry struct {
	ContentID, TypeID      uuid.UUID
	TypeNamespace, TypeKey string
	Locale, Path           string
	Revision               int64
	PublishedAt, UpdatedAt time.Time
}

// SitemapAnchors finds the start UUID of each shard with one ordered index
// scan. It returns only shard boundaries and detects the protocol's index limit.
func (s *Store) SitemapAnchors(ctx context.Context, siteID, hostID uuid.UUID, shardSize int) ([]uuid.UUID, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || shardSize < 1 || shardSize > MaxSitemapRows {
		return nil, ErrInvalid
	}
	const query = `SELECT content_id FROM (
		SELECT p.content_id, ROW_NUMBER() OVER (ORDER BY p.content_id) AS run_position
		FROM published_items p WHERE ` + indexablePublication + `
	) AS numbered WHERE MOD(run_position-1,?)=0 ORDER BY content_id LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), shardSize, MaxSitemapShards+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var anchors []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		anchors = append(anchors, id)
	}
	return anchors, rows.Err()
}

// SitemapEntries loads one keyset range, inclusive start and exclusive end.
// A nil end UUID leaves the final range open. One extra row detects overflow
// after an index was fetched and new articles were published into its range.
func (s *Store) SitemapEntries(ctx context.Context, siteID, hostID, start, end uuid.UUID) ([]SitemapEntry, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || (end != uuid.Nil && bytes.Compare(start[:], end[:]) >= 0) {
		return nil, ErrInvalid
	}
	query := `SELECT p.content_id,p.type_id,t.namespace,t.api_key,p.locale,p.canonical_path,
		p.revision,p.published_at,COALESCE(p.updated_at,p.published_at) FROM published_items p` + canonicalPublicationJoins +
		` WHERE ` + indexablePublication + ` AND p.content_id>=?`
	args := []any{s.id(siteID), s.id(hostID), s.id(start)}
	if end != uuid.Nil {
		query += " AND p.content_id<?"
		args = append(args, s.id(end))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY p.content_id LIMIT ?"), append(args, MaxSitemapRows+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []SitemapEntry
	for rows.Next() {
		var entry SitemapEntry
		if err := rows.Scan(&entry.ContentID, &entry.TypeID, &entry.TypeNamespace, &entry.TypeKey,
			&entry.Locale, &entry.Path, &entry.Revision, &entry.PublishedAt, &entry.UpdatedAt); err != nil {
			return nil, err
		}
		entry.PublishedAt = entry.PublishedAt.UTC()
		entry.UpdatedAt = entry.UpdatedAt.UTC()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
