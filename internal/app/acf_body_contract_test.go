package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

func TestACFBodyReviewContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("ACF body review requires a disposable database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	site, foreign, kind, foreignKind, host := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password, publisherPassword := uuid.NewString(), uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "acf-body-admin", password, access.Admin, "", uuid.Nil, true)
	must(err)
	publisher, err := identity.CreateUser(ctx, site, "acf-body-publisher", publisherPassword, access.Publisher, "", uuid.Nil, false)
	must(err)
	foreignAdmin, err := identity.CreateUser(ctx, foreign, "acf-foreign-admin", uuid.NewString(), access.Admin, "", uuid.Nil, true)
	must(err)
	restrictedField := uuid.New()
	roles, err := storage.NewFieldEditRoles([]string{"publisher"})
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "article", Namespace: "acfbody", Label: "Article",
		Fields: []storage.FieldDefinition{{ID: restrictedField, Key: "restricted", Kind: "text", EditRoles: roles, HideWhenRestricted: true}}}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: foreign, TypeID: foreignKind, Key: "article", Namespace: "acfbody", Label: "Article"}))

	const promoted, unselected, restricted = "promotedprose", "unselectedsecret", "restrictedfixture"
	const headingWord = "reviewedformula"
	const headingSource = `<h5><a href="/guide?kind=water&amp;view=full" target="_blank" rel="me"><em>H</em><sub>2</sub>O</a> and x<sup>3</sup><br>` + headingWord + `</h5>`
	const headingText = "H2O and x3\n" + headingWord
	sourceID := uuid.New()
	body, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1, "excerpt": "Fixture excerpt",
		"seo": map[string]string{"description": "Fixture SEO"},
		"blocks": []any{
			map[string]any{"id": uuid.New(), "type": "core.paragraph", "version": 1, "attrs": map[string]string{"text": "Original body"}},
			map[string]any{"id": sourceID, "type": "wordpress.source", "version": 1, "attrs": map[string]any{
				"post_id": "12", "meta": []map[string]string{
					{"key": "selected", "value": "<p><strong>" + promoted + "</strong></p><h4 class='text-primary'><strong>Reviewed heading</strong></h4>" + headingSource + "<ul><li>Reviewed list item</li></ul>"},
					{"key": "_selected", "value": "field_selected"},
					{"key": "unselected", "value": "<p>" + unselected + "</p>"},
					{"key": "_unselected", "value": "field_unselected"},
				},
			}},
		},
	})
	must(err)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "Original article title", Slug: "acf-body", Body: body,
		Values: []storage.FieldValue{{ID: uuid.New(), FieldID: restrictedField, Kind: "text", State: "scalar", Text: new(restricted)}}})
	must(err)
	foreignDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: foreign, TypeID: foreignKind, OwnerID: foreignAdmin, EditorID: foreignAdmin,
		Locale: "en", Title: "Foreign article", Body: body})
	must(err)
	const publicPath, origin = "/en/acf-body", "https://desk.example"
	publish := func(rev, version int64) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: version}, HostID: host, Revision: rev, Path: publicPath, Visibility: "public"})
		must(err)
	}
	publish(draft.Revision, draft.Version)
	status := func() storage.ContentStatus {
		t.Helper()
		state, err := store.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		return state
	}
	initial := status()
	handler, err := siteHandler(ctx, site, host, store, siteConfig{admin: origin, public: "https://public.example",
		preview: "https://preview.example", themesDir: t.TempDir()})
	must(err)
	session, err := identity.SignIn(ctx, site, "acf-body-admin", password)
	must(err)
	publisherSession, err := identity.SignIn(ctx, site, "acf-body-publisher", publisherPassword)
	must(err)
	input := importer.ACFBodyReviewInput{Fields: []importer.ACFBodySelection{{MetaKey: "selected", FieldKey: "field_selected"}}}
	httpReview := func(id uuid.UUID, token string, version int64, want int) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(input)
		must(err)
		request := httptest.NewRequest("POST", origin+"/api/v1/content/"+id.String()+"/acf-body-review", bytes.NewReader(payload))
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/json")
		if version != 0 {
			request.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(version, 10)))
		}
		request.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("HTTP review returned %d, want %d", response.Code, want)
		}
		if want != 200 && bytes.Contains(response.Body.Bytes(), []byte(unselected)) {
			t.Fatal("denied HTTP review disclosed retained source")
		}
		return response
	}
	httpReview(draft.ContentID, session.Token, 0, 428)
	httpReview(draft.ContentID, session.Token, draft.Version, 412)
	httpReview(draft.ContentID, publisherSession.Token, initial.Version, 403)
	httpReview(foreignDraft.ContentID, session.Token, foreignDraft.Version, 404)
	response := httpReview(draft.ContentID, session.Token, initial.Version, 200)
	var preview importer.ACFBodyReview
	must(json.Unmarshal(response.Body.Bytes(), &preview))
	if preview.Held != "" || preview.Blocks != 4 || preview.PlainHeadings != 1 || len(preview.Body) == 0 ||
		response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("operator HTTP preview did not return a private proposal with its heading conversion count")
	}

	work := t.TempDir()
	credential := filepath.Join(work, "database.dsn")
	must(os.WriteFile(credential, []byte(dsn), 0600))
	fieldsFile := filepath.Join(work, "fields.json")
	writeSelections := func(selected importer.ACFBodyReviewInput) {
		t.Helper()
		raw, err := json.Marshal(selected)
		must(err)
		must(os.WriteFile(fieldsFile, raw, 0600))
	}
	writeSelections(input)
	type receipt struct {
		importer.ACFBodyReview
		Revision, Version int64
		Applied           bool
	}
	cliReview := func(id, actor uuid.UUID, version int64, apply bool) (receipt, error) {
		t.Helper()
		args := []string{"pressprout", "--engine", string(engine), "--dsn-file", credential, "content", "acf-body",
			"--site-id", site.String(), "--content-id", id.String(), "--actor-id", actor.String(), "--expected-version", strconv.FormatInt(version, 10),
			"--fields-file", fieldsFile}
		if apply {
			args = append(args, "--apply")
		}
		var stdout bytes.Buffer
		err := Run(ctx, args, &stdout)
		if bytes.Contains(stdout.Bytes(), []byte(unselected)) || bytes.Contains(stdout.Bytes(), []byte(promoted)) {
			t.Fatal("CLI receipt disclosed retained or converted prose")
		}
		var got receipt
		if stdout.Len() > 0 {
			must(json.Unmarshal(stdout.Bytes(), &got))
		}
		return got, err
	}
	if _, err := cliReview(draft.ContentID, publisher, initial.Version, true); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("CLI review without the content capability returned %v", err)
	}
	if _, err := cliReview(foreignDraft.ContentID, admin, foreignDraft.Version, true); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("cross-site CLI review returned %v", err)
	}
	if _, err := cliReview(draft.ContentID, admin, draft.Version, true); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale CLI review returned %v", err)
	}
	reviewed, err := cliReview(draft.ContentID, admin, initial.Version, false)
	must(err)
	if reviewed.Applied || reviewed.Blocks != 4 || reviewed.PlainHeadings != 1 || reviewed.Version != initial.Version || reviewed.Revision != initial.DraftRevision {
		t.Fatalf("CLI preview changed or lost the current draft: %+v", reviewed)
	}
	missing := importer.ACFBodyReviewInput{Fields: append(append([]importer.ACFBodySelection(nil), input.Fields...),
		importer.ACFBodySelection{MetaKey: "missing", FieldKey: "field_missing"})}
	writeSelections(missing)
	if got, err := cliReview(draft.ContentID, admin, initial.Version, true); err == nil || got.Held != "missing_meta" || got.Applied || got.Selection != 2 {
		t.Fatalf("held CLI was not atomic: held=%s applied=%t selection=%d", got.Held, got.Applied, got.Selection)
	}
	if got := status(); got.Version != initial.Version || got.DraftRevision != initial.DraftRevision {
		t.Fatal("preview, denied or held operation changed the draft")
	}
	writeSelections(input)
	applied, err := cliReview(draft.ContentID, admin, initial.Version, true)
	must(err)
	if !applied.Applied || applied.Blocks != 4 || applied.PlainHeadings != 1 || applied.Revision != draft.Revision+1 || applied.Version != initial.Version+1 {
		t.Fatalf("unexpected apply receipt: %+v", applied)
	}
	saved, err := store.GetRevision(ctx, draft.ContentID, kind, applied.Revision)
	must(err)
	if saved.Title != draft.Title || saved.Slug != draft.Slug || !reflect.DeepEqual(saved.Values, draft.Values) ||
		content.ReadExcerpt(saved.Body) != content.ReadExcerpt(body) || !reflect.DeepEqual(content.ReadSEO(saved.Body), content.ReadSEO(body)) ||
		!bytes.Contains(saved.Body, []byte(sourceID.String())) || !bytes.Contains(saved.Body, []byte(unselected)) {
		t.Fatal("body-only apply changed the article metadata, fields or retained source")
	}
	var headingID string
	for _, block := range content.PublicBlocks(saved.Body) {
		if block.Type == "heading" && block.Level == 5 && block.Text == headingText {
			headingID = block.ID
			break
		}
	}
	if headingID == "" {
		t.Fatal("saved review lost the formatted heading")
	}
	headingMarkup := `<h5 id="` + headingID + `"><a href="/guide?kind=water&amp;view=full" target="_blank" rel="me noopener"><em>H</em><sub>2</sub>O</a> and x<sup>3</sup><br>` + headingWord + "</h5>"

	search := func(word string, want int) {
		t.Helper()
		items, err := store.SearchPublished(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en"}, word)
		must(err)
		if len(items) != want {
			t.Fatalf("public search %q returned %d, want %d", word, len(items), want)
		}
	}
	publicMarkup := func(wantPromoted bool) {
		t.Helper()
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest("GET", "https://public.example"+publicPath, nil))
		page := rr.Body.String()
		if rr.Code != 200 || !strings.Contains(page, "Original body") || strings.Contains(page, unselected) ||
			strings.Contains(page, restricted) || strings.Contains(page, promoted) != wantPromoted {
			t.Fatalf("wrong public article visibility: status=%d, promoted=%t", rr.Code, strings.Contains(page, promoted))
		}
		if strings.Contains(page, headingMarkup) != wantPromoted || strings.Contains(page, headingWord) != wantPromoted {
			t.Fatalf("wrong public visibility or markup for the formatted heading, want published=%t", wantPromoted)
		}
	}
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.FeedContent = storage.FeedContentFull
	_, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	feedText := func(wantHeading bool) {
		t.Helper()
		found := false
		must(store.WalkPublicFeed(ctx, site, host, "en", func(mode string, entry storage.FeedEntry) error {
			if entry.ContentID == draft.ContentID {
				found = true
				if mode != storage.FeedContentFull || strings.Contains(entry.Text, headingText) != wantHeading ||
					strings.Contains(entry.Text, headingWord) != wantHeading || strings.Contains(entry.Text, "/guide") ||
					strings.Contains(entry.Text, "<sup>") || strings.Contains(entry.Text, unselected) {
					t.Fatalf("wrong full feed text for formatted heading, want published=%t", wantHeading)
				}
			}
			return nil
		}))
		if !found {
			t.Fatal("published article missing from the feed")
		}
	}
	publicMarkup(false)
	feedText(false)
	search(promoted, 0)
	search(headingWord, 0)
	if got, err := cliReview(draft.ContentID, admin, applied.Version, true); err == nil || got.Held != "already_present" || got.Applied {
		t.Fatalf("replay generated a second conversion: held=%s applied=%t", got.Held, got.Applied)
	}
	edited := bytes.Replace(saved.Body, []byte(promoted), []byte(promoted+" edited"), 1)
	local, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: admin,
		ExpectedVersion: applied.Version, Title: saved.Title, Slug: saved.Slug, Body: edited, Values: saved.Values})
	must(err)
	if got, err := cliReview(draft.ContentID, admin, local.Version, true); err == nil || got.Held != "conversion_conflict" || got.Applied {
		t.Fatalf("review overwrote an edited block: held=%s applied=%t", got.Held, got.Applied)
	}
	if state := status(); state.Version != local.Version || state.DraftRevision != local.Revision {
		t.Fatal("held conflict changed the saved draft")
	}
	publish(local.Revision, local.Version)
	publicMarkup(true)
	feedText(true)
	search(promoted, 1)
	search(headingWord, 1)
	search(unselected, 0)
	search(restricted, 0)
}
