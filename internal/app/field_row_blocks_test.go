package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func fieldRowArticleBody(field, row uuid.UUID) []byte {
	block := uuid.NewString()
	return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"field_row_blocks":[%q],"blocks":[
		{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"Before the field row."}},
		{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}},
		{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"After the field row."}}]}`,
		block, uuid.NewString(), block, field.String(), row.String(), uuid.NewString())
}

func TestFieldRowBlockContract(t *testing.T) {
	engine, dsn, database := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("field row article contract requires a disposable database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer store.Close()
	version, err := store.ServerVersion(ctx)
	check(err)
	t.Logf("connected to %s %s", engine, version)
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	const public, desk, private = "https://field-row.example.test", "https://field-row-desk.example.test", "https://field-row-preview.example.test"
	const route = "/en/field-row"
	config := siteConfig{public: public, admin: desk, preview: private, themesDir: filepath.Join(t.TempDir(), "themes")}
	handler, err := siteHandler(ctx, site, host, store, config)
	check(err)
	repository, err := themes.Open(config.themesDir)
	check(err)
	publicOrigin, err := httpserver.ParseOrigin(public)
	check(err)
	deskOrigin, err := httpserver.ParseOrigin(desk)
	check(err)
	privateOrigin, err := httpserver.ParseOrigin(private)
	check(err)
	previews, err := preview.New(site, host, privateOrigin, deskOrigin, publicOrigin, store, repository, "", nil)
	check(err)
	identity := access.New(store)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "field-row-admin", password, access.Admin, "", true)
	check(err)
	adminSession, err := identity.SignIn(ctx, site, "field-row-admin", password)
	check(err)
	get := func(address, validator string, status int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		request.Header.Set("If-None-Match", validator)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("field row HTTP %d from %s, want %d", response.Code, request.Host, status)
		}
		return response
	}
	assert := func(html string, ordered, forbidden []string) {
		t.Helper()
		for _, value := range forbidden {
			if strings.Contains(html, value) {
				t.Fatalf("rendered unavailable or unescaped field row content %q", value)
			}
		}
		for _, value := range ordered {
			at := strings.Index(html, value)
			if at == -1 {
				t.Fatalf("missing ordered field row content %q", value)
			}
			html = html[at+len(value):]
		}
	}
	flex := storage.FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	card := storage.FieldDefinition{ID: uuid.New(), ParentID: flex.ID, Key: "feature_card", Label: "Feature card", Kind: "container", Layout: "layout", Public: true}
	first := storage.FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "z_copy", Kind: "text", Public: true}
	second := storage.FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "a_ending", Kind: "text", Public: true}
	secret := storage.FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "secret", Kind: "text"}
	restricted := storage.FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "staff_note", Kind: "text", Public: true}
	definition := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "field-row", Label: "Field row",
		Fields: []storage.FieldDefinition{flex, card, first, second, secret, restricted}}
	check(store.ProvisionType(ctx, definition))
	occurrence := func(field storage.FieldDefinition, parent *uuid.UUID, ordinal int64) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: field.ID, ParentID: parent, RowID: new(uuid.New()),
			Ordinal: ordinal, State: "container", Kind: "container", Layout: &field.Layout}
	}
	value := func(field storage.FieldDefinition, parent uuid.UUID, text string, ordinal int64) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: field.ID, ParentID: &parent, Ordinal: ordinal,
			State: "scalar", Kind: "text", Text: &text}
	}
	selected, adjacent := occurrence(flex, nil, 0), occurrence(flex, nil, 1)
	selectedCard, adjacentCard := occurrence(card, &selected.ID, 0), occurrence(card, &adjacent.ID, 0)
	neighbor := []storage.FieldValue{adjacent, adjacentCard, value(first, adjacentCard.ID, "Adjacent unplaced row", 0)}
	values := append([]storage.FieldValue{selected, selectedCard,
		value(first, selectedCard.ID, "Selected <script> & card", 0),
		value(second, selectedCard.ID, "Selected ending.", 1),
		value(secret, selectedCard.ID, "Never public secret", 2),
		value(restricted, selectedCard.ID, "Staff preview note", 3)}, neighbor...)
	body := fieldRowArticleBody(flex.ID, *selected.RowID)
	create := func(slug string, values []storage.FieldValue) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: "Field row article", Slug: slug, Body: body, Values: values})
		check(err)
		return draft
	}
	draft := create("field-row", values)
	unrelated := create("other-field-row", neighbor)
	translatorPassword := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "field-row-translator", translatorPassword, access.Translator, "en", false)
	check(err)
	translatorSession, err := identity.SignIn(ctx, site, "field-row-translator", translatorPassword)
	check(err)
	privatePage := func(snapshot storage.Snapshot, session string) string {
		t.Helper()
		link, err := previews.Issue(ctx, session, preview.Request{ContentID: snapshot.ContentID, Revision: snapshot.Revision})
		check(err)
		response := get(link.URL, "", http.StatusOK)
		if response.Header().Get("ETag") != "" || !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("field row draft preview is cacheable")
		}
		return response.Body.String()
	}
	ordered := []string{"Before the field row.", "Selected &lt;script&gt; &amp; card", "Selected ending.", "After the field row."}
	forbidden := []string{"Never public secret", "Adjacent unplaced row", "<script> & card"}
	assert(privatePage(draft, adminSession.Token), append(append([]string{}, ordered[:3]...), "Staff preview note", ordered[3]), forbidden)
	assert(privatePage(draft, translatorSession.Token), append(append([]string{}, ordered[:3]...), "Staff preview note", ordered[3]), forbidden)
	assert(privatePage(unrelated, adminSession.Token), []string{ordered[0], ordered[3]}, []string{"Selected ", "Adjacent unplaced row"})
	publish := func(snapshot storage.Snapshot) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: snapshot.ContentID, ActorID: admin, ExpectedVersion: snapshot.Version},
			Revision: snapshot.Revision, HostID: host, Path: route, Visibility: "public"})
		check(err)
	}
	publish(draft)
	warmed := get(public+route, "", http.StatusOK)
	assert(warmed.Body.String(), ordered, forbidden)
	if strings.Count(warmed.Body.String(), ordered[1]) != 1 {
		t.Fatal("default article renders the field row twice")
	}
	validator := warmed.Header().Get("ETag")
	if validator == "" {
		t.Fatal("public field row page is missing its render validator")
	}
	get(public+route, validator, http.StatusNotModified)

	sourceTheme := filepath.Join(t.TempDir(), "source")
	for _, directory := range []string{"templates", "partials"} {
		check(os.MkdirAll(filepath.Join(sourceTheme, directory), 0o700))
	}
	check(os.WriteFile(filepath.Join(sourceTheme, "theme.json"),
		[]byte(`{"id":"contract.field-row","version":"1.0.0","theme_api":"1.0.0"}`), 0o600))
	check(os.WriteFile(filepath.Join(sourceTheme, "templates", "single.html"),
		[]byte(`<main>{{renderBlocks .Content.Blocks}}</main>`), 0o600))
	check(os.WriteFile(filepath.Join(sourceTheme, "partials", "layout-feature_card.html"),
		[]byte(`<aside class="custom-field-row">{{renderField (index .Fields "z_copy")}}</aside>`), 0o600))
	release, err := repository.Install(sourceTheme)
	check(err)
	_, err = store.SetTheme(ctx, site, 0, &storage.ThemeReference{ID: release.ID, Version: release.Version, Digest: release.Digest})
	check(err)
	custom := get(public+route, validator, http.StatusOK)
	assert(custom.Body.String(), []string{ordered[0], `class="custom-field-row"`, ordered[1], ordered[3]}, forbidden)

	definition.Fields[1].Public = false
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	check(err)
	hidden := get(public+route, custom.Header().Get("ETag"), http.StatusOK)
	assert(hidden.Body.String(), []string{ordered[0], ordered[3]}, []string{"Selected ", "Adjacent unplaced row", "custom-field-row"})
	definition.Fields[1].Public = true
	_, err = store.UpdateTypeSchema(ctx, definition, 2)
	check(err)
	restored := get(public+route, hidden.Header().Get("ETag"), http.StatusOK)
	assert(restored.Body.String(), []string{ordered[1]}, forbidden)

	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	saved, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: admin,
		ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: body, Values: neighbor})
	check(err)
	assert(privatePage(saved, adminSession.Token), []string{ordered[0], ordered[3]}, []string{"Selected ", "Adjacent unplaced row", "custom-field-row"})
	get(public+route, restored.Header().Get("ETag"), http.StatusNotModified)
	publish(saved)
	revised := get(public+route, restored.Header().Get("ETag"), http.StatusOK)
	assert(revised.Body.String(), []string{ordered[0], ordered[3]}, []string{"Selected ", "Adjacent unplaced row", "custom-field-row"})
}
