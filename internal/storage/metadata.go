package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
)

// RevisionText loads the text columns of the selected site revision without
// expanding custom fields, taxonomy or shared editions. A title-only operation
// leaves the body in the database, even for a large imported document.
func (s *Store) RevisionText(ctx context.Context, siteID, contentID uuid.UUID, revision int64, includeBody bool) (string, json.RawMessage, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil || revision < 1 {
		return "", nil, ErrInvalid
	}
	var title string
	var body []byte
	columns := "a.title"
	dest := []any{&title}
	if includeBody {
		columns += ",a.body"
		dest = append(dest, &body)
	}
	err := s.db.QueryRowContext(ctx, s.bind("SELECT "+columns+` FROM article_revisions a
		JOIN content_items i ON i.content_id=a.content_id
		WHERE i.site_id=? AND a.content_id=? AND a.revision=?`), s.id(siteID), s.id(contentID), revision).Scan(dest...)
	if err == sql.ErrNoRows {
		return "", nil, ErrNotFound
	}
	return title, body, err
}

// GetRevision loads one immutable article, its value tree and its assigned
// terms. Version is zero because historical revisions do not represent the current
// mutable concurrency state. Missing snapshots return ErrNotFound.
func (s *Store) GetRevision(ctx context.Context, contentID, typeID uuid.UUID, revision int64) (Snapshot, error) {
	if contentID == uuid.Nil || typeID == uuid.Nil || revision < 1 {
		return Snapshot{}, ErrInvalid
	}
	return s.readRevision(ctx, s.db, contentID, typeID, revision)
}

type revisionReader interface {
	rowQueryer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) readRevision(ctx context.Context, q revisionReader, contentID, typeID uuid.UUID, revision int64) (Snapshot, error) {
	snap, _, err := s.readRevisionWithSchema(ctx, q, contentID, typeID, revision)
	return snap, err
}

func (s *Store) readRevisionWithSchema(ctx context.Context, q revisionReader, contentID, typeID uuid.UUID, revision int64) (Snapshot, []FieldDefinition, error) {
	snap := Snapshot{ContentID: contentID, TypeID: typeID, Revision: revision}
	var editor, group, garden, edition, featuredImage uuid.NullUUID
	var author uuid.NullUUID
	var published sql.NullTime
	var overrides, agent sql.NullString
	var body, fields []byte
	var hasTerms bool
	err := q.QueryRowContext(ctx, s.bind(`SELECT a.schema_version,a.title,a.slug,COALESCE(a.layout_key,''),a.body,a.fields,a.editor_id,a.created_at,i.translation_group_id,i.garden_id,e.edition_id,
		EXISTS (SELECT 1 FROM term_assignments t WHERE t.content_id=a.content_id AND t.revision=a.revision),a.featured_image_version_id,
		w.author_id,w.source_published_at,a.module_overrides,a.agent_name
		FROM article_revisions a JOIN content_items i ON i.content_id=a.content_id AND i.type_id=a.type_id
		LEFT JOIN revision_shared_editions e ON e.content_id=a.content_id AND e.revision=a.revision
		LEFT JOIN wordpress_revision_attribution w ON w.content_id=a.content_id AND w.revision=a.revision
		WHERE a.content_id=? AND a.revision=? AND a.type_id=?`), s.id(contentID), revision, s.id(typeID)).
		Scan(&snap.SchemaVersion, &snap.Title, &snap.Slug, &snap.LayoutKey, &body, &fields, &editor, &snap.CreatedAt, &group, &garden, &edition, &hasTerms, &featuredImage, &author, &published, &overrides, &agent)
	if err == sql.ErrNoRows {
		return Snapshot{}, nil, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, nil, err
	}
	snap.EditorID = editor.UUID
	snap.AgentName = agent.String
	snap.Body = body
	snap.TranslationGroupID = group.UUID
	snap.GardenID = garden.UUID
	snap.SharedEditionID = edition.UUID
	snap.FeaturedImageVersionID = uuidPointer(featuredImage)
	snap.Attribution = storedWordPressAttribution(author, published)
	snap.ModuleOverrides, err = decodeModuleOverrides(overrides)
	if err != nil {
		return Snapshot{}, nil, err
	}
	var defs []FieldDefinition
	snap.Values, defs, err = s.decodeRevisionFieldsWithSchema(ctx, q, typeID, snap.SchemaVersion, fields)
	if err != nil {
		return Snapshot{}, nil, err
	}
	snap.TermIDs = []uuid.UUID{}
	if hasTerms {
		snap.TermIDs, err = s.readRevisionTerms(ctx, q, contentID, revision)
		if err != nil {
			return Snapshot{}, nil, err
		}
	}
	return snap, defs, nil
}

func uuidPointer(value uuid.NullUUID) *uuid.UUID {
	if !value.Valid {
		return nil
	}
	id := value.UUID
	return &id
}

// uuidValue preserves the package's internal ID spelling while delegating the
// binary/text/null codec to the maintained UUID implementation.
type uuidValue struct {
	ID    uuid.UUID
	Valid bool
}

func (value *uuidValue) Scan(raw any) error {
	var decoded uuid.NullUUID
	err := decoded.Scan(raw)
	value.ID, value.Valid = decoded.UUID, decoded.Valid
	return err
}
