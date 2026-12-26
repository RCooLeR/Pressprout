package storage

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// prepareDraftReferences runs before draft code takes any item locks. The
// normal write still checks the version under lock, so the retained selections
// used here can only apply to the draft version the caller is replacing.
func (s *Store) prepareDraftReferences(ctx context.Context, tx *sql.Tx, in draftReferenceWrite) error {
	if len(in.values) > MaxFieldValues {
		return ErrInvalid
	}
	hasReferences := slices.ContainsFunc(in.values, func(v FieldValue) bool { return v.Reference != nil })
	hasFeatured := in.featuredImage != nil && *in.featuredImage != uuid.Nil
	hasInline := len(in.inlineImages) != 0
	if !hasFeatured && !hasReferences && !hasInline {
		return nil
	}
	var revision int64
	if in.source != uuid.Nil {
		var version int64
		var site, typeID, gardenID uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT site_id,type_id,garden_id,draft_revision,concurrency_version
			FROM content_items WHERE content_id=? AND trashed=FALSE`), s.id(in.source)).
			Scan(&site, &typeID, &gardenID, &revision, &version)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if (in.site != uuid.Nil && in.site != site) || (in.typeID != uuid.Nil && in.typeID != typeID) {
			return ErrNotFound
		}
		in.site, in.typeID = site, typeID
		if in.gardenID == uuid.Nil {
			in.gardenID = gardenID
		}
		if version != in.expectedVersion {
			return ErrConflict
		}
	}
	scope := EditorialScope{SiteID: in.site, Reach: EverythingReach()}
	if in.scope != nil {
		scope = *in.scope
		if scope.SiteID != in.site {
			return ErrNotFound
		}
	}
	if err := s.lockActiveDraftType(ctx, tx, in.site, in.typeID); err != nil {
		return err
	}
	pickers := make(map[uuid.UUID]string)
	fieldDefs := make(map[uuid.UUID]FieldDefinition)
	var fields []FieldDefinition
	if hasReferences {
		var err error
		_, fields, _, err = s.draftSchema(ctx, tx, in.typeID, uuid.Nil, 0)
		if err != nil {
			return err
		}
		for _, f := range fields {
			if f.ReferenceEditor != "" {
				pickers[f.ID] = f.ReferenceEditor
				fieldDefs[f.ID] = f
			}
		}
	}
	hasPickers := slices.ContainsFunc(in.values, func(v FieldValue) bool { return v.Reference != nil && pickers[v.FieldID] != "" })
	if !hasFeatured && !hasPickers && !hasInline {
		return nil
	}
	var priorFeatured uuid.NullUUID
	var prior []FieldValue
	retaining := in.source != uuid.Nil && in.source == in.content
	if retaining && (hasFeatured || hasPickers) {
		var raw []byte
		// A cover-only edit needs the previous version ID. Leave a large
		// custom-field document in the database unless its values are compared.
		fieldsColumn := "NULL"
		if hasPickers {
			fieldsColumn = "fields"
		}
		err := tx.QueryRowContext(ctx, s.bind(`SELECT `+fieldsColumn+`,featured_image_version_id FROM article_revisions WHERE content_id=? AND revision=?`),
			s.id(in.source), revision).Scan(&raw, &priorFeatured)
		if err != nil {
			return err
		}
		if hasPickers {
			prior, err = decodeFieldValues(raw)
			if err != nil {
				return err
			}
		}
	}
	articles, media, articleFields := changedDraftReferenceTargetsWithFields(pickers, fieldDefs, prior, in.values)
	if hasFeatured && *in.featuredImage != priorFeatured.UUID {
		media[*in.featuredImage] = true
	}
	var priorInline map[uuid.UUID]bool
	if hasInline && retaining {
		var err error
		priorInline, err = s.revisionInlineImages(ctx, tx, in.site, in.source, revision)
		if err != nil {
			return err
		}
	}
	for id := range in.inlineImages {
		if !priorInline[id] {
			media[id] = true
		}
	}
	if err := s.validateNewArticleTargetsWithFields(ctx, tx, in, scope, articles, articleFields); err != nil {
		return err
	}
	if len(media) != 0 {
		if _, invalid := media[uuid.Nil]; invalid {
			return ErrMediaReferenceUnavailable
		}
		// Mixed changes already lock the source with the article targets.
		// Media-only edits take the same source-before-media lock order.
		if in.source != uuid.Nil && len(articles) == 0 {
			var current int64
			err := tx.QueryRowContext(ctx, s.bind(`SELECT concurrency_version FROM content_items
				WHERE content_id=? AND site_id=? AND type_id=? AND trashed=FALSE FOR UPDATE`),
				s.id(in.source), s.id(in.site), s.id(in.typeID)).Scan(&current)
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if current != in.expectedVersion {
				return ErrConflict
			}
		}
		gardenID := in.gardenID
		if gardenID == uuid.Nil {
			var err error
			gardenID, err = s.ensureMainGardenTx(ctx, tx, scope.SiteID, uuid.Nil)
			if err != nil {
				return err
			}
		}
		return s.checkDraftMediaTargetsForGarden(ctx, tx, scope.SiteID, gardenID, in.scope == nil || in.allowPrivateMedia, media)
	}
	return nil
}

func (s *Store) validateNewArticleTargets(ctx context.Context, tx *sql.Tx, in draftReferenceWrite, scope EditorialScope, changed map[uuid.UUID]bool) error {
	return s.validateNewArticleTargetsWithFields(ctx, tx, in, scope, changed, nil)
}

func (s *Store) validateNewArticleTargetsWithFields(ctx context.Context, tx *sql.Tx, in draftReferenceWrite, scope EditorialScope, changed map[uuid.UUID]bool, articleFields map[uuid.UUID][]FieldDefinition) error {
	if len(changed) == 0 {
		return nil
	}
	for id := range changed {
		if (scope.ContentID != uuid.Nil && scope.ContentID != id) || id == uuid.Nil {
			return ErrArticleReferenceUnavailable
		}
	}
	selfRestricted := in.source == uuid.Nil && changed[in.content] && len(articleFields[in.content]) > 0
	if in.source == uuid.Nil && changed[in.content] {
		if !scope.effectiveReach().covers(in.locale) {
			return ErrArticleReferenceUnavailable
		}
		delete(changed, in.content)
	}
	if len(changed) > 0 {
		if err := s.lockArticleTargets(ctx, tx, scope, in.source, changed); err != nil {
			return err
		}
	}
	if selfRestricted {
		if err := s.checkTypeIDAllowed(ctx, tx, scope.SiteID, in.typeID, articleFields[in.content]); err != nil {
			return err
		}
	}
	if len(articleFields) > 0 && len(changed) > 0 {
		return s.checkArticleTargetTypes(ctx, tx, scope.SiteID, changed, articleFields)
	}
	return nil
}

func (s *Store) checkTypeIDAllowed(ctx context.Context, tx *sql.Tx, siteID, typeID uuid.UUID, defs []FieldDefinition) error {
	var ns, key string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT namespace,api_key FROM content_types WHERE site_id=? AND type_id=?`),
		s.id(siteID), s.id(typeID)).Scan(&ns, &key); err != nil {
		return err
	}
	for _, f := range defs {
		if f.TargetTypes != "" && !f.TargetTypes.Matches(ns, key) {
			return fieldValidationError(uuid.Nil, f.ID, f.Key, uuid.Nil, fmt.Sprintf("referenced article type %s/%s is not allowed by target_types", ns, key))
		}
	}
	return nil
}

func (s *Store) checkArticleTargetTypes(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, changed map[uuid.UUID]bool, articleFields map[uuid.UUID][]FieldDefinition) error {
	restricted := make([]uuid.UUID, 0, len(articleFields))
	for id := range changed {
		if len(articleFields[id]) > 0 {
			restricted = append(restricted, id)
		}
	}
	if len(restricted) == 0 {
		return nil
	}
	slices.SortFunc(restricted, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for batch := range slices.Chunk(restricted, 200) {
		query := `SELECT i.content_id,t.namespace,t.api_key FROM content_items i
			JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
			WHERE i.site_id=? AND i.content_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		args := make([]any, 0, len(batch)+1)
		args = append(args, s.id(siteID))
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid uuid.UUID
			var ns, key string
			if err := rows.Scan(&cid, &ns, &key); err != nil {
				rows.Close()
				return err
			}
			for _, f := range articleFields[cid] {
				if f.TargetTypes != "" && !f.TargetTypes.Matches(ns, key) {
					rows.Close()
					return fieldValidationError(uuid.Nil, f.ID, f.Key, uuid.Nil, fmt.Sprintf("referenced article type %s/%s is not allowed by target_types", ns, key))
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
}

type draftReferenceWrite struct {
	site, typeID, content, source, gardenID uuid.UUID
	expectedVersion                         int64
	locale                                  string
	scope                                   *EditorialScope
	allowPrivateMedia                       bool
	values                                  []FieldValue
	featuredImage                           *uuid.UUID
	inlineImages                            map[uuid.UUID]bool
}

// ErrArticleReferenceUnavailable covers missing and unreadable article targets.
var ErrArticleReferenceUnavailable = fmt.Errorf("%w: article reference target is unavailable", ErrInvalid)

// ErrMediaReferenceUnavailable covers missing, unreadable and incompatible file versions.
var ErrMediaReferenceUnavailable = fmt.Errorf("%w: media reference target is unavailable", ErrInvalid)

func changedDraftReferenceTargets(pickers map[uuid.UUID]string, prior, values []FieldValue) (articles, media map[uuid.UUID]bool) {
	articles, media, _ = changedDraftReferenceTargetsWithFields(pickers, nil, prior, values)
	return articles, media
}

func changedDraftReferenceTargetsWithFields(pickers map[uuid.UUID]string, defs map[uuid.UUID]FieldDefinition, prior, values []FieldValue) (articles, media map[uuid.UUID]bool, articleFields map[uuid.UUID][]FieldDefinition) {
	before := make(map[uuid.UUID]*FieldValue, len(prior))
	after := make(map[uuid.UUID]*FieldValue, len(values))
	for i := range prior {
		before[prior[i].ID] = &prior[i]
	}
	for i := range values {
		after[values[i].ID] = &values[i]
	}
	articles, media = make(map[uuid.UUID]bool), make(map[uuid.UUID]bool)
	for i := range values {
		v := &values[i]
		editor := pickers[v.FieldID]
		if v.Reference == nil || editor == "" {
			continue
		}
		old := before[v.ID]
		if old != nil && old.Reference != nil && *old.Reference == *v.Reference && sameReferenceOccurrence(before, after, v.ID) {
			continue
		}
		id := *v.Reference
		switch editor {
		case "article":
			articles[id] = true
			if def, ok := defs[v.FieldID]; ok && def.TargetTypes != "" {
				if articleFields == nil {
					articleFields = make(map[uuid.UUID][]FieldDefinition)
				}
				articleFields[id] = append(articleFields[id], def)
			}
		case "image", "file", "video":
			media[id] = media[id] || editor == "image"
		}
	}
	return articles, media, articleFields
}

func sameReferenceOccurrence(before, after map[uuid.UUID]*FieldValue, id uuid.UUID) bool {
	for range MaxNestingDepth + 1 {
		old, next := before[id], after[id]
		if old == nil || next == nil || old.FieldID != next.FieldID || old.Kind != next.Kind ||
			!sameOccurrenceKey(old.RowID, next.RowID) || !sameOccurrenceKey(old.ParentID, next.ParentID) ||
			!sameOccurrenceKey(old.Layout, next.Layout) {
			return false
		}
		if next.ParentID == nil {
			return true
		}
		id = *next.ParentID
	}
	return false
}

func sameOccurrenceKey[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Store) lockArticleTargets(ctx context.Context, tx *sql.Tx, scope EditorialScope, source uuid.UUID, changed map[uuid.UUID]bool) error {
	// Read eligibility first so out-of-scope IDs never enter the locking query.
	ordered := make([]uuid.UUID, 0, len(changed)+1)
	for id := range changed {
		ordered = append(ordered, id)
	}
	if source != uuid.Nil && !changed[source] {
		ordered = append(ordered, source)
	}
	compare := func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }
	slices.SortFunc(ordered, compare)
	if err := s.checkArticleTargetBatches(ctx, tx, scope, source, changed[source], ordered, ""); err != nil {
		return err
	}

	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	// Lock the writable source in place in UUID order. Taking it shared first
	// would require an upgrade and could deadlock when two articles link to each other.
	index, hasSource := slices.BinarySearchFunc(ordered, source, compare)
	if !hasSource {
		return s.checkArticleTargetBatches(ctx, tx, scope, uuid.Nil, false, ordered, share)
	}
	if err := s.checkArticleTargetBatches(ctx, tx, scope, uuid.Nil, false, ordered[:index], share); err != nil {
		return err
	}
	if err := s.checkArticleTargetBatches(ctx, tx, scope, source, changed[source], ordered[index:index+1], " FOR UPDATE"); err != nil {
		return err
	}
	return s.checkArticleTargetBatches(ctx, tx, scope, uuid.Nil, false, ordered[index+1:], share)
}

func (s *Store) checkArticleTargetBatches(ctx context.Context, tx *sql.Tx, scope EditorialScope, source uuid.UUID, validateSource bool, ordered []uuid.UUID, lock string) error {
	for batch := range slices.Chunk(ordered, 200) {
		query := `SELECT i.content_id FROM content_items i`
		if lock != "" && s.engine != PostgreSQL {
			query += " FORCE INDEX (PRIMARY)"
		}
		query += ` WHERE i.site_id=? AND i.trashed=FALSE AND i.content_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(scope.SiteID)}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		query += ` AND (EXISTS (SELECT 1 FROM content_types t WHERE t.type_id=i.type_id
			AND t.site_id=i.site_id AND t.provisioning_state='active')`
		if clause, reachArgs := s.reachWhere(scope.effectiveReach(), "i"); clause != "" {
			query += " AND " + clause
			args = append(args, reachArgs...)
		}
		if source != uuid.Nil && !validateSource {
			query += " OR i.content_id=?"
			args = append(args, s.id(source))
		}
		query += ") ORDER BY i.content_id" + lock
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			count++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if count != len(batch) {
			return ErrArticleReferenceUnavailable
		}
	}
	return nil
}
