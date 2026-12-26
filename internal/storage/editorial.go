package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// EditorialScope contains restrictions from the principal (Reach) and
// optional collection filters (GardenID, Locale, TypeID, TypeKey, TypeKeys, TypeNamespace).
type EditorialScope struct {
	SiteID, GardenID, ContentID, TypeID uuid.UUID
	Reach                               Reach
	Locale                              string
	TypeKey                             string
	TypeKeys                            []string // Optional list of allowed type specs ("key" or "namespace/key").
	TypeNamespace                       string   // Optional qualifier for ArticleRedirectDestinations.
}

// ValidateEditorialTypeKey accepts the same key values as the type registry.
func ValidateEditorialTypeKey(key string) error {
	if len(key) == 0 || len(key) > 64 || !portableText(key) {
		return ErrInvalid
	}
	return nil
}

type EditorialItem struct {
	ContentStatus
	TypeKey string `json:"type_key"`
	Title   string `json:"title"`
}

type TypeSummary struct {
	TypeID    uuid.UUID `json:"type_id"`
	Namespace string    `json:"namespace"`
	Key       string    `json:"key"`
	Label     string    `json:"label"`
	// Settings are the desk presentation (menu, labels, editor boxes) once an operator saved them.
	Settings *TypeSettings `json:"settings,omitempty"`
}

// ActiveTypeKey resolves a type within one site. Desk operations that need
// only the type identity can skip decoding large active and pending schemas.
func (s *Store) ActiveTypeKey(ctx context.Context, siteID, typeID uuid.UUID) (string, error) {
	const query = `SELECT api_key FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active'`
	var key string
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(typeID)).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return key, err
}

// EditorialList applies grants before keyset pagination. Filtering a retrieved
// page in Go would leak counts and could hide permitted items on later pages.
func (s *Store) EditorialList(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int) ([]EditorialItem, error) {
	return s.editorialList(ctx, scope, after, limit, false)
}

// EditorialTrash lists only retained, trashed items within the editorial scope.
func (s *Store) EditorialTrash(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int) ([]EditorialItem, error) {
	return s.editorialList(ctx, scope, after, limit, true)
}

// ArticleRedirectDestinations lists eligible canonical targets in content ID
// order within the editor's grant. Search uses the published revision.
func (s *Store) ArticleRedirectDestinations(ctx context.Context, scope EditorialScope, host, after uuid.UUID, limit int, text string) ([]EditorialItem, error) {
	words, err := querySearchTerms(text)
	if err != nil || scope.SiteID == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 101 ||
		scope.TypeNamespace != "" && ValidateEditorialTypeKey(scope.TypeNamespace) != nil {
		return nil, ErrInvalid
	}
	// Drive the selection by the ordered host index; hydrate only the chosen
	// page. A join over the full result can scan unrelated content IDs or sort
	// the whole host's publications before applying a deep cursor.
	page := `SELECT p.content_id FROM published_items p WHERE p.site_id=? AND p.visibility='public'` + archiveHostSQL
	args := []any{s.id(scope.SiteID), s.id(host)}
	page += ` AND (SELECT 1 FROM content_items i
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'
		WHERE i.content_id=p.content_id AND i.site_id=p.site_id AND i.trashed=FALSE`
	if scope.TypeID != uuid.Nil {
		page += " AND i.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	if scope.TypeKey != "" {
		page += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	if clause, tkArgs := typeKeysClause("t", scope.TypeKeys); clause != "" {
		page += " AND " + clause
		args = append(args, tkArgs...)
	}
	if scope.TypeNamespace != "" {
		page += " AND t.namespace=? AND OCTET_LENGTH(t.namespace)=?"
		args = append(args, scope.TypeNamespace, len(scope.TypeNamespace))
		if scope.TypeKey != "" {
			page += " AND OCTET_LENGTH(t.api_key)=?"
			args = append(args, len(scope.TypeKey))
		}
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		return []EditorialItem{}, nil
	}
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	page += ") IS NOT NULL"
	if scope.ContentID != uuid.Nil {
		page += " AND p.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	if after != uuid.Nil {
		page += " AND p.content_id>?"
		args = append(args, s.id(after))
	}
	if len(words) > 0 {
		predicates, terms := publicSearchPredicates(words)
		page += predicates
		args = append(args, terms...)
	}
	query := `SELECT i.content_id,i.type_id,i.garden_id,i.owner_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path,NULL,0,t.api_key,p.title FROM (` + page + ` ORDER BY p.content_id LIMIT ?) found
		JOIN published_items p ON p.content_id=found.content_id
		JOIN content_items i ON i.content_id=found.content_id
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		ORDER BY found.content_id`
	return s.readEditorialItems(ctx, scope.SiteID, query, append(args, limit), limit)
}

const editorialSummarySQL = `SELECT i.content_id,i.type_id,i.garden_id,i.owner_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
	p.revision,p.visibility,p.canonical_path,rr.normalized_path,
	CASE WHEN rr.normalized_path IS NOT NULL AND EXISTS (
		SELECT 1 FROM routes r WHERE r.site_id=rr.site_id AND r.host_id=rr.host_id AND r.normalized_path=rr.normalized_path
	) THEN 1 ELSE 0 END,
	t.api_key,a.title FROM content_items i
	JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
	LEFT JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id
	LEFT JOIN retained_article_routes rr ON p.content_id IS NULL AND rr.content_id=i.content_id AND rr.site_id=i.site_id AND rr.kind='canonical'`

// An inner LIMIT keeps the summary joins to the size of the authorized page.
// Both the selection and its hydration run in one statement snapshot.
func editorialPageSQL(selection string) string {
	return editorialSummarySQL + " JOIN (" + selection + ") found ON found.content_id=i.content_id ORDER BY found.content_id"
}

func (s *Store) editorialList(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int, trashed bool) ([]EditorialItem, error) {
	if scope.SiteID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	// The site, lifecycle and ID index can stop as soon as it has the page.
	// Verify the type and draft by their unique keys before taking that limit.
	q := `SELECT i.content_id FROM content_items i WHERE i.site_id=? AND i.trashed=?`
	args := []any{s.id(scope.SiteID), trashed}
	if scope.GardenID != uuid.Nil {
		q += " AND i.garden_id=?"
		args = append(args, s.id(scope.GardenID))
	}
	if scope.TypeID != uuid.Nil {
		q += " AND i.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	q += `
		AND (SELECT 1 FROM content_types t WHERE t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'`
	if scope.TypeKey != "" {
		q += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	if clause, tkArgs := typeKeysClause("t", scope.TypeKeys); clause != "" {
		q += " AND " + clause
		args = append(args, tkArgs...)
	}
	q += `) IS NOT NULL
		AND (SELECT 1 FROM article_revisions a WHERE a.content_id=i.content_id AND a.revision=i.draft_revision) IS NOT NULL`
	reach := scope.effectiveReach()
	if reach.Empty() {
		return []EditorialItem{}, nil
	}
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		q += " AND " + clause
		args = append(args, reachArgs...)
	}
	if scope.ContentID != uuid.Nil {
		q += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	if after != uuid.Nil {
		q += " AND i.content_id>?"
		args = append(args, s.id(after))
	}
	return s.readEditorialItems(ctx, scope.SiteID, editorialPageSQL(q+" ORDER BY i.content_id LIMIT ?"), append(args, limit), limit)
}

func (s *Store) readEditorialItems(ctx context.Context, siteID uuid.UUID, query string, args []any, limit int) ([]EditorialItem, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]EditorialItem, 0, limit)
	for rows.Next() {
		var item EditorialItem
		var lastPath sql.NullString
		var lastPathTaken int
		err := rows.Scan(&item.ContentID, &item.TypeID, &item.GardenID, &item.OwnerID, &item.Locale, &item.Version, &item.DraftRevision, &item.Generation, &item.Trashed,
			&item.PublishedRevision, &item.Visibility, &item.Path, &lastPath, &lastPathTaken, &item.TypeKey, &item.Title)
		if err != nil {
			return nil, err
		}
		item.LastPath = lastPath.String
		item.LastPathTaken = lastPathTaken != 0
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range items {
		if items[i].LastPath != "" && !items[i].LastPathTaken {
			claimed, err := s.archiveClaimsPathForHost(ctx, s.db, siteID, items[i].GardenID, items[i].LastPath)
			if err != nil {
				return nil, err
			}
			items[i].LastPathTaken = claimed
		}
	}
	return items, nil
}

func (s *Store) EditorialTypes(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int) ([]TypeSummary, error) {
	if scope.SiteID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		return []TypeSummary{}, nil
	}
	q := `SELECT t.type_id,t.namespace,t.api_key,t.label,s.settings FROM content_types t
		LEFT JOIN content_type_settings s ON s.site_id=t.site_id AND s.type_id=t.type_id
		WHERE t.site_id=? AND t.provisioning_state='active'`
	args := []any{s.id(scope.SiteID)}
	if scope.ContentID != uuid.Nil {
		q += " AND EXISTS (SELECT 1 FROM content_items i WHERE i.site_id=t.site_id AND i.type_id=t.type_id AND i.content_id=? AND i.trashed=FALSE"
		args = append(args, s.id(scope.ContentID))
		if clause, reachArgs := reach.where("i"); clause != "" {
			q += " AND " + clause
			args = append(args, reachArgs...)
		}
		q += ")"
	}
	if after != uuid.Nil {
		q += " AND t.type_id>?"
		args = append(args, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(q+" ORDER BY t.type_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]TypeSummary, 0, limit)
	budget := contentCollectionBudget{remaining: ContentCollectionResponseLimit}
	for rows.Next() {
		var item TypeSummary
		var settings []byte
		if err := rows.Scan(&item.TypeID, &item.Namespace, &item.Key, &item.Label, &settings); err != nil {
			return nil, err
		}
		if settings != nil {
			decoded, err := decodeTypeSettings(settings)
			if err != nil {
				return nil, err
			}
			item.Settings = &decoded
		}
		if err := appendCollectionValue(&budget, &items, item); err != nil {
			return nil, err
		}
	}
	return items, rows.Err()
}
