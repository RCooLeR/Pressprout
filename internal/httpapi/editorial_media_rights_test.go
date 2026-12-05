package httpapi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// A publisher can inspect the photograph that is actually in a selected
// edition even after an editor has replaced the current draft.
func TestEditorialMediaRightsHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "story", Label: "Story"}))
	id := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string, article uuid.UUID) (uuid.UUID, string) {
		t.Helper()
		actor, err := id.CreateUser(ctx, site, name, password, role, locale, article, role == access.Admin)
		must(err)
		session, err := id.SignIn(ctx, site, name, password)
		must(err)
		return actor, session.Token
	}
	owner, admin := login("operator", access.Admin, "", uuid.Nil)
	_, editor := login("editor", access.Translator, "uk", uuid.Nil)
	_, otherLocale := login("english", access.Translator, "en", uuid.Nil)
	_, err := store.SetSiteRole(ctx, site, "custom:reader", "Reader", []string{"seo"}, 0)
	must(err)
	_, reader := login("reader", "custom:reader", "uk", uuid.Nil)
	until := time.Date(2033, 5, 20, 0, 0, 0, 0, time.UTC)
	media := func(name string, width int, shared bool) uuid.UUID {
		t.Helper()
		digest := strings.Repeat("a", 64)
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, Size: 55, ContentType: "image/jpeg", Checksum: digest})
		must(err)
		must(store.SetMediaEditorial(ctx, site, version.ID, shared))
		must(store.SetInlineRendition(ctx, site, version.ID, &storage.FeaturedRendition{Checksum: digest, Size: 44, Width: width, Height: 200}))
		_, err = store.SaveMediaVersionRights(ctx, storage.SaveMediaRightsInput{SiteID: site, ActorID: owner, VersionID: version.ID, Territory: "UA",
			MediaRightsTerms: storage.MediaRightsTerms{ExpiresAt: &until, License: "private-license", Creator: "private-creator", Source: "private-source"}})
		must(err)
		return version.ID
	}
	old, next, unshared := media("First photo", 300, true), media("New photo", 200, true), media("Unshared", 200, false)
	block := uuid.New()
	body := func(version uuid.UUID, alt string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":%q,"caption":"Photo caption"}}]}`, block, version, alt)
	}
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: "uk", Slug: "city", Title: "City", Body: body(old, "Old edition alt")})
	must(err)
	publish := storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: owner, ExpectedVersion: draft.Version},
		HostID: host, Revision: draft.Revision, Path: "/uk/city", Visibility: "public"}
	_, err = store.Publish(ctx, publish)
	must(err)
	publish.ExpectedVersion++
	_, err = store.SchedulePublication(ctx, storage.ScheduleInput{PublishInput: publish, DueAt: time.Now().Add(2 * time.Hour), Timezone: "UTC"})
	must(err)
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	current, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: typ, EditorID: owner, ExpectedVersion: status.Version, Title: "Next city", Slug: "city", Body: body(next, "Current draft alt")})
	must(err)
	_, publisher := login("publisher", access.Publisher, "uk", draft.ContentID)
	_, wrongArticle := login("different", access.Publisher, "uk", uuid.New())
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const report = "/api/v1/editorial/media-rights/expiring?territory=UA&from=2033-05-01T00:00:00Z&to=2033-06-01T00:00:00Z&scope="
	root := "/api/v1/content/" + draft.ContentID.String()
	preview := root + "/media-replacement-preview"
	// Reading drafts comes with content, SEO or publishing, and so does the report.
	for _, token := range []string{publisher, editor, reader} {
		var session map[string]any
		must(json.Unmarshal(request("GET", "/api/v1/session", token, "", nil, 200).Body.Bytes(), &session))
		if !slices.ContainsFunc(sessionCapabilityList(session), func(name string) bool { return name == "content" || name == "seo" || name == "publish" }) {
			t.Fatal("missing report grant")
		}
	}
	request("GET", report+"public", "", "", nil, 401)
	request("GET", report+"history", publisher, "", nil, 400)
	request("GET", strings.Replace(report, "/editorial/media-rights/", "/media/rights/", 1)+"draft", publisher, "", nil, 403)
	for _, token := range []string{wrongArticle, otherLocale} {
		if got := request("GET", report+"public", token, "", nil, 200).Body.String(); strings.Contains(got, old.String()) {
			t.Fatal("out-of-scope media exposed")
		}
	}
	for _, stage := range []string{"draft", "scheduled", "public"} {
		res := request("GET", report+stage, publisher, "", nil, 200)
		var page struct {
			Items []map[string]json.RawMessage `json:"items"`
		}
		must(json.Unmarshal(res.Body.Bytes(), &page))
		expect := old
		if stage == "draft" {
			expect = next
		}
		if len(page.Items) != 1 || len(page.Items[0]) != 4 || string(page.Items[0]["version_id"]) != fmt.Sprintf("%q", expect) ||
			page.Items[0]["name"] == nil || page.Items[0]["territory"] == nil || page.Items[0]["expires_at"] == nil {
			t.Fatalf("%s report returned extra fields or the wrong edition", stage)
		}
	}
	change := storage.SelectedMediaReplacement{TargetID: old, ReplacementID: next, Revision: draft.Revision, Ordinal: 0}
	for _, stage := range []string{"public", "scheduled"} {
		change.Stage = stage
		var impact storage.ReferenceImpact
		must(json.Unmarshal(request("POST", preview, publisher, "", change, 200).Body.Bytes(), &impact))
		if impact.Alt != "Old edition alt" || impact.Caption != "Photo caption" || impact.OriginalWidth != 300 || impact.RenditionWidth != 200 || impact.RenditionKind != "inline" {
			t.Fatalf("%s impact did not reflect the selected original and replacement", stage)
		}
	}
	request("POST", preview, reader, "", change, 403)
	request("POST", preview, otherLocale, "", change, 404)
	request("POST", preview, wrongArticle, "", change, 404)
	change.Stage = "draft"
	request("POST", preview, publisher, "", change, 404)
	change.Stage = "public"
	change.ReplacementID = unshared
	request("POST", preview, publisher, "", change, 404)
	apply := storage.ReferenceChange{Kind: "media", TargetID: next, ReplacementID: old, SourceRevision: current.Revision, Ordinal: 0}
	request("POST", root+"/reference-change/apply", publisher, versionTag(current.Version), apply, 403)
	request("POST", root+"/reference-change/preview", editor, "", apply, 200)
	request("POST", root+"/reference-change/apply", editor, versionTag(current.Version), apply, 200)
	stored, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	if stored.DraftRevision != current.Revision+1 || stored.PublishedRevision == nil || *stored.PublishedRevision != draft.Revision {
		t.Fatal("replacement did not preserve the original public edition")
	}
	must(store.SetMediaEditorial(ctx, site, old, false))
	change.ReplacementID = next
	request("POST", preview, publisher, "", change, 404)
	if strings.Contains(request("GET", report+"public", publisher, "", nil, 200).Body.String(), old.String()) {
		t.Fatal("revoked sharing remained visible")
	}
	request("GET", "/api/v1/media/versions/"+old.String()+"/rights?territory=UA", admin, "", nil, 200)
}
