package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the disposable PostgreSQL schema test build overrides this fixture.
var workflowDatabase = ManagedTestDatabase

type workflowTransport struct {
	http.RoundTripper
	token string
}

func (w workflowTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Host = "desk.example"
	req.Header.Set("Authorization", "Bearer "+w.token)
	return w.RoundTripper.RoundTrip(req)
}

// Bootstrap a real site and an owner-approved OAuth client. The exercise gets
// only the MCP session, with no handle to the store or the desk API.
func workflowClient(t *testing.T) *mcp.ClientSession {
	engine, dsn := workflowDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "dsn"), filepath.Join(dir, "password")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte("fixture-password-for-workflow"), 0600))
	must(storage.Migrate(ctx, engine, dsn))
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "workflow-owner", "--password-file", passwordFile, "--modules", "analytics,collaboration,api-keys,agents,downloads,forms,announcements,discussion,consent,headless-api,sections,quality,ai-assistant"}, io.Discard))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { store.Close() })
	identity, err := store.InstalledSite(ctx)
	must(err)
	must(store.SetRecoveryEmail(ctx, identity.SiteID, "workflow-owner", "owner@workflow.test"))
	actor, err := store.SiteUserCredential(ctx, identity.SiteID, "workflow-owner")
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	config := `{"issuer":"https://desk.example/oauth","resource":"https://desk.example/mcp","clients":[{"id":"client","name":"Client","redirect_uris":["https://client.example/cb"]}]}`
	must(os.WriteFile(configFile, []byte(config), 0600))
	protocol, err := loadRemoteMCPFile(configFile, false, nil)
	must(err)
	state, err := store.ConfigureRemoteMCP(ctx, identity.SiteID, 0, true, protocol.Fingerprint())
	must(err)
	session := sha256.Sum256([]byte("workflow synthetic session"))
	browser := sha256.Sum256([]byte("workflow browser"))
	must(store.CreateUserSession(ctx, identity.SiteID, actor.UserID, actor.Version, session, time.Now().Add(time.Hour)))
	scopes := storage.AgentScopeNames()
	slices.Sort(scopes)
	challenge, err := oauthserver.PKCEChallenge(strings.Repeat("A", 43))
	must(err)
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
		SiteID: identity.SiteID, ID: uuid.New(), Generation: state.Generation, Configuration: protocol.Fingerprint(),
		BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(scopes, " "),
	})
	must(err)
	_, code, err := oauthserver.NewSecret(nil)
	must(err)
	connection, err := store.ApproveAgentConnection(ctx, storage.AgentApproval{
		SiteID: identity.SiteID, PendingID: pending.ID, ActorID: actor.UserID, SessionDigest: session, BrowserDigest: browser,
		Generation: state.Generation, Configuration: protocol.Fingerprint(), CodeDigest: code, ClientName: "Client", Scopes: scopes,
	})
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: identity.SiteID, ActorID: actor.UserID, SessionDigest: session, ExpectedEpoch: epoch}
	must(store.SetAgentDirectPublication(ctx, authority, connection, true))
	token, access, err := oauthserver.NewSecret(nil)
	must(err)
	_, refresh, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = store.ExchangeAgentCode(ctx, storage.AgentExchange{
		SiteID: identity.SiteID, Generation: state.Generation, Configuration: protocol.Fingerprint(), CodeDigest: code, AccessDigest: access, RefreshHash: refresh,
		ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: challenge,
	})
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	cfg := siteConfig{public: "https://public.example", admin: "https://desk.example", mailFrom: "site@workflow.test", privateFiles: t.TempDir(), themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile}
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "workflow-client", Version: "1"}, nil)
	httpClient := server.Client()
	httpClient.Transport = workflowTransport{httpClient.Transport, token}
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: httpClient}, nil)
	must(err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

type workflowArgs = map[string]any
type mcpWorkflow struct {
	t  *testing.T
	cs *mcp.ClientSession
}

func (w mcpWorkflow) call(name string, args workflowArgs) workflowArgs {
	w.t.Helper()
	if args == nil {
		args = workflowArgs{}
	}
	res, err := w.cs.CallTool(w.t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		w.t.Fatalf("%s: empty response", name)
	}
	raw := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		w.t.Fatalf("%s: %.450s", name, raw)
	}
	w.t.Log(name)
	var out any
	if err = json.Unmarshal([]byte(raw), &out); err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	if obj, ok := out.(workflowArgs); ok {
		return obj
	}
	return workflowArgs{"result": out}
}

func TestRemoteMCPWorkflowContract(t *testing.T) {
	cs := workflowClient(t)
	tools := map[string]bool{}
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools[tool.Name] = true
	}
	t.Logf("Discovered %d tools", len(tools))
	overview, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "pressprout://site/overview"})
	if err != nil || len(overview.Contents) == 0 {
		t.Fatalf("site overview: %v", err)
	}
	w := mcpWorkflow{t, cs}
	w.call("listTypes", nil)
	guide := w.call("get_writing_guide", workflowArgs{"locale": "en"})
	w.call("set_writing_guide", workflowArgs{"locale": "en", "instructions": "Explain workshop outcomes first.", "if_match": guide["etag"]})
	w.call("listLayouts", nil)
	w.call("listTaxonomyTerms", workflowArgs{"locale": "en"})
	t.Run("Mail", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		w.call("get_mail_health", nil)
		w.call("list_mail_templates", nil)
		m := w.call("get_mail_template", workflowArgs{"notification": "account.password_reset", "locale": "en"})
		mail := workflowArgs{"notification": m["notification"], "locale": m["locale"], "subject": "Studio account reset", "body": m["body"], "expected_version": m["version"]}
		w.call("save_mail_template", mail)
		if w.call("get_mail_template", workflowArgs{"notification": m["notification"], "locale": "en"})["subject"] != mail["subject"] {
			t.Fatal("mail template save was lost")
		}
		w.call("list_mail_queue", nil)
	})
	t.Run("Downloads", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		w.call("list_download_packages", nil)
		w.call("upload_media", workflowArgs{"name": "notes.txt", "data_base64": base64.StdEncoding.EncodeToString([]byte("Field notes\n"))})
	})
	t.Run("Publishing", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 640, 360))); err != nil {
			t.Fatal(err)
		}
		imageID := w.call("upload_media", workflowArgs{"name": "field-cover.png", "data_base64": base64.StdEncoding.EncodeToString(buf.Bytes())})["version_id"]
		w.call("set_media_editorial", workflowArgs{"version_id": imageID, "editorial": true})
		w.call("set_inline_rendition", workflowArgs{"version_id": imageID, "enabled": true})
		w.call("set_featured_rendition", workflowArgs{"version_id": imageID, "enabled": true})
		w.call("getMediaTexts", workflowArgs{"version_id": imageID, "locale": "en"})
		w.call("setMediaTexts", workflowArgs{"version_id": imageID, "locale": "en", "alt": "Field notes cover", "caption": "Workshop", "if_match": `"0"`})
		term := w.call("createTaxonomyTerm", workflowArgs{"locale": "en", "kind": "category", "label": "Workshops", "slug": "workshops"})
		def := workflowArgs{"namespace": "studio", "key": "workshop", "label": "Workshop", "fields": []workflowArgs{{"key": "venue", "label": "Venue", "kind": "text", "public": true}}}
		made := w.call("create_content_type", workflowArgs{"definition": def})
		typeID := made["definition"].(workflowArgs)["type_id"]
		schema := w.call("export_schema", workflowArgs{"type_id": typeID})
		def = schema["envelope"].(workflowArgs)["definition"].(workflowArgs)
		fields := def["fields"].([]any)
		fields[0].(workflowArgs)["group"] = "details"
		def["groups"] = []workflowArgs{{"key": "details", "title": "Workshop details"}}
		def["fields"] = append(fields, workflowArgs{"key": "seats", "label": "Seats", "kind": "integer", "group": "details", "public": true})
		w.call("update_content_type_schema", workflowArgs{"definition": def, "type_id": typeID, "expected_version": schema["version"]})
		w.call("typeSchema", workflowArgs{"type_id": typeID})
		schema = w.call("export_schema", workflowArgs{"type_id": typeID})
		fields = schema["envelope"].(workflowArgs)["definition"].(workflowArgs)["fields"].([]any)
		venueID := fields[0].(workflowArgs)["id"]
		seatsID := fields[1].(workflowArgs)["id"]
		values := []workflowArgs{
			{"field_id": venueID, "kind": "text", "state": "scalar", "text_value": "North Studio"},
			{"field_id": seatsID, "kind": "integer", "state": "scalar", "integer_value": 24},
		}
		doc := workflowArgs{"format": "pressprout.blocks", "version": 1, "blocks": []workflowArgs{
			{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": workflowArgs{"text": "Join the workshop."}},
			{"id": uuid.NewString(), "type": "core.image", "version": 1, "attrs": workflowArgs{"version_id": imageID, "alt": "Field notes cover", "caption": "Workshop"}},
		}}
		draft := w.call("createDraft", workflowArgs{"type_id": typeID, "locale": "en", "title": "Field notes", "slug": "field-notes", "body": doc, "featured_image_version_id": imageID, "term_ids": []any{term["term_id"]}, "values": values})
		id := draft["content_id"]
		articleArgs := workflowArgs{"content_id": id}
		article := w.call("get_article", articleArgs)
		changed := w.call("save_article", workflowArgs{"content_id": id, "changes": workflowArgs{"title": "Field notes workshop"}, "if_match": article["etag"]})
		w.call("publish", workflowArgs{"content_id": id, "revision": changed["summary"].(workflowArgs)["draft_revision"], "visibility": "public", "path": "/field-notes", "if_match": changed["etag"]})
		published := w.call("get_article", articleArgs)["article"].(workflowArgs)
		if published["path"] != "/field-notes" || published["title"] != "Field notes workshop" || published["published_revision"] != changed["summary"].(workflowArgs)["draft_revision"] {
			t.Fatal("published article did not match the edited revision")
		}
		stored := published["values"].([]any)
		if len(stored) != 2 || stored[0].(workflowArgs)["text_value"] != "North Studio" || stored[1].(workflowArgs)["integer_value"] != float64(24) {
			t.Fatal("custom fields did not survive the edit")
		}
		usage := w.call("list_media_version_usage", workflowArgs{"version_id": imageID, "scope": "public"})
		if len(usage["items"].([]any)) != 2 {
			t.Fatal("expected both inline and cover usage")
		}
		settings := w.call("getTypeSettings", workflowArgs{"type_id": typeID})["data"].(workflowArgs)
		w.call("set_type_settings", workflowArgs{"type_id": typeID, "expected_version": settings["version"], "settings": workflowArgs{"editor": "block", "plural_label": "Workshops"}})
		t.Run("Forms", func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			w.call("save_public_form", workflowArgs{"key": "booking", "title": "Book a workshop", "type_id": typeID, "locale": "en", "field_ids": []any{venueID, seatsID}, "enabled": true, "expected_version": 0})
			w.call("list_public_forms", nil)
		})
		t.Run("Navigation", func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			w.call("saveNavigationMenu", workflowArgs{"key": "workshops", "locale": "en", "name": "Workshop menu", "entries": []workflowArgs{{"label": "Field notes", "content_id": id}}, "if_match": `"0"`})
			w.call("getNavigationMenu", workflowArgs{"key": "workshops", "locale": "en"})
			w.call("getNavigationLocations", workflowArgs{"locale": "en"})
			w.call("assignNavigationLocations", workflowArgs{"locale": "en", "assignments": []workflowArgs{{"location": "primary", "menu_key": "workshops", "expected_menu_key": ""}}})
		})
		t.Run("Redirects", func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			w.call("set_article_redirect", workflowArgs{"content_id": id, "path": "/workshop-notes", "status": 301, "expected_version": published["version"]})
			w.call("list_article_redirects", articleArgs)
		})
		t.Run("SEO", func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			focus := w.call("getArticleSEOFocus", articleArgs)
			w.call("setArticleSEOFocus", workflowArgs{"content_id": id, "phrases": []string{"field notes"}, "if_match": focus["etag"]})
			cur := w.call("get_article", articleArgs)
			w.call("saveEditorialSEO", workflowArgs{"content_id": id, "patch": workflowArgs{"title": "Field notes at the North Studio"}, "if_match": cur["etag"]})
		})
		t.Run("Patterns", func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			w.call("create_block_pattern", workflowArgs{"title": "Workshop announcement", "document": doc})
			w.call("list_block_patterns", nil)
		})
	})
	t.Run("Reports", func(t *testing.T) {
		for _, name := range strings.Fields(`countManagedUsers count_articles_by_type getAnalyticsNotFound getAnalyticsOverview
            getAnalyticsSettings getAnalyticsSummary getConsentPolicies getConsentReceipts getConsentSettings
            getCrawlerReadiness getDiscussionSettings getGeneralSettings getMeasurementSettings
            getReadingSettings getSEOOverview getSearchSettings getSiteHealth getSiteSEOSettings
            get_cache_stats get_operational_settings get_page_tree get_permalink_bases get_queue_overview
            get_site_design get_theme_selection listAccountActivity listAnalyticsArticles listAnalyticsListings
            listAnalyticsReferrers listAnalyticsSearches listArticleFilters listArticles listEditorialReviews
            listEditorialSEODrafts listFormSubmissions listGrantCapabilities listManagedUserRoles
            listManagedUsers listMedia listMediaMonths listMediaSelections listPrefixRedirects
            listSiteRedirects list_audit_log list_diagnostic_traces list_not_found_report list_option_pages
            list_quality_queue list_queue_jobs list_recent_edits list_site_sections list_theme_releases
            list_webhooks`) {
			t.Run(name, func(t *testing.T) { mcpWorkflow{t, cs}.call(name, nil) })
		}
	})
}
