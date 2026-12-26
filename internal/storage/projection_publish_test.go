package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type publicationFixtureRows struct {
	hydrationRows
	columns int
}

func (r *publicationFixtureRows) Columns() []string { return make([]string, r.columns) }

func TestPublishReadsRevisionOnceAndFieldDocumentOnlyForIndexedPublicSelection(t *testing.T) {
	for _, tc := range []struct {
		name, visibility       string
		retainedFilterable     bool
		activeFilterable       bool
		missingRevision        bool
		wantLoads, wantInserts int
	}{
		{"display_public", "public", false, false, false, 0, 0},
		{"indexed_private", "private", true, true, false, 0, 0},
		{"indexed_public", "public", true, true, false, 1, 1},
		{"enabled_after_save", "public", false, true, false, 1, 1},
		{"disabled_after_save", "public", true, false, false, 0, 0},
		{"missing_indexed_revision", "public", true, true, true, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site, kind, content, group, actor, host, field := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
			definition := []FieldDefinition{{ID: field, Key: "label", Kind: "text", Filterable: tc.retainedFilterable}}
			rawDefinition, err := json.Marshal(definition)
			if err != nil {
				t.Fatal(err)
			}
			definition[0].Filterable = tc.activeFilterable
			activeDefinition, err := json.Marshal(definition)
			if err != nil {
				t.Fatal(err)
			}
			text := "value"
			rawValues, err := encodeFieldValues(definition, []FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &text}})
			if err != nil {
				t.Fatal(err)
			}
			revisionReads, loads, inserts := 0, 0, 0
			operation := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			s := &Store{engine: PostgreSQL, now: func() time.Time { return operation }, newID: uuid.NewV7}
			rows := func(columns int, values ...driver.Value) driver.Rows {
				return &publicationFixtureRows{hydrationRows: hydrationRows{values: [][]driver.Value{values}}, columns: columns}
			}
			s.db = sql.OpenDB(&hydrationConnector{
				query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
					switch {
					case strings.HasPrefix(query, "SELECT type_id FROM content_items"):
						return rows(1, kind.String()), nil
					case strings.Contains(query, "FROM content_types") && strings.HasSuffix(query, " FOR SHARE"):
						return rows(3, "article", int64(2), "fixture"), nil
					case strings.HasPrefix(query, "SELECT translation_group_id") && strings.HasSuffix(query, " FOR UPDATE"):
						return rows(9, group.String(), host.String(), actor.String(), "en", int64(1), int64(0), int64(1), false, nil), nil
					case strings.Contains(query, "FROM gardens"):
						// Bare fixture without gardens table rows.
						cols := 1
						if strings.Contains(query, "main_slot,address") {
							cols = 2
						}
						return &publicationFixtureRows{columns: cols}, nil
					case strings.HasPrefix(query, "SELECT a.title,a.schema_version,a.body,w.source_published_at,") && strings.Contains(query, " FROM article_revisions a"):
						revisionReads++
						// The native fixture is feed-eligible. Count a field load only
						// when the revision query actually selects its field document.
						if !strings.Contains(query, ",a.fields,") {
							return rows(7, "Title", int64(1), []byte(`[]`), nil, true, false, false), nil
						}
						loads++
						if tc.missingRevision {
							return &publicationFixtureRows{columns: 8}, nil
						}
						return rows(8, "Title", int64(1), []byte(`[]`), nil, true, false, rawValues, false), nil
					case strings.HasPrefix(query, "SELECT published_at FROM published_items"):
						// A first publication has no earlier date to keep.
						return &publicationFixtureRows{columns: 1}, nil
					case strings.Contains(query, "FROM type_schema_updates"):
						return &publicationFixtureRows{}, nil
					case strings.HasPrefix(query, "SELECT definition FROM schema_versions"):
						if args[1].Value == int64(2) {
							return rows(1, activeDefinition), nil
						}
						return rows(1, rawDefinition), nil
					case strings.HasPrefix(query, "SELECT default_locale,locales FROM reading_settings"):
						// The host has no reading settings: English at /.
						return &publicationFixtureRows{columns: 2}, nil
					case strings.HasPrefix(query, "SELECT content_id FROM routes"):
						return &publicationFixtureRows{columns: 1}, nil
					case strings.Contains(query, "FROM retained_article_routes"):
						return &publicationFixtureRows{columns: 3}, nil
					case strings.Contains(query, "FROM content_type_archives"):
						// A new canonical route checks that no type archive uses the address.
						return rows(1, int64(0)), nil
					case strings.Contains(query, "FROM content_search_documents"):
						return &publicationFixtureRows{columns: 3}, nil
					case strings.HasPrefix(query, "SELECT owner_id FROM content_items"):
						// The publication notice reads the owner; the publisher owns
						// this article, so no notice and no further read follow.
						return rows(1, actor.String()), nil
					case strings.Contains(query, "FROM navigation_menu_targets") || strings.Contains(query, "JOIN navigation_menu_targets"):
						// No navigation menus link this fixture article.
						return &publicationFixtureRows{columns: 3}, nil
					case strings.HasPrefix(query, "SELECT webhook_id,events_json FROM outbound_webhooks"):
						// No outbound webhooks subscribed in this projection test.
						return &publicationFixtureRows{columns: 2}, nil
					default:
						return nil, fmt.Errorf("unexpected publication read: %s", query)
					}
				},
				exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
					if strings.HasPrefix(query, "INSERT INTO published_field_values") {
						inserts++
					}
					return driver.RowsAffected(1), nil
				},
			})
			defer s.db.Close()
			item, err := s.Publish(context.Background(), PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: content, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Path: "/en/article", Visibility: tc.visibility})
			if err != nil && (!tc.missingRevision || !errors.Is(err, ErrNotFound)) {
				t.Fatal(err)
			}
			if revisionReads != 1 || loads != tc.wantLoads || inserts != tc.wantInserts {
				t.Fatalf("wrong publication field work: revision reads=%d loads=%d inserts=%d", revisionReads, loads, inserts)
			}
			if tc.missingRevision {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("missing revision returned %v, want ErrNotFound", err)
				}
				return
			}
			if item.Title != "Title" || item.Generation != 1 || !item.PublishedAt.Equal(operation) || !item.UpdatedAt.Equal(operation) {
				t.Fatalf("wrong publication item: %+v", item)
			}
		})
	}
}
