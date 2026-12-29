package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
)

// CopyGardenInput configures cloning a garden ("Spring 2028 from Spring 2027").
// Everything inside the source garden (settings, look, archives, taxonomies,
// source-owned media metadata, articles/translations, reusable sections, page
// tree, site sections, menus, option overrides) is duplicated into the new
// garden with internal links rewritten to point to the copies; links pointing
// outside the source garden stay untouched.
type CopyGardenInput struct {
	SiteID                 uuid.UUID
	SourceGardenID         uuid.UUID
	ActorID                uuid.UUID
	ParentGardenID         uuid.UUID
	Key                    string
	Name                   string
	Address                string
	SegmentsBeforeLanguage int
	// PublishCopies publishes copied articles that were publicly published in
	// the source garden at their matching inside paths in the new garden.
	// When false, all copied articles start as drafts.
	PublishCopies bool
}

// CopyGardenResult reports the newly created garden and counts of copied objects.
type CopyGardenResult struct {
	Garden              Garden `json:"garden"`
	GroupsCopied        int    `json:"groups_copied"`
	ArticlesCopied      int    `json:"articles_copied"`
	ArticlesPublished   int    `json:"articles_published"`
	TermsCopied         int    `json:"terms_copied"`
	MediaFilesCopied    int    `json:"media_files_copied"`
	MenusCopied         int    `json:"menus_copied"`
	PageTreeNodesCopied int    `json:"page_tree_nodes_copied"`
	SiteSectionsCopied  int    `json:"site_sections_copied"`
	OptionsCopied       int    `json:"options_copied"`
	ArchivesCopied      int    `json:"archives_copied"`
}

// CopyGarden creates a new sub-garden copied atomically from SourceGardenID.
func (s *Store) CopyGarden(ctx context.Context, in CopyGardenInput) (CopyGardenResult, error) {
	if in.SiteID == uuid.Nil || in.SourceGardenID == uuid.Nil || in.ActorID == uuid.Nil ||
		!ValidGardenKey(in.Key) || !ValidGardenAddress(in.Address) {
		return CopyGardenResult{}, fmt.Errorf("%w: invalid copy garden input", ErrInvalid)
	}
	name, err := validateGardenName(in.Name)
	if err != nil {
		return CopyGardenResult{}, err
	}
	if in.SegmentsBeforeLanguage < 0 || in.SegmentsBeforeLanguage > 2 {
		return CopyGardenResult{}, fmt.Errorf("%w: segments_before_language out of range", ErrInvalid)
	}

	var result CopyGardenResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.ensureMainGardenTx(ctx, tx, in.SiteID, uuid.Nil); err != nil {
			return err
		}
		existing, err := s.listGardensTx(ctx, tx, in.SiteID, true)
		if err != nil {
			return err
		}
		maxGardens := s.Limits().MaxGardens
		if len(existing) >= maxGardens {
			return fmt.Errorf("%w: a site can have at most %d gardens", ErrInvalid, maxGardens)
		}

		var mainGarden Garden
		var sourceGarden *Garden
		var parentGarden *Garden
		for i := range existing {
			g := existing[i]
			if g.Main {
				mainGarden = g
			}
			if g.Key == in.Key {
				return fmt.Errorf("%w: garden key %q is already in use", ErrConflict, in.Key)
			}
			if g.GardenID == in.SourceGardenID {
				sourceGarden = &existing[i]
			}
			if in.ParentGardenID != uuid.Nil && g.GardenID == in.ParentGardenID {
				parentGarden = &existing[i]
			}
		}
		if sourceGarden == nil {
			return fmt.Errorf("%w: source garden not found", ErrNotFound)
		}

		parentHostID := mainGarden.GardenID
		fullAddr := "/" + in.Address
		maxSegs := 1
		var parentCol uuid.UUID
		if in.ParentGardenID != uuid.Nil {
			if parentGarden == nil {
				return fmt.Errorf("%w: parent garden not found", ErrNotFound)
			}
			if parentGarden.State == GardenStateSeparate {
				return fmt.Errorf("%w: cannot nest a garden under a separate host", ErrInvalid)
			}
			if parentGarden.ParentGardenID != uuid.Nil {
				return fmt.Errorf("%w: gardens support at most one level of nesting", ErrInvalid)
			}
			parentHostID = parentGarden.GardenID
			parentCol = parentGarden.GardenID
			if !parentGarden.Main && parentGarden.Address != "" {
				fullAddr = "/" + parentGarden.Address + "/" + in.Address
				maxSegs = 2
			}
		}
		if in.SegmentsBeforeLanguage > maxSegs {
			return fmt.Errorf("%w: segments_before_language exceeds address depth", ErrInvalid)
		}
		if _, err := s.checkGardenAddressConflictsTx(ctx, tx, in.SiteID, uuid.Nil, parentHostID, in.Address, fullAddr, existing); err != nil {
			return err
		}

		newGardenID, err := s.newID()
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)

		// 1. Insert the new garden row copying type limits and look settings from source.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO gardens
			(site_id,garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at)
			VALUES (?,?,?,?,NULL,?,?,?,'open',?,?,?,?,?,1,?,?)`),
			s.id(in.SiteID), s.id(newGardenID), in.Key, name, s.nullableID(parentCol), in.Address, in.SegmentsBeforeLanguage,
			sourceGarden.AllTypes, sourceGarden.Layout, sourceGarden.TokenSet, sourceGarden.Navigation, sourceGarden.MenuKey, s.nullableID(in.ActorID), now); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		if !sourceGarden.AllTypes && len(sourceGarden.TypeIDs) > 0 {
			if err := s.replaceGardenTypesTx(ctx, tx, in.SiteID, newGardenID, sourceGarden.TypeIDs); err != nil {
				return err
			}
		}

		sourceSlot, err := s.archiveGardenSlot(ctx, tx, in.SiteID, sourceGarden.GardenID)
		if err != nil {
			return err
		}

		// 2. Copy reading settings (without homepage/posts-page until articles are created & optionally published)
		// and site profiles. Also build source & destination address policies for link rewriting.
		srcReading, err := s.readCompleteReadingSettings(ctx, tx, in.SiteID, sourceGarden.GardenID, false)
		if err != nil {
			return err
		}
		trailingSlash := true
		var tsVal bool
		if tsErr := tx.QueryRowContext(ctx, s.bind(`SELECT trailing_slash FROM site_permalink_settings WHERE site_id=?`), s.id(in.SiteID)).Scan(&tsVal); tsErr == nil {
			trailingSlash = tsVal
		} else if !errors.Is(tsErr, sql.ErrNoRows) {
			return tsErr
		}
		srcLayout := languageLayoutFromReading(srcReading)
		srcPolicy := srcLayout.AddressPolicy(trailingSlash)
		srcPolicy.Garden = sourceGarden.AddressSpec()
		dstSpec := address.Garden{Segments: splitAddressSegments(fullAddr), SegmentsBeforeLanguage: in.SegmentsBeforeLanguage}
		dstPolicy := srcLayout.AddressPolicy(trailingSlash)
		dstPolicy.Garden = dstSpec

		if err := s.copyReadingBaseTx(ctx, tx, in.SiteID, newGardenID, srcReading); err != nil {
			return err
		}

		// 3. Copy content_type_archives.
		archivesCopied, err := s.copyGardenArchivesTx(ctx, tx, in.SiteID, sourceSlot, newGardenID)
		if err != nil {
			return err
		}
		result.ArchivesCopied = archivesCopied

		// 4. Copy categories and tags (independent terms in the new garden).
		termMap, err := s.copyGardenTaxonomiesTx(ctx, tx, in.SiteID, sourceSlot, newGardenID)
		if err != nil {
			return err
		}
		result.TermsCopied = len(termMap)

		// 5. Discover all non-trashed articles & translation groups in sourceGarden,
		// and clone any source-garden-owned unshared media files referenced by them or option editions.
		articles, groupSources, publishedMap, err := s.loadGardenArticlesForCopyTx(ctx, tx, in.SiteID, sourceGarden.GardenID)
		if err != nil {
			return err
		}
		mediaMap, mediaFilesCopied, err := s.copyGardenOwnedMediaTx(ctx, tx, in.SiteID, sourceGarden.GardenID, newGardenID, in.ActorID, now)
		if err != nil {
			return err
		}
		result.MediaFilesCopied = mediaFilesCopied

		// Pre-assign UUIDs for every copied group and article so cross-references rewrite cleanly.
		groupMap := make(map[uuid.UUID]uuid.UUID, len(groupSources))
		contentMap := make(map[uuid.UUID]uuid.UUID, len(articles))
		for _, a := range articles {
			if _, ok := groupMap[a.groupID]; !ok {
				gid, err := s.newID()
				if err != nil {
					return err
				}
				groupMap[a.groupID] = gid
			}
			cid, err := s.newID()
			if err != nil {
				return err
			}
			contentMap[a.contentID] = cid
		}

		// Build map of source published inside paths -> insidePath (for main-garden copy link rewriting).
		srcPublishedPaths := make(map[string]string, len(publishedMap))
		for _, pub := range publishedMap {
			if pub.visibility == "public" {
				srcPublishedPaths[pub.path] = pub.path
			}
		}

		// 6. Create copied articles: reusable sections FIRST (so pins inside regular articles validate cleanly),
		// then regular articles grouped by translation_group_id with each group's source_content_id first.
		sectionType := SectionTypeID(in.SiteID)
		ordered := orderArticlesForCopy(articles, groupSources, sectionType)
		createdGroups := make(map[uuid.UUID]bool, len(groupMap))
		createdSnaps := make(map[uuid.UUID]Snapshot, len(ordered))
		publishRevisions := make(map[uuid.UUID]int64, len(ordered))

		prepareCopiedRevision := func(item copyArticleRow, rev int64) (Snapshot, revisionBody, []FieldValue, *uuid.UUID, []uuid.UUID, map[string]*int64, error) {
			snap, err := s.readRevision(ctx, tx, item.contentID, item.typeID, rev)
			if err != nil {
				return Snapshot{}, revisionBody{}, nil, nil, nil, nil, err
			}
			rewrittenBody, err := rewriteBodyForGardenCopy(snap.Body, contentMap, mediaMap, srcPolicy, dstPolicy, srcPublishedPaths)
			if err != nil {
				return Snapshot{}, revisionBody{}, nil, nil, nil, nil, err
			}
			body, err := s.prepareRevisionBody(rewrittenBody)
			if err != nil {
				return Snapshot{}, revisionBody{}, nil, nil, nil, nil, err
			}
			values := rewriteFieldValuesForCopy(snap.Values, contentMap, mediaMap)
			var featured *uuid.UUID
			if snap.FeaturedImageVersionID != nil && *snap.FeaturedImageVersionID != uuid.Nil {
				fv := *snap.FeaturedImageVersionID
				if mapped, ok := mediaMap[fv]; ok {
					fv = mapped
				}
				featured = &fv
			}
			srcTerms, err := s.readRevisionTermsForGarden(ctx, tx, in.SiteID, sourceSlot, item.contentID, rev)
			if err != nil {
				return Snapshot{}, revisionBody{}, nil, nil, nil, nil, err
			}
			var copiedTerms []uuid.UUID
			for _, tid := range srcTerms {
				if mapped, ok := termMap[tid]; ok {
					copiedTerms = append(copiedTerms, mapped)
				}
			}
			var modOverrides map[string]*int64
			if len(snap.ModuleOverrides) > 0 {
				modOverrides = make(map[string]*int64, len(snap.ModuleOverrides))
				for k, v := range snap.ModuleOverrides {
					val := v
					modOverrides[k] = &val
				}
			}
			return snap, body, values, featured, copiedTerms, modOverrides, nil
		}

		for _, item := range ordered {
			// Determine whether a distinct earlier live/approved revision must be
			// created as revision 1 so we never publish or approve unreviewed draft edits.
			var baseRev int64
			var approveSectionBase bool
			if in.PublishCopies {
				if pub, ok := publishedMap[item.contentID]; ok && pub.visibility == "public" {
					baseRev = pub.revision
				}
			}
			if item.typeID == sectionType {
				var approvedRev sql.NullInt64
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT MAX(revision) FROM section_public_approvals WHERE site_id=? AND content_id=?`),
					s.id(in.SiteID), s.id(item.contentID)).Scan(&approvedRev); err != nil {
					return err
				}
				if approvedRev.Valid && approvedRev.Int64 > 0 {
					approveSectionBase = true
					if baseRev == 0 {
						baseRev = approvedRev.Int64
					}
				}
			}
			firstRev := item.draftRevision
			hasSecondDraft := false
			if baseRev > 0 && baseRev != item.draftRevision {
				firstRev = baseRev
				hasSecondDraft = true
			}

			snap, body, values, featured, copiedTerms, modOverrides, err := prepareCopiedRevision(item, firstRev)
			if err != nil {
				return err
			}

			newGroupID := groupMap[item.groupID]
			newContentID := contentMap[item.contentID]
			draft := CreateDraftInput{
				SiteID:                 in.SiteID,
				GardenID:               newGardenID,
				TypeID:                 item.typeID,
				ContentID:              newContentID,
				OwnerID:                item.ownerID,
				EditorID:               in.ActorID,
				Locale:                 item.locale,
				Title:                  snap.Title,
				Slug:                   snap.Slug,
				LayoutKey:              snap.LayoutKey,
				Body:                   body.json,
				Values:                 values,
				FeaturedImageVersionID: featured,
				TermIDs:                copiedTerms,
				ModuleOverrides:        modOverrides,
			}
			if createdGroups[newGroupID] {
				draft.TranslationGroupID = newGroupID
			} else {
				draft.TranslationGroupID = newGroupID
				// Insert the translation_group explicitly first with the remapped source_content_id.
				srcContent := contentMap[groupSources[item.groupID]]
				if srcContent == uuid.Nil {
					srcContent = newContentID
				}
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO translation_groups (translation_group_id,site_id,type_id,source_content_id,garden_id) VALUES (?,?,?,?,?)`),
					s.id(newGroupID), s.id(in.SiteID), s.id(item.typeID), s.id(srcContent), s.id(newGardenID)); err != nil {
					return err
				}
				createdGroups[newGroupID] = true
			}
			createdSnap, err := s.createDraftFrom(ctx, tx, draft, body, nil)
			if err != nil {
				return err
			}
			if in.PublishCopies {
				if pub, ok := publishedMap[item.contentID]; ok && pub.visibility == "public" {
					publishRevisions[item.contentID] = createdSnap.Revision
				}
			}
			// Approve only the exact revision that was approved in the source garden.
			if approveSectionBase {
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO section_public_approvals
					(site_id,content_id,revision,publisher_id,approved_at,garden_id,all_gardens) VALUES (?,?,?,?,?,?,FALSE)`),
					s.id(in.SiteID), s.id(newContentID), createdSnap.Revision, s.id(in.ActorID), now, s.id(newGardenID)); err != nil {
					return err
				}
			}
			// If the source article has newer unpublished draft edits ahead of
			// the published/approved revision, copy them as unpublished revision 2.
			if hasSecondDraft {
				draftSnap, draftBody, draftValues, draftFeatured, draftTerms, _, err := prepareCopiedRevision(item, item.draftRevision)
				if err != nil {
					return err
				}
				var featuredVal uuid.UUID
				if draftFeatured != nil {
					featuredVal = *draftFeatured
				}
				saveIn := SaveDraftInput{
					ContentID:               newContentID,
					TypeID:                  item.typeID,
					EditorID:                in.ActorID,
					ExpectedVersion:         createdSnap.Version,
					Title:                   draftSnap.Title,
					Slug:                    draftSnap.Slug,
					LayoutKey:               &draftSnap.LayoutKey,
					Values:                  draftValues,
					TermIDs:                 draftTerms,
					FeaturedImageVersionID:  &featuredVal,
					restoredModuleOverrides: draftSnap.ModuleOverrides,
				}
				createdSnap, err = s.saveDraftWithEdition(ctx, tx, saveIn, draftBody, uuid.Nil, false)
				if err != nil {
					return err
				}
			}
			createdSnaps[item.contentID] = createdSnap
			result.ArticlesCopied++
		}
		result.GroupsCopied = len(createdGroups)

		// 7. Copy page_tree rows for the new garden (parent before child, rewritten ancestry).
		ptCopied, err := s.copyGardenPageTreeTx(ctx, tx, in.SiteID, sourceGarden.GardenID, newGardenID, groupMap)
		if err != nil {
			return err
		}
		result.PageTreeNodesCopied = ptCopied

		// 8. Copy site_sections & site_section_types.
		secCopied, err := s.copyGardenSiteSectionsTx(ctx, tx, in.SiteID, sourceSlot, newGardenID, in.ActorID, now, groupMap)
		if err != nil {
			return err
		}
		result.SiteSectionsCopied = secCopied

		// 9. Copy navigation_menus & navigation_locations (rewriting internal content/term IDs and garden URLs).
		menusCopied, err := s.copyGardenMenusTx(ctx, tx, in.SiteID, sourceSlot, newGardenID, in.ActorID, contentMap, termMap, srcPolicy, dstPolicy, srcPublishedPaths)
		if err != nil {
			return err
		}
		result.MenusCopied = menusCopied

		// 10. Copy site_option_editions (rewriting internal article/media references).
		optsCopied, err := s.copyGardenOptionsTx(ctx, tx, in.SiteID, sourceSlot, newGardenID, contentMap, mediaMap)
		if err != nil {
			return err
		}
		result.OptionsCopied = optsCopied

		// 11. Optionally publish copied articles that were published in the source garden,
		// and remap reading_settings homepages & posts pages if published.
		if in.PublishCopies {
			publishedCopies := make(map[uuid.UUID]bool)
			for _, item := range ordered {
				pub, ok := publishedMap[item.contentID]
				if !ok || pub.visibility != "public" {
					continue
				}
				snap := createdSnaps[item.contentID]
				pubRev := publishRevisions[item.contentID]
				if pubRev == 0 {
					pubRev = snap.Revision
				}
				pubIn := PublishInput{
					PublicationChange: PublicationChange{
						SiteID:          in.SiteID,
						ContentID:       snap.ContentID,
						ActorID:         in.ActorID,
						ExpectedVersion: snap.Version,
					},
					HostID:     newGardenID,
					Revision:   pubRev,
					Path:       pub.path,
					Visibility: "public",
				}
				path, err := normalizedPublishPath(pubIn)
				if err != nil {
					return err
				}
				t, err := s.lockPublication(ctx, tx, pubIn.PublicationChange)
				if err != nil {
					return err
				}
				t.suppressNotifications = true
				if err := s.publishLocked(ctx, tx, pubIn, path, t, &PublishedItem{}, nil); err != nil {
					return err
				}
				publishedCopies[item.contentID] = true
				result.ArticlesPublished++
			}
			if err := s.remapCopiedReadingPagesTx(ctx, tx, in.SiteID, newGardenID, srcReading, contentMap, publishedCopies); err != nil {
				return err
			}
		}

		if err := s.advanceSettingsGeneration(ctx, tx, in.SiteID); err != nil {
			return err
		}
		list, err := s.listGardensTx(ctx, tx, in.SiteID, false)
		if err != nil {
			return err
		}
		for _, g := range list {
			if g.GardenID == newGardenID {
				result.Garden = g
				return nil
			}
		}
		return ErrNotFound
	})
	if err != nil {
		return CopyGardenResult{}, err
	}
	return result, nil
}

func splitAddressSegments(fullAddr string) []string {
	trimmed := strings.Trim(fullAddr, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func languageLayoutFromReading(r ReadingSettings) LanguageLayout {
	layout := LanguageLayout{
		Default:     r.DefaultLocale,
		Locales:     make([]string, 0, len(r.Locales)),
		Codes:       make(map[string]string),
		FormerCodes: make(map[string][]string),
	}
	if layout.Default == "" {
		layout.Default = "en"
	}
	for _, entry := range r.Locales {
		layout.Locales = append(layout.Locales, entry.Locale)
		if entry.AddressCode != "" {
			layout.Codes[entry.Locale] = entry.AddressCode
		}
		if len(entry.FormerAddressCodes) > 0 {
			layout.FormerCodes[entry.Locale] = slices.Clone(entry.FormerAddressCodes)
		}
	}
	if len(layout.Locales) == 0 {
		layout.Locales = []string{layout.Default}
	}
	return layout
}

func (s *Store) copyReadingBaseTx(ctx context.Context, tx *sql.Tx, siteID, newGardenID uuid.UUID, src ReadingSettings) error {
	locales := make([]HomepageLocale, 0, len(src.Locales))
	for _, loc := range src.Locales {
		locales = append(locales, HomepageLocale{
			Locale:             loc.Locale,
			AddressCode:        loc.AddressCode,
			FormerAddressCodes: slices.Clone(loc.FormerAddressCodes),
		})
	}
	defaultLocale := src.DefaultLocale
	if defaultLocale == "" {
		defaultLocale = "en"
	}
	if len(locales) == 0 {
		locales = []HomepageLocale{{Locale: defaultLocale}}
	}
	postsPerPage := src.PostsPerPage
	if postsPerPage < 1 {
		postsPerPage = defaultPostsPerPage
	}
	feedItems := src.FeedItems
	if feedItems < 1 {
		feedItems = defaultFeedItems
	}
	feedContent := src.FeedContent
	if feedContent == "" {
		feedContent = FeedContentLinks
	}
	rawLocales, err := json.Marshal(locales)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO reading_settings
		(site_id,host_id,version,default_locale,locales,posts_per_page,feed_items,feed_content) VALUES (?,?,1,?,?,?,?,?)`),
		s.id(siteID), s.id(newGardenID), defaultLocale, string(rawLocales), postsPerPage, feedItems, feedContent); err != nil {
		return err
	}
	for _, loc := range src.Locales {
		if loc.SiteTitle == "" && loc.Tagline == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO reading_site_profiles(site_id,host_id,locale,site_title,tagline) VALUES (?,?,?,?,?)`),
			s.id(siteID), s.id(newGardenID), loc.Locale, loc.SiteTitle, loc.Tagline); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) remapCopiedReadingPagesTx(ctx context.Context, tx *sql.Tx, siteID, newGardenID uuid.UUID, src ReadingSettings, contentMap map[uuid.UUID]uuid.UUID, publishedCopies map[uuid.UUID]bool) error {
	locales := make([]HomepageLocale, 0, len(src.Locales))
	changedHome := false
	for _, loc := range src.Locales {
		entry := HomepageLocale{
			Locale:             loc.Locale,
			AddressCode:        loc.AddressCode,
			FormerAddressCodes: slices.Clone(loc.FormerAddressCodes),
		}
		if loc.ContentID != nil && *loc.ContentID != uuid.Nil && publishedCopies[*loc.ContentID] {
			if mapped, ok := contentMap[*loc.ContentID]; ok {
				id := mapped
				entry.ContentID = &id
				changedHome = true
			}
		}
		locales = append(locales, entry)
		if loc.PostsPageID != nil && *loc.PostsPageID != uuid.Nil && publishedCopies[*loc.PostsPageID] {
			if mapped, ok := contentMap[*loc.PostsPageID]; ok {
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO reading_posts_pages(site_id,host_id,locale,content_id) VALUES (?,?,?,?)`),
					s.id(siteID), s.id(newGardenID), loc.Locale, s.id(mapped)); err != nil {
					return err
				}
			}
		}
	}
	if changedHome {
		rawLocales, err := json.Marshal(locales)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE reading_settings SET locales=? WHERE site_id=? AND host_id=?`),
			string(rawLocales), s.id(siteID), s.id(newGardenID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) copyGardenArchivesTx(ctx context.Context, tx *sql.Tx, siteID, sourceSlot, newGardenID uuid.UUID) (int, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT type_id,enabled,slug FROM content_type_archives WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return 0, err
	}
	type row struct {
		typeID  uuid.UUID
		enabled bool
		slug    sql.NullString
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.typeID, &r.enabled, &r.slug); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range list {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO content_type_archives(site_id,garden_id,type_id,enabled,slug) VALUES (?,?,?,?,?)`),
			s.id(siteID), s.id(newGardenID), s.id(r.typeID), r.enabled, r.slug); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

func (s *Store) copyGardenTaxonomiesTx(ctx context.Context, tx *sql.Tx, siteID, sourceSlot, newGardenID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	type termRow struct {
		id     uuid.UUID
		kind   string
		parent uuid.NullUUID
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT term_id,kind,parent_id FROM taxonomy_terms WHERE site_id=? AND garden_id=? ORDER BY term_id`),
		s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return nil, err
	}
	var terms []termRow
	for rows.Next() {
		var r termRow
		if err := rows.Scan(&r.id, &r.kind, &r.parent); err != nil {
			rows.Close()
			return nil, err
		}
		terms = append(terms, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	termMap := make(map[uuid.UUID]uuid.UUID, len(terms))
	for _, r := range terms {
		id, err := s.newID()
		if err != nil {
			return nil, err
		}
		termMap[r.id] = id
	}

	// Insert in topological parent-before-child order so self-referencing FK never fails.
	inserted := make(map[uuid.UUID]bool, len(terms))
	for len(inserted) < len(terms) {
		progressed := false
		for _, r := range terms {
			if inserted[r.id] {
				continue
			}
			if r.parent.Valid && r.parent.UUID != uuid.Nil && !inserted[r.parent.UUID] {
				continue
			}
			var newParent uuid.UUID
			if r.parent.Valid && r.parent.UUID != uuid.Nil {
				newParent = termMap[r.parent.UUID]
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_terms(site_id,term_id,garden_id,kind,parent_id) VALUES (?,?,?,?,?)`),
				s.id(siteID), s.id(termMap[r.id]), s.id(newGardenID), r.kind, s.nullableID(newParent)); err != nil {
				return nil, err
			}
			inserted[r.id] = true
			progressed = true
		}
		if !progressed {
			return nil, fmt.Errorf("%w: taxonomy parent cycle in source garden", ErrConflict)
		}
	}

	// Copy localizations and slug claims for all copied terms.
	type locRow struct {
		termID      uuid.UUID
		locale      string
		kind        string
		label       string
		slug        string
		description string
	}
	lrows, err := tx.QueryContext(ctx, s.bind(`SELECT term_id,locale,kind,label,normalized_slug,description
		FROM taxonomy_localizations WHERE site_id=? AND garden_id=?`), s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return nil, err
	}
	var locs []locRow
	for lrows.Next() {
		var l locRow
		if err := lrows.Scan(&l.termID, &l.locale, &l.kind, &l.label, &l.slug, &l.description); err != nil {
			lrows.Close()
			return nil, err
		}
		locs = append(locs, l)
	}
	if err := lrows.Close(); err != nil {
		return nil, err
	}
	if err := lrows.Err(); err != nil {
		return nil, err
	}
	for _, l := range locs {
		newID, ok := termMap[l.termID]
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_localizations(site_id,garden_id,term_id,locale,kind,label,normalized_slug,description)
			VALUES (?,?,?,?,?,?,?,?)`), s.id(siteID), s.id(newGardenID), s.id(newID), l.locale, l.kind, l.label, l.slug, l.description); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_slug_claims(site_id,garden_id,kind,locale,normalized_slug,term_id)
			VALUES (?,?,?,?,?,?)`), s.id(siteID), s.id(newGardenID), l.kind, l.locale, l.slug, s.id(newID)); err != nil {
			return nil, err
		}
	}
	return termMap, nil
}

type copyArticleRow struct {
	contentID     uuid.UUID
	groupID       uuid.UUID
	typeID        uuid.UUID
	locale        string
	ownerID       uuid.UUID
	draftRevision int64
}

type copyPublishedRow struct {
	path       string
	visibility string
	revision   int64
}

func (s *Store) loadGardenArticlesForCopyTx(ctx context.Context, tx *sql.Tx, siteID, sourceGardenID uuid.UUID) ([]copyArticleRow, map[uuid.UUID]uuid.UUID, map[uuid.UUID]copyPublishedRow, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT i.content_id,i.translation_group_id,i.type_id,i.locale,i.owner_id,i.draft_revision,tg.source_content_id
		FROM content_items i
		JOIN translation_groups tg ON tg.translation_group_id=i.translation_group_id AND tg.site_id=i.site_id
		WHERE i.site_id=? AND i.garden_id=? AND i.trashed=FALSE
		ORDER BY i.translation_group_id, i.locale, i.content_id`), s.id(siteID), s.id(sourceGardenID))
	if err != nil {
		return nil, nil, nil, err
	}
	var articles []copyArticleRow
	groupSources := make(map[uuid.UUID]uuid.UUID)
	for rows.Next() {
		var a copyArticleRow
		var srcContent uuid.NullUUID
		if err := rows.Scan(&a.contentID, &a.groupID, &a.typeID, &a.locale, &a.ownerID, &a.draftRevision, &srcContent); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		articles = append(articles, a)
		if srcContent.Valid && srcContent.UUID != uuid.Nil {
			groupSources[a.groupID] = srcContent.UUID
		}
	}
	if err := rows.Close(); err != nil {
		return nil, nil, nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	pubRows, err := tx.QueryContext(ctx, s.bind(`SELECT content_id,canonical_path,visibility,revision FROM published_items WHERE site_id=? AND host_id=?`),
		s.id(siteID), s.id(sourceGardenID))
	if err != nil {
		return nil, nil, nil, err
	}
	pubMap := make(map[uuid.UUID]copyPublishedRow)
	for pubRows.Next() {
		var cid uuid.UUID
		var pr copyPublishedRow
		if err := pubRows.Scan(&cid, &pr.path, &pr.visibility, &pr.revision); err != nil {
			pubRows.Close()
			return nil, nil, nil, err
		}
		pubMap[cid] = pr
	}
	if err := pubRows.Close(); err != nil {
		return nil, nil, nil, err
	}
	return articles, groupSources, pubMap, pubRows.Err()
}

func orderArticlesForCopy(articles []copyArticleRow, groupSources map[uuid.UUID]uuid.UUID, sectionType uuid.UUID) []copyArticleRow {
	var sections, regular []copyArticleRow
	for _, a := range articles {
		if a.typeID == sectionType {
			sections = append(sections, a)
		} else {
			regular = append(regular, a)
		}
	}
	sortByGroupSource := func(list []copyArticleRow) {
		slices.SortFunc(list, func(a, b copyArticleRow) int {
			if c := bytes.Compare(a.groupID[:], b.groupID[:]); c != 0 {
				return c
			}
			aSrc := groupSources[a.groupID] == a.contentID
			bSrc := groupSources[b.groupID] == b.contentID
			if aSrc != bSrc {
				if aSrc {
					return -1
				}
				return 1
			}
			if a.locale != b.locale {
				return strings.Compare(a.locale, b.locale)
			}
			return bytes.Compare(a.contentID[:], b.contentID[:])
		})
	}
	sortByGroupSource(sections)
	sortByGroupSource(regular)
	return append(sections, regular...)
}

// copyGardenOwnedMediaTx clones metadata for every unshared media file owned by
// sourceGardenID into newGardenID (referencing the same content-addressed blob)
// so the copied garden shares zero mutable file metadata with the source garden.
func (s *Store) copyGardenOwnedMediaTx(ctx context.Context, tx *sql.Tx, siteID, sourceGardenID, newGardenID, actorID uuid.UUID, now time.Time) (map[uuid.UUID]uuid.UUID, int, error) {
	type mediaRow struct {
		versionID    uuid.UUID
		fileID       uuid.UUID
		checksum     string
		byteLength   int64
		detectedType string
		displayName  string
		editorial    bool
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT version_id,file_id,checksum,byte_length,detected_type,display_name,editorial
		FROM private_file_versions WHERE site_id=? AND garden_id=? AND all_gardens=FALSE ORDER BY file_id, created_at, version_id`),
		s.id(siteID), s.id(sourceGardenID))
	if err != nil {
		return nil, 0, err
	}
	var list []mediaRow
	for rows.Next() {
		var r mediaRow
		if err := rows.Scan(&r.versionID, &r.fileID, &r.checksum, &r.byteLength, &r.detectedType, &r.displayName, &r.editorial); err != nil {
			rows.Close()
			return nil, 0, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	fileMap := make(map[uuid.UUID]uuid.UUID)
	versionMap := make(map[uuid.UUID]uuid.UUID, len(list))
	for _, r := range list {
		newFileID, ok := fileMap[r.fileID]
		if !ok {
			newFileID, err = s.newID()
			if err != nil {
				return nil, 0, err
			}
			fileMap[r.fileID] = newFileID
		}
		newVersionID, err := s.newID()
		if err != nil {
			return nil, 0, err
		}
		versionMap[r.versionID] = newVersionID

		site := s.id(siteID)
		from := s.id(r.versionID)
		to := s.id(newVersionID)
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO private_file_versions
			(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,editorial,garden_id,all_gardens)
			VALUES (?,?,?,?,?,?,?,?,?,?,FALSE)`),
			site, to, s.id(newFileID), r.checksum, r.byteLength, r.detectedType, r.displayName, now, r.editorial, s.id(newGardenID)); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO media_texts(site_id,version_id,locale,alt,caption,revision)
			SELECT site_id,?,locale,alt,caption,1 FROM media_texts WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO image_descriptions(site_id,version_id,description,revision)
			SELECT site_id,?,description,1 FROM image_descriptions WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO image_description_terms(site_id,version_id,term)
			SELECT site_id,?,term FROM image_description_terms WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO public_featured_media(site_id,version_id,checksum,byte_length,width,height,media_type)
			SELECT site_id,?,checksum,byte_length,width,height,media_type FROM public_featured_media WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO public_inline_media(site_id,version_id,checksum,byte_length,width,height,media_type)
			SELECT site_id,?,checksum,byte_length,width,height,media_type FROM public_inline_media WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO public_video_media(site_id,version_id,width,height,duration_ms)
			SELECT site_id,?,width,height,duration_ms FROM public_video_media WHERE site_id=? AND version_id=?`), to, site, from); err != nil {
			return nil, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO media_rights
			(site_id,version_id,territory,rights_revision,is_current,creator,credit,license,source,use_scope,valid_from,expires_at,changed_by,changed_at)
			SELECT site_id,?,territory,1,TRUE,creator,credit,license,source,use_scope,valid_from,expires_at,?,? FROM media_rights
			WHERE site_id=? AND version_id=? AND is_current=TRUE`), to, s.id(actorID), now, site, from); err != nil {
			return nil, 0, err
		}
	}
	// Copy video_companions after all media versions exist in versionMap so
	// poster and subtitle references are remapped to the new garden's clones.
	for _, r := range list {
		newVideoID := versionMap[r.versionID]
		crows, err := tx.QueryContext(ctx, s.bind(`SELECT kind,locale,version_id,label FROM video_companions
			WHERE site_id=? AND video_version_id=?`), s.id(siteID), s.id(r.versionID))
		if err != nil {
			return nil, 0, err
		}
		type compRow struct {
			kind, locale, label string
			versionID           uuid.UUID
		}
		var comps []compRow
		for crows.Next() {
			var c compRow
			if err := crows.Scan(&c.kind, &c.locale, &c.versionID, &c.label); err != nil {
				crows.Close()
				return nil, 0, err
			}
			comps = append(comps, c)
		}
		if err := crows.Close(); err != nil {
			return nil, 0, err
		}
		if err := crows.Err(); err != nil {
			return nil, 0, err
		}
		for _, c := range comps {
			compID := c.versionID
			if mapped, ok := versionMap[compID]; ok {
				compID = mapped
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO video_companions
				(site_id,video_version_id,kind,locale,version_id,label) VALUES (?,?,?,?,?,?)`),
				s.id(siteID), s.id(newVideoID), c.kind, c.locale, s.id(compID), c.label); err != nil {
				return nil, 0, err
			}
		}
	}
	return versionMap, len(fileMap), nil
}

func rewriteFieldValuesForCopy(values []FieldValue, contentMap, mediaMap map[uuid.UUID]uuid.UUID) []FieldValue {
	if len(values) == 0 {
		return nil
	}
	out := make([]FieldValue, len(values))
	for i, v := range values {
		if v.Reference != nil {
			ref := *v.Reference
			if mapped, ok := contentMap[ref]; ok {
				ref = mapped
			} else if mapped, ok := mediaMap[ref]; ok {
				ref = mapped
			}
			v.Reference = &ref
		}
		out[i] = v
	}
	return out
}

func rewriteBodyForGardenCopy(raw json.RawMessage, contentMap, mediaMap map[uuid.UUID]uuid.UUID, srcPolicy, dstPolicy address.Policy, srcPublished map[string]string) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	rewriteJSONNode(doc, contentMap, mediaMap, srcPolicy, dstPolicy, srcPublished, false)
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func rewriteJSONNode(node any, contentMap, mediaMap map[uuid.UUID]uuid.UUID, srcPolicy, dstPolicy address.Policy, srcPublished map[string]string, inDesign bool) {
	switch val := node.(type) {
	case map[string]any:
		blockType, _ := val["type"].(string)
		if attrs, ok := val["attrs"].(map[string]any); ok {
			if blockType == "core.section" {
				if rawID, ok := attrs["section_id"].(string); ok {
					if oldID, err := uuid.Parse(rawID); err == nil {
						if newID, exists := contentMap[oldID]; exists {
							attrs["section_id"] = newID.String()
							attrs["revision"] = json.Number("1")
						}
					}
				}
			}
			if blockType == "core.image" {
				if rawID, ok := attrs["version_id"].(string); ok {
					if oldID, err := uuid.Parse(rawID); err == nil {
						if newID, exists := mediaMap[oldID]; exists {
							attrs["version_id"] = newID.String()
						}
					}
				}
			}
			if rawID, ok := attrs["content_id"].(string); ok {
				if oldID, err := uuid.Parse(rawID); err == nil {
					if newID, exists := contentMap[oldID]; exists {
						attrs["content_id"] = newID.String()
					}
				}
			}
			if href, ok := attrs["href"].(string); ok {
				attrs["href"] = rewriteGardenHref(href, srcPolicy, dstPolicy, srcPublished)
			}
			if u, ok := attrs["url"].(string); ok {
				attrs["url"] = rewriteGardenHref(u, srcPolicy, dstPolicy, srcPublished)
			}
		}
		if inDesign {
			if rawID, ok := val["version_id"].(string); ok {
				if oldID, err := uuid.Parse(rawID); err == nil {
					if newID, exists := mediaMap[oldID]; exists {
						val["version_id"] = newID.String()
					}
				}
			}
		}
		if seoObj, ok := val["seo"].(map[string]any); ok {
			if rawID, ok := seoObj["image_version_id"].(string); ok {
				if oldID, err := uuid.Parse(rawID); err == nil {
					if newID, exists := mediaMap[oldID]; exists {
						seoObj["image_version_id"] = newID.String()
					}
				}
			}
			if rawID, ok := seoObj["canonical_content_id"].(string); ok {
				if oldID, err := uuid.Parse(rawID); err == nil {
					if newID, exists := contentMap[oldID]; exists {
						seoObj["canonical_content_id"] = newID.String()
					}
				}
			}
		}
		for k, child := range val {
			rewriteJSONNode(child, contentMap, mediaMap, srcPolicy, dstPolicy, srcPublished, inDesign || k == "design")
		}
	case []any:
		for _, elem := range val {
			rewriteJSONNode(elem, contentMap, mediaMap, srcPolicy, dstPolicy, srcPublished, inDesign)
		}
	}
}

// rewriteGardenHref rewrites a root-relative URL pointing into srcPolicy's garden
// to the corresponding public address in dstPolicy's garden, preserving query and
// fragment. External URLs and links outside the source garden stay untouched.
func rewriteGardenHref(raw string, srcPolicy, dstPolicy address.Policy, srcPublished map[string]string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return raw
	}
	escaped := (&url.URL{Path: parsed.Path}).EscapedPath()
	resolved, ok := srcPolicy.ResolveRequest(escaped)
	if !ok || resolved.Platform || resolved.InsidePath == "" {
		return raw
	}
	// When copying from the main garden (no garden segments), only rewrite links
	// that actually point to a published article inside the source garden.
	if len(srcPolicy.Garden.Segments) == 0 {
		if _, known := srcPublished[resolved.InsidePath]; !known {
			return raw
		}
	}
	nextPath, ok := dstPolicy.PublicPath(resolved.InsidePath)
	if !ok {
		return raw
	}
	rebuilt := nextPath
	if parsed.RawQuery != "" {
		rebuilt += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		rebuilt += "#" + parsed.Fragment
	}
	return rebuilt
}

func (s *Store) copyGardenPageTreeTx(ctx context.Context, tx *sql.Tx, siteID, sourceGardenID, newGardenID uuid.UUID, groupMap map[uuid.UUID]uuid.UUID) (int, error) {
	type ptRow struct {
		groupID  uuid.UUID
		parentID uuid.NullUUID
		ordinal  int
		ancestry string
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT translation_group_id,parent_group_id,ordinal,ancestry
		FROM page_tree WHERE site_id=? AND garden_id=? ORDER BY LENGTH(ancestry), ordinal`),
		s.id(siteID), s.id(sourceGardenID))
	if err != nil {
		return 0, err
	}
	var list []ptRow
	for rows.Next() {
		var r ptRow
		if err := rows.Scan(&r.groupID, &r.parentID, &r.ordinal, &r.ancestry); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	maxNodes := s.Limits().MaxPageTreeNodes
	if maxNodes < 1 {
		maxNodes = MaxPageTreeNodes
	}
	copied := 0
	copiedAncestry := make(map[uuid.UUID]string, len(list))
	for _, r := range list {
		newGroup, ok := groupMap[r.groupID]
		if !ok {
			continue
		}
		if copied >= maxNodes {
			return 0, ErrPageTreeFull
		}
		// Rebuild parent and ancestry exclusively from already-copied ancestors
		// so a trashed middle parent never produces parent_group_id=NULL with
		// non-'/' ancestry (violating page_tree's CHECK constraint).
		var newParent uuid.UUID
		newAncestry := "/"
		if r.parentID.Valid && r.parentID.UUID != uuid.Nil {
			if mappedParent, exists := groupMap[r.parentID.UUID]; exists {
				if parentAnc, placed := copiedAncestry[mappedParent]; placed {
					newParent = mappedParent
					newAncestry = parentAnc + mappedParent.String() + "/"
				}
			} else if r.ancestry != "/" && r.ancestry != "" {
				// Nearest copied ancestor when an intermediate parent was trashed.
				segs := strings.Split(strings.Trim(r.ancestry, "/"), "/")
				for i := len(segs) - 1; i >= 0; i-- {
					if oldID, err := uuid.Parse(segs[i]); err == nil {
						if mapped, exists := groupMap[oldID]; exists {
							if anc, placed := copiedAncestry[mapped]; placed {
								newParent = mapped
								newAncestry = anc + mapped.String() + "/"
								break
							}
						}
					}
				}
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO page_tree(site_id,garden_id,translation_group_id,parent_group_id,ordinal,ancestry)
			VALUES (?,?,?,?,?,?)`), s.id(siteID), s.id(newGardenID), s.id(newGroup), s.nullableID(newParent), r.ordinal, newAncestry); err != nil {
			return 0, err
		}
		copiedAncestry[newGroup] = newAncestry
		copied++
	}
	if copied > 0 {
		if _, err := s.advancePageTree(ctx, tx, siteID); err != nil {
			return 0, err
		}
	}
	return copied, nil
}

func (s *Store) copyGardenSiteSectionsTx(ctx context.Context, tx *sql.Tx, siteID, sourceSlot, newGardenID, actorID uuid.UUID, now time.Time, groupMap map[uuid.UUID]uuid.UUID) (int, error) {
	type secRow struct {
		key, layout, tokenSet, nav, menuKey string
		rootGroup                           uuid.UUID
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT section_key,root_group_id,layout_key,token_set,navigation_mode,menu_key
		FROM site_sections WHERE site_id=? AND garden_id=? ORDER BY section_key`), s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return 0, err
	}
	var list []secRow
	for rows.Next() {
		var r secRow
		if err := rows.Scan(&r.key, &r.rootGroup, &r.layout, &r.tokenSet, &r.nav, &r.menuKey); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	copied := 0
	for _, r := range list {
		newRoot, ok := groupMap[r.rootGroup]
		if !ok {
			continue
		}
		version, err := s.advancePageTree(ctx, tx, siteID)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_sections
			(site_id,garden_id,section_key,root_group_id,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(newGardenID), r.key, s.id(newRoot), r.layout, r.tokenSet, r.nav, r.menuKey, version, s.id(actorID), now); err != nil {
			return 0, err
		}
		trows, err := tx.QueryContext(ctx, s.bind(`SELECT type_id FROM site_section_types WHERE site_id=? AND garden_id=? AND section_key=?`),
			s.id(siteID), s.id(sourceSlot), r.key)
		if err != nil {
			return 0, err
		}
		var typeIDs []uuid.UUID
		for trows.Next() {
			var tid uuid.UUID
			if err := trows.Scan(&tid); err != nil {
				trows.Close()
				return 0, err
			}
			typeIDs = append(typeIDs, tid)
		}
		if err := trows.Close(); err != nil {
			return 0, err
		}
		if err := s.writeSiteSectionTypes(ctx, tx, siteID, newGardenID, r.key, typeIDs); err != nil {
			return 0, err
		}
		copied++
	}
	return copied, nil
}

func (s *Store) copyGardenMenusTx(ctx context.Context, tx *sql.Tx, siteID, sourceSlot, newGardenID, actorID uuid.UUID, contentMap, termMap map[uuid.UUID]uuid.UUID, srcPolicy, dstPolicy address.Policy, srcPublished map[string]string) (int, error) {
	type menuRow struct {
		locale, key, name string
		publicAPI         bool
		raw               []byte
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT locale,menu_key,name,public_api,definition FROM navigation_menus WHERE site_id=? AND garden_id=? ORDER BY locale, menu_key`),
		s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return 0, err
	}
	var menus []menuRow
	for rows.Next() {
		var m menuRow
		if err := rows.Scan(&m.locale, &m.key, &m.name, &m.publicAPI, &m.raw); err != nil {
			rows.Close()
			return 0, err
		}
		menus = append(menus, m)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	menuDstPolicy := dstPolicy
	menuDstPolicy.TrailingSlash = false
	for _, m := range menus {
		var entries []NavigationEntry
		if err := json.Unmarshal(m.raw, &entries); err != nil {
			return 0, err
		}
		entries = rewriteMenuEntriesForCopy(entries, contentMap, termMap, srcPolicy, menuDstPolicy, srcPublished)
		targets, err := navigationTargetsWithLimits(entries, maxMenuItemsCeiling, maxMenuDepthCeiling)
		if err != nil {
			return 0, err
		}
		encoded, err := json.Marshal(entries)
		if err != nil {
			return 0, err
		}
		name := m.name
		pub := m.publicAPI
		menu := NavigationMenu{GardenID: newGardenID, Locale: m.locale, Key: m.key, Entries: entries}
		if err := s.replaceNavigationMenuWithPublic(ctx, tx, siteID, newGardenID, actorID, 0, &name, &pub, &menu, encoded, targets); err != nil {
			return 0, err
		}
	}

	// Copy navigation_locations.
	type locRow struct {
		locale, location, menuKey string
	}
	lrows, err := tx.QueryContext(ctx, s.bind(`SELECT locale,location,menu_key FROM navigation_locations WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return 0, err
	}
	var locs []locRow
	for lrows.Next() {
		var l locRow
		if err := lrows.Scan(&l.locale, &l.location, &l.menuKey); err != nil {
			lrows.Close()
			return 0, err
		}
		locs = append(locs, l)
	}
	if err := lrows.Close(); err != nil {
		return 0, err
	}
	for _, l := range locs {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO navigation_locations(site_id,garden_id,locale,location,menu_key) VALUES (?,?,?,?,?)`),
			s.id(siteID), s.id(newGardenID), l.locale, l.location, l.menuKey); err != nil {
			return 0, err
		}
	}
	return len(menus), nil
}

func rewriteMenuEntriesForCopy(entries []NavigationEntry, contentMap, termMap map[uuid.UUID]uuid.UUID, srcPolicy, dstPolicy address.Policy, srcPublished map[string]string) []NavigationEntry {
	out := make([]NavigationEntry, len(entries))
	for i, e := range entries {
		if e.ContentID != nil {
			if mapped, ok := contentMap[*e.ContentID]; ok {
				id := mapped
				e.ContentID = &id
			}
		}
		if e.TermID != nil {
			if mapped, ok := termMap[*e.TermID]; ok {
				id := mapped
				e.TermID = &id
			}
		}
		if e.URL != "" {
			e.URL = rewriteGardenHref(e.URL, srcPolicy, dstPolicy, srcPublished)
		}
		if len(e.Children) > 0 {
			e.Children = rewriteMenuEntriesForCopy(e.Children, contentMap, termMap, srcPolicy, dstPolicy, srcPublished)
		}
		out[i] = e
	}
	return out
}

func (s *Store) copyGardenOptionsTx(ctx context.Context, tx *sql.Tx, siteID, sourceSlot, newGardenID uuid.UUID, contentMap, mediaMap map[uuid.UUID]uuid.UUID) (int, error) {
	type optRow struct {
		pageKey, locale string
		definition      []byte
		fields          []byte
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT e.page_key,e.locale,p.definition,e.fields
		FROM site_option_editions e
		JOIN site_option_pages p ON p.site_id=e.site_id AND p.page_key=e.page_key
		WHERE e.site_id=? AND e.garden_id=? ORDER BY e.page_key, e.locale`),
		s.id(siteID), s.id(sourceSlot))
	if err != nil {
		return 0, err
	}
	var list []optRow
	for rows.Next() {
		var r optRow
		if err := rows.Scan(&r.pageKey, &r.locale, &r.definition, &r.fields); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range list {
		defs, err := decodePrivateFieldDefinition(r.definition)
		if err != nil {
			return 0, err
		}
		vals, err := decodeFieldValues(r.fields)
		if err != nil {
			return 0, err
		}
		rewritten := rewriteFieldValuesForCopy(vals, contentMap, mediaMap)
		encoded, err := encodeFieldValues(defs, rewritten)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_option_editions(site_id,garden_id,page_key,locale,version,fields) VALUES (?,?,?,?,1,?)`),
			s.id(siteID), s.id(newGardenID), r.pageKey, r.locale, string(encoded)); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}
