package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/mail"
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
	workflowMailWorker(t, store, identity.SiteID)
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

// Run the normal mail worker with a one-message loopback SMTP sink. It
// acknowledges only a test message for the fixture operator. The client
// observes delivery solely through list_mail_queue.
func workflowMailWorker(t *testing.T, store *storage.Store, site uuid.UUID) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	smtp, err := mail.NewSMTP(mail.SMTPConfig{Address: listener.Addr().String(), Mode: "plain", AllowLocalPlaintext: true})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); listener.Close(); workers.Wait() })
	workers.Go(func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		proto := textproto.NewConn(conn)
		_ = proto.PrintfLine("220 localhost")
		for {
			line, err := proto.ReadLine()
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO "), strings.HasPrefix(line, "HELO "), strings.HasPrefix(line, "MAIL FROM:<site@workflow.test>"), line == "RCPT TO:<owner@workflow.test>":
				_ = proto.PrintfLine("250 OK")
			case line == "DATA":
				_ = proto.PrintfLine("354 Proceed")
				body, err := proto.ReadDotBytes()
				if err != nil || len(body) == 0 {
					return
				}
				_ = proto.PrintfLine("250 OK")
			case line == "QUIT":
				_ = proto.PrintfLine("221 Bye")
				return
			default:
				_ = proto.PrintfLine("550 Unexpected envelope")
				return
			}
		}
	})
	workers.Go(func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				status, err := smtp.RunNext(ctx, store, site, uuid.Nil)
				if ctx.Err() != nil {
					return
				}
				if err != nil && !errors.Is(err, storage.ErrNotFound) {
					t.Error("mail delivery worker failed")
					return
				}
				if status.ID != uuid.Nil {
					return
				}
			}
		}
	})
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

// Read immutable bytes through MCP only. Use a deliberately short first
// range to check that continuation offsets refer to bytes, not base64 text.
func (w mcpWorkflow) download(file workflowArgs) []byte {
	w.t.Helper()
	var data []byte
	for {
		limit := 131072
		if len(data) == 0 {
			limit = 7
		}
		part := w.call("read_media_file", workflowArgs{"version_id": file["version_id"], "offset": len(data), "limit": limit})
		chunk, err := base64.StdEncoding.DecodeString(part["data_base64"].(string))
		if err != nil || len(chunk) == 0 || len(chunk) > limit || part["offset"] != float64(len(data)) || part["sha256"] != file["sha256"] || part["bytes"] != file["bytes"] {
			w.t.Fatal("inconsistent file chunk")
		}
		data = append(data, chunk...)
		if part["next_offset"] != float64(len(data)) || float64(len(data)) > file["bytes"].(float64) {
			w.t.Fatal("invalid download offset")
		}
		if part["eof"] == true {
			break
		}
	}
	digest := sha256.Sum256(data)
	if float64(len(data)) != file["bytes"] || hex.EncodeToString(digest[:]) != file["sha256"] {
		w.t.Fatal("download did not match the original checksum and size")
	}
	return data
}

func testMCPDownloads(t *testing.T, cs *mcp.ClientSession) {
	w := mcpWorkflow{t, cs}
	original := bytes.Repeat([]byte("Field notes\n"), 12000)
	first := w.call("upload_media", workflowArgs{"name": "notes.txt", "data_base64": base64.StdEncoding.EncodeToString(original)})
	second := w.call("upload_media", workflowArgs{"name": "dates.csv", "data_base64": base64.StdEncoding.EncodeToString([]byte("day,month\n5,June\n"))})
	if !bytes.Equal(w.download(first), original) {
		t.Fatal("file changed during transfer")
	}
	bundle := w.call("create_download_bundle", workflowArgs{"name": "workshop.zip", "version_ids": []any{first["version_id"], second["version_id"]}})
	archive := w.download(bundle)
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(z.File) != 2 {
		t.Fatal("expected a ZIP with two entries")
	}
	pack := w.call("create_download_package", workflowArgs{"label": "Workshop downloads", "version_ids": []any{first["version_id"]}})
	id := pack["package_id"]
	args := workflowArgs{"package_id": id}
	w.call("list_download_packages", nil)
	detail := w.call("add_download_file", workflowArgs{"package_id": id, "version_id": bundle["version_id"]})
	if len(detail["versions"].([]any)) != 2 || detail["public_url"] != nil {
		t.Fatal("package should contain two private files")
	}
	w.call("set_public_download", workflowArgs{"package_id": id, "expected_revision": detail["revision"], "version_id": bundle["version_id"]})
	live := w.call("get_download_package", args)
	if live["public_version_id"] != bundle["version_id"] || !strings.HasPrefix(live["public_url"].(string), "https://public.example/") {
		t.Fatal("missing public download URL")
	}
	w.call("get_download_statistics", args)
	withdrawn := w.call("set_public_download", workflowArgs{"package_id": id, "expected_revision": live["revision"], "withdraw": true})
	if withdrawn["public_url"] != nil || withdrawn["public_version_id"] != nil {
		t.Fatal("public download still selected")
	}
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
		sample := workflowArgs{"notification": m["notification"], "locale": "en", "body": m["body"], "subject": "Unsaved test"}
		if preview := w.call("preview_mail_template", sample); preview["subject"] != "Unsaved test" || len(preview["problems"].([]any)) != 0 {
			t.Fatal("unsaved template did not render")
		}
		delete(sample, "body")
		delete(sample, "subject")
		preview := w.call("preview_mail_template", sample)
		if preview["subject"] != mail["subject"] || !strings.Contains(preview["text"].(string), "https://desk.example/admin/#reset-password=sample-link-for-preview") || preview["html"] == "" {
			t.Fatal("effective mail template did not render")
		}
		queued := w.call("send_test_email", sample)
		deadline := time.Now().Add(6 * time.Second)
		for {
			items := w.call("list_mail_queue", nil)["items"].([]any)
			if len(items) != 1 || items[0].(workflowArgs)["mail_id"] != queued["mail_id"] {
				t.Fatal("missing or duplicate test message")
			}
			item := items[0].(workflowArgs)
			if item["state"] == "accepted" && item["outcome_code"] == "smtp_250" {
				break
			}
			if time.Now().After(deadline) || item["state"] == "failed" {
				t.Fatalf("loopback delivery failed: %v / %v", item["state"], item["outcome_code"])
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	t.Run("Downloads", func(t *testing.T) { testMCPDownloads(t, cs) })
	t.Run("Publishing", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 640, 360))); err != nil {
			t.Fatal(err)
		}
		cover := w.call("upload_media", workflowArgs{"name": "field-cover.png", "data_base64": base64.StdEncoding.EncodeToString(buf.Bytes())})
		imageID := cover["version_id"]
		if !bytes.Equal(buf.Bytes(), w.download(cover)) {
			t.Fatal("cover download mismatch")
		}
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
