package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// search_path alone cannot isolate the installation's schema-qualified
// recovery marker. Use the same generated schema for every Store in this test
// process, including stores opened independently by a contract.
func init() {
	schema := os.Getenv("PRESSPROUT_TEST_SCHEMA")
	if schema == "" {
		return
	}
	cfg, err := pgx.ParseConfig(os.Getenv("PRESSPROUT_TEST_DSN"))
	if os.Getenv("PRESSPROUT_TEST_ENGINE") != "postgres" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" ||
		!regexp.MustCompile(`^ps_test_[0-9]+_[0-9]+_[0-9]+$`).MatchString(schema) || len(schema) > 63 ||
		err != nil || cfg.RuntimeParams["search_path"] != schema {
		panic("invalid isolated storage test schema")
	}
	postgresRestoreTable = pgx.Identifier{schema, restoreStateTable}.Sanitize()
}

var contractSite = uuid.MustParse("019ab080-0000-7000-8000-000000000001")
var contractType = uuid.MustParse("019ab080-0000-7000-8000-000000000002")
var contractContent = uuid.MustParse("019ab080-0000-7000-8000-000000000003")
var contractActor = uuid.MustParse("019ab080-0000-7000-8000-000000000004")
var contractHost = uuid.MustParse("019ab080-0000-7000-8000-000000000005")

func contractStore(t *testing.T, restored bool) (context.Context, *Store, Engine, string) {
	t.Helper()
	engine, dsn := Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" {
		t.Skip("set PRESSPROUT_TEST_ENGINE and PRESSPROUT_TEST_DSN for database contracts")
	}
	if restored {
		if os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" {
			t.Skip("restore verification is explicitly opt-in")
		}
	} else if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("database contracts require an explicitly disposable database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	s, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if want := os.Getenv("PRESSPROUT_TEST_DATABASE"); want != "" {
		query := "SELECT DATABASE()"
		if engine == PostgreSQL {
			query = "SELECT current_database()"
		}
		var got string
		if err := s.db.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatal("connected database does not match the disposable fixture")
		}
	}
	if schema := os.Getenv("PRESSPROUT_TEST_SCHEMA"); schema != "" {
		var current string
		if err := s.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&current); err != nil || current != schema {
			t.Fatal("connected schema does not match the disposable fixture")
		}
	}
	if !restored {
		if err := Migrate(ctx, engine, dsn); err != nil {
			t.Fatal(err)
		}
		var previous int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM content_types").Scan(&previous); err != nil || previous != 0 {
			t.Fatalf("contract requires an empty disposable core registry, found %d registered types (%v)", previous, err)
		}
	}
	version, err := s.ServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connected to %s %s", engine, version)
	if err = s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, s, engine, dsn
}

func TestStorageContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	started := time.Now()
	fields, values := nestedFixture(500)
	fields[1].Filterable = true
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "article", Label: "Contract article", Fields: fields}
	if err := s.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err = s2.ProvisionType(ctx, def); err != nil {
		t.Fatalf("second pool did not inspect existing type: %v", err)
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent, OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Original public title", Slug: "original", Body: json.RawMessage(`[]`), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Revision != 1 || draft.Version != 1 {
		t.Fatalf("initial revision/version: %+v", draft)
	}
	loaded, err := s2.GetRevision(ctx, contractContent, contractType, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Values) != 1000 || loaded.Title != draft.Title {
		t.Fatal("large revision failed round trip")
	}
	// Both editors change the same field. Until that revision is selected, it must be invisible.
	updated := append([]FieldValue(nil), values...)
	text := "new draft only"
	updated[0].Text = &text
	// Two independent pools race against the same optimistic version.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, store := range []*Store{s, s2} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			_, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType, EditorID: contractActor, ExpectedVersion: 1, Title: "New draft title", Slug: "new", Body: json.RawMessage(`["new draft"]`), Values: updated})
			results <- err
		}(store)
	}
	wg.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("race winners=%d conflicts=%d", wins, conflicts)
	}
	original, err := s.GetRevision(ctx, contractContent, contractType, 1)
	if err != nil || original.Title != "Original public title" {
		t.Fatal("old revision changed", err)
	}
	change := PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: 2}
	pub, err := s.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: 1, Path: "/en/original", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if pub.Title != "Original public title" {
		t.Fatal("publication followed draft pointer")
	}
	assertSelectedText := func(want int) {
		t.Helper()
		test := FilterExpr{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{{Op: "eq", FieldID: fields[1].ID, Value: text}}}
		got, err := s2.ListPublished(ctx, ArchiveQuery{SiteID: contractSite, TypeID: contractType, Locale: "en", Filter: &test})
		if err != nil || len(got) != want {
			t.Fatalf("indexed draft value matched %d items, want %d: %v", len(got), want, err)
		}
	}
	assertSelectedText(0)
	hydrated, err := s2.LoadPublishedArticles(ctx, contractSite, []PublishedItem{pub, pub})
	if err != nil || len(hydrated) != 2 || string(hydrated[0].Body) != "[]" {
		t.Fatal("archive did not load both selections of the public revision", err)
	}
	public, redirect, err := s2.ResolvePublic(ctx, contractSite, contractHost, "/en/original")
	if err != nil || redirect || public.Revision != 1 {
		t.Fatal("public selection wrong", err)
	}
	page, err := s2.LookupPublicPage(ctx, contractSite, contractHost, "/en/%6Friginal/")
	if err != nil || page.Redirect || page.PublishedItem != public || page.TypeKey != def.Key || page.SchemaVersion != 1 || string(page.Body) != "[]" {
		t.Fatalf("public page did not select the published revision: %+v, %v", page, err)
	}
	for _, path := range []string{"/en/Original", "/uk/original"} {
		if _, err = s2.LookupPublicPage(ctx, contractSite, contractHost, path); !errors.Is(err, ErrNotFound) {
			t.Fatalf("lookup matched a different route for %s: %v", path, err)
		}
	}
	if _, err = s2.LookupPublicPage(ctx, contractSite, uuid.New(), public.Path); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lookup matched a different host: %v", err)
	}
	// A second item cannot take an existing route, and its version/event state rolls back.
	other, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Collision", Body: json.RawMessage(`[]`), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: other.ContentID, ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Path: "/en/original", Visibility: "public"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("route collision accepted: %v", err)
	}
	var version, events int64
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT concurrency_version FROM content_items WHERE content_id=?"), s.id(other.ContentID)).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM outbox WHERE content_id=?"), s.id(other.ContentID)).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if version != 1 || events != 0 {
		t.Fatal("collision leaked publication transaction")
	}
	change.ExpectedVersion = 3
	move := PublishInput{PublicationChange: change, HostID: contractHost, Revision: 2, Path: "/en/moved", Visibility: "public"}
	// Fail the outbox ID after the route, the public selection, its field rows
	// and the audit entry were written. A second connection must still see
	// the entire previous publication, and the same command must be retryable.
	idSource := s.newID
	outboxFailure := errors.New("injected publication outbox ID failure")
	allocatedAudit := false
	s.newID = func() (uuid.UUID, error) {
		if allocatedAudit {
			return uuid.Nil, outboxFailure
		}
		allocatedAudit = true
		return idSource()
	}
	_, err = s.Publish(ctx, move)
	s.newID = idSource
	if !errors.Is(err, outboxFailure) {
		t.Fatalf("publication did not reach the outbox: %v", err)
	}
	if got, alias, err := s2.ResolvePublic(ctx, contractSite, contractHost, pub.Path); err != nil || alias || got != pub {
		t.Fatalf("failed move changed the public route: %+v, alias=%t, err=%v", got, alias, err)
	}
	if _, _, err := s2.ResolvePublic(ctx, contractSite, contractHost, move.Path); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed publication kept the new route: %v", err)
	}
	assertSelectedText(0)
	restoredScaleCount(t, ctx, s2, "SELECT COUNT(*) FROM published_field_values WHERE content_id=? AND revision=? AND publication_generation=?", len(values), s2.id(contractContent), pub.Revision, pub.Generation)
	restoredScaleCount(t, ctx, s2, "SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.published'", 1, s2.id(contractContent))
	restoredScaleCount(t, ctx, s2, "SELECT COUNT(*) FROM outbox WHERE content_id=?", 1, s2.id(contractContent))
	_, err = s.Publish(ctx, move)
	if err != nil {
		t.Fatal(err)
	}
	public, redirect, err = s.ResolvePublic(ctx, contractSite, contractHost, "/en/original")
	if err != nil || !redirect || public.Path != "/en/moved" || public.Revision != 2 {
		t.Fatal("old route redirect wrong", err)
	}
	page, err = s2.LookupPublicPage(ctx, contractSite, contractHost, "/en/original")
	if err != nil || !page.Redirect || page.PublishedItem != public || len(page.Body) != 0 {
		t.Fatalf("public page alias did not resolve to the current target: %+v, %v", page, err)
	}
	page, err = s2.LookupPublicPage(ctx, contractSite, contractHost, public.Path)
	if err != nil || page.Redirect || page.PublishedItem != public || string(page.Body) != `["new draft"]` {
		t.Fatalf("public page did not follow the republished revision: %+v, %v", page, err)
	}
	assertSelectedText(1)
	change.ExpectedVersion = 4
	_, err = s.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: 2, Path: "/en/private", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	assertSelectedText(0)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values WHERE content_id=?", 0, s.id(contractContent))
	for _, path := range []string{"/en/original", "/en/moved", "/en/private"} {
		if _, _, err = s2.ResolvePublic(ctx, contractSite, contractHost, path); !errors.Is(err, ErrNotFound) {
			t.Fatalf("private route exposed %s: %v", path, err)
		}
		if _, err = s2.LookupPublicPage(ctx, contractSite, contractHost, path); !errors.Is(err, ErrNotFound) {
			t.Fatalf("public page lookup exposed private route %s: %v", path, err)
		}
	}
	privateArchive, err := s2.ListPublished(ctx, ArchiveQuery{SiteID: contractSite, TypeID: contractType, Locale: "en", Limit: 100})
	if err != nil || len(privateArchive) != 0 {
		t.Fatal("anonymous archive exposed private item", err)
	}
	hydrated, err = s2.LoadPublishedArticles(ctx, contractSite, []PublishedItem{pub})
	if err != nil || len(hydrated) != 0 {
		t.Fatal("archive hydrated a stale public selection", err)
	}
	change.ExpectedVersion = 5
	if err = s.Unpublish(ctx, change); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.ResolvePublic(ctx, contractSite, contractHost, "/en/private"); !errors.Is(err, ErrNotFound) {
		t.Fatal("withdrawn item resolved", err)
	}
	if _, err = s2.LookupPublicPage(ctx, contractSite, contractHost, "/en/original"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("public page lookup exposed a withdrawn alias: %v", err)
	}
	// The final public marker is intentionally retained for the backup/restore test.
	change.ExpectedVersion = 6
	if _, err = s.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: 1, Path: "/en/restore-marker", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	assertSelectedText(0)
	restoreMenu := []NavigationEntry{{Label: "Resources", Group: true, Children: []NavigationEntry{{
		Label: "Recovered article", ContentID: &contractContent, NewTab: true,
		Rel: "bookmark", Title: "Open recovered article",
	}}}}
	if _, err := s.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "restore-menu", 0, restoreMenu); err != nil {
		t.Fatal(err)
	}
	testRegistration(t, ctx, s, s2)
	testArchiveContract(t, ctx, s)
	testArchivePriceContract(t, ctx, s)
	testConcurrentRouteClaim(t, ctx, s, s2, values)
	testTypeEvolutionContract(t, ctx, s, s2)
	testTypeEvolutionRecovery(t, ctx, s, s2)
	testDeepProjectionLifecycleContract(t, ctx, s, s2)
	testWordPressImportContract(t, ctx, s, s2)
	testSearchLifecycle(t, ctx, s, s2)
	t.Logf("%s contract including 500 repeater rows and concurrent saves completed in %s", engine, time.Since(started))
}

func testConcurrentRouteClaim(t *testing.T, ctx context.Context, a, b *Store, values []FieldValue) {
	t.Helper()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, store := range []*Store{a, b} {
		draft, err := a.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor,
			EditorID: contractActor, Locale: "uk", Title: "Concurrent claimant", Body: json.RawMessage("[]"), Values: values})
		if err != nil {
			t.Fatal(err)
		}
		input := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version},
			HostID: contractHost, Revision: 1, Path: "/uk/concurrent-claim", Visibility: "public"}
		go func() { <-start; _, err := store.Publish(ctx, input); results <- err }()
	}
	close(start)
	first, second := <-results, <-results
	if (first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict)) {
		return
	}
	t.Fatalf("expected one committed route claim and one conflict, got %v and %v", first, second)
}

func testArchiveContract(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	typeID, fields := archiveFixture()
	for i := 1; i < len(fields); i++ {
		fields[i].Filterable = true
	}
	display := uuid.New()
	fields = append(fields, FieldDefinition{ID: display, Key: "caption", Kind: "text"})
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typeID, Namespace: "archive", Key: "offers", Label: "Offers", Fields: fields}); err != nil {
		t.Fatal(err)
	}
	for item := 0; item < 2; item++ {
		var values []FieldValue
		name := "a"
		if item == 1 {
			name = "a "
		}
		values = append(values, FieldValue{ID: uuid.New(), FieldID: fields[3].ID, Ordinal: 2, State: "scalar", Kind: "text", Text: &name})
		for i, year := range []int64{2024, 2010} {
			parent, row := uuid.New(), uuid.New()
			layout := "repeater"
			price := "200.00"
			if i == 1 {
				price = "20.00"
			}
			values = append(values, FieldValue{ID: parent, FieldID: fields[0].ID, RowID: &row, Ordinal: int64(i), State: "container", Kind: "container", Layout: &layout}, FieldValue{ID: uuid.New(), FieldID: fields[1].ID, ParentID: &parent, State: "scalar", Kind: "integer", Integer: &year, Ordinal: 0}, FieldValue{ID: uuid.New(), FieldID: fields[2].ID, ParentID: &parent, State: "scalar", Kind: "decimal", Decimal: &price, Ordinal: 1})
		}
		draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Offer", Body: json.RawMessage(`[]`), Values: values})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Path: "/en/offer-" + draft.ContentID.String(), Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	year := FilterExpr{Op: "gte", FieldID: fields[1].ID, Value: int64(2020)}
	price := FilterExpr{Op: "lt", FieldID: fields[2].ID, Value: "100.00"}
	query := ArchiveQuery{SiteID: contractSite, TypeID: typeID, Locale: "en", Limit: 10, Filter: &FilterExpr{Op: "sameRow", FieldID: fields[0].ID, Children: []FilterExpr{year, price}}}
	items, err := s.ListPublished(ctx, query)
	if err != nil || len(items) != 0 {
		t.Fatal("sameRow matched different rows", err)
	}
	query.Filter = &FilterExpr{Op: "and", Children: []FilterExpr{{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{year}}, {Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{price}}}}
	items, err = s.ListPublished(ctx, query)
	if err != nil || len(items) != 2 {
		t.Fatal("independent any predicates failed", err)
	}
	for text, expected := range map[string]int{"a": 1, "a ": 1, "A": 0, "á": 0} {
		query.Filter = &FilterExpr{Op: "eq", FieldID: fields[3].ID, Value: text}
		items, err = s.ListPublished(ctx, query)
		if err != nil || len(items) != expected {
			t.Fatalf("exact text comparison %q: got %d want %d: %v", text, len(items), expected, err)
		}
	}
	query.Filter = &FilterExpr{Op: "gt", Value: "a", FieldID: fields[3].ID}
	items, err = s.ListPublished(ctx, query)
	if err != nil || len(items) != 1 {
		t.Fatalf("bytewise text range must select only the value with a trailing space: got %d, %v", len(items), err)
	}
	query.Filter = &FilterExpr{Op: "eq", Value: "display", FieldID: display}
	if _, err = s.ListPublished(ctx, query); !errors.Is(err, ErrInvalid) {
		t.Fatalf("filter on display-only field: %v", err)
	}
	query.Filter = nil
	query.Limit = 1
	first, err := s.ListPublished(ctx, query)
	if err != nil || len(first) != 1 {
		t.Fatal("first archive page failed", err)
	}
	query.After = &ArchiveCursor{ContentID: first[0].ContentID, PublishedAt: first[0].PublishedAt}
	second, err := s.ListPublished(ctx, query)
	if err != nil || len(second) != 1 || second[0].ContentID == first[0].ContentID {
		t.Fatal("keyset archive page repeated or omitted item", err)
	}
}

func testRegistration(t *testing.T, ctx context.Context, s, s2 *Store) {
	t.Helper()
	for _, point := range []string{"provision.reserved", "provision.verified", "provision.active"} {
		id := scaleID(t)
		def := TypeDefinition{SiteID: contractSite, TypeID: id, Namespace: "recovery", Key: id.String(), Label: "Recovery"}
		interrupted := errors.New("interrupted registration")
		s.provisionHook = func(at string) error {
			if at == point {
				return interrupted
			}
			return nil
		}
		err := s.ProvisionType(ctx, def)
		s.provisionHook = nil
		if !errors.Is(err, interrupted) {
			t.Fatalf("%s interruption: %v", point, err)
		}
		want := 0
		if point == "provision.active" {
			want = 1
		}
		restoredScaleCount(t, ctx, s2, "SELECT COUNT(*) FROM content_types WHERE type_id=?", want, s.id(id))
		if err = s2.ProvisionType(ctx, def); err != nil {
			t.Fatalf("retry %s: %v", point, err)
		}
	}
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	def := TypeDefinition{SiteID: contractSite, TypeID: id, Namespace: "race", Key: "same", Label: "Race"}
	results := make(chan error, 2)
	go func() { results <- s.ProvisionType(ctx, def) }()
	go func() { results <- s2.ProvisionType(ctx, def) }()
	for i := 0; i < 2; i++ {
		if err = <-results; err != nil {
			t.Fatalf("racing provisioner: %v", err)
		}
	}
	changed := def
	changed.Label = "Conflicting definition"
	if err = s.ProvisionType(ctx, changed); err == nil {
		t.Fatal("registration accepted a different definition for the same identity")
	}
	create := CreateDraftInput{SiteID: contractSite, TypeID: id, OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Catalog integrity", Body: json.RawMessage("[]")}
	draft, err := s.CreateDraft(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	create.ContentID = draft.ContentID
	if _, err := s.CreateDraft(ctx, create); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate identity must conflict: %v", err)
	}
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Path: "/en/catalog-integrity", Visibility: "public"}
	if _, err = s.Publish(ctx, publish); err != nil {
		t.Fatal(err)
	}
	// A registry entry can be unavailable after a legacy upgrade. Public reads
	// still have to honor that gate even with the revision and route present.
	if _, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='failed' WHERE type_id=?"), s.id(id)); err != nil {
		t.Fatal(err)
	}
	publish.ExpectedVersion++
	if _, err = s.Publish(ctx, publish); !errors.Is(err, ErrNotFound) {
		t.Fatalf("publication of failed type returned %v", err)
	}
	if _, _, err = s.ResolvePublic(ctx, contractSite, contractHost, publish.Path); !errors.Is(err, ErrNotFound) {
		t.Fatalf("route of failed type returned %v", err)
	}
	if items, err := s.ListPublished(ctx, ArchiveQuery{SiteID: contractSite, TypeID: id, Locale: "en"}); err != nil || len(items) != 0 {
		t.Fatalf("archive of failed type returned %d items: %v", len(items), err)
	}
}

func TestStorageRestored(t *testing.T) {
	ctx, s, _, _ := contractStore(t, true)
	assertTypeEvolutionRestored(t, ctx, s)
	pub, redirect, err := s.ResolvePublic(ctx, contractSite, contractHost, "/en/restore-marker")
	if err != nil || redirect || pub.Revision != 1 || pub.Title != "Original public title" {
		t.Fatal("restored publication mismatch", err)
	}
	public, err := s.SearchPublished(ctx, ArchiveQuery{SiteID: contractSite, HostID: contractHost, TypeID: contractType, Locale: "en"}, "original public title")
	if err != nil || len(public) != 1 || public[0].ContentID != contractContent || public[0].Revision != pub.Revision ||
		public[0].Generation != pub.Generation || public[0].Path != pub.Path {
		t.Fatalf("restored search lost its public selection: %+v, %v", public, err)
	}
	scope := EditorialScope{SiteID: contractSite, ContentID: contractContent, Locale: "en"}
	editorial, err := s.SearchEditorial(ctx, scope, uuid.Nil, 1, "new draft title")
	if err != nil || len(editorial) != 1 || editorial[0].ContentID != contractContent {
		t.Fatalf("restored search lost its newer draft: %+v, %v", editorial, err)
	}
	links, err := s.PublicNavigation(ctx, contractSite, contractHost, "en", "restore-menu")
	if err != nil || len(links) != 1 || !links[0].Group || links[0].Label != "Resources" || links[0].URL != "" || len(links[0].Children) != 1 {
		t.Fatalf("restored navigation lost its group: %+v %v", links, err)
	}
	link := links[0].Children[0]
	if link.Label != "Recovered article" || link.URL != pub.Path || !link.NewTab || link.Rel != "bookmark" ||
		link.LinkRel() != "bookmark noopener" || link.Title != "Open recovered article" {
		t.Fatalf("restored navigation lost its article target or link attributes: %+v", link)
	}
	for revision := int64(1); revision <= 2; revision++ {
		snap, err := s.GetRevision(ctx, contractContent, contractType, revision)
		if err != nil || len(snap.Values) != 1000 {
			t.Fatalf("restored revision %d mismatch: %v", revision, err)
		}
	}
	var events, audits int64
	for _, check := range []struct {
		query string
		dest  *int64
	}{{"SELECT COUNT(*) FROM outbox WHERE content_id=?", &events}, {"SELECT COUNT(*) FROM audit_entries WHERE content_id=?", &audits}} {
		if err = s.db.QueryRowContext(ctx, s.bind(check.query), s.id(contractContent)).Scan(check.dest); err != nil {
			t.Fatal(err)
		}
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values WHERE content_id=? AND revision=1 AND publication_generation=?", 1000, s.id(contractContent), pub.Generation)
	if events != 5 || audits != 5 {
		t.Fatalf("restored audit/outbox mismatch: events=%d audits=%d", events, audits)
	}
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT event_id,created_at,payload FROM outbox WHERE content_id=? ORDER BY publication_generation"), s.id(contractContent))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	states := []string{"public", "public", "private", "unpublished", "public"}
	for i, state := range states {
		var id uuid.UUID
		var when time.Time
		var data []byte
		var event struct {
			EventID                               uuid.UUID `json:"event_id"`
			Generation                            int64     `json:"publication_generation"`
			Time                                  time.Time `json:"occurred_at"`
			Type, Name, Locale, Visibility, State string
		}
		if !rows.Next() {
			t.Fatalf("missing restored event %d: %v", i+1, rows.Err())
		}
		if err := rows.Scan(&id, &when, &data); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		if event.EventID != id || event.Generation != int64(i+1) || !event.Time.Equal(when) || event.Type != "article" || event.Locale != "en" {
			t.Fatalf("restored event identity or time mismatch at generation %d", i+1)
		}
		if state == "unpublished" {
			if event.Name != "content.unpublished" || event.State != state {
				t.Fatalf("missing withdrawal state at generation %d", i+1)
			}
		} else if event.Name != "content.published" || event.Visibility != state {
			t.Fatalf("missing publication visibility at generation %d", i+1)
		}
	}
}
