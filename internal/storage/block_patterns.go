package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

// BlockPattern is a run of native blocks someone saved for reuse in articles (the desk's
// "My patterns"). Patterns belong to the site: everyone who edits articles can insert one, and
// inserting copies its blocks with new IDs, so no article shares a block with the pattern. Its
// creator or an operator may rename or delete it; neither touches articles that used it.
type BlockPattern struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	// BlockTypes are the stored block types in order (the inserter's preview).
	BlockTypes []string  `json:"block_types"`
	CreatedBy  uuid.UUID `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Version    int64     `json:"version"`
	// Document is a pressprout.blocks v1 document with only blocks and list_blocks. Lists leave it out.
	Document json.RawMessage `json:"document,omitempty"`
}

const (
	// MaxBlockPatterns bounds a site's saved patterns.
	MaxBlockPatterns = 200
	// MaxBlockPatternBlocks bounds the blocks of one pattern.
	MaxBlockPatternBlocks = 100
	// MaxBlockPatternBytes bounds one pattern's document.
	MaxBlockPatternBytes = 128 << 10
	// MaxBlockPatternTitle bounds a pattern's name, in characters.
	MaxBlockPatternTitle = 200
)

// ErrBlockPatternLimit reports a site that already has MaxBlockPatterns patterns.
var ErrBlockPatternLimit = errors.New("the site has the maximum number of saved patterns")

// blockPatternTypes are the blocks a pattern can hold: native text, registered lists, images
// with a chosen version and pinned reusable sections. Flexible rows point at one article's
// fields, WordPress source is import residue and extension blocks are opaque to the desk.
var blockPatternTypes = map[string]bool{
	"core.paragraph": true, "core.heading": true, "core.rich-text": true, "core.list": true, "core.image": true, "core.section": true,
}

// ValidateBlockPatternTitle trims a pattern name and checks it is 1 to 200 printable characters.
func ValidateBlockPatternTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > MaxBlockPatternTitle ||
		strings.IndexFunc(title, func(r rune) bool { return unicode.IsControl(r) || r == '￾' || r == '￿' }) >= 0 {
		return "", fmt.Errorf("%w: a pattern name has 1 to %d characters without control characters", ErrInvalid, MaxBlockPatternTitle)
	}
	return title, nil
}

// ValidateBlockPatternDocument checks a pattern document and returns it compacted with its block
// types: format pressprout.blocks version 1, 1 to 100 blocks of the kinds a pattern can hold,
// every list registered in list_blocks, and nothing else (no excerpt, SEO or flexible rows).
func ValidateBlockPatternDocument(raw json.RawMessage) (json.RawMessage, []string, error) {
	invalid := func(reason string) (json.RawMessage, []string, error) {
		return nil, nil, fmt.Errorf("%w: %s", ErrInvalid, reason)
	}
	if len(raw) > MaxBlockPatternBytes {
		return invalid(fmt.Sprintf("a pattern document has at most %d bytes", MaxBlockPatternBytes))
	}
	var doc struct {
		Format     string            `json:"format"`
		Version    int               `json:"version"`
		Blocks     []json.RawMessage `json:"blocks"`
		ListBlocks []string          `json:"list_blocks,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil || decoder.More() || doc.Format != "pressprout.blocks" || doc.Version != 1 {
		return invalid("a pattern is a pressprout.blocks version 1 document with only blocks and list_blocks")
	}
	if len(doc.Blocks) == 0 || len(doc.Blocks) > MaxBlockPatternBlocks {
		return invalid(fmt.Sprintf("a pattern has 1 to %d blocks", MaxBlockPatternBlocks))
	}
	registered := make(map[string]bool, len(doc.ListBlocks))
	for _, id := range doc.ListBlocks {
		registered[strings.ToLower(id)] = true
	}
	types := make([]string, len(doc.Blocks))
	for index, block := range doc.Blocks {
		var envelope struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if json.Unmarshal(block, &envelope) != nil || !blockPatternTypes[envelope.Type] {
			return invalid("a pattern holds paragraphs, headings, rich text, lists, images and reusable sections only")
		}
		if envelope.Type == "core.list" && !registered[strings.ToLower(envelope.ID)] {
			return invalid("every list in a pattern is registered in list_blocks")
		}
		types[index] = envelope.Type
	}
	compact, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	if _, native, err := content.ParseBlocks(compact); err != nil || !native {
		if err == nil {
			err = errors.New("not a block document")
		}
		return invalid(err.Error())
	}
	return compact, types, nil
}

func blockPatternTypeList(types []string) string { return strings.Join(types, " ") }

func splitBlockPatternTypes(value string) []string {
	if value == "" {
		return []string{}
	}
	return strings.Split(value, " ")
}

// BlockPatterns lists a site's patterns without their documents, newest first.
func (s *Store) BlockPatterns(ctx context.Context, siteID uuid.UUID) ([]BlockPattern, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT pattern_id,title,block_types,created_by,created_at,updated_at,version
		FROM block_patterns WHERE site_id=? ORDER BY created_at DESC,pattern_id`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	patterns := []BlockPattern{}
	for rows.Next() {
		var p BlockPattern
		var types string
		if err := rows.Scan(&p.ID, &p.Title, &types, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt, &p.Version); err != nil {
			return nil, err
		}
		p.BlockTypes, p.CreatedAt, p.UpdatedAt = splitBlockPatternTypes(types), p.CreatedAt.UTC(), p.UpdatedAt.UTC()
		patterns = append(patterns, p)
	}
	return patterns, rows.Err()
}

// BlockPattern reads one pattern with its document.
func (s *Store) BlockPattern(ctx context.Context, siteID, patternID uuid.UUID) (BlockPattern, error) {
	if siteID == uuid.Nil || patternID == uuid.Nil {
		return BlockPattern{}, ErrInvalid
	}
	return s.scanBlockPattern(s.db.QueryRowContext(ctx, s.bind(`SELECT pattern_id,title,block_types,created_by,created_at,updated_at,version,document
		FROM block_patterns WHERE site_id=? AND pattern_id=?`), s.id(siteID), s.id(patternID)))
}

func (s *Store) scanBlockPattern(row *sql.Row) (BlockPattern, error) {
	var p BlockPattern
	var types string
	var document []byte
	err := row.Scan(&p.ID, &p.Title, &types, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt, &p.Version, &document)
	if errors.Is(err, sql.ErrNoRows) {
		return BlockPattern{}, ErrNotFound
	}
	if err != nil {
		return BlockPattern{}, err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, document); err != nil {
		return BlockPattern{}, fmt.Errorf("%w: malformed retained block pattern", ErrInvalid)
	}
	p.BlockTypes, p.CreatedAt, p.UpdatedAt, p.Document = splitBlockPatternTypes(types), p.CreatedAt.UTC(), p.UpdatedAt.UTC(), compact.Bytes()
	return p, nil
}

// canSaveBlockPatterns reports whether a grant may add patterns: one that edits articles and is not
// limited to a single article (a pattern is site-wide).
func canSaveBlockPatterns(grant UserGrant) bool {
	return grant.ObjectID == uuid.Nil && grant.Allows("content.edit", grant.Locale, uuid.Nil)
}

// CanSaveBlockPatterns reports whether a grant may add patterns (the desk's session flag).
func CanSaveBlockPatterns(grant UserGrant) bool { return canSaveBlockPatterns(grant) }

// CreateBlockPattern saves a new pattern for the actor, who needs an editing grant not limited to
// one article. A site keeps at most MaxBlockPatterns patterns.
func (s *Store) CreateBlockPattern(ctx context.Context, siteID, actorID uuid.UUID, title string, document json.RawMessage) (BlockPattern, error) {
	title, err := ValidateBlockPatternTitle(title)
	if err != nil {
		return BlockPattern{}, err
	}
	compact, types, err := ValidateBlockPatternDocument(document)
	if err != nil {
		return BlockPattern{}, err
	}
	if siteID == uuid.Nil || actorID == uuid.Nil {
		return BlockPattern{}, ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	pattern := BlockPattern{ID: uuid.New(), Title: title, BlockTypes: types, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now, Version: 1, Document: compact}
	site := s.id(siteID)
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Serialize additions (the count limit) and order authorization against grant changes.
		var generation int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations
			WHERE site_id=? AND scope='access' AND scope_key='' FOR UPDATE`), site).Scan(&generation)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) || err == nil && !canSaveBlockPatterns(grant) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM block_patterns WHERE site_id=?`), site).Scan(&count); err != nil {
			return err
		}
		if count >= MaxBlockPatterns {
			return ErrBlockPatternLimit
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO block_patterns(site_id,pattern_id,title,block_types,document,created_by,created_at,updated_at,version)
			VALUES (?,?,?,?,?,?,?,?,?)`), site, s.id(pattern.ID), title, blockPatternTypeList(types), string(compact), s.id(actorID), now, now, int64(1))
		return err
	})
	if err != nil {
		return BlockPattern{}, err
	}
	return pattern, nil
}

// lockBlockPatternForChange locks a pattern at the expected version and checks the actor is its
// creator (still able to save patterns) or an operator.
func (s *Store) lockBlockPatternForChange(ctx context.Context, tx *sql.Tx, siteID, patternID, actorID uuid.UUID, expected int64) (BlockPattern, error) {
	var p BlockPattern
	var types string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT pattern_id,title,block_types,created_by,created_at,updated_at,version
		FROM block_patterns WHERE site_id=? AND pattern_id=? FOR UPDATE`), s.id(siteID), s.id(patternID)).
		Scan(&p.ID, &p.Title, &types, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt, &p.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return BlockPattern{}, ErrNotFound
	}
	if err != nil {
		return BlockPattern{}, err
	}
	grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
	if errors.Is(err, ErrNotFound) {
		return BlockPattern{}, ErrForbidden
	}
	if err != nil {
		return BlockPattern{}, err
	}
	if !grant.Allows("site.operate", "", uuid.Nil) && (p.CreatedBy != actorID || !canSaveBlockPatterns(grant)) {
		return BlockPattern{}, ErrForbidden
	}
	if p.Version != expected {
		return BlockPattern{}, ErrConflict
	}
	p.BlockTypes, p.CreatedAt, p.UpdatedAt = splitBlockPatternTypes(types), p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	return p, nil
}

// RenameBlockPattern renames a pattern at the expected version. The same name keeps the version.
func (s *Store) RenameBlockPattern(ctx context.Context, siteID, patternID, actorID uuid.UUID, expected int64, title string) (BlockPattern, error) {
	title, err := ValidateBlockPatternTitle(title)
	if err != nil {
		return BlockPattern{}, err
	}
	if siteID == uuid.Nil || patternID == uuid.Nil || actorID == uuid.Nil || expected < 1 || expected == math.MaxInt64 {
		return BlockPattern{}, ErrInvalid
	}
	var result BlockPattern
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		p, err := s.lockBlockPatternForChange(ctx, tx, siteID, patternID, actorID, expected)
		if err != nil {
			return err
		}
		result = p
		if p.Title == title {
			return nil
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if now.Before(p.CreatedAt) {
			now = p.CreatedAt
		}
		result.Title, result.UpdatedAt, result.Version = title, now, expected+1
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE block_patterns SET title=?,updated_at=?,version=? WHERE site_id=? AND pattern_id=? AND version=?`),
			title, now, expected+1, s.id(siteID), s.id(patternID), expected)
		return err
	})
	if err != nil {
		return BlockPattern{}, err
	}
	return result, nil
}

// DeleteBlockPattern deletes a pattern at the expected version. Articles keep the blocks they copied.
func (s *Store) DeleteBlockPattern(ctx context.Context, siteID, patternID, actorID uuid.UUID, expected int64) error {
	if siteID == uuid.Nil || patternID == uuid.Nil || actorID == uuid.Nil || expected < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockBlockPatternForChange(ctx, tx, siteID, patternID, actorID, expected); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM block_patterns WHERE site_id=? AND pattern_id=?`), s.id(siteID), s.id(patternID))
		return err
	})
}
