package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// PublicSearchType identifies an exactly selected currently public type and its active policy.
type PublicSearchType struct {
	ID     uuid.UUID
	Policy string
}

func (s *Store) publicSearchType(ctx context.Context, tx *sql.Tx, q PublicContentQuery) (PublicSearchType, error) {
	var result PublicSearchType
	var namespace, key string
	var version int64
	var raw []byte
	const query = `SELECT t.type_id,t.namespace,t.api_key,t.active_schema_version,v.definition FROM content_types t JOIN schema_versions v ON v.type_id=t.type_id AND v.schema_version=t.active_schema_version WHERE t.site_id=? AND t.namespace=? AND t.api_key=? AND t.provisioning_state='active'`
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(q.SiteID), q.Namespace, q.TypeKey).Scan(&result.ID, &namespace, &key, &version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if namespace != q.Namespace || key != q.TypeKey {
		return result, ErrNotFound
	}
	var count int
	err = tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM (SELECT p.content_id"+publicContentSource+" AND p.type_id=? LIMIT 1) public_type"), s.id(q.SiteID), q.Locale, s.id(q.HostID), s.id(result.ID)).Scan(&count)
	if err != nil {
		return result, err
	}
	if count == 0 {
		return result, ErrNotFound
	}
	hash := sha256.Sum256(append(append([]byte(result.ID.String()+"/"+strconv.FormatInt(version, 10)+"/"), raw...), 0))
	result.Policy = hex.EncodeToString(hash[:])
	return result, nil
}

// ResolvePublicSearchType checks exact type identity and current public scope.
func (s *Store) ResolvePublicSearchType(ctx context.Context, q PublicContentQuery) (PublicSearchType, error) {
	if !validPublicContentQuery(q) || q.Namespace == "" || q.After != nil || q.SoftwareRelease != "" || q.TopicID != "" {
		return PublicSearchType{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PublicSearchType{}, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return PublicSearchType{}, err
	}
	result, err := s.publicSearchType(ctx, tx, q)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// RecheckPublicSearch resolves bounded candidate IDs against current public
// selections and field-policy stamps before exposing public summary metadata.
func (s *Store) RecheckPublicSearch(ctx context.Context, q PublicContentQuery, epoch uuid.UUID, selected PublicSearchType, candidates []PublishedItem) ([]PublicContentSummary, error) {
	return s.recheckPublicSearch(ctx, q, epoch, selected, candidates, nil, "", false)
}

func (s *Store) RecheckPublicFilteredSearch(ctx context.Context, q PublicContentQuery, epoch uuid.UUID, selected PublicSearchType, candidates []PublishedItem, filters []PublicFieldFilter, text string, subject bool) ([]PublicContentSummary, error) {
	if !validPublicSearchFilters(filters) {
		return nil, ErrInvalid
	}
	return s.recheckPublicSearch(ctx, q, epoch, selected, candidates, filters, text, subject)
}

func (s *Store) recheckPublicSearch(ctx context.Context, q PublicContentQuery, epoch uuid.UUID, selected PublicSearchType, candidates []PublishedItem, filters []PublicFieldFilter, text string, subject bool) ([]PublicContentSummary, error) {
	if !validPublicContentQuery(q) || q.After != nil || len(candidates) > 51 || q.SoftwareRelease != "" || q.TopicID != "" {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, err
	}
	var restoreSite, currentEpoch uuid.UUID
	var phase string
	err = tx.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase FROM "+s.restoreTable()+" WHERE singleton=1").Scan(&restoreSite, &currentEpoch, &phase)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil && (phase != "ready" || restoreSite == uuid.Nil || currentEpoch == uuid.Nil) {
		return nil, ErrRestoreMaintenance
	}
	if currentEpoch != epoch {
		return nil, ErrRestoreMaintenance
	}
	if q.Namespace != "" {
		current, e := s.publicSearchType(ctx, tx, q)
		if e != nil {
			return nil, e
		}
		if current != selected {
			return nil, ErrInvalid
		}
	} else if selected.ID != uuid.Nil || selected.Policy != "" {
		return nil, ErrInvalid
	}
	var filterClause string
	var filterArgs []any
	if len(filters) > 0 {
		if q.Namespace == "" {
			return nil, ErrInvalid
		}
		policy, e := s.resolvePublicFieldPolicy(ctx, tx, PublicFieldQuery{Base: q, Filters: filters})
		if e != nil {
			return nil, e
		}
		if policy.typeID != selected.ID || policy.policy != selected.Policy {
			return nil, ErrInvalid
		}
		words, e := querySearchTerms(text)
		if e != nil || len(words) == 0 {
			return nil, ErrInvalid
		}
		if subject {
			words = definitionSearchSubject(text)
			if len(words) == 0 {
				return nil, ErrInvalid
			}
		}
		filterClause, filterArgs, e = s.publicSearchFieldPredicate(policy, words)
		if e != nil {
			return nil, e
		}
	}
	result := make([]PublicContentSummary, 0, len(candidates))
	if len(candidates) == 0 {
		return result, tx.Commit()
	}
	args := []any{s.id(q.SiteID), q.Locale, s.id(q.HostID)}
	seen := map[uuid.UUID]bool{}
	for _, hit := range candidates {
		if hit.ContentID == uuid.Nil || seen[hit.ContentID] {
			return nil, ErrInvalid
		}
		seen[hit.ContentID] = true
		args = append(args, s.id(hit.ContentID))
	}
	source := strings.Replace(publicContentSource, "FROM published_items p JOIN content_items i", `FROM published_items p LEFT JOIN content_search_documents d ON d.content_id=p.content_id AND d.scope='public' AND d.revision=p.revision AND d.publication_generation=p.publication_generation JOIN content_items i`, 1)
	query := archiveColumnsSQL + `,` + semanticPolicySQL + `,(SELECT namespace FROM content_types WHERE type_id=p.type_id),(SELECT api_key FROM content_types WHERE type_id=p.type_id),(SELECT label FROM content_types WHERE type_id=p.type_id),` + publicDocumentationReleaseSQL + `,` + publicDocumentationTopicSQL + source + ` AND p.content_id IN (` + strings.TrimRight(strings.Repeat("?,", len(candidates)), ",") + ")"
	query += filterClause
	args = append(args, filterArgs...)
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current := map[uuid.UUID]PublicContentSummary{}
	for rows.Next() {
		var item PublicContentSummary
		var release, topic string
		if err = scanPublishedItem(rows, &item.PublishedItem, &item.FieldPolicyVersion, &item.Type.Namespace, &item.Type.Key, &item.Type.Label, &release, &topic); err != nil {
			return nil, err
		}
		item.Type.ID = item.TypeID
		if release != "" {
			item.Documentation = &PublicDocumentationIdentity{SoftwareRelease: release, TopicID: topic}
		}
		current[item.ContentID] = item
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, hit := range candidates {
		item, ok := current[hit.ContentID]
		if !ok || item.Revision != hit.Revision || item.Generation != hit.Generation || item.FieldPolicyVersion != hit.FieldPolicyVersion || item.FieldPolicyVersion < 0 {
			continue
		}
		if q.Namespace != "" && item.TypeID != selected.ID {
			continue
		}
		result = append(result, item)
	}
	return result, tx.Commit()
}
