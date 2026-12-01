package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"pressprout/internal/storage"
)

// TestPreviousReleaseUpgradeContract runs the normal CLIs in one untouched
// disposable database. Verification never calls the current demo command.
func TestPreviousReleaseUpgradeContract(t *testing.T) {
	previous := os.Getenv("PRESSPROUT_TEST_PREVIOUS_RELEASE_CLI")
	if previous == "" {
		t.Skip("no explicit local prior binary")
	}
	ctx := t.Context()
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	dbName := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(dbName) {
		t.Fatal("prior binary may only run against a fresh disposable fixture")
	}
	driver := "mysql"
	queryDSN := dsn
	if engine == storage.PostgreSQL {
		config, err := pgx.ParseConfig(dsn)
		if err != nil || config.Host != "127.0.0.1" || config.Port != 5432 || config.Database != dbName || len(config.Fallbacks) != 0 {
			t.Fatal("invalid isolated PostgreSQL fixture DSN")
		}
		driver = "pgx"
	} else {
		config, err := mysql.ParseDSN(dsn)
		if (engine != storage.MySQL && engine != storage.MariaDB) || err != nil ||
			config.Net != "tcp" || config.Addr != net.JoinHostPort("127.0.0.1", "3306") || config.DBName != dbName {
			t.Fatal("invalid isolated MySQL-family fixture DSN")
		}
		config.ParseTime = true
		config.Loc = time.UTC
		queryDSN = config.FormatDSN()
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	current := os.Getenv("PRESSPROUT_TEST_CURRENT_RELEASE_CLI")
	priorSHA, currentSHA := fixtureBinarySHA256(t, previous), fixtureBinarySHA256(t, current)
	if priorSHA == currentSHA || priorSHA != os.Getenv("PRESSPROUT_TEST_PREVIOUS_RELEASE_SHA256") {
		t.Fatal("the retained prior binary must match the explicit input and differ from the current build")
	}
	if expected := os.Getenv("PRESSPROUT_TEST_CURRENT_RELEASE_SHA256"); expected != "" && expected != currentSHA {
		t.Fatal("the candidate inside the fixture differs from the supplied release executable")
	}
	db, err := sql.Open(driver, queryDSN)
	must(err)
	defer db.Close()
	tables := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
	if engine == storage.PostgreSQL {
		tables = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
	}
	var count int
	must(db.QueryRowContext(ctx, tables).Scan(&count))
	if count != 0 {
		t.Fatal("prior-release fixture database is not empty")
	}
	state := func() int64 {
		t.Helper()
		var version int64
		var dirty bool
		must(db.QueryRowContext(ctx, "SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty))
		if dirty || version < 1 {
			t.Fatal("expected a clean schema journal")
		}
		return version
	}
	work := t.TempDir()
	credential := filepath.Join(work, "private.dsn")
	must(os.WriteFile(credential, []byte(dsn), 0600))
	execute := func(binary string, args ...string) ([]byte, error) {
		parameters := append([]string{"--engine", string(engine), "--dsn-file", credential}, args...)
		var output bytes.Buffer
		command, err := startUpgradeCLI(ctx, binary, parameters, &output)
		if err == nil {
			err = command.Wait()
		}
		return output.Bytes(), err
	}
	run := func(binary string, args ...string) []byte {
		t.Helper()
		output, err := execute(binary, args...)
		if err != nil {
			t.Fatalf("%s %s failed: %v: %s", filepath.Base(binary), args[0], err, strings.ReplaceAll(string(output), dsn, "[redacted]"))
		}
		return output
	}
	run(previous, "migrate")
	run(previous, "check")
	from := state()
	sameSchema := os.Getenv("PRESSPROUT_TEST_SAME_SCHEMA_RELEASE") == "1"
	legacyImageDescriptionUpgrade := from == 155 && !sameSchema
	var checkLegacyRecovery func(*testing.T, string, storage.Engine, string, uuid.UUID, *storage.Store)
	if !sameSchema && from >= 150 && from < previousReleaseRecoverySchema {
		checkLegacyRecovery = seedPreviousReleaseRecovery(t, previous, work, run)
	}
	run(previous, "demo", "--locale", "en")
	run(previous, "demo", "--locale", "uk")
	en, uk := uuid.MustParse("019ac000-0000-7000-8000-000000000005"), uuid.MustParse("019ac000-0000-7000-8000-000000000006")
	var checkLegacyGrant func(*storage.Store, int64)
	var editorSession, readingSession, fieldAdminSession, searchAdminSession string
	if from >= 150 {
		var token *string
		if (sameSchema && from >= 153) || legacyImageDescriptionUpgrade {
			token = &editorSession
		} else if from == 177 && !sameSchema {
			token = &fieldAdminSession
		} else if (from == 178 || from == 179 || from == 181) && !sameSchema {
			token = &searchAdminSession
		} else if (from == 163 || from == 164 || from == 167 || from == 173 || from == 174 || from == 176) && !sameSchema {
			token = &readingSession
		}
		checkLegacyGrant = seedPreviousReleaseGrant(t, engine, dsn, credential, previous, run, uk, from, token)
	}
	actor := uuid.MustParse("019ac000-0000-7000-8000-000000000003")
	host := uuid.MustParse("019ac000-0000-7000-8000-000000000004")
	var checkReadingUpgrade func(string)
	if from == 163 && !sameSchema {
		checkReadingUpgrade = seedPreviousReleaseReading(t, previous, engine, credential, actor, host, readingSession, run)
	} else if (from == 164 || from == 167) && !sameSchema {
		checkReadingUpgrade = seedPreviousReleasePostsPage(t, db, previous, engine, credential, actor, host, uk, readingSession, from, run)
	} else if from == 168 && !sameSchema {
		checkReadingUpgrade = seedPreviousReleaseFeedCutover(t, previous, engine, credential, actor, host, run, nil)
	} else if from == 173 && !sameSchema {
		checkReadingUpgrade = seedPreviousReleaseFeedCutover(t, previous, engine, credential, actor, host, run,
			&previousReleaseExcerptUpgrade{session: readingSession, execute: execute})
	}
	var checkPendingRecovery func(*testing.T, string, *storage.Store)
	if !sameSchema && from == previousReleaseRecoverySchema {
		checkPendingRecovery = seedPreviousReleasePendingRecovery(t, previous, work, engine, dsn, credential, host, db, run)
	}
	const newerTitle = "Unpublished rehearsal draft"
	body := json.RawMessage(`[{"type":"paragraph","text":"Edited with the prior CLI."}]`)
	write := func(name string, value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		must(err)
		path := filepath.Join(work, name)
		must(os.WriteFile(path, raw, 0600))
		return path
	}
	const englishDraftRevision = 10
	var checkRetainedACFBody func(string)
	var checkStickyPosts func(string)
	if !sameSchema && from == 185 {
		checkStickyPosts = seedPreviousReleaseSticky(t, previous, actor, host, engine, credential, run, write)
	}
	if sameSchema && from == 185 {
		checkRetainedACFBody = seedPreviousReleaseACFBody(t, previous, actor, host, engine, credential, editorSession, run, write)
	}
	var checkContribution func(string)
	if from == 174 && !sameSchema {
		checkContribution = seedPreviousReleaseContribution(t, previous, engine, credential, host, readingSession, run, write)
	}
	var checkFlexiblePreview func(string)
	if from == 176 && !sameSchema {
		checkFlexiblePreview = seedPreviousReleaseFlexiblePreview(t, previous, engine, credential, host, actor, readingSession, run, write)
	}
	var checkFieldPolicies func(string)
	if from == 177 && !sameSchema {
		checkFieldPolicies = seedPreviousReleaseFieldPolicies(t, previous, engine, dsn, credential, host, actor, uk, fieldAdminSession, run, write)
	}
	var checkExcerptSearch func(string)
	if from == 178 && !sameSchema {
		checkExcerptSearch = seedPreviousReleaseExcerptSearch(t, previous, engine, credential, host, actor, searchAdminSession, run, write)
	}
	var checkImportedFocus func(string)
	if from == 179 && !sameSchema {
		checkImportedFocus = seedPreviousReleaseImportedFocus(t, previous, engine, credential, host, actor, searchAdminSession, execute, write)
	}
	var checkDownloadTerms func(string)
	if from == 181 && !sameSchema {
		checkDownloadTerms = seedPreviousReleaseDownloadTerms(t, previous, engine, credential, host, searchAdminSession, run)
	}
	for revision := int64(2); revision <= englishDraftRevision; revision++ {
		run(previous, "content", "save", "--file", write("draft.json", storage.SaveDraftInput{ContentID: en, TypeID: demoType.TypeID, EditorID: actor,
			ExpectedVersion: revision, Title: newerTitle, Slug: "field-guide-working", Body: body}))
	}
	refType := uuid.MustParse("019ac000-0000-7000-8000-00000000000a")
	refContent := uuid.MustParse("019ac000-0000-7000-8000-00000000000b")
	refField := uuid.MustParse("019ac000-0000-7000-8000-00000000000c")
	refValue := uuid.MustParse("019ac000-0000-7000-8000-00000000000d")
	refDefinition := storage.TypeDefinition{SiteID: demoType.SiteID, TypeID: refType,
		Namespace: "rehearsal", Key: "article", Label: "Reference rehearsal", Fields: []storage.FieldDefinition{{
			ID: refField, Key: "related", Kind: "reference", ReferenceEditor: "article",
		}}}
	refBody := json.RawMessage(`[]`)
	expectedLocation, expectedField := "fields/"+refValue.String(), "related"
	typeArgs := []string{"migrate", "--type-file", write("type.json", refDefinition)}
	if raw, err := execute(previous, typeArgs...); err != nil {
		if !bytes.Contains(raw, []byte(`unknown field "reference_editor"`)) {
			t.Fatalf("prior CLI could not register the reference fixture: %v", err)
		}
		// Schema 74 can retain untyped UUID values and opaque blocks. The
		// current registry can resolve the retained resource-summary block.
		refDefinition.Fields[0].ReferenceEditor = ""
		typeArgs[2] = write("type.json", refDefinition)
		run(previous, typeArgs...)
		block := uuid.MustParse("019ac000-0000-7000-8000-00000000000e")
		encoded, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
			"id": block, "type": "library.resource-summary", "version": 1, "attrs": map[string]any{"content_id": en},
		}}})
		must(err)
		refBody = encoded
		expectedLocation, expectedField = "blocks/"+block.String(), ""
		t.Log("prior CLI rejected native article picker registration; saved an untyped reference and a retained Resource Tools block")
	}
	run(previous, "content", "create", "--file", write("reference.json", storage.CreateDraftInput{SiteID: demoType.SiteID, TypeID: refType,
		ContentID: refContent, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Historical article reference", Slug: "historical-reference",
		Body: refBody, Values: []storage.FieldValue{{FieldID: refField, ID: refValue, State: "scalar", Kind: "reference", Reference: &en}}}))
	type historical struct {
		id          uuid.UUID
		revision    int64
		title, slug string
		body        []byte
	}
	history := make([]historical, 0, englishDraftRevision+1)
	for revision := int64(1); revision <= englishDraftRevision; revision++ {
		history = append(history, historical{id: en, revision: revision})
	}
	history = append(history, historical{id: uk, revision: 1})
	for i := range history {
		point := &history[i]
		query, idArg := "SELECT title, slug, body FROM article_revisions WHERE content_id=? AND revision=?", any(point.id[:])
		if engine == storage.PostgreSQL {
			query, idArg = "SELECT title, slug, body FROM article_revisions WHERE content_id=$1 AND revision=$2", point.id.String()
		}
		must(db.QueryRowContext(ctx, query, idArg, point.revision).Scan(&point.title, &point.slug, &point.body))
	}
	var seoDraft uuid.UUID
	if editorSession != "" {
		seoDraft = uuid.MustParse("019ac000-0000-7000-8000-00000000000f")
		run(previous, "content", "create", "--file", write("seo.json", storage.CreateDraftInput{
			SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: seoDraft, Locale: "en",
			Title: "Native SEO rehearsal article", Slug: "release-seo", OwnerID: actor, EditorID: actor,
			Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"title":"Original release SEO"}}`),
		}))
		run(previous, "content", "publish", "--file", write("seo-publication.json", storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: seoDraft, ActorID: actor, ExpectedVersion: 1},
			HostID:            host, Revision: 1, Path: "/en/release-seo", Visibility: "public",
		}))
	}
	var classic previousReleaseClassic
	if (sameSchema && from >= 155) || legacyImageDescriptionUpgrade {
		classic = seedPreviousReleaseClassic(t, previous, engine, credential, editorSession, actor, host, legacyImageDescriptionUpgrade, run, write)
	}
	if history[1].title != newerTitle || history[0].title == history[1].title {
		t.Fatal("prior binary did not save a distinct second revision")
	}
	var privateArticle uuid.UUID
	const privatePath = "/en/legacy-private-edition"
	if from == 154 && !sameSchema {
		privateArticle = uuid.MustParse("019ac000-0000-7000-8000-000000000010")
		run(previous, "content", "create", "--file", write("private-edition.json", storage.CreateDraftInput{
			SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: privateArticle, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Legacy private edition", Slug: "legacy-private-edition", Body: json.RawMessage(`[]`),
		}))
		run(previous, "content", "publish", "--file", write("private-publication.json", storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: privateArticle, ActorID: actor, ExpectedVersion: 1},
			HostID:            host, Revision: 1, Path: privatePath, Visibility: "private",
		}))
	}
	var rejectLegacyInit func()
	if from == 162 && !sameSchema {
		passwordFile := filepath.Join(work, "first-site.password")
		must(os.WriteFile(passwordFile, []byte(uuid.NewString()), 0600))
		rejectLegacyInit = func() {
			t.Helper()
			before := state()
			if output, err := execute(current, "site", "init", "--username", "upgrade-operator", "--password-file", passwordFile); err == nil ||
				!bytes.Contains(output, []byte(storage.ErrSiteInstallOccupied.Error())) {
				t.Fatal("candidate did not reject first-site initialization on the populated legacy database")
			}
			if output, err := execute(current, "site", "show"); err == nil ||
				!bytes.Contains(output, []byte("no first-site installation receipt found")) {
				t.Fatal("candidate reported a first-site receipt for the legacy database")
			}
			if state() != before {
				t.Fatal("refused initialization migrated the legacy database")
			}
		}
		rejectLegacyInit()
	}
	// Retained releases may publish the default locale at / or below its tag.
	// Capture their actual routes before migration rather than imposing today's
	// demo convention on an older installation.
	priorPaths := make(map[uuid.UUID]string, 2)
	for _, id := range []uuid.UUID{en, uk} {
		query := "SELECT canonical_path FROM published_items WHERE site_id=? AND host_id=? AND content_id=?"
		args := []any{demoType.SiteID[:], host[:], id[:]}
		if engine == storage.PostgreSQL {
			query = "SELECT canonical_path FROM published_items WHERE site_id=$1 AND host_id=$2 AND content_id=$3"
			args = []any{demoType.SiteID.String(), host.String(), id.String()}
		}
		var route string
		must(db.QueryRowContext(ctx, query, args...).Scan(&route))
		if route == "" || !strings.HasPrefix(route, "/") {
			t.Fatal("retained demo publication has no absolute route")
		}
		priorPaths[id] = route
	}
	run(current, "migrate")
	run(current, "check")
	to := state()
	if sameSchema && to != from {
		t.Fatalf("expected the same clean schema version, got %d to %d", from, to)
	}
	if !sameSchema && to <= from {
		t.Fatalf("expected a real schema upgrade, got %d to %d", from, to)
	}
	run(current, "migrate")
	run(current, "check")
	if state() != to {
		t.Fatal("migration retry changed the clean version")
	}
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	if rejectLegacyInit != nil {
		rejectLegacyInit()
		must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_installation WHERE site_id IS NOT NULL").Scan(&count))
		if count != 0 {
			t.Fatal("migrating a legacy site created a first-site receipt")
		}
		must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_users WHERE username='upgrade-operator'").Scan(&count))
		if count != 0 {
			t.Fatal("refused initialization created an operator account")
		}
		t.Log("populated legacy installation rejected first-site initialization before and after migration")
	}
	if from < previousReleaseRecoverySchema && to >= previousReleaseRecoverySchema {
		must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_user_recovery").Scan(&count))
		if count != 0 {
			t.Fatal("migration unexpectedly enrolled recovery contacts for existing accounts")
		}
	}
	if checkLegacyGrant != nil {
		checkLegacyGrant(store, to)
	}
	if checkReadingUpgrade != nil {
		checkReadingUpgrade(current)
	}
	if checkContribution != nil {
		checkContribution(current)
	}
	if checkFlexiblePreview != nil {
		checkFlexiblePreview(current)
	}
	if checkFieldPolicies != nil {
		checkFieldPolicies(current)
	}
	if checkExcerptSearch != nil {
		checkExcerptSearch(current)
	}
	if checkImportedFocus != nil {
		checkImportedFocus(current)
	}
	if checkDownloadTerms != nil {
		checkDownloadTerms(current)
	}
	if checkRetainedACFBody != nil {
		checkRetainedACFBody(current)
	}
	if checkStickyPosts != nil {
		checkStickyPosts(current)
	}
	if checkPendingRecovery != nil && !t.Run("candidate_preserves_pending_recovery_and_prunes_old_limits", func(t *testing.T) {
		checkPendingRecovery(t, current, store)
	}) {
		t.FailNow()
	}
	if privateArticle != uuid.Nil {
		status, err := store.ContentStatus(ctx, demoType.SiteID, privateArticle)
		must(err)
		active, err := store.ArticlePasswordStatus(ctx, demoType.SiteID, privateArticle)
		must(err)
		if active || status.Visibility == nil || *status.Visibility != "private" || status.Path == nil || *status.Path != privatePath ||
			status.PublishedRevision == nil || *status.PublishedRevision != 1 || status.Version != 2 || status.DraftRevision != 1 {
			t.Fatal("upgrading changed a legacy private edition or created a reader password")
		}
		if _, err := store.ArticlePasswordPolicy(ctx, demoType.SiteID, host, privatePath); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("legacy private edition gained a reader gate: %v", err)
		}
		h := passwordFixtureHandler(t, ctx, store, demoType.SiteID, host, t.TempDir())
		readerRequest(t, h, http.MethodGet, privatePath, "", "", "", nil, http.StatusNotFound)
	}
	if from < 152 && to >= 152 {
		for _, locale := range []string{"uk", "en"} {
			guide, err := store.EditorialWritingGuide(ctx, demoType.SiteID, locale)
			if err != nil || guide != (storage.EditorialWritingGuide{Locale: locale}) {
				t.Fatalf("upgraded site did not start with an empty writing guide for %s: %v", locale, err)
			}
		}
	}
	for _, point := range history {
		actual, err := store.GetRevision(ctx, point.id, demoType.TypeID, point.revision)
		must(err)
		var before, after bytes.Buffer
		must(json.Compact(&before, point.body))
		must(json.Compact(&after, actual.Body))
		if point.title != actual.Title || point.slug != actual.Slug || !bytes.Equal(before.Bytes(), after.Bytes()) {
			t.Fatalf("historical revision %d changed", point.revision)
		}
	}
	for _, expected := range []struct {
		id, sibling                            uuid.UUID
		path, locale, siblingLocale, liveTitle string
		draftRevision, version                 int64
	}{
		{en, uk, priorPaths[en], "en", "uk", history[0].title, englishDraftRevision, englishDraftRevision + 1},
		{uk, en, priorPaths[uk], "uk", "en", history[len(history)-1].title, 1, 2},
	} {
		status, err := store.ContentStatus(ctx, demoType.SiteID, expected.id)
		must(err)
		public, redirect, err := store.ResolvePublic(ctx, demoType.SiteID, host, expected.path)
		must(err)
		if status.Locale != expected.locale || status.DraftRevision != expected.draftRevision || status.Version != expected.version ||
			status.PublishedRevision == nil || *status.PublishedRevision != 1 || status.Path == nil || *status.Path != expected.path ||
			redirect || public.Path != expected.path || public.ContentID != expected.id || public.Revision != 1 || public.Title != expected.liveTitle {
			t.Fatalf("%s draft and public selection did not survive independently", expected.locale)
		}
		peers, err := store.EditorialTranslations(ctx, storage.EditorialScope{SiteID: demoType.SiteID}, expected.id, uuid.Nil, 10)
		must(err)
		if len(peers) != 1 || peers[0].ContentID != expected.sibling || peers[0].Locale != expected.siblingLocale {
			t.Fatalf("%s translation link did not survive", expected.locale)
		}
	}
	referenceQuery := storage.ReferenceUsageQuery{Scope: storage.EditorialScope{SiteID: demoType.SiteID}, Kind: "article", Stage: "draft", TargetID: en, Limit: 10}
	reference, err := store.GetRevision(ctx, refContent, refType, 1)
	must(err)
	if len(reference.Values) != 1 || reference.Values[0].ID != refValue || reference.Values[0].FieldID != refField ||
		reference.Values[0].Reference == nil || *reference.Values[0].Reference != en {
		t.Fatal("historical reference field and value identity did not survive")
	}
	_, err = store.ReferenceUsage(ctx, referenceQuery)
	if from >= 129 && err == nil {
		t.Log("the supplied version already indexed reference usage and this fixture needs no post-upgrade rebuild")
	} else {
		if !errors.Is(err, storage.ErrReferenceUsageRebuilding) {
			t.Fatalf("migrate did not queue a pending reference usage rebuild: %v", err)
		}
		cliArgs := []string{"content", "reindex-usage", "--site-id", demoType.SiteID.String()}
		for _, invalid := range []string{"0", "-1"} {
			raw, err := execute(current, append(slices.Clone(cliArgs), "--max-batches", invalid)...)
			if err == nil || !bytes.Contains(raw, []byte("requires a positive --max-batches")) {
				t.Fatalf("reindex accepted non-positive batch limit %s", invalid)
			}
		}
		type progress struct {
			Ready     bool `json:"ready"`
			Revisions int  `json:"revisions_processed"`
		}
		reindex := func(extra ...string) progress {
			t.Helper()
			var result progress
			must(json.Unmarshal(run(current, append(slices.Clone(cliArgs), extra...)...), &result))
			return result
		}
		if got := reindex("--max-batches", "1"); got != (progress{false, 8}) {
			t.Fatalf("bounded rebuild did not commit exactly eight revisions: %+v", got)
		}
		readCursor := func() (uuid.NullUUID, int64) {
			t.Helper()
			query, idArg := "SELECT after_content_id,after_revision FROM reference_usage_rebuilds WHERE site_id=?", any(demoType.SiteID[:])
			if engine == storage.PostgreSQL {
				query, idArg = "SELECT after_content_id,after_revision FROM reference_usage_rebuilds WHERE site_id=$1", demoType.SiteID.String()
			}
			var item uuid.NullUUID
			var revision int64
			must(db.QueryRowContext(ctx, query, idArg).Scan(&item, &revision))
			return item, revision
		}
		if item, revision := readCursor(); !item.Valid || item.UUID != en || revision != 8 {
			t.Fatal("the bounded run did not persist the expected item and revision cursor")
		}
		_, err = store.ReferenceUsage(ctx, referenceQuery)
		if !errors.Is(err, storage.ErrReferenceUsageRebuilding) {
			t.Fatalf("lookup became available before the rebuild completed: %v", err)
		}
		if engine == storage.PostgreSQL {
			terminateBlockedReferenceReindex(t, db, current, string(engine), credential, demoType.SiteID, cliArgs)
			if item, revision := readCursor(); !item.Valid || item.UUID != en || revision != 8 {
				t.Fatal("terminating the blocked process changed the committed cursor")
			}
		}
		if got := reindex(); got != (progress{true, len(history) + 1 - 8}) {
			t.Fatalf("new CLI process did not resume from the persisted cursor: %+v", got)
		}
		if got := reindex("--max-batches", "1"); got != (progress{true, 0}) {
			t.Fatalf("finished rebuild did work again: %+v", got)
		}
		uses, err := store.ReferenceUsage(ctx, referenceQuery)
		must(err)
		if len(uses) != 1 || uses[0].ContentID != refContent || uses[0].Revision != 1 ||
			uses[0].Location != expectedLocation || uses[0].FieldKey != expectedField {
			t.Fatalf("historical reference did not retain its original occurrence identity: %+v", uses)
		}
		t.Logf("reference usage: bounded 8 ready=false, resumed %d ready=true, retry 0, historical article occurrence recovered", len(history)+1-8)
	}
	if classic.article != uuid.Nil && !t.Run("candidate_reviews_prior_classic_source", func(t *testing.T) {
		classic.rehearse(t, current, engine, credential, editorSession, store, legacyImageDescriptionUpgrade, run, write)
	}) {
		t.FailNow()
	}
	if seoDraft != uuid.Nil {
		rehearsePreviousReleaseSEO(t, current, engine, credential, host, seoDraft, editorSession, store)
	}
	if checkLegacyRecovery != nil && to >= previousReleaseRecoverySchema && !t.Run("candidate_enrolls_prior_account_recovery", func(t *testing.T) {
		checkLegacyRecovery(t, current, engine, credential, host, store)
	}) {
		t.FailNow()
	}
	t.Logf("prior local CLI SHA-256 %s; current CLI SHA-256 %s; clean schema %d -> %d; migration retry and readonly bilingual revision, publication and translation checks passed", priorSHA, currentSHA, from, to)
}

func fixtureBinarySHA256(t *testing.T, path string) string {
	t.Helper()
	input, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, input); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// Either supplied executable may need glibc on the Alpine fixture. A missing
// interpreter fails during Start, before any database operation can execute.
func startUpgradeCLI(ctx context.Context, binary string, args []string, output io.Writer) (*exec.Cmd, error) {
	command := exec.CommandContext(ctx, binary, args...)
	command.Stdout, command.Stderr = output, output
	err := command.Start()
	if loader := os.Getenv("PRESSPROUT_TEST_PREVIOUS_RELEASE_LOADER"); loader != "" && errors.Is(err, os.ErrNotExist) {
		parameters := append([]string{"--library-path", filepath.Dir(loader), binary}, args...)
		command = exec.CommandContext(ctx, loader, parameters...)
		command.Stdout, command.Stderr = output, output
		err = command.Start()
	}
	return command, err
}

func terminateBlockedReferenceReindex(t *testing.T, db *sql.DB, binary, engine, credential string, site uuid.UUID, args []string) {
	t.Helper()
	ctx := t.Context()
	lock, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	var blocker, revision int
	if err := lock.QueryRowContext(ctx, "SELECT pg_backend_pid(),after_revision FROM reference_usage_rebuilds WHERE site_id=$1 FOR UPDATE", site.String()).Scan(&blocker, &revision); err != nil {
		t.Fatal(err)
	}
	command, err := startUpgradeCLI(ctx, binary, append([]string{"--engine", engine, "--dsn-file", credential}, args...), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%reference_usage_rebuilds%FOR UPDATE%')`, blocker).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fresh CLI did not reach the held database row lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := command.Wait(); !errors.As(err, &exit) {
		t.Fatalf("expected the blocked CLI to terminate: %v", err)
	}
	t.Log("terminated the separate reindex CLI while PostgreSQL proved it was blocked on the committed cursor")
}
