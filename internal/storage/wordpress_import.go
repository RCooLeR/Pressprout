package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// ErrImportEdited signals that a previous import's target has changed locally.
var ErrImportEdited = errors.New("import target changed since its last checkpoint")

// ErrImportSEOProviderRequired prevents a retry without the selected adapter
// from dropping native crawler restrictions or bypassing a prior publication hold.
var ErrImportSEOProviderRequired = errors.New("WordPress import checkpoint requires an explicit SEO provider")

// ErrImportListsRequired keeps a replay from stripping converted list content
// or publishing a list that an earlier conversion held for review.
var ErrImportListsRequired = errors.New("WordPress import checkpoint requires --lists")

var wordpressSourceKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// ValidWordPressSourceKey checks the namespace shared by related import passes.
func ValidWordPressSourceKey(source string) bool { return wordpressSourceKey.MatchString(source) }

// WordPressImportLookupBatch bounds both buffered WXR IDs and SQL parameters
// while reconciling articles that fall outside a mapped editing screen.
const WordPressImportLookupBatch = 256

// WordPressImportItemTypes returns the destination type of each existing
// checkpoint. Include drafts and trashed articles so a template change cannot
// silently hide an earlier import from the operator's reconciliation report.
func (s *Store) WordPressImportItemTypes(ctx context.Context, site uuid.UUID, source string, ids []int64) (map[int64]uuid.UUID, error) {
	if site == uuid.Nil || !ValidWordPressSourceKey(source) || len(ids) > WordPressImportLookupBatch {
		return nil, ErrInvalid
	}
	found := make(map[int64]uuid.UUID, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	args := make([]any, 0, 2+len(ids))
	args = append(args, s.id(site), source)
	for _, id := range ids {
		if id < 1 {
			return nil, ErrInvalid
		}
		args = append(args, id)
	}
	query := `SELECT m.external_id,c.type_id FROM wordpress_import_items m
		JOIN content_items c ON c.site_id=m.site_id AND c.content_id=m.content_id
		WHERE m.site_id=? AND m.source_key=? AND m.external_id IN (` + strings.Repeat("?,", len(ids)-1) + "?)"
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var typeID uuid.UUID
		if err := rows.Scan(&id, &typeID); err != nil {
			return nil, err
		}
		found[id] = typeID
	}
	return found, rows.Err()
}

// NormalizeWordPressRouteForHost supports checking planned route collisions
// before import, applying host-root reserved prefixes when hostRoot is true
// and sub-garden reserved prefixes when hostRoot is false.
func NormalizeWordPressRouteForHost(layout LanguageLayout, locale, rawPath string, hostRoot bool) (string, error) {
	path, err := normalizePath(rawPath)
	if err != nil {
		return "", err
	}
	if IsReservedPathForHost(path, hostRoot) {
		return "", ErrReservedPath
	}
	policy := layout.AddressPolicy(false)
	if resolved, ok := policy.ResolveRequest((&url.URL{Path: path}).EscapedPath()); ok && resolved.InsidePath != "" {
		path = resolved.InsidePath
	}
	if IsReservedPathForHost(path, hostRoot) {
		return "", ErrReservedPath
	}
	if !layout.Fits(path, locale) {
		return "", ErrInvalid
	}
	return path, nil
}

// NormalizeWordPressRoute supports checking planned route collisions before import
// on a host root. The path may be a public address (with or without a trailing
// slash, and with a configured language address code or former code) and is
// translated to the internal storage path belonging to locale in the host's
// language layout.
func NormalizeWordPressRoute(layout LanguageLayout, locale, rawPath string) (string, error) {
	return NormalizeWordPressRouteForHost(layout, locale, rawPath, true)
}

type WordPressImportInput struct {
	SourceKey   string
	ExternalID  int64
	GroupKey    string
	Fingerprint [32]byte
	Draft       CreateDraftInput
	PostTargets []WordPressPostTarget
	Attribution WordPressAttribution
	// TermTargets validates the full assignment in Draft.TermIDs. Nil retains
	// existing assignments. A non-nil empty slice clears them.
	TermTargets []WordPressTermTarget
	// FeaturedImages treats the incoming draft selection as the full source snapshot.
	FeaturedImages  bool
	ConvertLists    bool
	ListsIncomplete bool
	SEOProvider     string
	// SEOFocus carries a private source proposal. Nil preserves existing focus.
	SEOFocus *SEOFocusGroups
	// A nonempty path is explicit approval to publish on HostID as part of this import.
	PublishPath string
	HostID      uuid.UUID
	// ModifiedAt optionally preserves the source's last-modified timestamp on publication.
	ModifiedAt time.Time
}

type WordPressImportResult struct {
	ContentID       uuid.UUID `json:"content_id"`
	Revision        int64     `json:"revision"`
	Version         int64     `json:"version"`
	Action          string    `json:"action"`
	Published       bool      `json:"published,omitempty"`
	PreviousPublic  bool      `json:"previous_public_revision_retained,omitempty"`
	SEOFocusUpdated bool      `json:"seo_focus_updated,omitempty"`
	listRevision    int64     // Last usable identity baseline, retained across publication holds.
	focusVersion    sql.NullInt64
}

// WordPressContentID identifies a source post within one destination site
// and import source. Menu conversion uses the same identity as draft creation
// even when a menu item appears before its target in the export.
func WordPressContentID(site uuid.UUID, source string, externalID int64) uuid.UUID {
	return uuid.NewSHA1(site, []byte("pressprout:wordpress:"+source+":"+strconv.FormatInt(externalID, 10)))
}

// VerifyWordPressListCheckpoints verifies the identity baseline in restored
// imports. Native dump tools can load data with foreign key checks suspended.
func (s *Store) VerifyWordPressListCheckpoints(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM wordpress_import_items m
		LEFT JOIN article_revisions r ON r.content_id=m.content_id AND r.revision=m.list_revision
		WHERE m.list_revision IS NOT NULL AND
			(NOT m.convert_lists OR m.list_revision>m.draft_revision OR r.revision IS NULL))`).Scan(&invalid)
	if err == nil && invalid {
		return errors.New("invalid WordPress list checkpoint")
	}
	return err
}

// ImportWordPressItem commits one draft and its source checkpoint together.
// Retrying after a rolled-back or unknown outcome cannot duplicate the source ID.
func (s *Store) ImportWordPressItem(ctx context.Context, in WordPressImportInput) (WordPressImportResult, error) {
	in, err := normalizeWordPressImportWithMaxTerms(in, s.Limits().MaxTermsPerRevision)
	if err != nil {
		return WordPressImportResult{}, err
	}
	body, err := s.prepareRevisionBody(in.Draft.Body)
	if err != nil {
		return WordPressImportResult{}, err
	}
	var result WordPressImportResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.importWordPressItem(ctx, tx, in, body)
		return err
	})
	if err != nil {
		return WordPressImportResult{}, err
	}
	return result, nil
}

func normalizeWordPressImport(in WordPressImportInput) (WordPressImportInput, error) {
	return normalizeWordPressImportWithMaxTerms(in, MaxTermsPerRevision)
}

func normalizeWordPressImportWithMaxTerms(in WordPressImportInput, maxTerms int) (WordPressImportInput, error) {
	if in.Draft.GardenID != uuid.Nil && in.HostID != uuid.Nil && in.Draft.GardenID != in.HostID {
		return WordPressImportInput{}, ErrInvalid
	}
	if in.HostID == uuid.Nil && in.Draft.GardenID != uuid.Nil && in.PublishPath != "" {
		in.HostID = in.Draft.GardenID
	}
	if !ValidWordPressSourceKey(in.SourceKey) || in.ExternalID < 1 || in.Draft.SiteID == uuid.Nil ||
		(in.SEOProvider != "" && in.SEOProvider != "yoast" && in.SEOProvider != "rank-math") ||
		(in.ListsIncomplete && (!in.ConvertLists || in.PublishPath != "")) ||
		in.Draft.TypeID == uuid.Nil || in.Draft.EditorID == uuid.Nil || in.Draft.OwnerID == uuid.Nil ||
		in.Draft.ContentID != uuid.Nil || in.Draft.TranslationGroupID != uuid.Nil || in.Fingerprint == [32]byte{} ||
		(in.GroupKey != "" && !wordpressSourceKey.MatchString(in.GroupKey)) || (in.PublishPath != "" && in.HostID == uuid.Nil) {
		return WordPressImportInput{}, ErrInvalid
	}
	locale, err := normalizeLocale(in.Draft.Locale)
	if err != nil {
		return WordPressImportInput{}, err
	}
	in.Draft.Locale = locale
	if in.SEOFocus != nil {
		focus, err := NormalizeSEOFocusGroups(locale, *in.SEOFocus)
		if err != nil {
			return WordPressImportInput{}, err
		}
		if in.Draft.TypeID == SectionTypeID(in.Draft.SiteID) {
			return WordPressImportInput{}, ErrInvalid
		}
		in.SEOFocus = &focus
	}
	if !in.Attribution.PublishedAt.IsZero() {
		instant, valid := archiveInstant(in.Attribution.PublishedAt)
		if !valid {
			return WordPressImportInput{}, ErrInvalid
		}
		in.Attribution.PublishedAt = instant
	}
	if !in.FeaturedImages {
		in.Draft.FeaturedImageVersionID = nil
	}
	in.PostTargets, err = orderedWordPressPostTargets(in.PostTargets)
	if err != nil {
		return WordPressImportInput{}, err
	}
	in.TermTargets, in.Draft.TermIDs, err = normalizeWordPressTermTargetsWithMax(in.TermTargets, in.Draft.TermIDs, maxTerms)
	if err != nil {
		return WordPressImportInput{}, err
	}
	return in, nil
}

func (s *Store) importWordPressItem(ctx context.Context, tx *sql.Tx, in WordPressImportInput, body revisionBody) (WordPressImportResult, error) {
	draft := in.Draft
	var result WordPressImportResult
	if len(draft.Values) > MaxFieldValues || (body.hasLists && !in.ConvertLists) {
		return result, ErrInvalid
	}
	hasReferences := slices.ContainsFunc(draft.Values, func(v FieldValue) bool { return v.Reference != nil })
	if len(in.PostTargets) != 0 {
		if err := s.lockWordPressPostTargets(ctx, tx, in); err != nil {
			return result, err
		}
	} else if hasReferences || len(body.images) != 0 || draft.FeaturedImageVersionID != nil && *draft.FeaturedImageVersionID != uuid.Nil {
		if err := s.lockActiveDraftType(ctx, tx, draft.SiteID, draft.TypeID); err != nil {
			return result, err
		}
	}
	if draft.GardenID == uuid.Nil && in.HostID != uuid.Nil {
		var hostIsGarden bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`),
			s.id(draft.SiteID), s.id(in.HostID)).Scan(&hostIsGarden); err != nil {
			return result, err
		}
		if hostIsGarden {
			draft.GardenID = in.HostID
		}
	}
	var fingerprint []byte
	var oldRevision, oldVersion, generation int64
	var locale, groupKey, priorSEOProvider string
	var typeID, groupID, ownerID, existingGardenID uuid.UUID
	var priorFeatured uuid.NullUUID
	var trashed, priorLists bool
	if in.GroupKey != "" {
		draft.TranslationGroupID = uuid.NewSHA1(draft.SiteID, []byte("pressprout:wordpress-group:"+in.SourceKey+":"+in.GroupKey))
	}
	err := tx.QueryRowContext(ctx, s.bind(`SELECT m.content_id,m.fingerprint,m.draft_revision,m.content_version,m.group_key,m.seo_provider,m.convert_lists,COALESCE(m.list_revision,0),m.seo_focus_version,
		c.draft_revision,c.concurrency_version,c.type_id,c.locale,c.translation_group_id,c.trashed,c.owner_id,c.publication_generation,c.garden_id,
		(SELECT r.featured_image_version_id FROM article_revisions r WHERE r.content_id=c.content_id AND r.revision=c.draft_revision)
		FROM wordpress_import_items m JOIN content_items c ON c.content_id=m.content_id AND c.site_id=m.site_id
		WHERE m.site_id=? AND m.source_key=? AND m.external_id=? FOR UPDATE`), s.id(draft.SiteID), in.SourceKey, in.ExternalID).
		Scan(&result.ContentID, &fingerprint, &oldRevision, &oldVersion, &groupKey, &priorSEOProvider, &priorLists, &result.listRevision, &result.focusVersion,
			&result.Revision, &result.Version, &typeID, &locale, &groupID, &trashed, &ownerID, &generation, &existingGardenID, &priorFeatured)
	newItem := errors.Is(err, sql.ErrNoRows)
	if err != nil && !newItem {
		return result, err
	}
	if priorSEOProvider != "" && in.SEOProvider == "" {
		return result, ErrImportSEOProviderRequired
	}
	if priorLists && !in.ConvertLists {
		return result, ErrImportListsRequired
	}
	// Even a matching fingerprint may publish, so reject local edits before validation.
	if !newItem && (trashed || result.Revision != oldRevision || result.Version != oldVersion || draft.TypeID != typeID || draft.Locale != locale ||
		groupKey != in.GroupKey || (draft.TranslationGroupID != uuid.Nil && draft.TranslationGroupID != groupID) ||
		(draft.GardenID != uuid.Nil && draft.GardenID != existingGardenID)) {
		return result, ErrImportEdited
	}
	if err := s.verifyWordPressAuthor(ctx, tx, draft.SiteID, in.Attribution.AuthorID); err != nil {
		return result, err
	}
	if err := s.verifyWordPressTermTargets(ctx, tx, draft.SiteID, draft.GardenID, draft.Locale, in.TermTargets); err != nil {
		return result, err
	}
	var desiredFeatured *uuid.UUID
	featuredChanged := false
	media := make(map[uuid.UUID]bool, len(body.images)+1)
	if hasReferences {
		_, fields, _, err := s.draftSchema(ctx, tx, draft.TypeID, uuid.Nil, 0)
		if err != nil {
			return result, err
		}
		for id := range galleryMediaTargets(fields, draft.Values) {
			media[id] = true
		}
	}
	for id := range body.images {
		media[id] = true
	}
	if in.FeaturedImages {
		wanted := uuid.Nil
		if draft.FeaturedImageVersionID != nil {
			wanted = *draft.FeaturedImageVersionID
		}
		desiredFeatured = &wanted
		featuredChanged = wanted != priorFeatured.UUID
		if featuredChanged && wanted != uuid.Nil {
			media[wanted] = true
		}
	}
	if len(media) != 0 {
		if err := s.checkDraftMediaTargets(ctx, tx, draft.SiteID, true, media); err != nil {
			return result, err
		}
	}
	if newItem {
		// A concurrent first writer competes for this same content ID even
		// when neither transaction found an existing checkpoint row.
		draft.ContentID = WordPressContentID(draft.SiteID, in.SourceKey, in.ExternalID)
		draft.attribution = in.Attribution
		if in.Attribution.AuthorID != uuid.Nil {
			draft.OwnerID = in.Attribution.AuthorID
		}
		if draft.TranslationGroupID != uuid.Nil {
			if err := s.ensureImportedGroup(ctx, tx, draft); err != nil {
				return result, err
			}
		}
		created, err := s.createDraftFrom(ctx, tx, draft, body, nil)
		if err != nil {
			return result, err
		}
		result = WordPressImportResult{ContentID: created.ContentID, Revision: created.Revision, Version: created.Version, Action: "created"}
	} else {
		result.Action = "unchanged"
		ownerChanged := in.Attribution.AuthorID != uuid.Nil && in.Attribution.AuthorID != ownerID
		var desiredAttribution *WordPressAttribution
		if !in.Attribution.IsZero() {
			// Read after the checkpoint lock. A waiter may have obtained the
			// new draft pointer after the lock statement's snapshot started.
			attribution, err := s.readWordPressAttribution(ctx, tx, result.ContentID, result.Revision)
			if err != nil {
				return result, err
			}
			wanted := attribution.withWordPressAttribution(in.Attribution)
			if wanted != attribution {
				desiredAttribution = &wanted
			}
		}
		changed := featuredChanged || ownerChanged || desiredAttribution != nil || !bytes.Equal(fingerprint, in.Fingerprint[:])
		if !changed && in.TermTargets != nil {
			priorTerms, err := s.readRevisionTerms(ctx, tx, result.ContentID, result.Revision)
			if err != nil {
				return result, err
			}
			changed = !slices.Equal(priorTerms, draft.TermIDs)
		}
		if changed {
			if in.ConvertLists && body.hasLists && result.listRevision > 0 {
				// WXR stores list order and text, without stable item UUIDs.
				// Compare against the last usable revision under the checkpoint
				// lock. Unchanged retries avoid fetching or decoding that body.
				var previous []byte
				err := tx.QueryRowContext(ctx, s.bind("SELECT body FROM article_revisions WHERE content_id=? AND revision=?"),
					s.id(result.ContentID), result.listRevision).Scan(&previous)
				if err != nil {
					return result, err
				}
				transitionID := uuid.NewSHA1(result.ContentID, []byte("list-import:"+strconv.FormatInt(oldRevision, 10)))
				raw, err := content.ReconcileImportedLists(previous, body.json, transitionID)
				if err != nil {
					return result, err
				}
				body, err = s.prepareRevisionBody(raw)
				if err != nil {
					return result, err
				}
			}
			updated, err := s.saveDraftWithEdition(ctx, tx, SaveDraftInput{ContentID: result.ContentID, TypeID: draft.TypeID, EditorID: draft.EditorID,
				ExpectedVersion: result.Version, Title: draft.Title, Slug: draft.Slug, Values: draft.Values,
				FeaturedImageVersionID: desiredFeatured, TermIDs: draft.TermIDs, attribution: desiredAttribution}, body, uuid.Nil, false)
			if err != nil {
				return result, err
			}
			if ownerChanged {
				if _, err := tx.ExecContext(ctx, s.bind("UPDATE content_items SET owner_id=? WHERE site_id=? AND content_id=?"),
					s.id(in.Attribution.AuthorID), s.id(draft.SiteID), s.id(result.ContentID)); err != nil {
					return result, err
				}
			}
			result.Revision, result.Version, result.Action = updated.Revision, updated.Version, "updated"
		}
	}
	priorFocusVersion := result.focusVersion
	if in.SEOFocus != nil {
		item := transition{PublicationChange: PublicationChange{SiteID: draft.SiteID, ContentID: result.ContentID, ActorID: draft.EditorID},
			draftRevision: result.Revision, generation: generation + 1}
		result.focusVersion, err = s.applyWordPressSEOFocus(ctx, tx, item, priorFocusVersion, *in.SEOFocus)
		if err != nil {
			return result, err
		}
		result.SEOFocusUpdated = result.focusVersion != priorFocusVersion
	}
	if in.PublishPath != "" {
		if err := s.publishImportedDraft(ctx, tx, in, &result); err != nil {
			return result, err
		}
	} else if result.Action == "updated" {
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM published_items WHERE site_id=? AND content_id=? AND visibility='public'`),
			s.id(draft.SiteID), s.id(result.ContentID)).Scan(new(int))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		result.PreviousPublic = err == nil
	}
	// A held source can omit an entire list. Keep the last usable baseline
	// until its corrected replacement arrives, including for draft-only imports.
	// A complete removal also becomes the baseline, so reintroducing a list
	// later cannot silently attach an old fragment link to a different item.
	if in.ConvertLists && (!in.ListsIncomplete || (result.listRevision == 0 && body.hasLists)) {
		result.listRevision = result.Revision
	}
	if newItem {
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO wordpress_import_items
			(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version,seo_provider,convert_lists,list_revision,seo_focus_version)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(draft.SiteID), in.SourceKey, in.ExternalID, in.GroupKey, s.id(result.ContentID), in.Fingerprint[:],
			result.Revision, result.Version, in.SEOProvider, in.ConvertLists, sql.NullInt64{Int64: result.listRevision, Valid: result.listRevision > 0}, result.focusVersion)
	} else if result.Action != "unchanged" || result.Published || in.SEOProvider != priorSEOProvider || in.ConvertLists != priorLists || result.SEOFocusUpdated {
		err = s.updateWordPressCheckpoint(ctx, tx, in, result)
	}
	return result, err
}

func (s *Store) updateWordPressCheckpoint(ctx context.Context, tx *sql.Tx, in WordPressImportInput, result WordPressImportResult) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE wordpress_import_items SET fingerprint=?,draft_revision=?,content_version=?,seo_provider=?,convert_lists=?,list_revision=?,seo_focus_version=?
		WHERE site_id=? AND source_key=? AND external_id=?`), in.Fingerprint[:], result.Revision, result.Version, in.SEOProvider, in.ConvertLists, sql.NullInt64{Int64: result.listRevision, Valid: result.listRevision > 0},
		result.focusVersion, s.id(in.Draft.SiteID), in.SourceKey, in.ExternalID)
	return err
}

func (s *Store) applyWordPressSEOFocus(ctx context.Context, tx *sql.Tx, item transition, owned sql.NullInt64, proposal SEOFocusGroups) (sql.NullInt64, error) {
	if !owned.Valid && len(proposal.Phrases) == 0 {
		return owned, nil
	}
	current, err := s.readSEOFocus(ctx, tx, item.SiteID, item.ContentID)
	if err != nil {
		return owned, err
	}
	if owned.Valid && (owned.Int64 <= 0 || current.Version < owned.Int64) {
		return owned, ErrImportEdited
	}
	if equalSEOFocusGroups(current.groups(), proposal) {
		return owned, nil
	}
	if !owned.Valid || owned.Int64 != current.Version {
		if len(proposal.Phrases) == 0 {
			// A source clear cannot remove focus created or edited locally.
			return owned, nil
		}
		if current.Version != 0 {
			return owned, ErrImportEdited
		}
	}
	updated, err := s.writeSEOFocus(ctx, tx, item, current.Version, proposal)
	if err != nil {
		return owned, err
	}
	return sql.NullInt64{Int64: updated.Version, Valid: true}, nil
}

func (s *Store) ensureImportedGroup(ctx context.Context, tx *sql.Tx, draft CreateDraftInput) error {
	gardenID, err := s.resolveWriteGardenTx(ctx, tx, draft.SiteID, draft.GardenID, draft.TypeID)
	if err != nil {
		return err
	}
	var existingGarden uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM translation_groups WHERE translation_group_id=? AND site_id=?`),
		s.id(draft.TranslationGroupID), s.id(draft.SiteID)).Scan(&existingGarden)
	if err == nil {
		if existingGarden != gardenID {
			return ErrInvalid
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	query := "INSERT INTO translation_groups (translation_group_id,site_id,type_id,garden_id) VALUES (?,?,?,?)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (translation_group_id) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE translation_group_id=translation_group_id"
	}
	_, err = tx.ExecContext(ctx, s.bind(query), s.id(draft.TranslationGroupID), s.id(draft.SiteID), s.id(draft.TypeID), s.id(gardenID))
	return err
}

func (s *Store) publishImportedDraft(ctx context.Context, tx *sql.Tx, in WordPressImportInput, result *WordPressImportResult) error {
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: in.Draft.SiteID, ContentID: result.ContentID,
		ActorID: in.Draft.EditorID, ExpectedVersion: result.Version}, HostID: in.HostID, Revision: result.Revision,
		Path: in.PublishPath, Visibility: "public", UpdatedAt: in.ModifiedAt}
	path, err := normalizedPublishPath(publish)
	if err != nil {
		return err
	}
	var host uuid.UUID
	var priorPath, visibility string
	var revision int64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT host_id,canonical_path,visibility,revision FROM published_items WHERE site_id=? AND content_id=?`),
		s.id(in.Draft.SiteID), s.id(result.ContentID)).Scan(&host, &priorPath, &visibility, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && host == publish.HostID && priorPath == path && visibility == publish.Visibility && revision == publish.Revision {
		return nil
	}
	t, err := s.lockPublication(ctx, tx, publish.PublicationChange)
	if err != nil {
		return err
	}
	// Keep publication projections, audit and invalidation events while
	// identifying the cutover as ineligible for routine notifications.
	t.suppressNotifications = true
	// A first publication precedes its checkpoint in this transaction.
	t.wordpressImport = true
	if err := s.publishLocked(ctx, tx, publish, path, t, &PublishedItem{}, nil); err != nil {
		return err
	}
	result.Version++
	result.Published = true
	return nil
}
