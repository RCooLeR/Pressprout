package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
)

// parityExample is one read, as a key asks for it over HTTP and as an agent asks for it over MCP.
type parityExample struct {
	operation, query string
	arguments        map[string]any
}

// answersOfTheirOwn names the reads whose answers differ in form between HTTP and MCP. Whether they
// are refused is compared as for all others.
var answersOfTheirOwn = map[string]string{
	"convertHTMLFragment": "every conversion gives its blocks new IDs",
	"exportAnalytics":     "a CSV file over HTTP, pages of it over MCP",
}

// For every read of the registry and every single capability, a personal key and an agent connection
// of the same administrator are refused both, or get the same answer. A new read needs an example
// here. The storage contract with the same purpose compares the rights inside every operation, also
// of the writes.
func TestKeyAndAgentReadParityContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	modules := builtinmodules.Defaults()
	for _, module := range builtinmodules.All() {
		modules = modules.With(module.ID, true)
	}
	installed, err := s.InstallSite(ctx, "parity-owner", "fixture-verifier", modules)
	must(err)
	site, host := installed.SiteID, installed.HostID
	identity, password := access.New(s), uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "parity-admin", password, access.Admin, "", false)
	must(err)
	writer, err := identity.CreateUser(ctx, site, "parity-writer", password, access.Editor, "", false)
	must(err)
	session, err := identity.SignIn(ctx, site, "parity-admin", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: admin, SessionDigest: digest, ExpectedEpoch: epoch}

	// Something to find for every capability: more for some, and private for others.
	count := storage.FieldDefinition{ID: uuid.New(), Key: "count", Label: "Count", Kind: "integer"}
	typeID := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "parity", Key: "report", Label: "Report", Fields: []storage.FieldDefinition{count}}))
	tag, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Parity", Slug: "parity"})
	must(err)
	draft := func(title string) storage.Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: writer, EditorID: writer, Locale: "en",
			Title: title, Slug: strings.ToLower(title), Body: []byte("[]"), TermIDs: []uuid.UUID{tag.ID}})
		must(err)
		return item
	}
	change := func(item storage.Snapshot) storage.PublicationChange {
		return storage.PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: admin, ExpectedVersion: item.Version}
	}
	live, reviewed, planned, trashed := draft("Live"), draft("Reviewed"), draft("Planned"), draft("Trashed")
	publish := func(item storage.Snapshot, path string) storage.PublishInput {
		return storage.PublishInput{PublicationChange: change(item), HostID: host, Revision: item.Revision, Path: path, Visibility: "public"}
	}
	_, err = s.Publish(ctx, publish(live, "/live"))
	must(err)
	_, err = s.SchedulePublication(ctx, storage.ScheduleInput{PublishInput: publish(planned, "/planned"), DueAt: time.Now().Add(time.Hour), Timezone: "UTC"})
	must(err)
	_, err = s.Trash(ctx, change(trashed))
	must(err)
	_, err = s.SubmitEditorialReview(ctx, storage.EditorialReviewRequest{SiteID: site, ContentID: reviewed.ContentID, ActorID: writer, ReviewerID: admin, Revision: 1, ExpectedVersion: 1})
	must(err)
	_, err = s.AppendEditorialReviewComment(ctx, storage.EditorialReviewCommentInput{SiteID: site, ContentID: reviewed.ContentID, ActorID: writer, RequestID: uuid.New(), Revision: 1, Body: "Please look"})
	must(err)
	_, err = s.SetPatternRedirect(ctx, site, host, 0, storage.PatternRedirect{Source: "/old/*", Target: "/new/*", Status: 301})
	must(err)
	_, err = s.SaveNavigationMenu(ctx, site, admin, "en", "primary", 0, []storage.NavigationEntry{{Label: "Home", URL: "/"}})
	must(err)
	_, err = s.DefineUserFieldGroup(ctx, site, 0, storage.UserFieldGroupDefinition{UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: "sample", Title: "Sample"}, Fields: []storage.FieldDefinition{{ID: uuid.New(), Key: "note", Label: "Note", Kind: "text"}}})
	must(err)
	formVersion, err := s.SaveForm(ctx, site, 0, storage.FormDefinition{Key: "survey", Title: "Survey", Locale: "en", TypeID: typeID, Enabled: true, FieldIDs: []uuid.UUID{count.ID}, NotifyFrom: "desk@example.test", NotifyTo: "review@example.test"})
	must(err)
	submission := uuid.New()
	_, err = s.SubmitForm(ctx, site, "survey", formVersion, submission, map[uuid.UUID]string{count.ID: "7"})
	must(err)
	file := func(name, checksum string) storage.PrivateFileVersion {
		t.Helper()
		version, err := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, Size: 12, ContentType: "image/png", Checksum: strings.Repeat(checksum, 64)})
		must(err)
		_, err = s.SetMediaTexts(ctx, site, version.ID, "en", 0, name+" alt", "")
		must(err)
		return version
	}
	private, shared := file("private.png", "a"), file("shared.png", "b")
	must(s.SetMediaEditorial(ctx, site, shared.ID, true))

	id := func(value uuid.UUID) string { return value.String() }
	examples := []parityExample{
		{"getAnalyticsArticle", "/api/v1/analytics/articles/" + id(live.ContentID), map[string]any{"content_id": id(live.ContentID)}},
		{"listDiscussion", "/api/v1/content/" + id(live.ContentID) + "/discussion", map[string]any{"content_id": id(live.ContentID)}},
		{"getDiscussionPolicy", "/api/v1/content/" + id(live.ContentID) + "/discussion/policy", map[string]any{"content_id": id(live.ContentID)}},
		{"getFormSubmission", "/api/v1/form-submissions/survey/" + id(submission), map[string]any{"form_key": "survey", "submission_id": id(submission)}},
		{"getArticleSEOFocus", "/api/v1/content/" + id(live.ContentID) + "/seo-focus", map[string]any{"content_id": id(live.ContentID)}},
		{"listReadingTargets", "/api/v1/site/reading/targets?locale=en", map[string]any{"locale": "en"}},
		{"mediaSelectionSummaries", "/api/v1/media/selections/summaries?ids=" + id(private.ID) + "," + id(shared.ID), map[string]any{"version_ids": []string{id(private.ID), id(shared.ID)}}},
		{"listManagedUserGrantHistory", "/api/v1/users/" + id(writer) + "/grant-history", map[string]any{"user_id": id(writer)}},
		{"getManagedUser", "/api/v1/users/" + id(writer), map[string]any{"user_id": id(writer)}},
		{"taxonomyTermUsage", "/api/v1/taxonomy/terms/" + id(tag.ID) + "/usage?locale=en", map[string]any{"term_id": id(tag.ID), "locale": "en"}},
		{"listTaxonomyTranslations", "/api/v1/taxonomy/terms/" + id(tag.ID) + "/translations", map[string]any{"term_id": id(tag.ID)}},
		{"listTaxonomyAliases", "/api/v1/taxonomy/terms/" + id(tag.ID) + "/aliases?locale=en", map[string]any{"term_id": id(tag.ID), "locale": "en"}},
		{"getTypeSettings", "/api/v1/types/" + id(typeID) + "/settings", map[string]any{"type_id": id(typeID)}},
		{"getFieldGroup", "/api/v1/field-groups/users/sample", map[string]any{"location": "users", "key": "sample"}},
		{"getImageDescription", "/api/v1/media/versions/" + id(private.ID) + "/description", map[string]any{"version_id": id(private.ID)}},
		{"getMediaTexts", "/api/v1/media/versions/" + id(private.ID) + "/texts?locale=en", map[string]any{"version_id": id(private.ID), "locale": "en"}},
		{"getMediaTexts", "/api/v1/media/versions/" + id(shared.ID) + "/texts?locale=en", map[string]any{"version_id": id(shared.ID), "locale": "en"}},
		{"getMediaRights", "/api/v1/media/versions/" + id(private.ID) + "/rights", map[string]any{"version_id": id(private.ID)}},
		{"listMediaRightsHistory", "/api/v1/media/versions/" + id(private.ID) + "/rights/history", map[string]any{"version_id": id(private.ID)}},
		{"listMediaVersions", "/api/v1/media/files/" + id(private.FileID) + "/versions", map[string]any{"file_id": id(private.FileID)}},
		{"listArticles", "/api/v1/content?locale=en", map[string]any{"locale": "en"}},
		{"listArticles", "/api/v1/content?locale=en&state=trash", map[string]any{"locale": "en", "state": "trash"}},
		{"listArticles", "/api/v1/content?locale=en&state=redirect-destinations", map[string]any{"locale": "en", "state": "redirect-destinations"}},
		{"listArticles", "/api/v1/content?locale=en&page=1&status=trash", map[string]any{"locale": "en", "page": 1, "status": "trash"}},
		{"listArticles", "/api/v1/content?locale=en&page=1&status=scheduled", map[string]any{"locale": "en", "page": 1, "status": "scheduled"}},
		{"listArticleFilters", "/api/v1/content/filters?locale=en", map[string]any{"locale": "en"}},
		{"listTaxonomyTerms", "/api/v1/taxonomy/terms?locale=en", map[string]any{"locale": "en"}},
		{"listTaxonomyTerms", "/api/v1/taxonomy/terms?locale=en&counts=1", map[string]any{"locale": "en", "counts": true}},
		{"getNavigationLocations", "/api/v1/navigation-locations/en", map[string]any{"locale": "en"}},
		{"listNavigationMenus", "/api/v1/navigation/en", map[string]any{"locale": "en"}},
		{"getNavigationMenu", "/api/v1/navigation/en/primary", map[string]any{"locale": "en", "key": "primary"}},
		{"convertHTMLFragment", "/api/v1/content/html-conversion", map[string]any{"html": "<p>Parity</p>"}},
		{"typeSchema", "/api/v1/types/" + id(typeID), map[string]any{"type_id": id(typeID)}},
		{"listEditorialModuleFields", "/api/v1/types/" + id(typeID) + "/module-fields", map[string]any{"type_id": id(typeID)}},
		{"listTranslations", "/api/v1/content/" + id(live.ContentID) + "/translations", map[string]any{"content_id": id(live.ContentID)}},
		{"getSchedule", "/api/v1/content/" + id(planned.ContentID) + "/schedule", map[string]any{"content_id": id(planned.ContentID)}},
		{"listEditorialReviewComments", "/api/v1/content/" + id(reviewed.ContentID) + "/reviews/1/comments", map[string]any{"content_id": id(reviewed.ContentID), "revision": 1}},
		{"listArticleEditorialReviews", "/api/v1/content/" + id(reviewed.ContentID) + "/reviews", map[string]any{"content_id": id(reviewed.ContentID)}},
		{"listEligibleEditorialReviewers", "/api/v1/content/" + id(reviewed.ContentID) + "/reviewers", map[string]any{"content_id": id(reviewed.ContentID)}},
	}
	routes := map[string]machineops.Route{}
	named := map[string]bool{}
	for _, example := range examples {
		named[example.operation] = true
	}
	for _, route := range machineops.PerCallRoutes() {
		definition, ok := machineops.Lookup(route.ID)
		if !ok || definition.Effect == "write" {
			continue
		}
		routes[route.ID] = route
		// A read without parameters is its own example.
		_, path, _ := strings.Cut(route.Pattern, " ")
		if !named[route.ID] {
			if strings.Contains(path, "{") {
				t.Errorf("%s has no example, so nothing compares a key with an agent", route.ID)
				continue
			}
			examples = append(examples, parityExample{route.ID, path, map[string]any{}})
		}
	}

	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Parity client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	remote.PublicOrigin = origin
	connect := func(capabilities []string) string {
		t.Helper()
		browser, verifier := sha256.Sum256([]byte(uuid.NewString())), strings.Repeat("A", 43)
		challenge, err := oauthserver.PKCEChallenge(verifier)
		must(err)
		pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser,
			ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(capabilities, " ")})
		must(err)
		code, codeDigest, err := oauthserver.NewSecret(nil)
		must(err)
		_, err = approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: admin, SessionDigest: digest, BrowserDigest: browser,
			Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest}, capabilities)
		must(err)
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
		r := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		remote.TokenHandler().ServeHTTP(w, r)
		var token struct {
			AccessToken string `json:"access_token"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &token))
		if token.AccessToken == "" {
			t.Fatalf("agent with %v got no token: %d %s", capabilities, w.Code, w.Body)
		}
		return token.AccessToken
	}
	// ask returns the answer, or nothing with the reason of the refusal.
	ask := func(handler http.Handler, method, target, credential string, body any) (int, []byte) {
		t.Helper()
		var content io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			must(err)
			content = bytes.NewReader(encoded)
		}
		r := httptest.NewRequest(method, origin.String()+target, content)
		r.Header.Set("Authorization", "Bearer "+credential)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}
	answered := map[string]bool{}
	// Every capability alone, and the one pair that a single answer needs: counts of terms.
	held := [][]string{{"content", "taxonomy"}}
	for _, capability := range storage.AgentScopeNames() {
		held = append(held, []string{capability})
	}
	for _, capabilities := range held {
		capability := strings.Join(capabilities, " and ")
		issued, err := s.CreatePersonalKey(ctx, authority, "Parity "+capability, storage.PersonalKeyPolicy{Capabilities: capabilities, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		token := connect(capabilities)
		// The number of requests with one key is limited for each instance.
		api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote})
		must(err)
		for i, example := range examples {
			route := routes[example.operation]
			var body any
			if route.Method == http.MethodPost {
				body = example.arguments
			}
			status, keyBody := ask(api, route.Method, example.query, issued.Credential, body)
			_, reply := ask(remote.Handler(), http.MethodPost, "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "tools/call",
				"params": map[string]any{"name": route.Tool, "arguments": completeView(example.operation, example.arguments)}})
			var tool struct {
				Result struct {
					IsError bool                    `json:"isError"`
					Content []struct{ Text string } `json:"content"`
				}
				Error json.RawMessage
			}
			if err := json.Unmarshal(reply, &tool); err != nil {
				t.Fatalf("agent with %s: %v: %.300s", capability, err, reply)
			}
			agentBody := ""
			if len(tool.Result.Content) > 0 {
				agentBody = tool.Result.Content[0].Text
			}
			name := fmt.Sprintf("%s with %s", example.query, capability)
			agentAnswered := len(tool.Error) == 0 && !tool.Result.IsError
			if (status == http.StatusOK) != agentAnswered {
				t.Errorf("%s: the key gets %d %.200s, the agent %.200s%s", name, status, keyBody, agentBody, tool.Error)
				continue
			}
			if !agentAnswered {
				continue
			}
			answered[example.query] = true
			if answersOfTheirOwn[example.operation] != "" {
				continue
			}
			var fromKey, fromAgent any
			must(json.Unmarshal(keyBody, &fromKey))
			must(json.Unmarshal(completeList(t, []byte(agentBody)), &fromAgent))
			// What HTTP says in the ETag header stands beside the data here.
			if envelope, ok := fromAgent.(map[string]any); ok && len(envelope) == 2 && envelope["etag"] != nil {
				delete(envelope, "etag")
				for _, data := range envelope {
					fromAgent = data
				}
			}
			if !reflect.DeepEqual(fromKey, fromAgent) {
				t.Errorf("%s:\nkey   %.600s\nagent %.600s", name, keyBody, agentBody)
			}
		}
	}
	for _, example := range examples {
		if !answered[example.query] {
			t.Errorf("%s: nobody gets an answer, so nothing was compared", example.query)
		}
	}
}
