package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type PublicationChange struct {
	SiteID          uuid.UUID `json:"site_id"`
	ContentID       uuid.UUID `json:"content_id"`
	ActorID         uuid.UUID `json:"actor_id"`
	ExpectedVersion int64     `json:"expected_version"`
}

type PublishInput struct {
	PublicationChange
	HostID     uuid.UUID `json:"host_id"`
	Revision   int64     `json:"revision"`
	Path       string    `json:"path"`
	Visibility string    `json:"visibility"`
	// PublishedAt optionally sets the original publication date of an article first published
	// elsewhere. Without it a public article keeps its first date and a new one gets the current time.
	PublishedAt time.Time `json:"published_at,omitzero"`
	// UpdatedAt optionally preserves the source last-modified timestamp during imports.
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

type PublishedItem struct {
	*PublishedCard
	ContentID, TypeID, SiteID, HostID uuid.UUID
	Locale, Title, Path               string
	Excerpt                           string
	Revision, Generation              int64
	PublishedAt                       time.Time
	UpdatedAt                         time.Time
	Sticky                            bool  `json:"-"`
	FieldPolicyVersion                int64 `json:"-"`
}

// PublishedCard contains the safe card projection loaded by ListPublishedType.
type PublishedCard struct {
	FeaturedImageURL    string              `json:",omitempty"`
	FeaturedImageWidth  int                 `json:",omitempty"`
	FeaturedImageHeight int                 `json:",omitempty"`
	Fields              content.ThemeFields `json:",omitempty"`
	// FeaturedImageAlt and FeaturedImageCaption are the cover's media library
	// texts in the item's language.
	FeaturedImageAlt     string `json:",omitempty"`
	FeaturedImageCaption string `json:",omitempty"`
}

type transition struct {
	PublicationChange
	typeID, groupID       uuid.UUID
	gardenID, ownerID     uuid.UUID
	locale, typeKey       string
	typeNamespace         string
	generation            int64
	schemaVersion         int64
	draftRevision         int64
	originalPublishedAt   sql.NullTime
	trashed               bool
	suppressNotifications bool
	wordpressImport       bool
	preserveUpdatedAt     bool
	// reviewedCopy publishes a system copy of the live revision that differs
	// only by a removed term, so it needs no review of its own.
	reviewedCopy bool
	// existingSchedule runs a schedule that was already persisted before reserved
	// path enforcement took effect.
	existingSchedule bool
}

// PathError says why an address cannot be used. It matches ErrInvalid when the
// address itself is wrong and ErrConflict when something else holds it.
type PathError struct {
	Reason string
	kind   error
}

func (e *PathError) Error() string { return e.kind.Error() + ": " + e.Reason }
func (e *PathError) Unwrap() error { return e.kind }

func normalizePath(raw string) (string, error) {
	if !strings.HasPrefix(raw, "/") || len(raw) > 1536 || strings.ContainsAny(raw, "?#") {
		return "", &PathError{"invalid absolute route path", ErrInvalid}
	}
	if raw == "/" {
		return "/", nil
	}
	parts := strings.Split(strings.TrimSuffix(raw[1:], "/"), "/")
	for i, part := range parts {
		value, err := url.PathUnescape(part)
		if err != nil || !utf8.ValidString(value) || value == "" || value == "." || value == ".." ||
			strings.ContainsAny(value, "/\\%?#") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return "", &PathError{"invalid route segment", ErrInvalid}
		}
		parts[i] = norm.NFC.String(value)
	}
	path := "/" + strings.Join(parts, "/")
	if len(path) > 512 {
		return "", &PathError{"route exceeds 512 UTF-8 bytes", ErrInvalid}
	}
	return path, nil
}

func (t transition) target() Target {
	return TargetFor(t.gardenID, t.locale, t.typeID, t.ownerID)
}

func (s *Store) lockPublication(ctx context.Context, tx *sql.Tx, change PublicationChange) (transition, error) {
	t, err := s.lockPublicationVersion(ctx, tx, change, false)
	if err == nil && t.trashed {
		err = ErrConflict
	}
	return t, err
}

func (s *Store) lockPublicationVersion(ctx context.Context, tx *sql.Tx, change PublicationChange, latest bool) (transition, error) {
	t := transition{PublicationChange: change}
	if change.SiteID == uuid.Nil || change.ContentID == uuid.Nil || change.ActorID == uuid.Nil || (!latest && change.ExpectedVersion < 1) {
		return t, ErrInvalid
	}
	// Acquire the shared registry lock before the item lock. Schema updates
	// take an exclusive registry lock and disjoint publications share this lock.
	err := tx.QueryRowContext(ctx, s.bind("SELECT type_id FROM content_items WHERE site_id=? AND content_id=?"), s.id(change.SiteID), s.id(change.ContentID)).Scan(&t.typeID)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT api_key,active_schema_version,namespace FROM content_types
		WHERE type_id=? AND site_id=? AND provisioning_state='active'`+lock), s.id(t.typeID), s.id(change.SiteID)).
		Scan(&t.typeKey, &t.schemaVersion, &t.typeNamespace)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	var version int64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT translation_group_id,garden_id,owner_id,locale,concurrency_version,publication_generation,draft_revision,trashed,original_published_at
		FROM content_items WHERE site_id=? AND content_id=? AND type_id=? FOR UPDATE`), s.id(change.SiteID), s.id(change.ContentID), s.id(t.typeID)).
		Scan(&t.groupID, &t.gardenID, &t.ownerID, &t.locale, &version, &t.generation, &t.draftRevision, &t.trashed, &t.originalPublishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if !latest && version != change.ExpectedVersion {
		return t, ErrConflict
	}
	t.ExpectedVersion = version
	if t.generation == int64(^uint64(0)>>1) || version == int64(^uint64(0)>>1) {
		return t, ErrInvalid
	}
	t.generation++
	return t, nil
}

// Publish selects one immutable revision. A caller that has authorized the
// command supplies its site, actor and expected item version.
func (s *Store) Publish(ctx context.Context, in PublishInput) (PublishedItem, error) {
	result, _, err := s.PublishWithEvent(ctx, in)
	return result, err
}

// PublishWithEvent returns the publication and its committed outbox event ID.
func (s *Store) PublishWithEvent(ctx context.Context, in PublishInput) (PublishedItem, uuid.UUID, error) {
	var result PublishedItem
	var eventID uuid.UUID
	path, err := normalizedPublishPath(in)
	if err != nil {
		return result, uuid.Nil, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		t, err := s.lockPublication(ctx, tx, in.PublicationChange)
		if err != nil {
			return err
		}
		if err := s.publishLocked(ctx, tx, in, path, t, &result, &eventID); err != nil {
			return err
		}
		return s.notifyPublishedTx(ctx, tx, result, in.ActorID, false)
	})
	if err != nil {
		return PublishedItem{}, uuid.Nil, err
	}
	return result, eventID, nil
}

func normalizedPublishPath(in PublishInput) (string, error) {
	if in.HostID == uuid.Nil || in.Revision < 1 || (in.Visibility != "public" && in.Visibility != "private") {
		return "", ErrInvalid
	}
	return normalizePath(in.Path)
}

// checkLanguagePath accepts a path the host's language layout gives to locale, or the item's
// current or retained canonical path on the host, which stays usable after the layout changes.
func (s *Store) checkLanguagePath(ctx context.Context, tx *sql.Tx, site, host, content uuid.UUID, locale, path string) error {
	layout, err := s.languageLayout(ctx, tx, site, host)
	if err != nil {
		return err
	}
	if layout.Fits(path, locale) {
		return nil
	}
	var current string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT canonical_path FROM published_items WHERE site_id=? AND host_id=? AND content_id=?`),
		s.id(site), s.id(host), s.id(content)).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current == path {
		return nil
	}
	var retained string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT normalized_path FROM retained_article_routes WHERE content_id=? AND site_id=? AND host_id=? AND kind='canonical'`),
		s.id(content), s.id(site), s.id(host)).Scan(&retained)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if retained == path {
		return nil
	}
	if locale == layout.Default {
		return &PathError{fmt.Sprintf("a path in the default language %s cannot start with another language's code", locale), ErrInvalid}
	}
	return &PathError{fmt.Sprintf("a path in %s must start with /%s/", locale, locale), ErrInvalid}
}

// checkReservedPath refuses new reserved addresses while letting a page that
// already holds that canonical path publish again at it. Path-prefixed
// sub-gardens reserve only garden-scoped platform routes; host roots (the main
// garden and separate-host gardens) reserve all platform routes.
func (s *Store) checkReservedPath(ctx context.Context, tx *sql.Tx, site, host, content uuid.UUID, path string) error {
	hostRoot, err := s.hostIsRootTx(ctx, tx, site, host)
	if err != nil {
		return err
	}
	if !IsReservedPathForHost(path, hostRoot) {
		return nil
	}
	var current string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT canonical_path FROM published_items WHERE site_id=? AND host_id=? AND content_id=?`),
		s.id(site), s.id(host), s.id(content)).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current == path {
		return nil
	}
	return ErrReservedPath
}

type preloadedRevision struct {
	revision int64
	snap     Snapshot
	retained []FieldDefinition
	active   []FieldDefinition
}

func (s *Store) publishLocked(ctx context.Context, tx *sql.Tx, in PublishInput, path string, t transition, result *PublishedItem, eventID *uuid.UUID) error {
	return s.publishLockedWithPreload(ctx, tx, in, path, t, nil, result, eventID)
}

func (s *Store) publishLockedWithPreload(ctx context.Context, tx *sql.Tx, in PublishInput, path string, t transition, preloaded *preloadedRevision, result *PublishedItem, eventID *uuid.UUID) error {
	if t.typeID == SectionTypeID(in.SiteID) {
		return fmt.Errorf("%w: approve this reusable section revision for inclusion in articles", ErrInvalid)
	}
	if !t.existingSchedule {
		if err := s.checkReservedPath(ctx, tx, in.SiteID, in.HostID, in.ContentID, path); err != nil {
			return err
		}
	}
	// A garden can take an address after a schedule was saved. Visitors would
	// never reach a page published there, so a due schedule fails instead.
	if err := s.checkGardenAddressClaimTx(ctx, tx, in.SiteID, in.HostID, path); err != nil {
		return err
	}
	// If in.HostID is registered as a garden on this site, the article must belong to it.
	if t.gardenID != uuid.Nil && t.gardenID != in.HostID {
		var hostIsGarden bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`),
			s.id(in.SiteID), s.id(in.HostID)).Scan(&hostIsGarden); err != nil {
			return err
		}
		if hostIsGarden {
			return fmt.Errorf("%w: article belongs to another garden; move it before publishing here", ErrConflict)
		}
	}
	if err := s.checkLanguagePath(ctx, tx, in.SiteID, in.HostID, in.ContentID, t.locale, path); err != nil {
		return err
	}
	operationTime := s.now().UTC().Truncate(time.Microsecond)
	item := PublishedItem{ContentID: in.ContentID, TypeID: t.typeID, SiteID: in.SiteID, HostID: in.HostID, Locale: t.locale, Path: path,
		Revision: in.Revision, Generation: t.generation, PublishedAt: operationTime, UpdatedAt: operationTime}
	snapshot := Snapshot{ContentID: in.ContentID, TypeID: t.typeID, Revision: in.Revision}
	var fields []FieldDefinition
	var activeFields []FieldDefinition
	var selected map[uuid.UUID]bool
	var err error
	validateContent := !t.reviewedCopy && !t.wordpressImport
	usePreloaded := preloaded != nil && preloaded.revision == in.Revision
	if in.Visibility == "public" || validateContent {
		if usePreloaded {
			activeFields = preloaded.active
			fields = preloaded.active
		} else {
			fields, err = s.retainedSchema(ctx, tx, t.typeID, t.schemaVersion)
			if err != nil {
				return err
			}
			activeFields = fields
		}
	}
	if in.Visibility == "public" {
		policy, err := s.schemaProjectionFields(ctx, tx, t.typeID, activeFields)
		if err != nil {
			return err
		}
		selected = projectedFields(policy)
	}
	checkValues := validateContent && checksPublication(activeFields)
	loadFields := len(selected) > 0 || checkValues
	// The projection policy is fixed by the registry lock, so the immutable
	// revision can be read once while loading its field document only when needed.
	var body, rawValues []byte
	var sourcePublished sql.NullTime
	var nativeItem, wordpressFeedMember bool
	var reviewBlocked bool
	var columns string
	var destinations []any
	if usePreloaded {
		item.Title = preloaded.snap.Title
		snapshot.SchemaVersion = preloaded.snap.SchemaVersion
		body = preloaded.snap.Body
		columns = `w.source_published_at,
		(NOT ? AND NOT EXISTS (SELECT 1 FROM wordpress_import_items m WHERE m.content_id=a.content_id)),
		EXISTS (SELECT 1 FROM wordpress_feed_identities i WHERE i.content_id=a.content_id AND i.site_id=? AND i.host_id=?)`
		destinations = []any{&sourcePublished, &nativeItem, &wordpressFeedMember, &reviewBlocked}
	} else {
		columns = `a.title,a.schema_version,a.body,w.source_published_at,
		(NOT ? AND NOT EXISTS (SELECT 1 FROM wordpress_import_items m WHERE m.content_id=a.content_id)),
		EXISTS (SELECT 1 FROM wordpress_feed_identities i WHERE i.content_id=a.content_id AND i.site_id=? AND i.host_id=?)`
		destinations = []any{&item.Title, &snapshot.SchemaVersion, &body, &sourcePublished, &nativeItem, &wordpressFeedMember}
		if loadFields {
			columns += ",a.fields"
			destinations = append(destinations, &rawValues)
		}
		destinations = append(destinations, &reviewBlocked)
	}
	err = tx.QueryRowContext(ctx, s.bind("SELECT "+columns+","+editorialReviewBlocked+` FROM article_revisions a
		LEFT JOIN wordpress_revision_attribution w ON w.content_id=a.content_id AND w.revision=a.revision
		WHERE a.content_id=? AND a.revision=? AND a.type_id=?`), t.wordpressImport, s.id(in.SiteID), s.id(in.HostID),
		s.id(in.SiteID), s.id(in.SiteID), s.id(in.ContentID), in.Revision, s.id(t.typeID)).Scan(destinations...)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if reviewBlocked && !t.reviewedCopy {
		return ErrReviewRequired
	}
	if validateContent && strings.TrimSpace(item.Title) == "" {
		return fmt.Errorf("%w: title is required", ErrInvalid)
	}
	wordpressFeedMember = nativeItem || wordpressFeedMember
	if in.Visibility == "public" {
		if _, err := s.expandSections(ctx, tx, sectionRead{site: in.SiteID, locale: t.locale, approveOnly: true, includeRetired: true}, in.ContentID, body); err != nil {
			return sectionEditorialError(err, "approve all exact reusable section revisions before publishing")
		}
	}
	switch {
	case sourcePublished.Valid:
		item.PublishedAt = sourcePublished.Time.UTC()
	case !in.PublishedAt.IsZero():
		original, valid := archiveInstant(in.PublishedAt)
		if !valid || original.After(operationTime) {
			return fmt.Errorf("%w: the original publication date must be a past date", ErrInvalid)
		}
		item.PublishedAt = original
	case t.originalPublishedAt.Valid:
		item.PublishedAt = t.originalPublishedAt.Time.UTC()
	}
	if in.Visibility == "public" {
		t.originalPublishedAt = sql.NullTime{Time: item.PublishedAt, Valid: true}
	}
	if (t.wordpressImport || t.preserveUpdatedAt) && !in.UpdatedAt.IsZero() {
		if mod, valid := archiveInstant(in.UpdatedAt); valid && !mod.After(operationTime) {
			if mod.Before(item.PublishedAt) {
				mod = item.PublishedAt
			}
			item.UpdatedAt = mod
		}
	}
	var values []FieldValue
	if usePreloaded {
		fields = preloaded.retained
		snapshot.Values = preloaded.snap.Values
	}
	if loadFields {
		if !usePreloaded {
			if snapshot.SchemaVersion != t.schemaVersion {
				fields, err = s.retainedSchema(ctx, tx, t.typeID, snapshot.SchemaVersion)
				if err != nil {
					return err
				}
			}
			snapshot.Values, err = decodeFieldValues(rawValues)
			if err != nil {
				return err
			}
		}
		if checkValues {
			if err = validatePublicationValues(fields, snapshot.Values); err != nil {
				return err
			}
		}
		if len(selected) > 0 {
			values, err = projectionValues(fields, snapshot.Values, selected)
			if err != nil {
				return err
			}
		}
	}
	delta, err := s.planPublicationDelta(ctx, tx, item, values)
	if err != nil {
		return err
	}
	if err = s.claimRoute(ctx, tx, item); err != nil {
		return err
	}
	if err = s.restoreRetainedRoutes(ctx, tx, item); err != nil {
		return err
	}
	// Both sitemap policies follow the selected immutable revision, including
	// when an older reviewed revision replaces the current publication.
	metadata := content.ReadSEO(body)
	if in.Visibility == "public" {
		if id := metadata.CanonicalContentID; id != uuid.Nil {
			if _, err := s.validateCanonicalTarget(ctx, tx, in.SiteID, in.HostID, in.ContentID, id); err != nil {
				return err
			}
		}
		item.Excerpt = content.ReadExcerpt(body)
		item.Sticky, err = s.postSticky(ctx, tx, in.SiteID, t.typeID, body)
		if err != nil {
			return err
		}
	}
	if delta != nil {
		err = s.applyPublicationDelta(ctx, tx, item, &snapshot, in.Visibility, metadata, wordpressFeedMember, delta)
	} else {
		err = s.replacePublication(ctx, tx, item, &snapshot, in.Visibility, metadata, wordpressFeedMember, values)
	}
	if err != nil {
		return err
	}
	if in.Visibility == "public" {
		var placed placedFieldSearch
		if fieldSearchEnabled(activeFields) {
			placed, err = s.projectPublicationFieldSearch(ctx, tx, item, t.schemaVersion, snapshot, body, fields, activeFields, loadFields || usePreloaded)
			if err != nil {
				return err
			}
		}
		err = s.writePublicSearchDocument(ctx, tx, item, body, placed, false)
	} else {
		err = s.clearPublicSearchDocument(ctx, tx, item.ContentID)
	}
	if err != nil {
		return err
	}
	if t.isCorePost() {
		if err := s.recordNewsPublication(ctx, tx, t, in.Visibility, nativeItem, sourcePublished, operationTime); err != nil {
			return err
		}
	}
	id, err := s.finishPublication(ctx, tx, t, in.Revision, "content.published", in.Visibility, operationTime)
	if err != nil {
		return err
	}
	*result = item
	if eventID != nil {
		*eventID = id
	}
	return nil
}

func (s *Store) replacePublication(ctx context.Context, tx *sql.Tx, item PublishedItem, snapshot *Snapshot, visibility string, metadata content.SEO, wordpressFeedMember bool, values []FieldValue) error {
	// The content row is already locked. Replacing the projection in this
	// transaction is portable and cannot expose an intermediate withdrawal.
	if err := s.clearPublishedFields(ctx, tx, item.ContentID, len(values)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM published_items WHERE content_id=?"), s.id(item.ContentID)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO published_items
		(content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,updated_at,publication_generation,noindex,noimageindex,wordpress_feed_member,excerpt,sticky)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(item.ContentID), s.id(item.SiteID), s.id(item.TypeID), item.Locale, item.Revision,
		item.Title, s.id(item.HostID), item.Path, visibility, item.PublishedAt, item.UpdatedAt, item.Generation, metadata.NoIndex, metadata.NoImageIndex, wordpressFeedMember,
		sql.NullString{String: item.Excerpt, Valid: item.Excerpt != ""}, item.Sticky)
	if err != nil {
		return err
	}
	return s.writePublishedFields(ctx, tx, snapshot, item.Generation, values)
}

func (s *Store) claimRoute(ctx context.Context, tx *sql.Tx, item PublishedItem) error {
	_, err := tx.ExecContext(ctx, s.bind("UPDATE routes SET kind='redirect',redirect_status=308 WHERE site_id=? AND content_id=? AND kind='canonical'"), s.id(item.SiteID), s.id(item.ContentID))
	if err != nil {
		return err
	}
	args := []any{s.id(item.SiteID), s.id(item.HostID), item.Path}
	var owner uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM routes WHERE site_id=? AND host_id=? AND normalized_path=? FOR UPDATE"), args...).Scan(&owner)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// A content type's archive at /{locale}/{slug} keeps its address.
		var claimed bool
		claimed, err = s.archiveClaimsPathForHost(ctx, tx, item.SiteID, item.HostID, item.Path)
		if err != nil {
			return err
		}
		if claimed {
			return &PathError{"the archive of a content type uses " + item.Path, ErrConflict}
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind) VALUES (?,?,?,?,'canonical')"), append(args, s.id(item.ContentID))...)
		if uniqueViolation(err) {
			return &PathError{"another page uses " + item.Path, ErrConflict}
		}
	case err != nil:
		return err
	case owner != item.ContentID:
		return &PathError{"another page uses " + item.Path, ErrConflict}
	default:
		_, err = tx.ExecContext(ctx, s.bind("UPDATE routes SET kind='canonical',redirect_status=308 WHERE site_id=? AND host_id=? AND normalized_path=?"), args...)
	}
	return err
}

func (s *Store) Unpublish(ctx context.Context, change PublicationChange) error {
	_, err := s.UnpublishWithEvent(ctx, change)
	return err
}

// UnpublishWithEvent returns the committed outbox event ID for the withdrawal.
func (s *Store) UnpublishWithEvent(ctx context.Context, change PublicationChange) (uuid.UUID, error) {
	var eventID uuid.UUID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		t, err := s.lockPublication(ctx, tx, change)
		if err != nil {
			return err
		}
		var revision int64
		err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=?"), s.id(change.SiteID), s.id(change.ContentID)).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		eventID, err = s.unpublishLocked(ctx, tx, t, revision)
		return err
	})
	if err != nil {
		return uuid.Nil, err
	}
	return eventID, nil
}

func (s *Store) unpublishLocked(ctx context.Context, tx *sql.Tx, t transition, revision int64) (uuid.UUID, error) {
	if err := s.removePublication(ctx, tx, t.PublicationChange); err != nil {
		return uuid.Nil, err
	}
	return s.finishPublication(ctx, tx, t, revision, "content.unpublished", "", s.now().UTC().Truncate(time.Microsecond))
}

func (s *Store) retainArticleRoutes(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID) error {
	var hasRoutes bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM routes WHERE site_id=? AND content_id=?)`),
		s.id(site), s.id(contentID)).Scan(&hasRoutes); err != nil {
		return err
	}
	if !hasRoutes {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM retained_article_routes WHERE content_id=? AND site_id=?`),
		s.id(contentID), s.id(site)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO retained_article_routes
		(content_id,site_id,host_id,normalized_path,kind,redirect_status)
		SELECT content_id,site_id,host_id,normalized_path,kind,redirect_status
		FROM routes WHERE site_id=? AND content_id=?`),
		s.id(site), s.id(contentID))
	return err
}

func (s *Store) restoreRetainedRoutes(ctx context.Context, tx *sql.Tx, item PublishedItem) error {
	type retainedRoute struct {
		path   string
		kind   string
		status int
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT normalized_path,kind,redirect_status
		FROM retained_article_routes
		WHERE content_id=? AND site_id=? AND host_id=?
		ORDER BY normalized_path`),
		s.id(item.ContentID), s.id(item.SiteID), s.id(item.HostID))
	if err != nil {
		return err
	}
	var retained []retainedRoute
	for rows.Next() {
		var r retainedRoute
		if err := rows.Scan(&r.path, &r.kind, &r.status); err != nil {
			rows.Close()
			return err
		}
		retained = append(retained, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(retained) == 0 {
		return nil
	}
	hostRoot, err := s.hostIsRootTx(ctx, tx, item.SiteID, item.HostID)
	if err != nil {
		return err
	}
	for _, r := range retained {
		if r.path == item.Path {
			continue
		}
		if IsReservedPathForHost(r.path, hostRoot) {
			continue
		}
		if err := s.checkGardenAddressClaimTx(ctx, tx, item.SiteID, item.HostID, r.path); err != nil {
			continue
		}
		claimed, err := s.archiveClaimsPathForHost(ctx, tx, item.SiteID, item.HostID, r.path)
		if err != nil {
			return err
		}
		if claimed {
			continue
		}
		status := r.status
		if r.kind == "canonical" {
			status = 308
		}
		insert := `INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind,redirect_status) VALUES (?,?,?,?,'redirect',?)`
		if s.engine == PostgreSQL {
			insert += ` ON CONFLICT (site_id,host_id,normalized_path) DO NOTHING`
		} else {
			insert += ` ON DUPLICATE KEY UPDATE normalized_path=routes.normalized_path`
		}
		if _, err := tx.ExecContext(ctx, s.bind(insert), s.id(item.SiteID), s.id(item.HostID), r.path, s.id(item.ContentID), status); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM retained_article_routes WHERE content_id=? AND site_id=? AND host_id=?`),
		s.id(item.ContentID), s.id(item.SiteID), s.id(item.HostID))
	return err
}

func (s *Store) removePublication(ctx context.Context, tx *sql.Tx, change PublicationChange) error {
	if err := s.retainPatternRedirectWithdrawals(ctx, tx, change.SiteID, change.ContentID); err != nil {
		return err
	}
	if err := s.retainArticleRoutes(ctx, tx, change.SiteID, change.ContentID); err != nil {
		return err
	}
	if err := s.clearPublicSearchDocument(ctx, tx, change.ContentID); err != nil {
		return err
	}
	if err := s.clearPublishedFields(ctx, tx, change.ContentID, 0); err != nil {
		return err
	}
	for _, q := range []string{"DELETE FROM routes WHERE site_id=? AND content_id=?", "DELETE FROM published_items WHERE site_id=? AND content_id=?"} {
		if _, err := tx.ExecContext(ctx, s.bind(q), s.id(change.SiteID), s.id(change.ContentID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) recordPublicationAudit(ctx context.Context, tx *sql.Tx, t transition, revision int64, action string, when time.Time) error {
	return s.insertPublicationAudit(ctx, tx, t, revision, action, when, nil)
}

func (s *Store) insertPublicationAudit(ctx context.Context, tx *sql.Tx, t transition, revision int64, action string, when time.Time, redirect *RedirectAudit) error {
	var details []byte
	if redirect != nil {
		raw, err := json.Marshal(redirect)
		if err != nil {
			return err
		}
		details = raw
	}
	auditID, err := s.newID()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO audit_entries(audit_id,site_id,content_id,actor_id,action,revision,publication_generation,created_at,redirect_details)
		VALUES (?,?,?,?,?,?,?,?,?)`), s.id(auditID), s.id(t.SiteID), s.id(t.ContentID), s.id(t.ActorID), action, revision, t.generation, when, nullableJSON(details))
	return err
}

func (s *Store) finishPublication(ctx context.Context, tx *sql.Tx, t transition, revision int64, event, visibility string, when time.Time) (uuid.UUID, error) {
	_, err := tx.ExecContext(ctx, s.bind("UPDATE content_items SET publication_generation=?,concurrency_version=concurrency_version+1,original_published_at=? WHERE content_id=?"), t.generation, t.originalPublishedAt, s.id(t.ContentID))
	if err != nil {
		return uuid.Nil, err
	}
	return s.recordPublicationEvent(ctx, tx, t, revision, event, visibility, when)
}

func (s *Store) recordPublicationEvent(ctx context.Context, tx *sql.Tx, t transition, revision int64, event, visibility string, when time.Time) (uuid.UUID, error) {
	if err := s.recordPublicationAudit(ctx, tx, t, revision, event, when); err != nil {
		return uuid.Nil, err
	}
	eventID, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	envelope := map[string]any{"name": event, "version": 1, "event_id": eventID, "site_id": t.SiteID, "type": t.typeKey, "type_id": t.typeID,
		"content_id": t.ContentID, "revision": revision, "publication_generation": t.generation, "locale": t.locale,
		"occurred_at": when.Format("2006-01-02T15:04:05.000000Z07:00")}
	if t.suppressNotifications {
		envelope["suppress_notifications"] = true
	}
	if event == "content.unpublished" {
		envelope["state"] = "unpublished"
	} else {
		envelope["visibility"] = visibility
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox(event_id,event_name,event_version,site_id,content_id,revision,publication_generation,payload,created_at)
		VALUES (?,?,1,?,?,?,?,?,?)`), s.id(eventID), event, s.id(t.SiteID), s.id(t.ContentID), revision, t.generation, string(payload), when)
	if err != nil {
		return uuid.Nil, err
	}
	if !t.suppressNotifications {
		if err := s.EnqueueWebhookEventTx(ctx, tx, t.SiteID, event, eventID.String(), envelope); err != nil {
			return uuid.Nil, err
		}
	}
	if err := s.advanceFeed(ctx, tx, t, when); err != nil {
		return uuid.Nil, err
	}
	// All writers acquire shared counter rows in the same order.
	for _, scope := range [][2]string{{"alternates", t.groupID.String()}, {"content", t.locale}} {
		if err := s.advanceDependency(ctx, tx, t.SiteID, scope[0], scope[1]); err != nil {
			return uuid.Nil, err
		}
	}
	if err := s.bumpLinkedNavigation(ctx, tx, t); err != nil {
		return uuid.Nil, err
	}
	return eventID, nil
}

func (s *Store) advanceDependency(ctx context.Context, tx *sql.Tx, site uuid.UUID, scope, key string) error {
	query := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,?,?,1)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
	} else {
		query += " ON DUPLICATE KEY UPDATE generation=generation+1"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(site), scope, key)
	return err
}

// ResolvePublic gates canonical and redirect responses on the same current
// publication, avoiding stale redirect targets and exposure of private items.
func (s *Store) ResolvePublic(ctx context.Context, site, host uuid.UUID, rawPath string) (item PublishedItem, redirect bool, err error) {
	path, err := normalizePath(rawPath)
	if err != nil {
		return item, false, err
	}
	var kind string
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT p.content_id,p.type_id,p.site_id,p.host_id,p.locale,p.title,p.canonical_path,p.revision,p.publication_generation,p.published_at,COALESCE(p.updated_at,p.published_at),r.kind
		FROM routes r JOIN published_items p ON p.content_id=r.content_id AND p.site_id=r.site_id AND (r.kind='redirect' OR p.host_id=r.host_id)
		JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'
		WHERE r.site_id=? AND r.host_id=? AND r.normalized_path=? AND p.visibility='public'
		AND (p.host_id=r.host_id OR EXISTS (
			SELECT 1 FROM gardens g
			LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
			WHERE g.site_id=p.site_id AND g.garden_id=p.host_id
				AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
		))`), s.id(site), s.id(host), path).
		Scan(&item.ContentID, &item.TypeID, &item.SiteID, &item.HostID, &item.Locale, &item.Title, &item.Path, &item.Revision, &item.Generation, &item.PublishedAt, &item.UpdatedAt, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	// pgx can attach the driver's local time zone to timestamptz. Return
	// the same UTC representation as Publish and the render-cache gate.
	item.PublishedAt = item.PublishedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, kind == "redirect", err
}
