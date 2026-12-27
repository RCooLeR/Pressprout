package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// TestStorageScale measures full storage API calls against a populated disposable database.
func TestStorageScale(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_SCALE_TYPES") == "" {
		t.Skip("scale comparison requires explicit disposable database and PRESSPROUT_SCALE_TYPES")
	}
	types := scaleEnvInt(t, "PRESSPROUT_SCALE_TYPES", 5, 5, 100)
	if types != 5 && types != 100 {
		t.Fatal("PRESSPROUT_SCALE_TYPES must be 5 or 100")
	}
	items := scaleEnvInt(t, "PRESSPROUT_SCALE_ITEMS", 100000, types*2, 1000000)
	engine, dsn := Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if dsn == "" || engine == "" {
		t.Fatal("set PRESSPROUT_TEST_ENGINE and PRESSPROUT_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	if err := Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Refuse populated databases, including abandoned physical type tables. No
	// cleanup/delete is attempted and no existing fixture can be overwritten.
	for _, table := range []string{"content_types", "content_items", "published_items", "translation_groups"} {
		var count int
		if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatal("scale comparison requires a fresh empty database")
		}
	}
	catalog := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND (table_name LIKE 'ct!_%' ESCAPE '!' OR table_name LIKE 'scale!_%' ESCAPE '!')"
	if engine == PostgreSQL {
		catalog = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND (table_name LIKE 'ct!_%' ESCAPE '!' OR table_name LIKE 'scale!_%' ESCAPE '!')"
	}
	var existing int
	if err = s.db.QueryRowContext(ctx, catalog).Scan(&existing); err != nil {
		t.Fatal(err)
	}
	if existing != 0 {
		t.Fatal("scale fixture names already exist; use a new disposable database")
	}
	site, actor, host := scaleID(t), scaleID(t), scaleID(t)
	number, container, child := scaleID(t), scaleID(t), scaleID(t)
	definitions := make([]TypeDefinition, types)
	provisionStart := time.Now()
	for i := range definitions {
		namespace, key := scaleFixtureType(i, types)
		definitions[i] = TypeDefinition{SiteID: site, TypeID: scaleID(t), Namespace: namespace, Key: key, Label: fmt.Sprintf("Scale type %d", i), Fields: []FieldDefinition{{ID: number, Key: "number", Kind: "integer", Filterable: true}, {ID: container, Key: "rows", Kind: "container", Layout: "repeater"}, {ID: child, ParentID: container, Key: "year", Kind: "integer", Filterable: true}}}
		if err = s.ProvisionType(ctx, definitions[i]); err != nil {
			t.Fatalf("provision type %d: %v", i, err)
		}
	}
	t.Logf("fixture engine=%s core_schema=%d types=%d localized_items=%d locales=en,uk revisions_per_item=1..3 provision_total=%s", engine, coreSchemaVersion, types, items, time.Since(provisionStart))
	loadStart := time.Now()
	snapshots, metadata, english := 0, 0, 0
	var sampleID uuid.UUID
	for i, definition := range definitions {
		count := items / types
		if i < items%types {
			count++
		}
		id, n, m := loadScaleType(t, ctx, s, definition, count, i, actor, host, number, container, child, coreSchemaVersion, true)
		if i == 0 {
			sampleID = id
		}
		snapshots += n
		metadata += m
		english += (count + 1) / 2
	}
	t.Logf("fixture_load_total=%s immutable_snapshots=%d public_field_rows=%d", time.Since(loadStart), snapshots, metadata)
	scaleAnalyze(t, ctx, s)
	firstType := definitions[0].TypeID
	scaleMeasure(t, "production/detail", func() (int, error) {
		snapshot, err := s.GetRevision(ctx, sampleID, firstType, 1)
		return len(snapshot.Values), err
	})
	publicArchive := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 20}
	scaleMeasure(t, "production/cross_type_archive", func() (int, error) {
		items, err := s.ListPublished(ctx, publicArchive)
		if err != nil {
			return 0, err
		}
		articles, err := s.LoadPublishedArticles(ctx, site, items)
		if err == nil && (len(items) == 0 || len(articles) != len(items)) {
			err = fmt.Errorf("hydrated %d of %d published items", len(articles), len(items))
		}
		return len(items) + len(articles), err
	})
	var selection []PublishedItem
	scaleArchivePlan(t, ctx, s, publicArchive)
	scaleMeasure(t, "production/archive_listing", func() (int, error) {
		var err error
		selection, err = s.ListPublished(ctx, publicArchive)
		return len(selection), err
	})
	scaleMeasure(t, "production/archive_bodies", func() (int, error) {
		articles, err := s.LoadPublishedArticles(ctx, site, selection)
		return len(articles), err
	})
	filter := FilterExpr{Op: "and", Children: []FilterExpr{
		{Op: "gte", FieldID: number, Value: int64(0)},
		{Op: "lt", FieldID: number, Value: int64(100)},
	}}
	scaleMeasure(t, "production/typed_numeric_filter", func() (int, error) {
		items, err := s.ListPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, TypeID: firstType, Locale: "en", Limit: 20, Filter: &filter})
		if err == nil && len(items) == 0 {
			err = fmt.Errorf("numeric filter failed to select seeded public items")
		}
		return len(items), err
	})
	scaleSearchTimings(t, ctx, s, site, host, min(20, english))
	scaleSearchPlan(t, ctx, s, site, host)
	if count := items / types; count >= minStickyScalePosts {
		page, _, err := s.ResolvePublic(ctx, site, host, scaleBlogPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetReadingSettings(ctx, site, host, 0, ReadingSettings{DefaultLocale: "en", PostsPerPage: stickyScalePageSize,
			Locales: []HomepageLocale{{Locale: "en", PostsPageID: &page.ContentID}, {Locale: "uk"}}}); err != nil {
			t.Fatal(err)
		}
		verifyScaleStickyArchives(t, ctx, s, site, host, definitions[types-1].TypeID, types-1, count, true)
	}
	scaleNavigationTimings(t, ctx, s, site, actor, host)
	scaleWriteTimings(t, ctx, s, site, actor, host, false)
	scaleWriteTimings(t, ctx, s, site, actor, host, true)
	scaleSchemaUpdate(t, ctx, s, definitions[0])
}

const (
	scalePublicSearchNeedle = "publicationneedle"
	scaleDraftSearchNeedle  = "editorialneedle"
	scaleMissingSearchWord  = "nonmatchingneedle"
)

func scaleSearchTimings(t *testing.T, ctx context.Context, s *Store, site, host uuid.UUID, common int) {
	t.Helper()
	scaleMeasure(t, "production/EditorialList", func() (int, error) {
		items, err := s.EditorialList(ctx, EditorialScope{SiteID: site, Reach: LocaleReach("en")}, uuid.Nil, 20)
		if err == nil && len(items) != common {
			err = fmt.Errorf("editorial listing returned %d results, want %d", len(items), common)
		}
		return len(items), err
	})
	for _, probe := range []struct {
		name, locale, publicTerm, draftTerm string
		want                                int
	}{
		{"common", "en", "fixture", "fixture", common},
		{"selective", "uk", scalePublicSearchNeedle, scaleDraftSearchNeedle, 1},
		{"missing", "en", scaleMissingSearchWord, scaleMissingSearchWord, 0},
		{"common_first", "uk", "fixture " + scalePublicSearchNeedle, "fixture " + scaleDraftSearchNeedle, 1},
		{"selective_first", "uk", scalePublicSearchNeedle + " fixture", scaleDraftSearchNeedle + " fixture", 1},
	} {
		baseline, args := publicSearchPredicatesWithPolicy(strings.Fields(probe.publicTerm), false)
		bindings := append([]any{s.id(site), probe.locale, s.id(host)}, args...)
		bindings = append(bindings, 20)
		scaleMeasure(t, "comparison/BodyOnlySearch_"+probe.name, func() (int, error) {
			rows, err := s.db.QueryContext(ctx, s.bind(archiveProjectionSQL+archiveHostSQL+baseline+archiveOrderSQL), bindings...)
			if err != nil {
				return 0, err
			}
			results, err := scanPublishedItems(rows, 20)
			if err == nil && len(results) != probe.want {
				err = fmt.Errorf("body-only comparison returned %d results, want %d", len(results), probe.want)
			}
			return len(results), err
		})
		scaleMeasure(t, "production/SearchPublished_"+probe.name, func() (int, error) {
			results, err := s.SearchPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: probe.locale, Limit: 20}, probe.publicTerm)
			if err == nil && len(results) != probe.want {
				err = fmt.Errorf("public search returned %d results, want %d", len(results), probe.want)
			}
			return len(results), err
		})
		scaleMeasure(t, "production/SearchEditorial_"+probe.name, func() (int, error) {
			results, err := s.SearchEditorial(ctx, EditorialScope{SiteID: site, Reach: LocaleReach(probe.locale)}, uuid.Nil, 20, probe.draftTerm)
			if err == nil && len(results) != probe.want {
				err = fmt.Errorf("editorial search returned %d results, want %d", len(results), probe.want)
			}
			return len(results), err
		})
	}
}

func scaleSearchPlan(t *testing.T, ctx context.Context, s *Store, site, host uuid.UUID) {
	t.Helper()
	explain := "EXPLAIN ANALYZE "
	indexPattern := regexp.MustCompile(`(?i)\busing ([A-Za-z0-9_]+)`)
	switch s.engine {
	case PostgreSQL:
		explain = "EXPLAIN (ANALYZE) "
	case MariaDB:
		explain = "ANALYZE FORMAT=JSON "
		indexPattern = regexp.MustCompile(`"key"\s*:\s*"([A-Za-z0-9_]+)"`)
	}
	predicates, args := publicSearchPredicates([]string{scalePublicSearchNeedle})
	bindings := append([]any{s.id(site), "uk", s.id(host)}, args...)
	bindings = append(bindings, 20)
	rows, err := s.db.QueryContext(ctx, s.bind(explain+archiveProjectionSQL+archiveHostSQL+predicates+archiveOrderSQL), bindings...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var indexes []string
	hasPlan := false
	for rows.Next() {
		var plan string
		if err = rows.Scan(&plan); err != nil {
			t.Fatal(err)
		}
		hasPlan = true
		for _, match := range indexPattern.FindAllStringSubmatch(plan, -1) {
			indexes = append(indexes, match[1])
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !hasPlan {
		t.Fatal("no selective public search plan")
	}
	slices.Sort(indexes)
	indexes = slices.Compact(indexes)
	t.Logf("search plan workload=selective_public term_lookup=%t indexes=%v", slices.Contains(indexes, "content_search_terms_lookup_idx"), indexes)
}

// Capture the engine's unforced plan on the actual fixture so a latency change
// can be traced to the number of candidates scanned before the page limit.
func scaleArchivePlan(t *testing.T, ctx context.Context, s *Store, q ArchiveQuery) {
	t.Helper()
	explain := "EXPLAIN ANALYZE "
	switch s.engine {
	case PostgreSQL:
		explain = "EXPLAIN (ANALYZE, BUFFERS) "
	case MariaDB:
		explain = "ANALYZE FORMAT=JSON "
	}
	rows, err := s.db.QueryContext(ctx, s.bind(explain+archiveProjectionSQL+archiveHostSQL+archiveOrderSQL), s.id(q.SiteID), q.Locale, s.id(q.HostID), q.Limit)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var plan string
		if err := rows.Scan(&plan); err != nil {
			t.Fatal(err)
		}
		t.Logf("archive plan: %s", plan)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func scaleNavigationTimings(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID) {
	t.Helper()
	items, err := s.ListPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: MaxNavigationEntries})
	if err != nil || len(items) == 0 {
		t.Fatalf("select published navigation targets: %v", err)
	}
	entries := make([]NavigationEntry, len(items))
	for i, item := range items {
		entries[i] = NavigationEntry{Label: item.Title, ContentID: &item.ContentID}
	}
	if _, err := s.SaveNavigationMenu(ctx, site, actor, "en", "primary", 0, entries); err != nil {
		t.Fatal(err)
	}
	selectMenu := func(context.Context, PublicRenderGate) (string, error) { return "primary", nil }
	measureGate := func(name string, profile SiteProfile) {
		read := func(ctx context.Context) (int, error) {
			gate, _, err := s.ReadArticleRender(ctx, site, host, items[0].Path, false, selectMenu)
			if err == nil && (gate.NavigationGeneration != 1 || gate.SiteProfile != profile) {
				err = fmt.Errorf("menu generation=%d profile=%+v, want 1 and %+v", gate.NavigationGeneration, gate.SiteProfile, profile)
			}
			return 1, err
		}
		scaleMeasure(t, name, func() (int, error) { return read(ctx) })
		traces := diagnostics.NewStore(1, 0)
		traced, capture := traces.Begin(ctx, site, "GET", items[0].Path)
		if _, err := read(traced); err != nil {
			t.Fatal(err)
		}
		traces.Finish(capture)
		trace := traces.Latest(site, 1)
		wantOperations := []string{"public_route_gate", "public_render_dependencies"}
		if len(trace) != 1 || trace[0].SQLCalls != len(wantOperations) || len(trace[0].Operations) != len(wantOperations) {
			t.Fatalf("%s: unexpected warm query count: %+v", name, trace)
		}
		for i, operation := range trace[0].Operations {
			if operation.Name != wantOperations[i] {
				t.Fatalf("%s: warm SQL %d = %s, want %s", name, i, operation.Name, wantOperations[i])
			}
		}
		t.Logf("operation=%s warm_sql=%d operations=%v", name, trace[0].SQLCalls, wantOperations)
	}
	measureGate("production/navigation_gate", SiteProfile{})
	scaleMeasure(t, "production/navigation_links", func() (int, error) {
		links, err := s.PublicNavigation(ctx, site, host, "en", "primary")
		if err == nil && len(links) != len(items) {
			err = fmt.Errorf("resolved %d of %d public menu links", len(links), len(items))
		}
		return len(links), err
	})
	settings, err := s.ReadingSettings(ctx, site, host)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Version == 0 {
		settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"})
	}
	for i := range settings.Locales {
		settings.Locales[i].SiteProfile = scaleSiteProfile(settings.Locales[i].Locale)
	}
	if _, err := s.SetReadingSettings(ctx, site, host, settings.Version, settings); err != nil {
		t.Fatal(err)
	}
	measureGate("production/navigation_gate_with_site_profile", scaleSiteProfile("en"))
}

func scaleSiteProfile(locale string) SiteProfile {
	if locale == "uk" {
		return SiteProfile{SiteTitle: "Польове видання", Tagline: "Довідники та польові нотатки"}
	}
	return SiteProfile{SiteTitle: "Field Edition", Tagline: "Reference guides and field notes"}
}

// Change the filter on one populated type, leaving every retained revision on
// v1. Measure the operator API through completion, including index cleanup.
func scaleSchemaUpdate(t *testing.T, ctx context.Context, s *Store, def TypeDefinition) {
	t.Helper()
	var public int
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM published_items WHERE type_id=? AND visibility='public'"), s.id(def.TypeID)).Scan(&public); err != nil {
		t.Fatal(err)
	}
	def.Fields = append([]FieldDefinition(nil), def.Fields...)
	for _, enabled := range []bool{false, true} {
		expected, factsPerItem := int64(1), 1
		if enabled {
			expected, factsPerItem = 2, 3
		}
		def.Fields[2].Filterable = enabled
		start := time.Now()
		version, err := s.UpdateTypeSchema(ctx, def, expected)
		duration := time.Since(start)
		if err != nil || version != expected+1 {
			t.Fatalf("change filter on populated type: version=%d err=%v", version, err)
		}
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values WHERE type_id=?", public*factsPerItem, s.id(def.TypeID))
		t.Logf("operation=production/UpdateTypeSchema nested_filter_enabled=%t public_items=%d duration=%s", enabled, public, duration)
	}
}

// A hundred committed writes make p95 and p99 observable separately from the
// longest request. Restore verification checks the last publication in this run.
const scaleWriteSamples = 100

// Updating a real authored field on every publication exercises the excerpt
// projection in both the initial insert and the indexed repeater's delta path.
func scaleWriteExcerpt(sample int) string {
	return strings.Repeat("A reader can use this guide in the field. ", 14) + fmt.Sprintf("Видання %d.", sample)
}

func scaleWriteTimings(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID, indexed bool) {
	t.Helper()
	typeID, container, child := scaleID(t), scaleID(t), scaleID(t)
	mode := "display"
	if indexed {
		mode = "indexed"
	}
	definition := TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "scale-writes", Key: mode, Label: "Large draft timing", Fields: []FieldDefinition{
		{ID: container, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: child, ParentID: container, Key: "year", Kind: "integer", Required: true, Filterable: indexed},
	}}
	if err := s.ProvisionType(ctx, definition); err != nil {
		t.Fatal(err)
	}
	values := make([]FieldValue, 0, 1000)
	for i := 0; i < 500; i++ {
		parent, row := scaleID(t), scaleID(t)
		layout := "repeater"
		year := int64(2000 + i%30)
		values = append(values, FieldValue{ID: parent, FieldID: container, RowID: &row, Ordinal: int64(i), State: "container", Kind: "container", Layout: &layout}, FieldValue{ID: scaleID(t), FieldID: child, ParentID: &parent, Ordinal: 0, State: "scalar", Kind: "integer", Integer: &year})
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Large draft", Body: json.RawMessage(`[]`), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	saves, publishes := make([]time.Duration, 0, scaleWriteSamples), make([]time.Duration, 0, scaleWriteSamples)
	profile := newScaleMySQLProfile(t, ctx, s)
	defer profile.close()
	version := draft.Version
	path := "/en/" + mode + "-" + draft.ContentID.String()
	for i := range scaleWriteSamples {
		*values[1].Integer = int64(2001 + i)
		body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":%q,"blocks":[]}`, scaleWriteExcerpt(i))
		input := SaveDraftInput{ContentID: draft.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: version, Title: fmt.Sprintf("Large draft %d", i), Body: body, Values: values}
		start := time.Now()
		draft, err = s.SaveDraft(ctx, input)
		saves = append(saves, time.Since(start))
		if err != nil {
			t.Fatalf("large draft sample %d: %v", i, err)
		}
		publish := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: "public"}
		before := profile.snapshot(ctx)
		start = time.Now()
		_, err = s.Publish(ctx, publish)
		publishes = append(publishes, time.Since(start))
		if err != nil {
			t.Fatalf("large publication sample %d: %v", i, err)
		}
		profile.record(ctx, before)
		version = draft.Version + 1
	}
	profile.report(t, mode, len(publishes))
	for _, measurement := range []struct {
		name    string
		samples []time.Duration
		budget  time.Duration
	}{{"production/SaveDraft_500_repeater_rows", saves, 500 * time.Millisecond}, {"production/Publish_500_repeater_rows", publishes, 250 * time.Millisecond}} {
		slices.Sort(measurement.samples)
		t.Logf("operation=%s mode=%s samples=%d p50=%s p95=%s p99=%s max=%s (successful service calls including transaction commit; query counts not instrumented)",
			measurement.name, mode, scaleWriteSamples, measurement.samples[49], measurement.samples[94], measurement.samples[98], measurement.samples[99])
		// Timing is hardware-dependent. Only release runs on the reference
		// machine assert the roadmap's strict upper bounds.
		if os.Getenv("PRESSPROUT_SCALE_ENFORCE_WRITES") == "1" && measurement.samples[94] >= measurement.budget {
			t.Errorf("%s mode=%s: p95 %s must be below %s", measurement.name, mode, measurement.samples[94], measurement.budget)
		}
	}
}

func scaleEnvInt(t *testing.T, key string, fallback, min, max int) int {
	t.Helper()
	value := fallback
	if raw := os.Getenv(key); raw != "" {
		var err error
		value, err = strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("invalid %s", key)
		}
	}
	if value < min || value > max {
		t.Fatalf("%s outside %d..%d", key, min, max)
	}
	return value
}
func scaleID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func scaleLoadType(t *testing.T, ctx context.Context, s *Store, definition TypeDefinition, count, typeIndex int, actor, host, number, container, child uuid.UUID, schemaVersion uint) (uuid.UUID, int, int) {
	t.Helper()
	return loadScaleType(t, ctx, s, definition, count, typeIndex, actor, host, number, container, child, schemaVersion, false)
}

func loadScaleType(t *testing.T, ctx context.Context, s *Store, definition TypeDefinition, count, typeIndex int, actor, host, number, container, child uuid.UUID, schemaVersion uint, seedPostsArchive bool) (uuid.UUID, int, int) {
	t.Helper()
	// Keep memory and transaction size bounded even for a million-item run.
	// Even boundaries keep both locales of each translation group together.
	const chunkSize = 500
	var first uuid.UUID
	var snapshots, values int
	for start := 0; start < count; start += chunkSize {
		id, n, m := scaleLoadChunk(t, ctx, s, definition, start, min(start+chunkSize, count), typeIndex, actor, host, number, container, child, schemaVersion, seedPostsArchive)
		if start == 0 {
			first = id
		}
		snapshots += n
		values += m
	}
	return first, snapshots, values
}

func scaleLoadChunk(t *testing.T, ctx context.Context, s *Store, definition TypeDefinition, start, end, typeIndex int, actor, host, number, container, child uuid.UUID, schemaVersion uint, seedPostsArchive bool) (uuid.UUID, int, int) {
	t.Helper()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	garden, err := s.ensureMainGardenTx(ctx, tx, definition.SiteID, host)
	if err != nil {
		t.Fatal(err)
	}
	groups, identities, articles, facts, anchors, published := [][]any{}, [][]any{}, [][]any{}, [][]any{}, [][]any{}, [][]any{}
	var routes [][]any
	var searchDocuments, searchTerms [][]any
	const searchTermsSchema, imageIndexPolicySchema, excerptSchema = 79, 150, 174
	const searchExcerptSchema = 179
	projectSearch := schemaVersion >= searchTermsSchema
	searchColumns := []string{"content_id", "scope", "revision", "publication_generation", "terms_digest"}
	if schemaVersion >= searchExcerptSchema {
		searchColumns = append(searchColumns, "excerpt_indexed")
	}
	projectImageIndexPolicy := schemaVersion >= imageIndexPolicySchema
	publicationColumns := []string{"content_id", "site_id", "type_id", "locale", "revision", "title", "host_id", "canonical_path", "visibility", "published_at", "publication_generation"}
	if projectImageIndexPolicy {
		publicationColumns = append(publicationColumns, "noimageindex")
	}
	if schemaVersion >= excerptSchema {
		publicationColumns = append(publicationColumns, "excerpt")
	}
	stickyPosts := seedPostsArchive && definition.Namespace == "core" && definition.Key == "post"
	if stickyPosts {
		publicationColumns = append(publicationColumns, "sticky")
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var group, first uuid.UUID
	for i := start; i < end; i++ {
		if i%2 == 0 {
			group = scaleID(t)
			groups = append(groups, []any{s.id(group), s.id(definition.SiteID), s.id(definition.TypeID), s.id(garden)})
		}
		id := scaleID(t)
		if i == start {
			first = id
		}
		locale := "en"
		if i%2 == 1 {
			locale = "uk"
		}
		revisions := 1 + i%3
		identities = append(identities, []any{s.id(id), s.id(definition.SiteID), s.id(definition.TypeID), locale, s.id(group), s.id(actor), revisions, revisions, 1, s.id(garden)})
		visibility := "public"
		if i%10 == 9 {
			visibility = "private"
		}
		parent, row := scaleID(t), scaleID(t)
		numID, yearID := scaleID(t), scaleID(t)
		layout := "repeater"
		var publishedTitle string
		var publishedExcerpt *string
		for revision := 1; revision <= revisions; revision++ {
			num, year := int64(i%10000+revision-1), int64(2000+i%26)
			tree := []FieldValue{
				{ID: numID, FieldID: number, Ordinal: 0, State: "scalar", Kind: "integer", Integer: &num},
				{ID: parent, FieldID: container, Ordinal: 1, RowID: &row, State: "container", Kind: "container", Layout: &layout},
				{ID: yearID, FieldID: child, ParentID: &parent, State: "scalar", Kind: "integer", Integer: &year},
			}
			doc, _, err := encodeFields(definition.Fields, tree)
			if err != nil {
				t.Fatal(err)
			}
			title := fmt.Sprintf("Fixture %d %d revision %d", typeIndex, i, revision)
			if projectSearch && typeIndex == 0 && i == 1 {
				if revision == 1 {
					title += " " + scalePublicSearchNeedle
				} else {
					title += " " + scaleDraftSearchNeedle
				}
			}
			body := fmt.Sprintf(`[{"type":"paragraph","text":"%s"}]`, title)
			// Mix authored excerpts with legacy paragraphs in both locales.
			// Historical migration fixtures keep their original wire format.
			hasExcerpt := schemaVersion >= excerptSchema && i%5 < 2
			if sticky := stickyPosts && scaleRevisionSticky(i, revision); hasExcerpt || sticky {
				header := ""
				if hasExcerpt {
					excerpt := "Authored field notes for " + title
					header += fmt.Sprintf(`"excerpt":%q,`, excerpt)
					if revision == 1 && visibility == "public" {
						publishedExcerpt = &excerpt
					}
				}
				if sticky {
					header += `"sticky":true,`
				}
				body = fmt.Sprintf(`{"format":"pressprout.blocks","version":1,%s"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, header, id.String(), title)
			}
			articles = append(articles, []any{s.id(id), revision, s.id(definition.TypeID), 1, title, fmt.Sprintf("fixture-%d-%d", typeIndex, i), body, string(doc), s.id(actor), base})
			if revision == 1 {
				publishedTitle = title
			}
			if projectSearch && (revision == revisions || (revision == 1 && visibility == "public")) {
				// Seed the projections the fixture release actually wrote, so an
				// upgrade must still backfill excerpt-only words from that release.
				var selection searchProjectionTerms
				if schemaVersion >= searchExcerptSchema {
					selection = readSearchProjection(title, []byte(body))
				} else {
					selection.words = legacyDocumentSearchTerms(title, []byte(body))
				}
				digest := searchTermsDigest(selection.words)
				addSearch := func(scope string, generation int) {
					content := s.id(id)
					doc := []any{content, scope, revision, generation, digest}
					if schemaVersion >= searchExcerptSchema {
						doc = append(doc, selection.excerpt)
					}
					searchDocuments = append(searchDocuments, doc)
					for _, term := range selection.words {
						searchTerms = append(searchTerms, []any{content, scope, []byte(term)})
					}
				}
				if revision == revisions {
					addSearch(searchDraftScope, 0)
				}
				if revision == 1 && visibility == "public" {
					addSearch(searchPublicScope, 1)
				}
			}
			if revision == 1 && visibility == "public" {
				anchors = append(anchors, []any{s.id(id), s.id(definition.TypeID), revision, 1, s.id(parent), s.id(container), nil, s.id(row), 1, "container", "container", layout, nil})
				facts = append(facts,
					[]any{s.id(id), s.id(definition.TypeID), revision, 1, s.id(numID), s.id(number), nil, nil, 0, "scalar", "integer", nil, num},
					[]any{s.id(id), s.id(definition.TypeID), revision, 1, s.id(yearID), s.id(child), s.id(parent), nil, 0, "scalar", "integer", nil, year})
			}
		}
		path := scaleFixturePath(typeIndex, i)
		if seedPostsArchive && definition.Namespace == "core" && definition.Key == "page" && i == 0 {
			path = scaleBlogPath
		}
		clock := i
		if stickyPosts && (i%scalePinInterval == 22 || i%scalePinInterval == 23) {
			clock -= 2
		}
		publication := []any{s.id(id), s.id(definition.SiteID), s.id(definition.TypeID), locale, 1, publishedTitle, s.id(host), path, visibility, base.Add(-time.Duration(clock) * time.Second), 1}
		if projectImageIndexPolicy {
			// These revisions have no restriction. NULL marks a saved
			// publication awaiting the image policy backfill.
			publication = append(publication, false)
		}
		if schemaVersion >= excerptSchema {
			publication = append(publication, publishedExcerpt)
		}
		if stickyPosts {
			publication = append(publication, visibility == "public" && scaleRevisionSticky(i, 1))
		}
		published = append(published, publication)
		routes = append(routes, []any{s.id(definition.SiteID), s.id(host), path, s.id(id), "canonical"})
	}
	scaleInsert(t, ctx, s, tx, "translation_groups", []string{"translation_group_id", "site_id", "type_id", "garden_id"}, groups)
	scaleInsert(t, ctx, s, tx, "content_items", []string{"content_id", "site_id", "type_id", "locale", "translation_group_id", "owner_id", "draft_revision", "concurrency_version", "publication_generation", "garden_id"}, identities)
	scaleInsert(t, ctx, s, tx, "article_revisions", []string{"content_id", "revision", "type_id", "schema_version", "title", "slug", "body", "fields", "editor_id", "created_at"}, articles)
	if projectSearch {
		scaleInsert(t, ctx, s, tx, "content_search_documents", searchColumns, searchDocuments)
		scaleInsert(t, ctx, s, tx, "content_search_terms", []string{"content_id", "scope", "term"}, searchTerms)
	}
	scaleInsert(t, ctx, s, tx, "published_items", publicationColumns, published)
	scaleInsert(t, ctx, s, tx, "routes", []string{"site_id", "host_id", "normalized_path", "content_id", "kind"}, routes)
	columns := []string{"content_id", "type_id", "revision", "publication_generation", "value_id", "field_id", "parent_value_id", "row_id", "ordinal", "state", "kind", "layout", "integer_value"}
	scaleInsert(t, ctx, s, tx, "published_field_values", columns, anchors)
	scaleInsert(t, ctx, s, tx, "published_field_values", columns, facts)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return first, len(articles), len(facts) + len(anchors)
}

func scaleInsert(t *testing.T, ctx context.Context, s *Store, tx *sql.Tx, table string, columns []string, rows [][]any) {
	t.Helper()
	const batchSize = 200
	placeholder := "(" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
	for start := 0; start < len(rows); start += batchSize {
		end := start + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		args := make([]any, 0, (end-start)*len(columns))
		for _, row := range rows[start:end] {
			args = append(args, row...)
		}
		query := "INSERT INTO " + table + " (" + strings.Join(columns, ",") + ") VALUES " + strings.TrimSuffix(strings.Repeat(placeholder+",", end-start), ",")
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			t.Fatalf("load %s: %v", table, err)
		}
	}
}

func scaleMeasure(t *testing.T, name string, operation func() (int, error)) {
	t.Helper()
	durations := make([]time.Duration, 0, 30)
	expected := 0
	for n := 0; n <= 30; n++ {
		start := time.Now()
		rows, err := operation()
		elapsed := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			expected = rows
			continue
		}
		if rows != expected {
			t.Fatalf("%s returned %d rows, previously %d", name, rows, expected)
		}
		durations = append(durations, elapsed)
	}
	slices.Sort(durations)
	t.Logf("operation=%s warm_p50=%s warm_p95=%s samples=%d result_rows=%d", name, durations[14], durations[28], len(durations), expected)
}

func scaleAnalyze(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	for _, table := range []string{"article_revisions", "published_field_values", "published_items", "routes", "content_search_documents", "content_search_terms"} {
		stmt := "ANALYZE TABLE " + table
		if s.engine == PostgreSQL {
			stmt = "ANALYZE " + table
		}
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
}
