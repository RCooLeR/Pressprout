package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/diagnostics"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

func TestEditorialProviderDiagnosticsHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, foreign, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "traces", Key: "article", Label: "Article"}))
	identity := access.New(store)
	login := func(site uuid.UUID, name string, role access.Role) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, "", uuid.Nil, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	_, operator := login(site, "trace-operator", access.Admin)
	author, editor := login(site, "trace-editor", access.Editor)
	_, foreignOperator := login(foreign, "foreign-operator", access.Admin)
	const prompt, title, model, rawError = "PRIVATE-BRIEF", "PRIVATE-DRAFT-TITLE", "fixture-secret-local-model", "PRIVATE-PROVIDER-ERROR"
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: author, EditorID: author,
		Locale: "en", Slug: "private-slug", Title: title, Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	must(err)
	digest := strings.Repeat("a", 64)
	filename := "private-media-evidence.jpg"
	file, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: filename, Size: 32, ContentType: "image/jpeg", Checksum: digest})
	must(err)
	must(store.SetMediaEditorial(ctx, site, file.ID, true))
	must(store.SetInlineRendition(ctx, site, file.ID, &storage.FeaturedRendition{Checksum: digest, Size: 80, Height: 8, Width: 10}))
	var inspection, inference, mode atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Error("local model did not use POST")
		}
		switch r.URL.Path {
		case "/api/show":
			inspection.Add(1)
			if mode.Load() == 1 {
				http.Error(w, rawError, http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `{"capabilities":["tools"],"model_info":{"general.parameter_count":100000}}`)
		case "/api/chat":
			inference.Add(1)
			if mode.Load() == 2 {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
				return
			}
			if mode.Load() == 3 {
				fmt.Fprint(w, rawError)
				return
			}
			var body struct {
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Tools) != 1 {
				t.Error("no bounded tool selection reached the local model")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			name := body.Tools[0].Function.Name
			arguments := map[string]string{
				"propose_text_change": `{"field":"title","value":"A revised title"}`,
				"propose_draft":       `{"title":"A proposed draft","blocks":[{"kind":"paragraph","text":"New paragraph."}]}`,
				"propose_body_blocks": `{"blocks":[{"kind":"paragraph","text":"New paragraph."}]}`,
				"recommend_media":     `{"choice":1}`,
			}[name]
			if mode.Load() == 4 {
				arguments = `{"field":"title","value":"PRIVATE-DRAFT-TITLE"}`
			}
			fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":%q,"arguments":%s}}]}}`, name, arguments)
		default:
			t.Error("unexpected local model request")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer provider.Close()
	ollama, err := editorialai.NewOllama(provider.URL, model)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	traces := diagnostics.NewStore(10, time.Minute)
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public,
		Traces: traces, TraceEvery: 2, PrivateFilesDir: t.TempDir(), TextAssistant: ollama, AssistantRoles: []string{"editor"}})
	must(err)
	call := editorialAIRequest(t, &api, origin)
	path, tag := "/api/v1/content/"+draft.ContentID.String(), versionTag(draft.Version)
	suggestion := map[string]any{"fields": []string{"title"}, "brief": prompt}
	call("POST", path+"/ai-suggestions", "", tag, suggestion, 401)
	call("POST", path+"/ai-suggestions", operator, tag, suggestion, 403)
	call("POST", path+"/ai-suggestions", editor, versionTag(draft.Version+1), suggestion, 412)
	call("POST", path+"/ai-media-suggestions", editor, tag, map[string]any{"brief": prompt, "prefix": "no-matching-media", "placement": "inline"}, 200)
	if inspection.Load() != 0 || inference.Load() != 0 || api.assistantRequests.Load() != 0 {
		t.Fatal("an unauthenticated, stale or no-provider request reached the assistant sampler")
	}
	publication := httptest.NewRequest("POST", origin.String()+path+"/publish", nil)
	if _, capture := api.beginPublicationTrace(publication); capture != nil {
		t.Fatal("publication cadence did not start independently")
	}
	expect := func(operation diagnostics.AssistantOperation, outcome string, results []diagnostics.OutboundOutcome, statuses []int) diagnostics.Trace {
		t.Helper()
		items := traces.Latest(site, 1)
		if len(items) != 1 || items[0].AssistantOperation != operation || items[0].Outcome != outcome {
			t.Fatalf("missing or incorrect assistant trace for %s: %+v", operation, items)
		}
		trace := items[0]
		if trace.SQLCalls != 0 || trace.RouteFingerprint == "" || len(trace.OutboundHTTP) != len(results) {
			t.Fatal("assistant trace used a request-shaped capture or lost HTTP timings")
		}
		for i, req := range trace.OutboundHTTP {
			operation := diagnostics.OllamaModelInspection
			if i == 1 {
				operation = diagnostics.OllamaInference
			}
			if req.Operation != operation || req.Method != "POST" || req.Outcome != results[i] || req.Status != statuses[i] ||
				req.DurationUS < 0 || req.DurationUS > trace.DurationUS {
				t.Fatalf("invalid exchange timing: %+v", req)
			}
		}
		return trace
	}
	operations := []struct {
		operation diagnostics.AssistantOperation
		path, tag string
		input     any
	}{
		{diagnostics.AssistantSuggest, path + "/ai-suggestions", tag, suggestion},
		{diagnostics.AssistantCompose, "/api/v1/content/ai-compose", "", map[string]any{"draft_id": uuid.New(), "type_id": typ, "locale": "en", "brief": prompt}},
		{diagnostics.AssistantProposeBlocks, path + "/ai-insertions", tag, map[string]any{"brief": prompt}},
		{diagnostics.AssistantRecommendMedia, path + "/ai-media-suggestions", tag, map[string]any{"brief": prompt, "prefix": "private-media", "placement": "inline"}},
	}
	var last diagnostics.Trace
	for i, action := range operations {
		call("POST", action.path, editor, action.tag, action.input, 200)
		if len(traces.Latest(site, 50)) != i {
			t.Fatal("assistant sampler retained an unsampled operation")
		}
		call("POST", action.path, editor, action.tag, action.input, 200)
		last = expect(action.operation, "proposed", []diagnostics.OutboundOutcome{diagnostics.OutboundOK, diagnostics.OutboundOK}, []int{200, 200})
	}
	if _, capture := api.beginPublicationTrace(publication); capture == nil || api.publicationRequests.Load() != 2 {
		t.Fatal("assistant traffic advanced the ordinary publication sampler")
	}
	for _, scenario := range []struct {
		mode     int64
		outcomes []diagnostics.OutboundOutcome
		statuses []int
	}{
		{1, []diagnostics.OutboundOutcome{diagnostics.OutboundHTTPError}, []int{503}},
		{2, []diagnostics.OutboundOutcome{diagnostics.OutboundOK, diagnostics.OutboundTransportError}, []int{200, 0}},
		{3, []diagnostics.OutboundOutcome{diagnostics.OutboundOK, diagnostics.OutboundInvalidResponse}, []int{200, 200}},
		{4, []diagnostics.OutboundOutcome{diagnostics.OutboundOK, diagnostics.OutboundOK}, []int{200, 200}},
	} {
		mode.Store(scenario.mode)
		call("POST", path+"/ai-suggestions", editor, tag, suggestion, 502)
		call("POST", path+"/ai-suggestions", editor, tag, suggestion, 502)
		outcome := "provider_error"
		if scenario.mode == 4 {
			outcome = "provider_validation_error"
		}
		last = expect(diagnostics.AssistantSuggest, outcome, scenario.outcomes, scenario.statuses)
	}
	call("GET", "/api/v1/diagnostics/"+last.ID.String(), editor, "", nil, 403)
	full := call("GET", "/api/v1/diagnostics/"+last.ID.String(), operator, "", nil, 200).Body.String()
	summary := call("GET", "/api/v1/diagnostics?view=summary", operator, "", nil, 200).Body.String()
	for _, secret := range []string{prompt, title, model, rawError, provider.URL, "/api/show", "/api/chat", path, filename, author.String(), editor} {
		if strings.Contains(full, secret) || strings.Contains(summary, secret) {
			t.Fatal("operator trace disclosed private assistant request data")
		}
	}
	if !strings.Contains(full, `"outbound_http"`) || strings.Contains(summary, `"outbound_http"`) || !strings.Contains(summary, `"assistant_operation"`) {
		t.Fatal("operator list and detail have incorrect timing separation")
	}
	otherAPI, err := New(Config{SiteID: foreign, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public, Traces: traces, TraceEvery: 2})
	must(err)
	editorialAIRequest(t, &otherAPI, origin)("GET", "/api/v1/diagnostics/"+last.ID.String(), foreignOperator, "", nil, 404)
}
