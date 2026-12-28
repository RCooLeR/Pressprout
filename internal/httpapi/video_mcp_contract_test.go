package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An agent can take a film from upload to a draft's video field with MCP tools alone.
func TestVideoMCPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("video MCP contract requires a disposable database")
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
	t.Cleanup(func() { store.Close() })

	const origin, callback = "https://desk.example", "https://client.example/cb"
	installed, err := store.InstallSite(ctx, "video-site-owner", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.APIKeys, true).With(builtinmodules.Agents, true))
	must(err)
	site, host := installed.SiteID, installed.HostID
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "video-agent-owner", password, access.Admin, "", false)
	must(err)
	session, err := identity.SignIn(ctx, site, "video-agent-owner", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: origin + "/oauth", Resource: origin + "/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Video client", RedirectURIs: []string{callback}}}})
	must(err)
	config, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, config.Generation, origin, host)
	must(err)
	remote.PrivateFilesDir = t.TempDir()
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: callback, Resource: origin + "/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	_, err = approveAgentScopes(ctx, store, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser,
		Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest}, []string{"content", "media"})
	must(err)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {callback}, "resource": {origin + "/mcp"}, "code_verifier": {verifier}}
	exchange := httptest.NewRequest("POST", origin+"/oauth/token", strings.NewReader(form.Encode()))
	exchange.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(reply, exchange)
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &token) != nil {
		t.Fatal("token exchange refused")
	}
	for _, profile := range []string{"all", "editorial", "ops", "builder"} {
		endpoint := origin + "/mcp?profile=" + profile
		list := func(method string) map[string]bool {
			t.Helper()
			body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method + "/list", "params": map[string]any{}})
			must(err)
			r := httptest.NewRequest("POST", endpoint, bytes.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+token.AccessToken)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("MCP-Protocol-Version", "2025-11-25")
			w := httptest.NewRecorder()
			remote.Handler().ServeHTTP(w, r)
			var reply struct{ Result map[string]json.RawMessage }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Result[method] == nil {
				t.Fatalf("%s %s: HTTP %d %s", profile, method, w.Code, w.Body)
			}
			var rows []struct{ Name string }
			must(json.Unmarshal(reply.Result[method], &rows))
			names := map[string]bool{}
			for _, item := range rows {
				names[item.Name] = true
			}
			t.Logf("content + media %s %s: %d entries, %d bytes", profile, method, len(names), w.Body.Len())
			return names
		}
		tools, prompts := list("tools"), list("prompts")
		editorial := profile == "all" || profile == "editorial"
		if tools["get_article"] != editorial || tools["save_article"] != editorial || prompts["draft-article"] != tools["createDraft"] || prompts["translate-article"] && !tools["createTranslation"] {
			t.Fatalf("%s: inconsistent tool and prompt discovery", profile)
		}
	}
	call := func(name string, args map[string]any, refusal string) map[string]any {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		must(err)
		r := httptest.NewRequest("POST", origin+"/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.AccessToken)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		var out struct {
			Error  json.RawMessage
			Result struct {
				IsError           bool
				StructuredContent map[string]any
				Content           []struct{ Text string }
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Error) != 0 || len(out.Result.Content) != 1 {
			t.Fatalf("%s: HTTP %d %s", name, w.Code, w.Body)
		}
		text := out.Result.Content[0].Text
		if out.Result.IsError != (refusal != "") || !strings.Contains(text, refusal) {
			t.Fatalf("%s: %s, want refusal %q", name, text, refusal)
		}
		if name == "save_article" && refusal != "" && out.Result.StructuredContent["code"] == nil {
			t.Fatal("missing structured article error")
		}
		var result map[string]any
		if refusal == "" {
			must(json.Unmarshal([]byte(text), &result))
		}
		return result
	}
	upload := func(name string, raw []byte) string {
		t.Helper()
		return call("upload_media", map[string]any{"name": name, "data_base64": base64.StdEncoding.EncodeToString(raw)}, "")["version_id"].(string)
	}

	film := upload("film.mp4", mp4test.Movie(mp4test.Options{Width: 1620, Height: 1080}))
	captions := upload("film.vtt", []byte("WEBVTT\n\n00:00.000 --> 00:01.500\nHello\n"))
	var still bytes.Buffer
	must(png.Encode(&still, image.NewGray(image.Rect(0, 0, 32, 18))))
	poster := upload("poster.png", still.Bytes())

	call("set_public_video", map[string]any{"version_id": upload("modern.mp4", mp4test.Movie(mp4test.Options{Audio: "Opus"})), "enabled": true}, "must be AAC, not Opus")
	call("set_public_video", map[string]any{"version_id": uuid.NewString(), "enabled": true}, "not found")
	if got := call("set_public_video", map[string]any{"version_id": film, "enabled": true}, ""); got["public_video"] != true || got["width"] != 1620.0 {
		t.Fatalf("approval %v", got)
	}
	companions := map[string]any{"version_id": film, "poster_version_id": poster, "subtitles": []map[string]any{{"version_id": captions, "locale": "en", "label": "English"}}}
	call("set_video_companions", companions, "set_inline_rendition")
	call("set_inline_rendition", map[string]any{"version_id": poster, "enabled": true}, "")
	call("set_video_companions", companions, "")
	call("set_video_companions", map[string]any{"version_id": film}, "complete subtitles list")
	if got := call("get_video_companions", map[string]any{"version_id": film}, ""); got["poster_version_id"] != poster || len(got["subtitles"].([]any)) != 1 {
		t.Fatalf("companions %v", got)
	}
	if items := call("listMediaSelections", map[string]any{"kind": "video"}, "")["items"].([]any); len(items) != 1 || items[0].(map[string]any)["version_id"] != film {
		t.Fatalf("video selections %v", items)
	}

	kind, field := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "video", Key: "lesson", Label: "Lesson",
		Fields: []storage.FieldDefinition{{ID: field, Key: "film", Kind: "reference", ReferenceEditor: "video", Public: true}}}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Film", Slug: "film", Body: []byte("[]")})
	must(err)
	read := call("get_article", map[string]any{"content_id": draft.ContentID.String(), "view": "full"}, "")
	article := read["article"].(map[string]any)
	article["title"] = "Film lesson"
	roundTrip := map[string]any{"content_id": draft.ContentID.String(), "if_match": read["etag"], "draft": article}
	article["titel"] = "typo"
	call("save_article", roundTrip, "titel")
	delete(article, "titel")
	updated := call("save_article", roundTrip, "")
	call("save_article", roundTrip, "conflict")
	read = call("get_article", map[string]any{"content_id": draft.ContentID.String(), "view": "full"}, "")
	article = read["article"].(map[string]any)
	if article["title"] != "Film lesson" || article["slug"] != "film" || article["published_revision"] != nil || read["etag"] != updated["etag"] {
		t.Fatal("saving the read article did not preserve the draft")
	}
	brief := call("get_article", map[string]any{"content_id": draft.ContentID, "view": "summary"}, "")
	if brief["etag"] != read["etag"] || brief["article"] != nil || brief["summary"].(map[string]any)["title"] != "Film lesson" {
		t.Fatal("incorrect summary")
	}
	partial := map[string]any{"content_id": draft.ContentID, "if_match": brief["etag"], "changes": map[string]any{"title": "Short edit"}}
	receipt := call("save_article", partial, "")
	call("save_article", partial, "conflict")
	read = call("get_article", map[string]any{"content_id": draft.ContentID, "view": "full"}, "")
	article = read["article"].(map[string]any)
	if receipt["article"] != nil || receipt["etag"] != read["etag"] || article["title"] != "Short edit" || article["slug"] != "film" || article["published_revision"] != nil {
		t.Fatal("partial edit changed the wrong fields")
	}
	save := func(version string) map[string]any {
		return map[string]any{"content_id": draft.ContentID.String(), "if_match": read["etag"], "draft": map[string]any{
			"title": article["title"], "slug": article["slug"], "body": article["body"],
			"values": []map[string]any{{"value_id": uuid.NewString(), "field_id": field, "kind": "reference", "state": "scalar", "reference_value": version}}}}
	}
	for _, version := range []string{film, captions} {
		call("set_media_editorial", map[string]any{"version_id": version, "editorial": true}, "")
	}
	call("save_article", save(captions), "invalid")
	saved := call("save_article", save(film), "")["article"].(map[string]any)["values"].([]any)
	if len(saved) != 1 || saved[0].(map[string]any)["reference_value"] != film {
		t.Fatalf("draft values %v", saved)
	}

	// This agent may not publish, so it cannot take the poster or the film off a live page.
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: status.GardenID, Revision: status.DraftRevision, Path: "/film", Visibility: "public"})
	must(err)
	call("set_video_companions", map[string]any{"version_id": film, "subtitles": []any{}}, "requires publishing rights")
	call("set_public_video", map[string]any{"version_id": film, "enabled": false}, "publishing rights")
	change.ExpectedVersion++
	must(store.Unpublish(ctx, change))
	call("set_video_companions", map[string]any{"version_id": film, "subtitles": []any{}}, "")

	call("set_public_video", map[string]any{"version_id": film, "enabled": false}, "")
	if items := call("listMediaSelections", map[string]any{"kind": "video"}, "")["items"].([]any); len(items) != 0 {
		t.Fatalf("withdrawn video still listed: %v", items)
	}
}
