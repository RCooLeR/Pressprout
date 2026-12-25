package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestExternalEditorialArtworkHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	identity := access.New(store)
	login := func(name string, role access.Role, bootstrap bool) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, "", bootstrap)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	operator, session := login("artwork-operator", access.Admin, true)
	_, otherSession := login("artwork-other-operator", access.Admin, false)
	// A writer edits content but holds no media capability for artwork.
	_, err := store.SetSiteRole(ctx, site, "custom:writer", "Writer", []string{"content"}, 0)
	must(err)
	_, editorSession := login("artwork-writer", access.Role("custom:writer"), false)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, Locale: "en",
		Title: "Unshared draft title", Slug: "artwork", Body: json.RawMessage(`[{"type":"paragraph","text":"Unshared paragraph"}]`),
		OwnerID: operator, EditorID: operator})
	must(err)
	const prompt = "A hand-drawn paper map\nUse a muted palette."
	var submissions atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sdcpp/v1/img_gen" {
			t.Error("unexpected image provider request")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		submissions.Add(1)
		var in struct {
			Prompt string `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Prompt != prompt {
			t.Error("image provider did not receive the approved brief")
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"job_artwork_fixture","kind":"img_gen","status":"queued"}`))
	}))
	defer upstream.Close()
	local, err := imagegen.NewLocal(upstream.URL, `{"recipe":"sd-fixture","models":{"model":"checkpoints/fixture.safetensors"}}`)
	must(err)
	dir := t.TempDir()
	generator, err := imagegen.NewService(store, site, uuid.New(), dir, 1, local)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	config := Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin,
		PrivateFilesDir: dir}
	api, err := New(config)
	must(err)
	call := editorialAIRequest(t, &api, origin)
	articlePath := "/api/v1/content/" + draft.ContentID.String()
	deskPath := articlePath + "/external-editorial"
	tag := versionTag(draft.Version)
	scope := externalEditorialScope{ShareArtwork: true}
	call("POST", deskPath, session, tag, scope, 503)
	config.ImageGeneration = generator
	api, err = New(config)
	must(err)
	call("POST", deskPath, editorSession, tag, scope, 403)
	issue := func(scope externalEditorialScope) externalEditorialDeskState {
		t.Helper()
		var state externalEditorialDeskState
		var current externalEditorialDeskState
		must(json.Unmarshal(call("GET", deskPath, session, "", nil, 200).Body.Bytes(), &current))
		request := externalEditorialIssue{externalEditorialScope: scope}
		if current.Grant != nil {
			request.ExpectedID = current.Grant.ID
			request.DiscardProposal = current.Proposal != nil
		}
		must(json.Unmarshal(call("POST", deskPath, session, tag, request, 201).Body.Bytes(), &state))
		if state.Grant == nil || !state.Grant.Active || state.Grant.ShareArtwork != scope.ShareArtwork {
			t.Fatal("editorial connection did not reflect artwork consent")
		}
		return state
	}
	bearer := func(method, path, token string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			must(err)
		}
		req := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(raw))
		req.Header.Set("Origin", origin.String())
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
		return res
	}
	propose := func(token string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return bearer("POST", externalEditorialPath+"/proposal", token, body, status)
	}
	rawPrompt := " \tA hand-drawn paper map\r\nUse a muted palette.\r\n "
	artwork := map[string]any{"artwork_brief": map[string]string{"brief": rawPrompt, "placement": "inline"}}
	otherScope := issue(externalEditorialScope{ShareSEO: true})
	propose(otherScope.Token, artwork, 403)
	grant := issue(scope)
	assertEditorialPermissions(t, bearer("GET", externalEditorialPath+"/draft?view=permissions", grant.Token, nil, 200), scope)
	private := bearer("GET", externalEditorialPath+"/draft", grant.Token, nil, 200).Body.String()
	if !strings.Contains(private, `"share_artwork":true`) || strings.Contains(private, "Unshared") ||
		strings.Contains(private, `"title"`) || strings.Contains(private, `"paragraphs"`) || strings.Contains(private, `"seo_description"`) {
		t.Fatal("artwork-only permission disclosed draft text or SEO")
	}
	bearer("GET", externalEditorialPath+"/media", grant.Token, nil, 403)
	propose(grant.Token, map[string]string{"paragraph": "Unshared capability"}, 403)
	propose(grant.Token, json.RawMessage(`{"artwork_brief":null}`), 400)
	propose(grant.Token, json.RawMessage(`{"artwork_brief":{"brief":"A map","placement":"inline","publish":true}}`), 400)
	propose(grant.Token, json.RawMessage(`{"artwork_brief":{"brief":"A map","placement":"cover"}}`), 422)
	propose(grant.Token, json.RawMessage(`{"artwork_brief":{"brief":"A map\u000b","placement":"inline"}}`), 422)
	propose(grant.Token, map[string]any{"artwork_brief": map[string]string{"brief": strings.Repeat("é", 2049), "placement": "featured"}}, 422)
	held := propose(grant.Token, artwork, 202).Body.String()
	var receipt map[string]any
	must(json.Unmarshal([]byte(held), &receipt))
	if len(receipt) != 2 || receipt["id"] != grant.Grant.ID.String() || receipt["status"] != "held_for_desk" ||
		propose(grant.Token, artwork, 202).Body.String() != held {
		t.Fatal("bearer did not receive an idempotent held-only receipt")
	}
	jobs, err := store.ImageJobs(ctx, site, uuid.Nil, 10)
	must(err)
	if len(jobs) != 0 || submissions.Load() != 0 {
		t.Fatal("holding artwork queued or submitted an image job")
	}
	checkDesk := func(want string) {
		t.Helper()
		var state externalEditorialDeskState
		must(json.Unmarshal(call("GET", deskPath, session, "", nil, 200).Body.Bytes(), &state))
		if state.ArtworkDecision != want || state.Proposal == nil || state.Proposal.ArtworkBrief == nil ||
			state.Proposal.ArtworkBrief.Brief != prompt || state.Proposal.ArtworkBrief.Placement != "inline" {
			t.Fatal("editorial desk artwork state mismatch")
		}
	}
	checkDesk("")
	action := func(connection uuid.UUID, name string) string {
		return deskPath + "/" + connection.String() + "/artwork/" + name
	}
	approve, dismiss := action(grant.Grant.ID, "approve"), action(grant.Grant.ID, "dismiss")
	empty := struct{}{}
	// A bearer credential on a Desk route is an integration key, and the key
	// transport refuses any request that carries a browser Origin.
	bearer("POST", approve, grant.Token, empty, 403)
	call("POST", approve, editorSession, tag, empty, 403)
	call("POST", approve, otherSession, tag, empty, 404)
	call("POST", action(uuid.New(), "approve"), session, tag, empty, 404)
	call("POST", approve, session, "", empty, 428)
	call("POST", approve, session, "W/"+tag, empty, 412)
	stale := call("POST", approve, session, versionTag(draft.Version+1), empty, 412)
	if stale.Header().Get("ETag") != tag {
		t.Fatal("stale decision did not return the current draft tag")
	}
	call("POST", approve, session, tag, nil, 415)
	call("POST", approve, session, tag, map[string]string{"brief": "Replacement"}, 400)
	readJob := func(status int) storage.ImageJob {
		t.Helper()
		res := call("POST", approve, session, tag, empty, status)
		var job storage.ImageJob
		must(json.Unmarshal(res.Body.Bytes(), &job))
		if job.ID != grant.Grant.ID || res.Header().Get("Location") != "/api/v1/media/image-generations/"+grant.Grant.ID.String() ||
			strings.Contains(res.Body.String(), "paper map") {
			t.Fatal("operation did not return the normal job receipt for the connection")
		}
		return job
	}
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, false)
	must(err)
	call("POST", approve, session, tag, empty, 503)
	jobs, err = store.ImageJobs(ctx, site, uuid.Nil, 10)
	must(err)
	if len(jobs) != 0 {
		t.Fatal("disabled approval created a job")
	}
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, true)
	must(err)
	checkDesk("")
	if readJob(202).State != "queued" || readJob(200).State != "queued" || submissions.Load() != 0 {
		t.Fatal("approval did not create one queued job")
	}
	checkDesk("approved")
	call("POST", dismiss, session, tag, empty, 409)
	must(generator.Step(ctx, uuid.New()))
	if readJob(200).State != "running" || submissions.Load() != 1 {
		t.Fatal("normal worker did not submit the approved brief exactly once")
	}
	second := issue(scope)
	propose(second.Token, artwork, 202)
	secondApprove, secondDismiss := action(second.Grant.ID, "approve"), action(second.Grant.ID, "dismiss")
	quota := call("POST", secondApprove, session, tag, empty, 429)
	if quota.Header().Get("Retry-After") == "" {
		t.Fatal("artwork approval did not report the normal budget retry")
	}
	config.ImageGeneration = nil
	api, err = New(config)
	must(err)
	call("POST", secondApprove, session, tag, empty, 503)
	call("POST", secondDismiss, session, tag, empty, 204)
	call("POST", secondDismiss, session, tag, empty, 204)
	checkDesk("dismissed")
	config.ImageGeneration = generator
	api, err = New(config)
	must(err)
	call("POST", secondApprove, session, tag, empty, 409)
	jobs, err = store.ImageJobs(ctx, site, uuid.Nil, 10)
	must(err)
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	if len(jobs) != 1 || jobs[0].ID != grant.Grant.ID || status.Version != draft.Version ||
		status.DraftRevision != draft.Revision || status.PublishedRevision != nil {
		t.Fatal("artwork moderation edited the draft, published it or created an extra generation")
	}
	// Simulate a live grant losing the media capability, which artwork needs,
	// while the issuing session and the article edit grant remain valid: a
	// translator in the article's language edits content without media.
	updateExternalEditorialFixture(t, "UPDATE site_user_grants SET role='translator', all_locales=FALSE WHERE ordinal=0 AND user_id=", operator)
	updateExternalEditorialFixture(t, "INSERT INTO site_user_grant_locales (site_id,user_id,ordinal,locale) SELECT site_id,user_id,0,'en' FROM site_user_grants WHERE ordinal=0 AND user_id=", operator)
	assertEditorialPermissions(t, bearer("GET", externalEditorialPath+"/draft?view=permissions", second.Token, nil, 200), externalEditorialScope{})
	downgraded := bearer("GET", externalEditorialPath+"/draft", second.Token, nil, 200).Body.String()
	if strings.Contains(downgraded, "share_artwork") {
		t.Fatal("default draft still advertised revoked artwork permission")
	}
	propose(second.Token, artwork, 403)
}
