package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	searchDraftScope    = "draft"
	searchPublicScope   = "public"
	searchUpgradeKey    = "search-v1"
	searchUpgradeBatch  = 32
	searchTermBatchSize = 100
)

// writeSearchDocument runs under the content item lock, or while installing
// the item. Each term belongs to the current selection for this scope.
func (s *Store) writeSearchDocument(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, scope string, revision, generation int64, title string, body []byte) error {
	return s.writeSearchProjection(ctx, tx, contentID, scope, revision, generation, true, false, func() (searchProjectionTerms, error) {
		return readSearchProjection(title, body), nil
	})
}

// writeDraftSearchDocument indexes title, body, and all text custom fields
// (with HTML stripped) for Desk search only. Storing field_search_text prevents
// public search from blindly reusing private draft field postings.
func (s *Store) writeDraftSearchDocument(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, revision int64, title string, body []byte, values []FieldValue) error {
	fieldText := draftFieldSearchText(values)
	placed := placedFieldSearch{policy: 0, text: fieldText}
	return s.writeSearchProjectionWithFields(ctx, tx, contentID, searchDraftScope, revision, 0, true, false, &placed, func() (searchProjectionTerms, error) {
		texts, excerpt := content.SearchText(body)
		if fieldText == "" {
			return searchProjectionTerms{words: collectSearchTerms(title, texts), excerpt: excerpt}, nil
		}
		combined := func(yield func(string) bool) {
			for text := range texts {
				if !yield(text) {
					return
				}
			}
			yield(fieldText)
		}
		return searchProjectionTerms{words: collectSearchTerms(title, combined), excerpt: excerpt}, nil
	})
}

func (s *Store) writeSearchTerms(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, scope string, revision, generation int64, loadTerms func() ([]string, error)) error {
	return s.writeSearchProjection(ctx, tx, contentID, scope, revision, generation, false, false, func() (searchProjectionTerms, error) {
		words, err := loadTerms()
		return searchProjectionTerms{words: words}, err
	})
}

type searchProjectionTerms struct {
	words   []string
	excerpt bool
}

func (s *Store) writeSearchProjection(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, scope string, revision, generation int64, trackExcerpt, backfill bool, loadTerms func() (searchProjectionTerms, error)) error {
	return s.writeSearchProjectionWithFields(ctx, tx, contentID, scope, revision, generation, trackExcerpt, backfill, nil, loadTerms)
}

type placedFieldSearch struct {
	policy int64
	text   string
}

func (s *Store) writePublicSearchDocument(ctx context.Context, tx *sql.Tx, item PublishedItem, body []byte, fields placedFieldSearch, backfill bool) error {
	return s.writeSearchProjectionWithFields(ctx, tx, item.ContentID, searchPublicScope, item.Revision, item.Generation, true, backfill, &fields, func() (searchProjectionTerms, error) {
		texts, excerpt := content.SearchText(body)
		if fields.text == "" {
			return searchProjectionTerms{words: collectSearchTerms(item.Title, texts), excerpt: excerpt}, nil
		}
		combined := func(yield func(string) bool) {
			for text := range texts {
				if !yield(text) {
					return
				}
			}
			yield(fields.text)
		}
		return searchProjectionTerms{words: collectSearchTerms(item.Title, combined), excerpt: excerpt}, nil
	})
}

func (s *Store) writeSearchProjectionWithFields(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, scope string, revision, generation int64,
	trackExcerpt, backfill bool, placed *placedFieldSearch, loadTerms func() (searchProjectionTerms, error)) error {
	id := s.id(contentID)
	var existing []byte
	var oldRevision, oldGeneration, oldPolicy int64
	var indexedExcerpt bool
	columns := "revision,publication_generation,terms_digest"
	dest := []any{&oldRevision, &oldGeneration, &existing}
	if trackExcerpt {
		columns += ",excerpt_indexed"
		dest = append(dest, &indexedExcerpt)
	}
	if placed != nil {
		columns += ",field_policy_version"
		dest = append(dest, &oldPolicy)
	}
	err := tx.QueryRowContext(ctx, s.bind("SELECT "+columns+" FROM content_search_documents WHERE content_id=? AND scope=?"), id, scope).Scan(dest...)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	draftFields := scope == searchDraftScope && placed != nil
	policyChanged := placed != nil && oldPolicy != placed.policy
	fieldsChanged := policyChanged || draftFields || (placed != nil && placed.policy != 0 && (backfill || oldRevision != revision))
	if err == nil && oldRevision == revision && !backfill && !policyChanged {
		if oldGeneration == generation {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE content_search_documents SET publication_generation=? WHERE content_id=? AND scope=?"), generation, id, scope)
		return err
	}
	if trackExcerpt && !backfill && scope == searchPublicScope && oldPolicy == 0 && (placed == nil || placed.policy == 0) {
		reused, reuseErr := s.reuseDraftSearchProjection(ctx, tx, id, revision, generation, existing)
		if reused || reuseErr != nil {
			return reuseErr
		}
	}
	projection, loadErr := loadTerms()
	if loadErr != nil {
		return loadErr
	}
	terms := projection.words
	digest := searchTermsDigest(terms)
	var removed []string
	var replaceTerms bool
	var updateExcerpt string
	updateArgs := []any{revision, generation, digest}
	if trackExcerpt {
		updateExcerpt = ",excerpt_indexed=?"
		updateArgs = append(updateArgs, projection.excerpt)
	}
	if fieldsChanged {
		updateExcerpt += ",field_policy_version=?,field_search_text=?"
		updateArgs = append(updateArgs, placed.policy, sql.NullString{String: placed.text, Valid: placed.text != ""})
	}
	updateArgs = append(updateArgs, id, scope)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		columns, values := "content_id,scope,revision,publication_generation,terms_digest", "?,?,?,?,?"
		args := []any{id, scope, revision, generation, digest}
		if trackExcerpt {
			columns += ",excerpt_indexed"
			values += ",?"
			args = append(args, projection.excerpt)
		}
		if (placed != nil && placed.policy != 0) || (draftFields && placed.text != "") {
			columns += ",field_policy_version,field_search_text"
			values += ",?,?"
			args = append(args, placed.policy, sql.NullString{String: placed.text, Valid: placed.text != ""})
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO content_search_documents ("+columns+") VALUES ("+values+")"), args...)
	case bytes.Equal(digest, existing):
		if fieldsChanged {
			_, err = tx.ExecContext(ctx, s.bind("UPDATE content_search_documents SET revision=?,publication_generation=?,terms_digest=?"+updateExcerpt+" WHERE content_id=? AND scope=?"), updateArgs...)
		} else if trackExcerpt && indexedExcerpt != projection.excerpt {
			_, err = tx.ExecContext(ctx, s.bind("UPDATE content_search_documents SET revision=?,publication_generation=?,excerpt_indexed=? WHERE content_id=? AND scope=?"),
				revision, generation, projection.excerpt, id, scope)
		} else {
			_, err = tx.ExecContext(ctx, s.bind("UPDATE content_search_documents SET revision=?,publication_generation=? WHERE content_id=? AND scope=?"),
				revision, generation, id, scope)
		}
		return err
	default:
		replaceTerms = true
		// Small sets already fit in one insert. For larger sets, stream
		// the index in byte order and leave unchanged postings in place.
		if len(terms) > searchTermBatchSize {
			terms, removed, replaceTerms, loadErr = s.searchTermChanges(ctx, tx, id, scope, terms)
			if loadErr != nil {
				return loadErr
			}
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE content_search_documents SET revision=?,publication_generation=?,terms_digest=?"+updateExcerpt+" WHERE content_id=? AND scope=?"), updateArgs...)
	}
	if err != nil {
		return err
	}
	if replaceTerms {
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM content_search_terms WHERE content_id=? AND scope=?"), id, scope); err != nil {
			return err
		}
	} else {
		for batch := range slices.Chunk(removed, searchTermBatchSize) {
			query := "DELETE FROM content_search_terms WHERE content_id=? AND scope=? AND term IN (" + strings.Repeat("?,", len(batch)-1) + "?)"
			args := make([]any, 2, len(batch)+2)
			args[0], args[1] = id, scope
			for _, term := range batch {
				args = append(args, []byte(term))
			}
			if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
				return err
			}
		}
	}
	for batch := range slices.Chunk(terms, searchTermBatchSize) {
		query := "INSERT INTO content_search_terms(content_id,scope,term) VALUES " + strings.Repeat("(?,?,?),", len(batch)-1) + "(?,?,?)"
		args := make([]any, 0, len(batch)*3)
		for _, term := range batch {
			args = append(args, id, scope, []byte(term))
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

// When publication selects the current indexed draft, reuse its digest and
// postings in place. Keep shared terms on the public inverted index without
// sending a large term set across the database connection.
func (s *Store) reuseDraftSearchProjection(ctx context.Context, tx *sql.Tx, id any, revision, generation int64, existing []byte) (bool, error) {
	var digest []byte
	var excerpt bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT terms_digest,excerpt_indexed FROM content_search_documents
		WHERE content_id=? AND scope='draft' AND revision=? AND field_search_text IS NULL`), id, revision).Scan(&digest, &excerpt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if existing == nil {
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_search_documents
			(content_id,scope,revision,publication_generation,terms_digest,excerpt_indexed) VALUES (?,'public',?,?,?,?)`),
			id, revision, generation, digest, excerpt)
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_search_terms(content_id,scope,term)
			SELECT content_id,'public',term FROM content_search_terms WHERE content_id=? AND scope='draft'`), id)
		return true, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_search_documents SET revision=?,publication_generation=?,terms_digest=?,excerpt_indexed=?
		WHERE content_id=? AND scope='public'`), revision, generation, digest, excerpt, id)
	if err != nil || bytes.Equal(digest, existing) {
		return true, err
	}
	remove := `DELETE FROM content_search_terms p WHERE p.content_id=? AND p.scope='public' AND NOT EXISTS (
		SELECT 1 FROM content_search_terms d WHERE d.content_id=p.content_id AND d.scope='draft' AND d.term=p.term)`
	if s.engine != PostgreSQL {
		remove = `DELETE p FROM content_search_terms p LEFT JOIN content_search_terms d
			ON d.content_id=p.content_id AND d.scope='draft' AND d.term=p.term
			WHERE p.content_id=? AND p.scope='public' AND d.term IS NULL`
	}
	if _, err := tx.ExecContext(ctx, s.bind(remove), id); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_search_terms(content_id,scope,term)
		SELECT d.content_id,'public',d.term FROM content_search_terms d LEFT JOIN content_search_terms p
		ON p.content_id=d.content_id AND p.scope='public' AND p.term=d.term
		WHERE d.content_id=? AND d.scope='draft' AND p.term IS NULL`), id)
	return true, err
}

func (s *Store) searchTermChanges(ctx context.Context, tx *sql.Tx, id any, scope string, terms []string) (added, removed []string, replace bool, err error) {
	rows, err := tx.QueryContext(ctx, s.bind("SELECT term FROM content_search_terms WHERE content_id=? AND scope=? ORDER BY term"), id, scope)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()
	remaining := terms
	var retained bool
	for rows.Next() {
		var old sql.RawBytes
		if err := rows.Scan(&old); err != nil {
			return nil, nil, false, err
		}
		for len(remaining) > 0 && remaining[0] < string(old) {
			added = append(added, remaining[0])
			remaining = remaining[1:]
		}
		if len(remaining) > 0 && remaining[0] == string(old) {
			retained = true
			remaining = remaining[1:]
		} else {
			removed = append(removed, string(old))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	if !retained {
		return terms, nil, true, nil
	}
	return append(added, remaining...), removed, false, nil
}

func searchTermsDigest(terms []string) []byte {
	hash := sha256.New()
	var length [4]byte
	for _, term := range terms {
		binary.BigEndian.PutUint32(length[:], uint32(len(term)))
		hash.Write(length[:])
		hash.Write([]byte(term))
	}
	return hash.Sum(nil)
}

func (s *Store) clearPublicSearchDocument(ctx context.Context, tx *sql.Tx, contentID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, s.bind("DELETE FROM content_search_documents WHERE content_id=? AND scope='public'"), s.id(contentID))
	return err
}

// UpgradeSearch projects current selections after the offline hybrid upgrade.
func (s *Store) UpgradeSearch(ctx context.Context) error {
	if err := s.upgradeSearchLegacy(ctx); err != nil {
		return err
	}
	return s.upgradeSearchKeywords(ctx)
}

// Completed items act as checkpoints. Each batch takes the same content-row
// lock as runtime writes and rereads current selections under that lock.
func (s *Store) upgradeSearchLegacy(ctx context.Context) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	if err = s.lockProvision(ctx, conn); err != nil {
		discardConnection(conn)
		conn.Close()
		return err
	}
	defer s.closeUpgradeSession(conn, &err)
	var completed int
	if err = conn.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NOT NULL"), searchUpgradeKey).Scan(&completed); err != nil || completed == 1 {
		return err
	}
	if err = conn.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NOT NULL"), hybridUpgradeKey).Scan(&completed); err != nil {
		return err
	}
	if completed != 1 {
		return errors.New("search upgrade requires completed hybrid data upgrade")
	}
	var cursor uuid.UUID
	for {
		ids, err := s.searchUpgradeIDs(ctx, conn, cursor)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		if err := s.searchUpgradeItems(ctx, conn, ids); err != nil {
			return err
		}
		if err := s.provisionPoint("search-upgrade.batch"); err != nil {
			return err
		}
		cursor = ids[len(ids)-1]
	}
	_, err = conn.ExecContext(ctx, s.bind("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES(?,?)"), searchUpgradeKey, s.now().UTC())
	return err
}

func (s *Store) searchUpgradeIDs(ctx context.Context, conn *sql.Conn, cursor uuid.UUID) ([]uuid.UUID, error) {
	query := `SELECT c.content_id FROM content_items c
		LEFT JOIN published_items p ON p.content_id=c.content_id AND p.visibility='public' AND NOT c.trashed
		LEFT JOIN content_search_documents draft ON draft.content_id=c.content_id AND draft.scope='draft'
		LEFT JOIN content_search_documents published ON published.content_id=c.content_id AND published.scope='public'
		WHERE ((c.draft_revision>0 AND (draft.content_id IS NULL OR draft.revision<>c.draft_revision))
			OR (p.content_id IS NULL AND published.content_id IS NOT NULL)
			OR (p.content_id IS NOT NULL AND (published.content_id IS NULL
				OR published.revision<>p.revision OR published.publication_generation<>p.publication_generation)))`
	var args []any
	if cursor != uuid.Nil {
		query += " AND c.content_id>?"
		args = append(args, s.id(cursor))
	}
	query += " ORDER BY c.content_id LIMIT ?"
	rows, err := conn.QueryContext(ctx, s.bind(query), append(args, searchUpgradeBatch)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0, searchUpgradeBatch)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) searchUpgradeItems(ctx context.Context, conn *sql.Conn, ids []uuid.UUID) error {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		var draftRevision int64
		var trashed bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT draft_revision,trashed
			FROM content_items WHERE content_id=? FOR UPDATE`), s.id(id)).Scan(&draftRevision, &trashed)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var indexedRevision int64
		var indexedTerms []string
		load := func(revision int64) ([]string, error) {
			if indexedRevision == revision {
				return indexedTerms, nil
			}
			var title string
			var body []byte
			err := tx.QueryRowContext(ctx, s.bind("SELECT title,body FROM article_revisions WHERE content_id=? AND revision=?"), s.id(id), revision).Scan(&title, &body)
			if err != nil {
				return nil, err
			}
			indexedRevision, indexedTerms = revision, legacyDocumentSearchTerms(title, body)
			return indexedTerms, nil
		}
		if draftRevision > 0 {
			if err := s.writeSearchTerms(ctx, tx, id, searchDraftScope, draftRevision, 0, func() ([]string, error) { return load(draftRevision) }); err != nil {
				return err
			}
		}
		var revision, generation int64
		if !trashed {
			err = tx.QueryRowContext(ctx, s.bind(`SELECT revision,publication_generation
				FROM published_items WHERE content_id=? AND visibility='public'`), s.id(id)).Scan(&revision, &generation)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if revision == 0 {
			err = s.clearPublicSearchDocument(ctx, tx, id)
		} else {
			err = s.writeSearchTerms(ctx, tx, id, searchPublicScope, revision, generation, func() ([]string, error) { return load(revision) })
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
