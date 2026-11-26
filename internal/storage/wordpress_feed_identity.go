package storage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const maxWordPressFeedIdentityBytes = 2048
const wordpressNativeFeedIDSuffix = "#pressprout-entry"

// WordPressFeedIdentity associates captured subscriber identifiers with a
// WordPress post that already has an import checkpoint.
type WordPressFeedIdentity struct {
	ExternalID   int64
	RSSGUID      string
	RSSPermalink bool
	AtomID       string
}

// WordPressFeedImport binds a captured main feed to one destination host and
// content type. Later imports may extend the capture without changing IDs.
type WordPressFeedImport struct {
	SiteID, HostID, TypeID uuid.UUID
	SourceKey, AtomFeedID  string
	Items                  []WordPressFeedIdentity
}

// WordPressNativeFeedID identifies an uncaptured native post on a legacy alias.
func WordPressNativeFeedID(id uuid.UUID) string {
	return id.URN() + wordpressNativeFeedIDSuffix
}

// ValidWordPressRSSGUID accepts opaque XML text and preserves its exact value.
func ValidWordPressRSSGUID(value string) bool {
	if len(value) > maxWordPressFeedIdentityBytes || strings.TrimSpace(value) == "" || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if !(r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF ||
			r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF) {
			return false
		}
	}
	id, found := strings.CutSuffix(value, wordpressNativeFeedIDSuffix)
	if !found {
		return true
	}
	parsed, err := uuid.Parse(id)
	return err != nil || WordPressNativeFeedID(parsed) != value
}

// ValidWordPressAtomID accepts an absolute IRI without normalizing its bytes.
func ValidWordPressAtomID(value string) bool {
	if !ValidWordPressRSSGUID(value) {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() {
		return false
	}
	fragment := strings.IndexByte(value, '#')
	if fragment >= 0 && strings.ContainsRune(value[fragment+1:], '#') {
		return false
	}
	query := strings.IndexByte(value, '?')
	authorityStart := len(parsed.Scheme) + 3
	authorityEnd := authorityStart
	if strings.HasPrefix(value[len(parsed.Scheme)+1:], "//") {
		authorityEnd = len(value)
		if end := strings.IndexAny(value[authorityStart:], "/?#"); end >= 0 {
			authorityEnd = authorityStart + end
		}
	}
	// The URL parser does not examine percent escapes in opaque schemes.
	for i, r := range value {
		switch {
		case r == '%':
			if i+2 >= len(value) || !wordpressIRIHex(value[i+1]) || !wordpressIRIHex(value[i+2]) {
				return false
			}
		case r == '[' || r == ']':
			if i < authorityStart || i >= authorityEnd {
				return false
			}
		case r <= 0x7F:
			if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~:/?#@!$&'()*+,;=", r) {
				return false
			}
		default:
			inQuery := query >= 0 && i > query && (fragment < 0 || i < fragment)
			if !wordpressIRIUnicode(r, inQuery) {
				return false
			}
		}
	}
	return true
}

func wordpressIRIHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func wordpressIRIUnicode(r rune, query bool) bool {
	// RFC 3987 allows the ucschar ranges in IRI components. The iprivate
	// ranges may also appear in the query.
	if r >= 0xA0 && r <= 0xD7FF || r >= 0xF900 && r <= 0xFDCF || r >= 0xFDF0 && r <= 0xFFEF ||
		r >= 0x10000 && r <= 0xDFFFD && r&0xFFFF <= 0xFFFD || r >= 0xE1000 && r <= 0xEFFFD {
		return true
	}
	return query && (r >= 0xE000 && r <= 0xF8FF || r >= 0xF0000 && r&0xFFFF <= 0xFFFD)
}

// ImportWordPressFeed atomically applies a capture or an additive chunk of it.
// The upsert serializes overlapping imports even before a host has a binding.
func (s *Store) ImportWordPressFeed(ctx context.Context, in WordPressFeedImport) error {
	items, err := checkedWordPressFeedCapture(in)
	if err != nil {
		return err
	}
	in.Items = items
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.bindWordPressFeed(ctx, tx, in); err != nil {
			return err
		}
		for _, item := range in.Items {
			if err := s.persistWordPressFeedIdentity(ctx, tx, in, item); err != nil {
				return fmt.Errorf("WordPress post %d feed identity: %w", item.ExternalID, err)
			}
		}
		return nil
	})
}

func checkedWordPressFeedCapture(in WordPressFeedImport) ([]WordPressFeedIdentity, error) {
	if in.SiteID == uuid.Nil || in.HostID == uuid.Nil || in.TypeID == uuid.Nil ||
		!ValidWordPressSourceKey(in.SourceKey) || !ValidWordPressAtomID(in.AtomFeedID) {
		return nil, ErrInvalid
	}
	seen := make(map[int64]struct{}, len(in.Items))
	for _, item := range in.Items {
		if item.ExternalID <= 0 || !ValidWordPressRSSGUID(item.RSSGUID) || !ValidWordPressAtomID(item.AtomID) || item.AtomID == in.AtomFeedID {
			return nil, fmt.Errorf("invalid feed identity for WordPress post %d: %w", item.ExternalID, ErrInvalid)
		}
		if _, exists := seen[item.ExternalID]; exists {
			return nil, fmt.Errorf("duplicate WordPress post %d in feed capture: %w", item.ExternalID, ErrConflict)
		}
		seen[item.ExternalID] = struct{}{}
	}
	in.Items = slices.Clone(in.Items)
	slices.SortFunc(in.Items, func(a, b WordPressFeedIdentity) int {
		return cmp.Compare(a.ExternalID, b.ExternalID)
	})
	return in.Items, nil
}

func (s *Store) bindWordPressFeed(ctx context.Context, tx *sql.Tx, in WordPressFeedImport) error {
	site, host, kind := s.id(in.SiteID), s.id(in.HostID), s.id(in.TypeID)
	if err := s.requireWordPressFeedHost(ctx, tx, site, host); err != nil {
		return err
	}
	if err := s.lockWordPressFeedType(ctx, tx, in.SiteID, in.TypeID); err != nil {
		return err
	}
	var overlap bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM wordpress_event_feed_imports
		WHERE site_id=? AND host_id=? AND type_id=?)`), site, host, kind).Scan(&overlap); err != nil {
		return err
	}
	if overlap {
		return fmt.Errorf("WordPress Event subscription requires a separate type: %w", ErrConflict)
	}
	insert := `INSERT INTO wordpress_feed_imports (site_id,host_id,type_id,source_key,atom_feed_id) VALUES (?,?,?,?,?)`
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT (site_id,host_id) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE host_id=wordpress_feed_imports.host_id"
	}
	if _, err := tx.ExecContext(ctx, s.bind(insert), site, host, kind, in.SourceKey, in.AtomFeedID); err != nil {
		return err
	}
	var boundType uuid.UUID
	var boundSource, boundAtomID string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id,source_key,atom_feed_id FROM wordpress_feed_imports
		WHERE site_id=? AND host_id=? FOR UPDATE`), site, host).Scan(&boundType, &boundSource, &boundAtomID)
	if err != nil {
		return err
	}
	if boundType != in.TypeID || boundSource != in.SourceKey || boundAtomID != in.AtomFeedID {
		return fmt.Errorf("WordPress feed host already has a different binding: %w", ErrConflict)
	}
	return nil
}

func (s *Store) requireWordPressFeedHost(ctx context.Context, tx *sql.Tx, site, host any) error {
	var knownHost bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_installation WHERE site_id=? AND host_id=?)
		OR EXISTS (SELECT 1 FROM reading_settings WHERE site_id=? AND host_id=?)
		OR EXISTS (SELECT 1 FROM routes WHERE site_id=? AND host_id=?)`), site, host, site, host, site, host).Scan(&knownHost)
	if err != nil {
		return err
	}
	if !knownHost {
		return fmt.Errorf("destination feed host: %w", ErrNotFound)
	}
	return nil
}

func (s *Store) lockWordPressFeedType(ctx context.Context, tx *sql.Tx, site, kind uuid.UUID) error {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id FROM content_types
		WHERE site_id=? AND type_id=? AND provisioning_state='active' FOR UPDATE`), s.id(site), s.id(kind)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) persistWordPressFeedIdentity(ctx context.Context, tx *sql.Tx, in WordPressFeedImport, item WordPressFeedIdentity) error {
	contentID, err := s.saveWordPressFeedIdentity(ctx, tx, "wordpress_feed_identities", in, item)
	if err != nil {
		return err
	}
	// The content lock serializes the capture with publication and host moves.
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE published_items SET wordpress_feed_member=TRUE
		WHERE content_id=? AND site_id=? AND host_id=? AND NOT wordpress_feed_member`), s.id(contentID), s.id(in.SiteID), s.id(in.HostID))
	return err
}

func (s *Store) saveWordPressFeedIdentity(ctx context.Context, tx *sql.Tx, table string, in WordPressFeedImport, item WordPressFeedIdentity) (uuid.UUID, error) {
	site, host := s.id(in.SiteID), s.id(in.HostID)
	var contentID uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT m.content_id FROM wordpress_import_items m JOIN content_items c
		ON c.site_id=m.site_id AND c.content_id=m.content_id
		WHERE m.site_id=? AND m.source_key=? AND m.external_id=? AND c.type_id=? FOR UPDATE`),
		site, in.SourceKey, item.ExternalID, s.id(in.TypeID)).Scan(&contentID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	prior := WordPressFeedIdentity{ExternalID: item.ExternalID}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT rss_guid,rss_permalink,atom_id FROM `+table+`
		WHERE site_id=? AND host_id=? AND content_id=?`), site, host, s.id(contentID)).
		Scan(&prior.RSSGUID, &prior.RSSPermalink, &prior.AtomID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO `+table+` (site_id,host_id,content_id,rss_guid,rss_permalink,atom_id)
			VALUES (?,?,?,?,?,?)`), site, host, s.id(contentID), item.RSSGUID, item.RSSPermalink, item.AtomID)
		if uniqueViolation(err) {
			return uuid.Nil, ErrConflict
		}
	case err == nil && prior != item:
		return uuid.Nil, ErrConflict
	}
	return contentID, err
}

func (s *Store) verifyWordPressFeedIdentities(ctx context.Context) error {
	// Native restore can bypass foreign keys. Stream identifiers through the
	// same validation used during capture and check their exact ownership.
	if err := s.verifyWordPressFeedBindings(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.rss_guid,i.rss_permalink,i.atom_id,
		(f.site_id IS NOT NULL AND c.content_id IS NOT NULL AND m.external_id IS NOT NULL
			AND m.external_id>0 AND i.atom_id<>f.atom_feed_id)
		FROM wordpress_feed_identities i
		LEFT JOIN wordpress_feed_imports f ON f.site_id=i.site_id AND f.host_id=i.host_id
		LEFT JOIN content_items c ON c.site_id=i.site_id AND c.content_id=i.content_id AND c.type_id=f.type_id
		LEFT JOIN wordpress_import_items m ON m.content_id=i.content_id AND m.site_id=i.site_id AND m.source_key=f.source_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var guid, atomID string
		var permalink, owned bool
		if err := rows.Scan(&guid, &permalink, &atomID, &owned); err != nil {
			return err
		}
		if !owned || !ValidWordPressRSSGUID(guid) || !ValidWordPressAtomID(atomID) {
			return errors.New("invalid WordPress feed identity or import ownership")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.verifyWordPressFeedMembership(ctx)
}

func (s *Store) verifyWordPressFeedMembership(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM published_items p
		LEFT JOIN wordpress_feed_identities i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.host_id=p.host_id
		LEFT JOIN wordpress_import_items w ON w.content_id=p.content_id AND w.site_id=p.site_id
		WHERE p.wordpress_feed_member<>(i.content_id IS NOT NULL OR w.content_id IS NULL)
	)`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid WordPress feed publication membership")
	}
	return nil
}

func (s *Store) verifyWordPressFeedBindings(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT f.site_id,f.host_id,f.type_id,f.source_key,f.atom_feed_id,t.type_id IS NOT NULL
		FROM wordpress_feed_imports f LEFT JOIN content_types t ON t.site_id=f.site_id AND t.type_id=f.type_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, host, kind uuid.UUID
		var sourceKey, atomID string
		var owned bool
		if err := rows.Scan(&site, &host, &kind, &sourceKey, &atomID, &owned); err != nil {
			return err
		}
		if !owned || site == uuid.Nil || host == uuid.Nil || kind == uuid.Nil ||
			!ValidWordPressSourceKey(sourceKey) || !ValidWordPressAtomID(atomID) {
			return errors.New("invalid WordPress feed binding or type ownership")
		}
	}
	return rows.Err()
}
