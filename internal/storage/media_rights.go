package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

var ErrMediaRightsInterval = errors.New("invalid media rights time interval")
var ErrMediaRightsForbidden = errors.New("media rights management is forbidden")

const MaxMediaRightsRange = 366 * 24 * time.Hour

// MediaRightsTerms are independent of the immutable media bytes and entitlements.
type MediaRightsTerms struct {
	Creator   string     `json:"creator"`
	Credit    string     `json:"credit"`
	License   string     `json:"license"`
	Source    string     `json:"source"`
	UseScope  string     `json:"use_scope"`
	ValidFrom *time.Time `json:"valid_from,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type MediaRights struct {
	MediaRightsTerms
	VersionID uuid.UUID  `json:"version_id"`
	FileID    uuid.UUID  `json:"file_id"`
	Name      string     `json:"name"`
	Territory string     `json:"territory"`
	Revision  int64      `json:"rights_revision"`
	ChangedBy uuid.UUID  `json:"changed_by,omitzero"`
	ChangedAt *time.Time `json:"changed_at,omitempty"`
}

type SaveMediaRightsInput struct {
	MediaRightsTerms
	SiteID, VersionID, ActorID uuid.UUID
	Territory                  string
	ExpectedRevision           int64
}

type MediaRightsCursor struct {
	ExpiresAt time.Time `json:"expires_at"`
	VersionID uuid.UUID `json:"version_id"`
	Territory string    `json:"territory"`
}

type MediaRightsRange struct {
	SiteID    uuid.UUID
	From, To  time.Time
	Territory string
	After     *MediaRightsCursor
	Limit     int
}

type EditorialMediaExpiry struct {
	VersionID uuid.UUID `json:"version_id"`
	Name      string    `json:"name"`
	Territory string    `json:"territory"`
	ExpiresAt time.Time `json:"expires_at"`
}

func ValidMediaRightsTerritory(territory string) bool {
	return territory == "GLOBAL" || len(territory) == 2 &&
		territory[0] >= 'A' && territory[0] <= 'Z' && territory[1] >= 'A' && territory[1] <= 'Z'
}

func validRightsTime(at time.Time) bool {
	return !at.IsZero() && at.UTC().Year() >= 1000 && at.UTC().Year() <= 9999 && at.Nanosecond()%1000 == 0
}

func validateMediaRightsTerms(terms MediaRightsTerms) error {
	for _, text := range []string{terms.Creator, terms.Credit, terms.License} {
		if text != "" && !fileText(text, 255) {
			return ErrInvalid
		}
	}
	for _, text := range []string{terms.Source, terms.UseScope} {
		if text != "" && !fileText(text, 1024) {
			return ErrInvalid
		}
	}
	if (terms.ValidFrom != nil && !validRightsTime(*terms.ValidFrom)) ||
		(terms.ExpiresAt != nil && !validRightsTime(*terms.ExpiresAt)) ||
		(terms.ValidFrom != nil && terms.ExpiresAt != nil && !terms.ValidFrom.Before(*terms.ExpiresAt)) {
		return ErrMediaRightsInterval
	}
	return nil
}

const rightsColumns = `r.version_id,v.file_id,v.display_name,r.territory,r.rights_revision,r.creator,r.credit,r.license,
	r.source,r.use_scope,r.valid_from,r.expires_at,r.changed_by,r.changed_at`
const rightsJoin = ` FROM media_rights r JOIN private_file_versions v ON v.site_id=r.site_id AND v.version_id=r.version_id`

func scanMediaRights(row interface{ Scan(...any) error }) (MediaRights, error) {
	var rights MediaRights
	var starts, expires sql.NullTime
	var changed time.Time
	err := row.Scan(&rights.VersionID, &rights.FileID, &rights.Name, &rights.Territory, &rights.Revision, &rights.Creator,
		&rights.Credit, &rights.License, &rights.Source, &rights.UseScope, &starts, &expires, &rights.ChangedBy, &changed)
	if err != nil {
		return MediaRights{}, err
	}
	rights.ChangedAt = mediaRightsTime(changed)
	if starts.Valid {
		rights.ValidFrom = mediaRightsTime(starts.Time)
	}
	if expires.Valid {
		rights.ExpiresAt = mediaRightsTime(expires.Time)
	}
	return rights, nil
}

func mediaRightsTime(value time.Time) *time.Time {
	utc := value.UTC()
	return &utc
}

func (s *Store) mediaRightsFile(ctx context.Context, db rowQueryer, site, version uuid.UUID, lock string) (MediaRights, uuid.UUID, error) {
	result := MediaRights{VersionID: version}
	var gardenID uuid.UUID
	err := db.QueryRowContext(ctx, s.bind(`SELECT file_id,display_name,garden_id FROM private_file_versions
		WHERE site_id=? AND version_id=?`+lock), s.id(site), s.id(version)).Scan(&result.FileID, &result.Name, &gardenID)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaRights{}, uuid.Nil, ErrNotFound
	}
	return result, gardenID, err
}

func (s *Store) MediaVersionRights(ctx context.Context, site, version uuid.UUID, territory string) (MediaRights, error) {
	if site == uuid.Nil || version == uuid.Nil || !ValidMediaRightsTerritory(territory) {
		return MediaRights{}, ErrInvalid
	}
	rights, err := scanMediaRights(s.db.QueryRowContext(ctx, s.bind("SELECT "+rightsColumns+rightsJoin+
		" WHERE r.site_id=? AND r.version_id=? AND r.territory=? ORDER BY r.rights_revision DESC LIMIT 1"),
		s.id(site), s.id(version), territory))
	if !errors.Is(err, sql.ErrNoRows) {
		return rights, err
	}
	rights, _, err = s.mediaRightsFile(ctx, s.db, site, version, "")
	rights.Territory = territory
	return rights, err
}

func (s *Store) SaveMediaVersionRights(ctx context.Context, in SaveMediaRightsInput) (MediaRights, error) {
	var result MediaRights
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.saveMediaVersionRightsTx(ctx, tx, in)
		return err
	})
	return result, err
}

func (s *Store) saveMediaVersionRightsTx(ctx context.Context, tx *sql.Tx, in SaveMediaRightsInput) (MediaRights, error) {
	if in.SiteID == uuid.Nil || in.VersionID == uuid.Nil || in.ActorID == uuid.Nil || !ValidMediaRightsTerritory(in.Territory) ||
		in.ExpectedRevision < 0 || in.ExpectedRevision == math.MaxInt64 {
		return MediaRights{}, ErrInvalid
	}
	if err := validateMediaRightsTerms(in.MediaRightsTerms); err != nil {
		return MediaRights{}, err
	}
	var result MediaRights
	err := func() error {
		grant, err := s.lockSiteUserGrant(ctx, tx, in.SiteID, in.ActorID)
		if errors.Is(err, ErrNotFound) {
			return ErrMediaRightsForbidden
		}
		if err != nil {
			return err
		}
		if !grant.Access().AnyPlace(CapMedia) {
			return ErrMediaRightsForbidden
		}
		var fileGarden uuid.UUID
		result, fileGarden, err = s.mediaRightsFile(ctx, tx, in.SiteID, in.VersionID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if !grant.Access().Place(CapMedia, PlaceIn(fileGarden)) {
			return ErrMediaRightsForbidden
		}
		err = tx.QueryRowContext(ctx, s.bind(`SELECT rights_revision FROM media_rights
			WHERE site_id=? AND version_id=? AND territory=? ORDER BY rights_revision DESC LIMIT 1`),
			s.id(in.SiteID), s.id(in.VersionID), in.Territory).Scan(&result.Revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if result.Revision != in.ExpectedRevision {
			return ErrConflict
		}
		if result.Revision != 0 {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE media_rights SET is_current=FALSE
				WHERE site_id=? AND version_id=? AND territory=? AND rights_revision=?`),
				s.id(in.SiteID), s.id(in.VersionID), in.Territory, result.Revision)
			if err != nil {
				return err
			}
		}
		result.Revision++
		result.Territory, result.MediaRightsTerms, result.ChangedBy = in.Territory, in.MediaRightsTerms, in.ActorID
		result.ChangedAt = mediaRightsTime(s.now().Truncate(time.Microsecond))
		if result.ValidFrom != nil {
			result.ValidFrom = mediaRightsTime(*result.ValidFrom)
		}
		if result.ExpiresAt != nil {
			result.ExpiresAt = mediaRightsTime(*result.ExpiresAt)
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO media_rights
			(site_id,version_id,territory,rights_revision,is_current,creator,credit,license,source,use_scope,valid_from,expires_at,changed_by,changed_at)
			VALUES (?,?,?,?,TRUE,?,?,?,?,?,?,?,?,?)`),
			s.id(in.SiteID), s.id(in.VersionID), result.Territory, result.Revision, result.Creator, result.Credit, result.License,
			result.Source, result.UseScope, result.ValidFrom, result.ExpiresAt, s.id(result.ChangedBy), result.ChangedAt)
		return err
	}()
	return result, err
}

func (s *Store) MediaRightsHistory(ctx context.Context, site, version uuid.UUID, territory string, before int64, limit int) ([]MediaRights, error) {
	if site == uuid.Nil || version == uuid.Nil || !ValidMediaRightsTerritory(territory) || before < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if _, _, err := s.mediaRightsFile(ctx, s.db, site, version, ""); err != nil {
		return nil, err
	}
	query := "SELECT " + rightsColumns + rightsJoin + " WHERE r.site_id=? AND r.version_id=? AND r.territory=?"
	args := []any{s.id(site), s.id(version), territory}
	if before != 0 {
		query += " AND r.rights_revision<?"
		args = append(args, before)
	}
	return s.mediaRightsPage(ctx, query+" ORDER BY r.rights_revision DESC LIMIT ?", append(args, limit))
}

func (s *Store) ExpiringMediaRights(ctx context.Context, in MediaRightsRange) ([]MediaRights, error) {
	filter, args, err := s.mediaRightsRangeFilter(in)
	if err != nil {
		return nil, err
	}
	return s.mediaRightsPage(ctx, "SELECT "+rightsColumns+rightsJoin+filter+rightsExpiryOrder, append(args, in.Limit))
}

const rightsExpiryOrder = " ORDER BY r.expires_at,r.version_id,r.territory LIMIT ?"

func (s *Store) mediaRightsRangeFilter(in MediaRightsRange) (string, []any, error) {
	if in.SiteID == uuid.Nil || in.Limit < 1 || in.Limit > 101 ||
		(in.Territory != "" && !ValidMediaRightsTerritory(in.Territory)) {
		return "", nil, ErrInvalid
	}
	if !validRightsTime(in.From) || !validRightsTime(in.To) || !in.From.Before(in.To) || in.To.Sub(in.From) > MaxMediaRightsRange {
		return "", nil, ErrMediaRightsInterval
	}
	start := in.From.UTC()
	filter := " WHERE r.site_id=? AND r.is_current=TRUE AND r.expires_at>=? AND r.expires_at<?"
	args := []any{s.id(in.SiteID), start, in.To.UTC()}
	if in.Territory != "" {
		filter += " AND r.territory=?"
		args = append(args, in.Territory)
	}
	if after := in.After; after != nil {
		if !validRightsTime(after.ExpiresAt) || after.ExpiresAt.Before(start) || !after.ExpiresAt.Before(in.To) ||
			after.VersionID == uuid.Nil || !ValidMediaRightsTerritory(after.Territory) || (in.Territory != "" && in.Territory != after.Territory) {
			return "", nil, ErrInvalid
		}
		args[1] = after.ExpiresAt.UTC()
		filter += " AND (r.expires_at,r.version_id,r.territory)>(?,?,?)"
		args = append(args, after.ExpiresAt.UTC(), s.id(after.VersionID), after.Territory)
	}
	return filter, args, nil
}

// ExpiringEditorialMediaRights lists shared versions with a visible usage in
// the selected stage. Multiple visible occurrences qualify a rights row once.
func (s *Store) ExpiringEditorialMediaRights(ctx context.Context, in MediaRightsRange, scope EditorialScope, stage string) ([]EditorialMediaExpiry, error) {
	selected := referenceUsageSelection(stage)
	if scope.SiteID != in.SiteID || selected == "" {
		return nil, ErrInvalid
	}
	filter, args, err := s.mediaRightsRangeFilter(in)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.checkReferenceUsageReady(ctx, tx, scope.SiteID); err != nil {
		return nil, err
	}

	const shared = ` AND (SELECT 1 FROM private_file_versions v
		WHERE v.site_id=r.site_id AND v.version_id=r.version_id AND v.editorial=TRUE) IS NOT NULL`
	from := "media_rights r"
	if scope.ContentID == uuid.Nil {
		// Read candidates in expiry-index order for site and locale grants.
		visible, scopeArgs := s.referenceUsageVisibility(scope, selected)
		filter += ` AND (SELECT 1 FROM revision_reference_uses u
			WHERE u.site_id=r.site_id AND u.target_kind='media' AND u.target_id=r.version_id` +
			visible + " LIMIT 1) IS NOT NULL"
		args = append(args, scopeArgs...)
	} else {
		// A key restricted to one article only needs rights for media from its
		// selected revision. Use the content/revision index to find them.
		itemScope, scopeArgs := s.referenceUsageItemScope(scope)
		uses := "SELECT DISTINCT u.site_id,u.target_id FROM " + referenceUsageActiveItem +
			` JOIN revision_reference_uses u ON u.site_id=i.site_id AND u.content_id=i.content_id` + selected +
			` WHERE i.site_id=? AND i.content_id=? AND i.trashed=FALSE AND u.target_kind='media'
			AND u.occurrence_path NOT LIKE 'sections/%'` + itemScope
		from = "(" + uses + ") used JOIN media_rights r ON r.site_id=used.site_id AND r.version_id=used.target_id"
		usesArgs := append([]any{s.id(scope.SiteID), s.id(scope.ContentID)}, scopeArgs...)
		args = append(usesArgs, args...)
	}
	// Hydrate display names after the selected page has been limited.
	page := "SELECT r.site_id,r.version_id,r.territory,r.expires_at FROM " + from + filter + shared + rightsExpiryOrder
	query := `SELECT page.version_id,v.display_name,page.territory,page.expires_at FROM (` + page + `) page
		JOIN private_file_versions v ON v.site_id=page.site_id AND v.version_id=page.version_id
		ORDER BY page.expires_at,page.version_id,page.territory`
	rows, err := tx.QueryContext(ctx, s.bind(query), append(args, in.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]EditorialMediaExpiry, 0, in.Limit)
	for rows.Next() {
		var item EditorialMediaExpiry
		if err := rows.Scan(&item.VersionID, &item.Name, &item.Territory, &item.ExpiresAt); err != nil {
			return nil, err
		}
		item.ExpiresAt = item.ExpiresAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func (s *Store) mediaRightsPage(ctx context.Context, query string, args []any) ([]MediaRights, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MediaRights, 0)
	for rows.Next() {
		rights, err := scanMediaRights(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, rights)
	}
	return items, rows.Err()
}
