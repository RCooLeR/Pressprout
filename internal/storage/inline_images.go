package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type revisionBody struct {
	json     json.RawMessage
	images   map[uuid.UUID]bool
	hasLists bool
}

func prepareRevisionBody(raw json.RawMessage) (revisionBody, error) {
	data, err := validatedJSON(raw)
	if err != nil {
		return revisionBody{}, err
	}
	return prepareCanonicalRevisionBodyWithMax(data, nil, content.MaxBlocks)
}

func prepareRevisionBodyCeiling(raw json.RawMessage) (revisionBody, error) {
	data, err := validatedJSONWithLimit(raw, 16<<20)
	if err != nil {
		return revisionBody{}, err
	}
	return prepareCanonicalRevisionBodyWithMax(data, nil, content.MaxConfigurableBlocks)
}

func (s *Store) prepareRevisionBody(raw json.RawMessage) (revisionBody, error) {
	limits := s.Limits()
	data, err := validatedJSONWithLimit(raw, limits.MaxArticleBodyBytes())
	if err != nil {
		return revisionBody{}, err
	}
	return prepareCanonicalRevisionBodyWithMax(data, nil, limits.MaxArticleBlocks)
}

func prepareCanonicalRevisionBody(data json.RawMessage, retain func(uuid.UUID, json.RawMessage) bool) (revisionBody, error) {
	return prepareCanonicalRevisionBodyWithMax(data, retain, content.MaxBlocks)
}

func prepareCanonicalRevisionBodyWithMax(data json.RawMessage, retain func(uuid.UUID, json.RawMessage) bool, maxBlocks int) (revisionBody, error) {
	blocks, _, err := content.ParseBlocksRetainingOpaqueImagesWithMax(data, retain, maxBlocks)
	if err != nil {
		return revisionBody{}, fmt.Errorf("%w: body: %w", ErrInvalid, err)
	}
	body := revisionBody{json: data}
	for _, block := range blocks {
		if block.List != nil {
			body.hasLists = true
		}
		if block.ImageVersionID == uuid.Nil {
			continue
		}
		if body.images == nil {
			body.images = make(map[uuid.UUID]bool)
		}
		body.images[block.ImageVersionID] = true
	}
	// Background images in the design settings are claimed like image
	// blocks: the same reference checks, approval and delivery grants.
	for _, version := range content.DesignImages(content.ReadDesign(data)) {
		if body.images == nil {
			body.images = make(map[uuid.UUID]bool)
		}
		body.images[version] = true
	}
	return body, nil
}

func (s *Store) prepareSavedRevisionBody(ctx context.Context, tx *sql.Tx, in SaveDraftInput, data json.RawMessage) (revisionBody, error) {
	var previous map[uuid.UUID]json.RawMessage
	var readErr error
	body, err := prepareCanonicalRevisionBodyWithMax(data, func(id uuid.UUID, candidate json.RawMessage) bool {
		if previous == nil && readErr == nil {
			previous, readErr = s.previousOpaqueImages(ctx, tx, in)
		}
		return readErr == nil && bytes.Equal(candidate, previous[id])
	}, s.Limits().MaxArticleBlocks)
	if readErr != nil {
		return revisionBody{}, readErr
	}
	return body, err
}

func (s *Store) previousOpaqueImages(ctx context.Context, tx *sql.Tx, in SaveDraftInput) (map[uuid.UUID]json.RawMessage, error) {
	var version int64
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT i.concurrency_version,a.body FROM content_items i
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision AND a.type_id=i.type_id
		WHERE i.content_id=? AND i.type_id=? AND i.trashed=FALSE`), s.id(in.ContentID), s.id(in.TypeID)).Scan(&version, &raw)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if version != in.ExpectedVersion {
		return nil, ErrConflict
	}
	// Canonicalize both submitted and stored blocks so object key order
	// cannot change the comparison, including nested extension attributes.
	data, err := validatedJSONWithLimit(raw, max(MaxJSONBytes, s.maxArticleBodyBytes(), 16<<20))
	if err != nil {
		return nil, err
	}
	images := make(map[uuid.UUID]json.RawMessage)
	_, _, err = content.ParseBlocksRetainingOpaqueImagesWithMax(data, func(id uuid.UUID, block json.RawMessage) bool {
		images[id] = block
		return true
	}, content.MaxConfigurableBlocks)
	return images, err
}

// A direct and inherited occurrence of the same version retains the direct
// bit. A narrow editor may preview it as part of the authorized source.
func inlineImageClaims(direct map[uuid.UUID]bool, inherited []content.SectionImageUse) map[uuid.UUID]bool {
	if len(inherited) == 0 {
		return direct
	}
	claims := make(map[uuid.UUID]bool, len(direct)+len(inherited))
	maps.Copy(claims, direct)
	for _, image := range inherited {
		claims[image.VersionID] = direct[image.VersionID]
	}
	return claims
}

func (s *Store) insertInlineImages(ctx context.Context, tx *sql.Tx, site, article uuid.UUID, revision int64, versions map[uuid.UUID]bool) error {
	ids := slices.Collect(maps.Keys(versions))
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for batch := range slices.Chunk(ids, MaxEditorialSummaryIDs) {
		args := make([]any, 0, len(batch)*5)
		for _, id := range batch {
			args = append(args, s.id(article), revision, s.id(site), s.id(id), versions[id])
		}
		query := `INSERT INTO revision_inline_images (content_id,revision,site_id,version_id,direct_reference) VALUES ` +
			strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(batch)), ",")
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) revisionInlineImages(ctx context.Context, tx *sql.Tx, site, article uuid.UUID, revision int64) (map[uuid.UUID]bool, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT version_id FROM revision_inline_images
		WHERE content_id=? AND revision=? AND site_id=? AND direct_reference=TRUE`), s.id(article), revision, s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// Replaying a retained body can carry forward only previously validated images.
// A legacy unknown image block may have the current shape but no projection.
func (s *Store) replayRevisionBody(ctx context.Context, tx *sql.Tx, site uuid.UUID, snapshot Snapshot) (revisionBody, error) {
	data, err := validatedJSONWithLimit(snapshot.Body, max(MaxJSONBytes, s.maxArticleBodyBytes(), 16<<20))
	if err != nil {
		return revisionBody{}, err
	}
	images, err := s.revisionInlineImages(ctx, tx, site, snapshot.ContentID, snapshot.Revision)
	return revisionBody{json: data, images: images}, err
}
