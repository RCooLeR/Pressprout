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
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the disposable PostgreSQL schema test build overrides this fixture.
var workflowDatabase = ManagedTestDatabase

type workflowSession struct {
	*mcp.ClientSession
	calls map[string]int
	// The private files directory and the mirror let the downloads exercise
	// leave a file on the mirror alone.
	files  string
	mirror *privateS3Fixture
}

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
func workflowClients(t *testing.T) (*workflowSession, *workflowSession) {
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
	_, err = access.New(store).CreateUser(ctx, identity.SiteID, "workflow-reviewer", uuid.NewString(), access.Admin, "", false)
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	config := `{"issuer":"https://desk.example/oauth","resource":"https://desk.example/mcp","clients":[{"id":"client","name":"Client","redirect_uris":["https://client.example/cb"]}]}`
	must(os.WriteFile(configFile, []byte(config), 0600))
	protocol, err := loadRemoteMCPFile(configFile, false, nil)
	must(err)
	state, err := store.ConfigureRemoteMCP(ctx, identity.SiteID, 0, true, protocol.Fingerprint())
	must(err)
	authorize := func(username string, direct bool) string {
		actor, err := store.SiteUserCredential(ctx, identity.SiteID, username)
		must(err)
		session := sha256.Sum256([]byte(username + " synthetic session"))
		browser := sha256.Sum256([]byte(username + " browser"))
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
		if direct {
			must(store.SetAgentDirectPublication(ctx, authority, connection, true))
		}
		token, access, err := oauthserver.NewSecret(nil)
		must(err)
		_, refresh, err := oauthserver.NewSecret(nil)
		must(err)
		_, err = store.ExchangeAgentCode(ctx, storage.AgentExchange{
			SiteID: identity.SiteID, Generation: state.Generation, Configuration: protocol.Fingerprint(), CodeDigest: code, AccessDigest: access, RefreshHash: refresh,
			ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: challenge,
		})
		must(err)
		return token
	}
	owner, reviewer := authorize("workflow-owner", true), authorize("workflow-reviewer", false)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	cfg := siteConfig{public: "https://public.example", admin: "https://desk.example", mailFrom: "site@workflow.test", privateFiles: t.TempDir(), themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile}
	workflowIntegrations(t, store, identity.SiteID, &cfg)
	mirror, mirrorFile := newPrivateS3Fixture(t, identity.SiteID)
	cfg.downloadMirror, err = downloads.LoadS3Mirror(mirrorFile)
	must(err)
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	workflowMailWorker(t, store, identity.SiteID)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	calls := make(map[string]int)
	connect := func(token string) *workflowSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "workflow-client", Version: "1"}, nil)
		httpClient := *server.Client()
		httpClient.Transport = workflowTransport{httpClient.Transport, token}
		cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &httpClient}, nil)
		must(err)
		t.Cleanup(func() { _ = cs.Close() })
		return &workflowSession{cs, calls, cfg.privateFiles, mirror}
	}
	return connect(owner), connect(reviewer)
}

// Serve the two external integrations on loopback. Only transport routing
// changes. The site still downloads the file and sends real HTTPS requests.
type workflowRouting struct {
	http.RoundTripper
	host string
}

func (r workflowRouting) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "receiver.example.test" || req.URL.Scheme != "https" {
		return nil, errors.New("unexpected external destination")
	}
	clone := req.Clone(req.Context())
	clone.URL.Host = r.host
	return r.RoundTripper.RoundTrip(clone)
}

func workflowIntegrations(t *testing.T, store *storage.Store, site uuid.UUID, cfg *siteConfig) {
	var attempts atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/studio.txt":
			_, _ = io.WriteString(w, "Notes from the studio.\n")
		case r.Method == "POST" && r.URL.Path == "/events" && r.Header.Get("X-Pressprout-Event") == "webhook.test":
			if attempts.Add(1) <= 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(receiver.Close)
	local := receiver.Client()
	local.Transport = workflowRouting{local.Transport, receiver.Listener.Addr().String()}
	cfg.onRemoteMCP = func(s *remotemcp.Server) { s.MediaImportClient = local }
	pool := jobs.NewPool(store, site, "workflow")
	cfg.jobPool = pool
	pool.SetWebhookClient(local)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); pool.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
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
	cs *workflowSession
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
	content, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		w.t.Fatalf("%s: expected JSON text", name)
	}
	raw := content.Text
	if res.IsError {
		w.t.Fatalf("%s: %.450s", name, raw)
	}
	w.cs.calls[name]++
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

func testMCPDownloads(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	external := w.call("import_media_from_url", workflowArgs{"url": "https://receiver.example.test/studio.txt"})
	if string(w.download(external)) != "Notes from the studio.\n" {
		t.Fatal("imported media mismatch")
	}
	// One single-call upload cannot carry this file. Retry the initial part
	// with the same offset, then complete and download the registered version.
	large := bytes.Repeat([]byte("Pressprout\x00"), 200000)
	sum := sha256.Sum256(large)
	input := workflowArgs{"upload_id": uuid.NewString(), "name": "workshop.bin", "total_bytes": len(large), "sha256": hex.EncodeToString(sum[:])}
	const partSize = 2 << 20
	input["offset"] = 0
	input["data_base64"] = base64.StdEncoding.EncodeToString(large[:partSize])
	for range 2 {
		part := w.call("upload_media_chunk", input)
		if part["next_offset"] != float64(partSize) || part["complete"] != false {
			t.Fatal("unexpected partial upload progress")
		}
	}
	input["offset"] = partSize
	input["data_base64"] = base64.StdEncoding.EncodeToString(large[partSize:])
	done := w.call("upload_media_chunk", input)
	if done["complete"] != true || !bytes.Equal(large, w.download(done)) {
		t.Fatal("multipart file did not round trip")
	}

	original := bytes.Repeat([]byte("Field notes\n"), 12000)
	first := w.call("upload_media", workflowArgs{"name": "notes.txt", "data_base64": base64.StdEncoding.EncodeToString(original)})
	second := w.call("upload_media", workflowArgs{"name": "dates.csv", "data_base64": base64.StdEncoding.EncodeToString([]byte("day,month\n5,June\n"))})
	if !bytes.Equal(w.download(first), original) {
		t.Fatal("file changed during transfer")
	}
	// The bundle takes a member that only the mirror still holds, and the
	// mirror gets a copy of the new ZIP.
	local := filepath.Join(cs.files, second["sha256"].(string))
	dates, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	cs.mirror.putObject(second["sha256"].(string), dates)
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	bundle := w.call("create_download_bundle", workflowArgs{"name": "workshop.zip", "version_ids": []any{first["version_id"], second["version_id"]}})
	archive := w.download(bundle)
	if !bytes.Equal(cs.mirror.object(bundle["sha256"].(string)), archive) {
		t.Fatal("the mirror has no copy of the new bundle")
	}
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
	recent := w.call("get_download_statistics", args)
	// The documented bounds, written with an offset, cover the same transfers.
	zone := time.FixedZone("EET", 2*60*60)
	until := time.Now().Add(time.Hour).In(zone)
	bounded := w.call("get_download_statistics", workflowArgs{"package_id": id,
		"from": until.AddDate(0, 0, -7).Format(time.RFC3339), "until": until.Format(time.RFC3339)})
	for _, window := range []workflowArgs{recent, bounded} {
		delete(window, "from")
		delete(window, "until")
	}
	if !reflect.DeepEqual(recent, bounded) {
		t.Fatalf("statistics differ between the default and an explicit window: %v and %v", recent, bounded)
	}
	found := w.call("list_download_packages", workflowArgs{"search": "Workshop", "status": "active"})["items"].([]any)
	none := w.call("list_download_packages", workflowArgs{"search": "No such label"})["items"].([]any)
	if len(found) != 1 || len(none) != 0 {
		t.Fatalf("package search returned %d and %d packages", len(found), len(none))
	}
	withdrawn := w.call("set_public_download", workflowArgs{"package_id": id, "expected_revision": live["revision"], "withdraw": true})
	if withdrawn["public_url"] != nil || withdrawn["public_version_id"] != nil {
		t.Fatal("public download still selected")
	}
}

func testMCPFieldGroups(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	for _, location := range []string{"options", "category", "tag", "users"} {
		group := w.call("define_field_group", workflowArgs{"location": location, "key": "studio", "title": "Studio", "expected_version": 0,
			"fields": []workflowArgs{{"key": "city", "label": "City", "kind": "text"}}})
		found := w.call("getFieldGroup", workflowArgs{"location": location, "key": "studio"})
		if group["version"] != found["data"].(workflowArgs)["version"] {
			t.Fatalf("%s group version mismatch", location)
		}
	}
	args := workflowArgs{"key": "studio", "locale": "en"}
	edition := w.call("get_option_edition", args)
	field := edition["page"].(workflowArgs)["fields"].([]any)[0].(workflowArgs)
	w.call("save_option_edition", workflowArgs{"key": "studio", "locale": "en", "schema_version": edition["schema_version"], "expected_version": edition["version"],
		"values": []workflowArgs{{"field_id": field["id"], "kind": "text", "state": "scalar", "text_value": "Cambridge"}}})
	if got := w.call("get_option_edition", args)["values"].([]any); len(got) != 1 || got[0].(workflowArgs)["text_value"] != "Cambridge" {
		t.Fatal("option edition was not saved")
	}
}

func testMCPMedia(t *testing.T, cs *workflowSession, cover workflowArgs) {
	w := mcpWorkflow{t, cs}
	imageID := cover["version_id"]
	args := workflowArgs{"version_id": imageID}
	w.call("listMediaVersions", workflowArgs{"file_id": cover["file_id"]})
	w.call("mediaSelectionSummaries", workflowArgs{"version_ids": []any{imageID}})
	desc := w.call("getImageDescription", args)
	w.call("setImageDescription", workflowArgs{"version_id": imageID, "if_match": fmt.Sprintf(`"%v"`, desc["revision"]), "description": "Workshop cover"})
	rights := w.call("getMediaRights", args)
	w.call("saveMediaRights", workflowArgs{"version_id": imageID, "if_match": fmt.Sprintf(`"%v"`, rights["rights_revision"]), "creator": "Studio"})
	w.call("listMediaRightsHistory", args)
	now := time.Now().UTC()
	w.call("list_expiring_media_rights", workflowArgs{"from": now.Format(time.RFC3339), "to": now.AddDate(0, 0, 7).Format(time.RFC3339)})
	film := w.call("upload_media", workflowArgs{"name": "trailer.mp4", "data_base64": base64.StdEncoding.EncodeToString(mp4test.Movie(mp4test.Options{Width: 1280, Height: 720}))})["version_id"]
	captions := w.call("upload_media", workflowArgs{"name": "trailer.vtt", "data_base64": base64.StdEncoding.EncodeToString([]byte("WEBVTT\n\n00:00.000 --> 00:01.500\nField notes\n"))})["version_id"]
	w.call("set_public_video", workflowArgs{"version_id": film, "enabled": true})
	w.call("set_video_companions", workflowArgs{"version_id": film, "poster_version_id": imageID, "subtitles": []workflowArgs{{"version_id": captions, "locale": "en", "label": "English"}}})
	got := w.call("get_video_companions", workflowArgs{"version_id": film})
	if got["poster_version_id"] != imageID || len(got["subtitles"].([]any)) != 1 {
		t.Fatal("missing video poster or captions")
	}
}

func testMCPPage(t *testing.T, cs *workflowSession, types []any) {
	w := mcpWorkflow{t, cs}
	var pageID any
	for _, entry := range types {
		if entry.(workflowArgs)["key"] == "page" {
			pageID = entry.(workflowArgs)["type_id"]
		}
	}
	w.call("convertHTMLFragment", workflowArgs{"html": "<p>Our studios</p>"})
	page := w.call("createDraft", workflowArgs{"type_id": pageID, "locale": "en", "title": "Studio", "slug": "studio"})
	id := page["content_id"]
	args := workflowArgs{"content_id": id}
	t.Run("Schedule", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		now := time.Now().UTC()
		schedule := w.call("getSchedule", args)
		edit := w.call("get_article", args)
		w.call("schedule", workflowArgs{"content_id": id, "revision": page["draft_revision"], "if_match": edit["etag"], "expected_generation": schedule["generation"], "action": "publish", "visibility": "public", "path": "/studio", "timezone": "UTC", "due_at": now.Add(48 * time.Hour).Format(time.RFC3339)})
		w.call("list_editorial_calendar", workflowArgs{"from": now.Format(time.DateOnly), "through": now.AddDate(0, 0, 7).Format(time.DateOnly)})
		scheduled := w.call("getSchedule", args)
		w.call("cancelSchedule", workflowArgs{"content_id": id, "expected_generation": scheduled["generation"]})
	})
	t.Run("Tree", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		tree := w.call("get_page_tree", workflowArgs{"view": "full"})
		group := page["translation_group_id"]
		w.call("place_page_tree_node", workflowArgs{"group_id": group, "position": 0, "expected_version": tree["tree"].(workflowArgs)["version"]})
		tree = w.call("get_page_tree", workflowArgs{"view": "full"})
		w.call("save_site_section", workflowArgs{"key": "studio", "expected_tree_version": tree["tree"].(workflowArgs)["version"], "expected_version": 0, "root_group_id": group, "menu_key": "workshops"})
		section := w.call("get_site_section", workflowArgs{"key": "studio"})["section"].(workflowArgs)
		w.call("delete_site_section", workflowArgs{"key": "studio", "expected_version": section["version"]})
		tree = w.call("get_page_tree", workflowArgs{"view": "full"})
		w.call("remove_page_tree_node", workflowArgs{"group_id": group, "expected_version": tree["tree"].(workflowArgs)["version"]})
	})
	current := w.call("get_article", workflowArgs{"content_id": id, "view": "full"})["article"].(workflowArgs)
	w.call("createTranslation", workflowArgs{"content_id": id, "expected_version": current["version"], "source_revision": current["draft_revision"], "locale": "fr", "title": "Atelier", "slug": "atelier"})
	w.call("listTranslations", args)
}

func testMCPSettings(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	updates := []struct {
		name string
		args workflowArgs
	}{
		{"GeneralSettings", workflowArgs{"time_zone": "UTC", "date_format": "Y-m-d", "time_format": "H:i", "week_start": 0}},
		{"ReadingSettings", workflowArgs{"default_locale": "en", "locales": []workflowArgs{{"locale": "en"}, {"locale": "fr"}}, "posts_per_page": 12, "feed_items": 10, "feed_content": "excerpt"}},
		{"DiscussionSettings", workflowArgs{"client_limit": 8, "site_limit": 120}},
		{"AnalyticsSettings", workflowArgs{"not_found_monitor": true}},
		{"SearchSettings", workflowArgs{"mode": "keyword"}},
		{"MeasurementSettings", workflowArgs{"measurement_id": "", "enabled": false}},
		{"SiteSEOSettings", workflowArgs{"settings": workflowArgs{}}},
	}
	for _, setting := range updates {
		t.Run(setting.name, func(t *testing.T) {
			w := mcpWorkflow{t, cs}
			setting.args["if_match"] = w.call("get"+setting.name, nil)["etag"]
			w.call("set"+setting.name, setting.args)
		})
	}
	bases := w.call("get_permalink_bases", nil)
	w.call("save_permalink_bases", workflowArgs{"expected_version": bases["version"], "category_base": "topics", "tag_base": "tags", "search_base": "search", "feed_base": "updates"})
	design := w.call("get_site_design", nil)["design"].(workflowArgs)
	design["accent"] = "#126553"
	w.call("save_site_design", workflowArgs{"design": design})
	w.call("set_prefix_redirect", workflowArgs{"source": "/en/past/*", "target": "/en/events/*", "status": 301, "expected_version": 0})
	w.call("remove_prefix_redirect", workflowArgs{"source": "/en/past/*", "expected_version": 1})
	w.call("exportAnalytics", workflowArgs{"limit": 10})
}

func testMCPHistory(t *testing.T, cs *workflowSession, types []any) {
	w := mcpWorkflow{t, cs}
	draft := w.call("createDraft", workflowArgs{"type_id": types[0].(workflowArgs)["type_id"], "locale": "en", "title": "Lab notes", "slug": "lab-notes"})
	id := draft["content_id"]
	get := func() workflowArgs { return w.call("get_article", workflowArgs{"content_id": id, "view": "full"}) }
	w.call("save_article", workflowArgs{"content_id": id, "if_match": get()["etag"], "changes": workflowArgs{"title": "Draft two"}})
	w.call("restoreRevision", workflowArgs{"content_id": id, "revision": draft["draft_revision"], "expected_version": get()["article"].(workflowArgs)["version"]})
	restored := get()
	if restored["article"].(workflowArgs)["title"] != "Lab notes" {
		t.Fatal("revision was not restored")
	}
	w.call("publish", workflowArgs{"content_id": id, "if_match": restored["etag"], "revision": restored["article"].(workflowArgs)["draft_revision"], "visibility": "public", "path": "/lab-notes"})
	w.call("unpublish", workflowArgs{"content_id": id, "if_match": get()["etag"]})
	trashed := w.call("trashArticle", workflowArgs{"content_id": id, "if_match": get()["etag"]})
	w.call("restoreTrashedArticle", workflowArgs{"content_id": id, "if_match": fmt.Sprintf(`"%v"`, trashed["version"])})
	if get()["article"].(workflowArgs)["trashed"] != false {
		t.Fatal("article was not restored")
	}
}

func testMCPOperations(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	users := w.call("listManagedUsers", nil)
	if items, ok := users["items"].([]any); ok && len(items) > 0 {
		person := workflowArgs{"user_id": items[0].(workflowArgs)["user_id"]}
		w.call("getManagedUser", person)
		w.call("listManagedUserGrantHistory", person)
	}
	traces := w.call("list_diagnostic_traces", nil)["items"].([]any)
	if len(traces) == 0 {
		t.Fatal("missing MCP trace")
	}
	w.call("get_diagnostic_trace", workflowArgs{"trace_id": traces[0].(workflowArgs)["id"]})
	w.call("run_scheduled_task_now", workflowArgs{"task_key": "core.jobs.purge_settled"})
	hook := w.call("create_webhook", workflowArgs{"name": "Studio events", "target_url": "https://receiver.example.test/events", "events": []string{"webhook.test"}, "enabled": true})
	job := w.call("test_webhook", workflowArgs{"webhook_id": hook["webhook_id"]})
	id := workflowArgs{"job_id": job["job_id"]}
	wait := func(want string) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for {
			item := w.call("get_queue_job", id)["job"].(workflowArgs)
			if item["state"] == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("job state %v, expected %s", item["state"], want)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	wait("exhausted")
	w.call("retry_queue_job", id)
	wait("completed")
	deliveries := w.call("list_webhook_deliveries", workflowArgs{"webhook_id": hook["webhook_id"]})["items"].([]any)
	if len(deliveries) != 4 || deliveries[0].(workflowArgs)["status_code"] != float64(204) {
		t.Fatal("expected three failed attempts and one successful delivery")
	}
}

func testMCPLocalSettings(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	// Only an unassigned fixture role. Preserve the site's default notices and policy.
	role := workflowArgs{"id": "custom:studio", "label": "Studio", "capabilities": []string{"content"}}
	created := w.call("createManagedUserRole", role)
	role["if_match"] = created["etag"]
	role["label"] = "Studio staff"
	updated := w.call("updateManagedUserRole", role)
	w.call("deleteManagedUserRole", workflowArgs{"id": role["id"], "if_match": updated["etag"]})
	settings := w.call("getConsentSettings", nil)
	data := settings["data"].(workflowArgs)
	edit := workflowArgs{"if_match": settings["etag"]}
	for _, key := range []string{"notices", "choice_ttl_days", "receipt_retention_days", "services", "regional", "remember_until_change", "vendors"} {
		if value, exists := data[key]; exists {
			edit[key] = value
		}
	}
	w.call("setConsentSettings", edit)
}

func testMCPReview(t *testing.T, cs, reviewer *workflowSession, types []any) {
	author := mcpWorkflow{t, cs}
	editor := mcpWorkflow{t, reviewer}
	draft := author.call("createDraft", workflowArgs{"type_id": types[0].(workflowArgs)["type_id"], "locale": "en", "title": "Visiting the studio", "slug": "visiting"})
	id, rev := draft["content_id"], draft["draft_revision"]
	article := author.call("get_article", workflowArgs{"content_id": id})
	review := author.call("requestEditorialReview", workflowArgs{"content_id": id, "if_match": article["etag"], "revision": rev, "note": "Check the workshop details."})
	editor.call("appendEditorialReviewComment", workflowArgs{"content_id": id, "revision": rev, "request_id": review["data"].(workflowArgs)["id"], "body": "The details are current."})
	author.call("listEditorialReviewComments", workflowArgs{"content_id": id, "revision": rev})
	editor.call("decideEditorialReview", workflowArgs{"content_id": id, "revision": rev, "if_match": review["etag"], "decision": "approved"})
	pending := editor.call("purge_cache", nil)
	status := editor.call("get_approval_request", workflowArgs{"request_id": pending["request_id"]})
	if status["status"] != "pending" {
		t.Fatal("expected a pending cache request")
	}
	author.call("purge_cache", nil)
}

func testMCPTaxonomy(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	term := w.call("createTaxonomyTerm", workflowArgs{"kind": "tag", "locale": "en", "label": "Studio", "slug": "studio"})
	state := workflowArgs{"label": "Studio", "slug": "studio", "description": "", "parent_id": uuid.Nil.String()}
	w.call("updateTaxonomyTerm", workflowArgs{"term_id": term["term_id"], "kind": "tag", "locale": "en", "label": "Studio lab", "slug": "studio-lab", "expected_state": state})
	state["label"], state["slug"] = "Studio lab", "studio-lab"
	w.call("deleteTaxonomyTerm", workflowArgs{"term_id": term["term_id"], "locale": "en", "expected_state": state})
}

func testMCPPartialValueEdits(t *testing.T, cs, peer *workflowSession) {
	w := mcpWorkflow{t, cs}
	callError := func(session *workflowSession, name string, args workflowArgs) (string, map[string]any) {
		t.Helper()
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s transport error: %v", name, err)
		}
		if !res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s: expected tool error, got %+v", name, res)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		var sc map[string]any
		if res.StructuredContent != nil {
			raw, _ := json.Marshal(res.StructuredContent)
			_ = json.Unmarshal(raw, &sc)
		}
		return text, sc
	}

	fBlocks, fStmt, fTitle, fNote, fSummary := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	createdType := w.call("create_content_type", workflowArgs{
		"definition": workflowArgs{
			"namespace": "site", "key": "briefing", "label": "Briefings",
			"fields": []workflowArgs{
				{"id": fSummary, "key": "summary", "kind": "text"},
				{"id": fBlocks, "key": "blocks", "kind": "container", "layout": "blocks", "one_layout": true, "max_rows": 3},
				{"id": fStmt, "parent_id": fBlocks, "key": "statement", "kind": "container", "layout": "statement"},
				{"id": fTitle, "parent_id": fStmt, "key": "title", "kind": "text", "required": true},
				{"id": fNote, "parent_id": fStmt, "key": "note", "kind": "text"},
			},
		},
	})
	typeID := createdType["definition"].(workflowArgs)["type_id"].(string)

	row0, lay0, row1, lay1 := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	draft := w.call("createDraft", workflowArgs{
		"type_id": typeID, "locale": "en", "title": "Grant totals", "slug": "grant-totals",
		"values": []workflowArgs{
			{"field_id": fSummary, "state": "scalar", "kind": "text", "text_value": "Unchanged summary"},
			{"value_id": row0, "field_id": fBlocks, "state": "container", "kind": "container", "layout": "blocks"},
			{"value_id": lay0, "field_id": fStmt, "parent_value_id": row0, "state": "container", "kind": "container", "layout": "statement"},
			{"field_id": fTitle, "parent_value_id": lay0, "state": "scalar", "kind": "text", "text_value": "Over 5 million awarded grants"},
			{"field_id": fNote, "parent_value_id": lay0, "state": "scalar", "kind": "text", "text_value": "Footnote zero"},
			{"value_id": row1, "field_id": fBlocks, "state": "container", "kind": "container", "layout": "blocks"},
			{"value_id": lay1, "field_id": fStmt, "parent_value_id": row1, "state": "container", "kind": "container", "layout": "statement"},
			{"field_id": fTitle, "parent_value_id": lay1, "state": "scalar", "kind": "text", "text_value": "Second 5 million reference"},
		},
	})
	contentID := draft["content_id"].(string)

	// 1. view=content -> set_values directly with returned value_id (no other call needed).
	contentView := w.call("get_article", workflowArgs{"content_id": contentID, "view": "content"})
	etag1 := contentView["etag"].(string)
	blocks := contentView["blocks"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks in view=content, got %d", len(blocks))
	}
	block0 := blocks[0].(workflowArgs)
	title0ID := block0["title"].(workflowArgs)["id"].(string)
	note0ID := block0["note"].(workflowArgs)["id"].(string)

	// get_article(block=...) and get_article(find=...)
	singleBlock := w.call("get_article", workflowArgs{"content_id": contentID, "block": block0["id"]})
	if singleBlock["block"].(workflowArgs)["id"] != block0["id"] {
		t.Fatalf("unexpected single block response: %+v", singleBlock)
	}
	found := w.call("get_article", workflowArgs{"content_id": contentID, "find": "5 million"})
	matches := found["matches"].([]any)
	if len(matches) != 2 || matches[0].(workflowArgs)["value_id"] != title0ID {
		t.Fatalf("unexpected find matches: %+v", matches)
	}

	// Capture untouched values before partial save to confirm byte-for-byte preservation.
	beforeFull := w.call("get_article", workflowArgs{"content_id": contentID, "view": "full"})
	beforeVals := beforeFull["article"].(workflowArgs)["values"].([]any)

	// Save single text update using ID directly from view=content.
	saved1 := w.call("save_article", workflowArgs{
		"content_id": contentID, "if_match": etag1,
		"changes": workflowArgs{
			"set_values": []workflowArgs{
				{"value_id": title0ID, "text_value": "Over 6 million awarded grants"},
			},
		},
	})
	etag2 := saved1["etag"].(string)
	if saved1["updated_count"] != float64(1) {
		t.Fatalf("expected 1 updated value: %+v", saved1)
	}

	// Second agent with the same stale etag1 gets stale_version, nothing mixed.
	_, stale := callError(peer, "save_article", workflowArgs{
		"content_id": contentID, "if_match": etag1,
		"changes": workflowArgs{"set_values": []workflowArgs{{"value_id": note0ID, "text_value": "Stale edit"}}},
	})
	if stale["code"] != "stale_version" {
		t.Fatalf("expected stale_version for concurrent agent, got %+v", stale)
	}

	afterFull := w.call("get_article", workflowArgs{"content_id": contentID, "view": "full"})
	afterVals := afterFull["article"].(workflowArgs)["values"].([]any)
	if len(afterVals) != len(beforeVals) {
		t.Fatalf("value count changed: %d vs %d", len(afterVals), len(beforeVals))
	}
	for i := range beforeVals {
		bv, av := beforeVals[i].(workflowArgs), afterVals[i].(workflowArgs)
		// The compact view writes the last eight characters of an ID.
		if strings.HasSuffix(bv["value_id"].(string), title0ID) {
			if av["text_value"] != "Over 6 million awarded grants" {
				t.Fatalf("target value not updated: %+v", av)
			}
			continue
		}
		if !reflect.DeepEqual(bv, av) {
			t.Fatalf("untouched value %d changed:\n got: %+v\nwant: %+v", i, av, bv)
		}
	}

	// 2. Add block between two others, verify max_rows=3 refusal on 4th block, then remove a block.
	saved2 := w.call("save_article", workflowArgs{
		"content_id": contentID, "if_match": etag2,
		"changes": workflowArgs{
			"add_values": []workflowArgs{
				{"field_id": fStmt, "after": block0["id"], "children": []workflowArgs{{"field_id": fTitle, "text_value": "Middle block"}}},
			},
		},
	})
	etag3 := saved2["etag"].(string)
	if len(saved2["added_values"].([]any)) != 3 {
		t.Fatalf("expected 3 added values (row+layout+title), got %+v", saved2["added_values"])
	}
	errMsg, errDetail := callError(cs, "save_article", workflowArgs{
		"content_id": contentID, "if_match": etag3,
		"changes": workflowArgs{
			"add_values": []workflowArgs{
				{"field_id": fStmt, "children": []workflowArgs{{"field_id": fTitle, "text_value": "Fourth block"}}},
			},
		},
	})
	if errDetail["field"] != "/changes/add_values/0" || !strings.Contains(errMsg, "maximum") {
		t.Fatalf("expected max_rows refusal at /changes/add_values/0, got %q %+v", errMsg, errDetail)
	}

	// Removing required field is refused with pointer /changes/remove_values/0.
	errMsg, errDetail = callError(cs, "save_article", workflowArgs{
		"content_id": contentID, "if_match": etag3,
		"changes":    workflowArgs{"remove_values": []any{title0ID}},
	})
	if errDetail["field"] != "/changes/remove_values/0" || !strings.Contains(errMsg, "required") {
		t.Fatalf("expected required-field refusal at /changes/remove_values/0, got %q %+v", errMsg, errDetail)
	}

	// Removing block 1 by layout ID removes row + layout + title (3 values).
	saved3 := w.call("save_article", workflowArgs{
		"content_id": contentID, "if_match": etag3,
		"changes":    workflowArgs{"remove_values": []any{lay1}},
	})
	etag4 := saved3["etag"].(string)
	if saved3["removed_count"] != float64(3) {
		t.Fatalf("expected removed_count=3, got %+v", saved3)
	}

	// 3. Bug 16: flat changes.values adding a new optional note inside the middle block without value_id.
	currentFull := w.call("get_article", workflowArgs{"content_id": contentID, "view": "full"})
	currentVals := currentFull["article"].(workflowArgs)["values"].([]any)
	// Find the middle block's layout container ID.
	var middleLayoutID string
	for _, rawVal := range currentVals {
		v := rawVal.(workflowArgs)
		if v["field_id"] == fStmt && v["value_id"] != lay0 {
			middleLayoutID = v["value_id"].(string)
			break
		}
	}
	if middleLayoutID == "" {
		t.Fatal("middle block layout ID not found")
	}
	withNewNote := append(slices.Clone(currentVals), workflowArgs{
		"field_id": fNote, "parent_value_id": middleLayoutID, "state": "scalar", "kind": "text", "text_value": "Added without value_id",
	})
	saved4 := w.call("save_article", workflowArgs{
		"content_id": contentID, "if_match": etag4,
		"changes":    workflowArgs{"values": withNewNote},
	})
	etag5 := saved4["etag"].(string)
	if len(saved4["added_values"].([]any)) != 1 {
		t.Fatalf("expected allocated value_id in answer for Bug 16, got %+v", saved4)
	}

	// Bug 16: sending an existing single-value field again without value_id must be refused (no silent duplicate).
	withDupSummary := append(slices.Clone(currentVals), workflowArgs{
		"field_id": fSummary, "state": "scalar", "kind": "text", "text_value": "Duplicate summary",
	})
	errMsg, _ = callError(cs, "save_article", workflowArgs{
		"content_id": contentID, "if_match": etag5,
		"changes":    workflowArgs{"values": withDupSummary},
	})
	if !strings.Contains(errMsg, "duplicate") {
		t.Fatalf("expected duplicate refusal for single-value field, got %q", errMsg)
	}
}

func TestRemoteMCPWorkflowContract(t *testing.T) {
	cs, reviewer := workflowClients(t)
	tools := map[string]bool{}
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools[tool.Name] = true
	}
	t.Logf("Discovered %d tools", len(tools))
	if _, err := cs.ListPrompts(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.ListResources(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	overview, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "pressprout://site/overview"})
	if err != nil || len(overview.Contents) == 0 {
		t.Fatalf("site overview: %v", err)
	}
	w := mcpWorkflow{t, cs}
	types := w.call("listTypes", nil)["items"].([]any)
	guide := w.call("get_writing_guide", workflowArgs{"locale": "en"})
	w.call("set_writing_guide", workflowArgs{"locale": "en", "instructions": "Explain workshop outcomes first.", "if_match": guide["etag"]})
	w.call("listLayouts", nil)
	w.call("listTaxonomyTerms", workflowArgs{"locale": "en"})
	t.Run("FieldGroups", func(t *testing.T) { testMCPFieldGroups(t, cs) })
	t.Run("Mail", func(t *testing.T) { testMCPMail(t, cs) })
	t.Run("Downloads", func(t *testing.T) { testMCPDownloads(t, cs) })
	t.Run("Publishing", func(t *testing.T) { testMCPPublishing(t, cs) })
	t.Run("Settings", func(t *testing.T) { testMCPSettings(t, cs) })
	t.Run("Review", func(t *testing.T) { testMCPReview(t, cs, reviewer, types) })
	t.Run("Taxonomy", func(t *testing.T) { testMCPTaxonomy(t, cs) })
	t.Run("History", func(t *testing.T) { testMCPHistory(t, cs, types) })
	t.Run("LocalSettings", func(t *testing.T) { testMCPLocalSettings(t, cs) })
	t.Run("Operations", func(t *testing.T) { testMCPOperations(t, cs) })
	t.Run("Pages", func(t *testing.T) { testMCPPage(t, cs, types) })
	t.Run("Campaign", func(t *testing.T) { testMCPCampaign(t, cs, types) })
	t.Run("PartialValueEdits", func(t *testing.T) { testMCPPartialValueEdits(t, cs, reviewer) })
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
            listSiteRedirects list_audit_log list_diagnostic_traces list_gardens list_not_found_report list_option_pages
            list_quality_queue list_queue_jobs list_recent_edits list_site_sections list_theme_releases
            list_webhooks`) {
			t.Run(name, func(t *testing.T) { mcpWorkflow{t, cs}.call(name, nil) })
		}
	})

	var calls int
	for name := range tools {
		calls += cs.calls[name]
		if cs.calls[name] == 0 {
			t.Errorf("no successful MCP call for %s", name)
		}
	}
	t.Logf("Completed %d calls across %d of %d advertised tools", calls, len(cs.calls), len(tools))
}

func testMCPCampaign(t *testing.T, cs *workflowSession, types []any) {
	w := mcpWorkflow{t, cs}
	var pages []workflowArgs
	for _, slug := range []string{"spring-program", "spring-tickets"} {
		draft := w.call("createDraft", workflowArgs{"type_id": types[0].(workflowArgs)["type_id"], "locale": "en", "title": "Spring at the studio", "slug": slug})
		pages = append(pages, workflowArgs{"content_id": draft["content_id"], "path": "/" + slug})
	}
	proposed := w.call("propose_campaign", workflowArgs{"title": "Spring program", "pages": pages})
	campaign := w.call("get_campaign", workflowArgs{"campaign_id": proposed["campaign_id"]})
	if len(campaign["pages"].([]any)) != 2 {
		t.Fatalf("campaign = %+v", campaign)
	}
	w.call("list_campaigns", nil)
}

func testMCPMail(t *testing.T, cs *workflowSession) {
	w := mcpWorkflow{t, cs}
	w.call("get_mail_health", nil)
	w.call("list_mail_templates", nil)
	m := w.call("get_mail_template", workflowArgs{"notification": "account.password_reset", "locale": "en"})
	const design = templates.MJMLPrefix + `<mjml><mj-body><mj-section><mj-column>
		<mj-text>Reset within {{expires_minutes}} minutes.</mj-text>
		<mj-button href="{{reset_link}}">Reset now</mj-button>
	</mj-column></mj-section></mj-body></mjml>`
	mail := workflowArgs{"notification": m["notification"], "locale": m["locale"], "subject": "Studio account reset", "body": design, "expected_version": m["version"]}
	w.call("save_mail_template", mail)
	if w.call("get_mail_template", workflowArgs{"notification": m["notification"], "locale": "en"})["subject"] != mail["subject"] {
		t.Fatal("mail template save was lost")
	}
	sample := workflowArgs{"notification": m["notification"], "locale": "en", "body": m["body"], "subject": "Unsaved test"}
	if preview := w.call("preview_mail_template", sample); preview["subject"] != "Unsaved test" || len(preview["problems"].([]any)) != 0 {
		t.Fatal("unsaved template did not render")
	}
	sample["body"] = templates.MJMLPrefix + "<mjml/>"
	if invalid := w.call("preview_mail_template", sample); len(invalid["problems"].([]any)) == 0 || invalid["text"] != "" || invalid["html"] != "" {
		t.Fatal("invalid design produced a preview")
	}
	delete(sample, "body")
	delete(sample, "subject")
	preview := w.call("preview_mail_template", sample)
	const resetLink = "https://desk.example/admin/#reset-password=sample-link-for-preview"
	if preview["subject"] != mail["subject"] || len(preview["problems"].([]any)) != 0 ||
		!strings.Contains(preview["text"].(string), resetLink) || strings.Contains(preview["text"].(string), "<mj-") ||
		!strings.Contains(preview["html"].(string), `href="`+resetLink+`"`) {
		t.Fatal("effective mail design did not render both alternatives")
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
}

func testMCPPublishing(t *testing.T, cs *workflowSession) {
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
	// Visual inspection returns an MCP ImageContent block + metadata JSON by default for raster images.
	imgRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_media_file", Arguments: workflowArgs{"version_id": imageID}})
	if err != nil || imgRes.IsError || len(imgRes.Content) != 2 {
		t.Fatalf("read_media_file image inspection failed: err=%v res=%+v", err, imgRes)
	}
	imgBlock, ok := imgRes.Content[0].(*mcp.ImageContent)
	if !ok || imgBlock.MIMEType != "image/jpeg" {
		t.Fatalf("expected JPEG ImageContent, got %T", imgRes.Content[0])
	}
	decodedPreview, err := jpeg.Decode(bytes.NewReader(imgBlock.Data))
	if err != nil || decodedPreview.Bounds().Size() != image.Pt(640, 360) {
		t.Fatalf("unexpected inspection preview: err=%v bounds=%v", err, decodedPreview)
	}
	rawBytes := w.call("read_media_file", workflowArgs{"version_id": imageID, "format": "bytes"})
	if rawBytes["data_base64"] == nil || rawBytes["detected_type"] != "image/png" {
		t.Fatalf("format=bytes did not return raw bytes: %+v", rawBytes)
	}
	emptyRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "upload_media", Arguments: workflowArgs{"name": "zero.txt", "data_base64": ""}})
	if err != nil || !emptyRes.IsError || !strings.Contains(emptyRes.Content[0].(*mcp.TextContent).Text, "The file is empty.") {
		t.Fatalf("empty upload_media did not report empty file: err=%v res=%+v", err, emptyRes)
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
	fullSchema := w.call("typeSchema", workflowArgs{"type_id": typeID, "view": "full"})
	summarySchema := w.call("typeSchema", workflowArgs{"type_id": typeID, "view": "summary"})
	if summarySchema["etag"] != fullSchema["etag"] {
		t.Fatalf("summary etag %v != full etag %v", summarySchema["etag"], fullSchema["etag"])
	}
	schema = w.call("export_schema", workflowArgs{"type_id": typeID})
	fields = schema["envelope"].(workflowArgs)["definition"].(workflowArgs)["fields"].([]any)
	venueID := fields[0].(workflowArgs)["id"]
	seatsID := fields[1].(workflowArgs)["id"]
	// Invalid field value on createDraft reports the exact field key and reason.
	badFieldRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "createDraft", Arguments: workflowArgs{
		"type_id": typeID, "locale": "en", "title": "Bad field", "slug": "bad-field",
		"values": []workflowArgs{{"field_id": seatsID, "kind": "integer", "state": "scalar", "text_value": "wrong"}},
	}})
	if err != nil || !badFieldRes.IsError || !strings.Contains(badFieldRes.Content[0].(*mcp.TextContent).Text, "seats") {
		t.Fatalf("createDraft invalid field did not name field: err=%v res=%+v", err, badFieldRes)
	}
	// Unknown JSON key on createDraft reports exact JSON pointer.
	badKeyRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "createDraft", Arguments: workflowArgs{
		"type_id": typeID, "locale": "en", "titel": "Typo",
	}})
	if err != nil || !badKeyRes.IsError || !strings.Contains(badKeyRes.Content[0].(*mcp.TextContent).Text, "/titel") {
		t.Fatalf("createDraft unknown field did not report /titel: err=%v res=%+v", err, badKeyRes)
	}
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
	published := w.call("get_article", workflowArgs{"content_id": id, "view": "full"})["article"].(workflowArgs)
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
	t.Run("Media", func(t *testing.T) { testMCPMedia(t, cs, cover) })
	t.Run("ArticleTools", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		for _, name := range strings.Fields("getAnalyticsArticle getDiscussionPolicy listDiscussion listArticleEditorialReviews listEligibleEditorialReviewers list_article_reference_usage get_article_quality_policy check_article_quality list_article_quality_findings") {
			w.call(name, articleArgs)
		}
		w.call("listEditorialModuleFields", workflowArgs{"type_id": typeID})
		policy := w.call("getDiscussionPolicy", articleArgs)
		w.call("setDiscussionPolicy", workflowArgs{"content_id": id, "comments_open": true, "if_match": policy["etag"]})
		w.call("submit_discussion", workflowArgs{"content_id": id, "request_id": uuid.NewString(), "author_name": "Workshop participant", "body": "Will there be time for questions?"})
		comments := w.call("listDiscussion", workflowArgs{"content_id": id, "status": "pending"})["items"].([]any)
		if len(comments) != 1 {
			t.Fatal("expected one pending comment")
		}
		comment := comments[0].(workflowArgs)
		w.call("moderateDiscussion", workflowArgs{"content_id": id, "comment_id": comment["id"], "status": "approved", "if_match": fmt.Sprintf(`"%v"`, comment["version"])})
		quality := w.call("get_article_quality_policy", articleArgs)
		w.call("set_article_quality_policy", workflowArgs{"content_id": id, "review_due_at": time.Now().UTC().AddDate(0, 1, 0).Format(time.RFC3339), "if_match": quality["etag"]})
		w.call("taxonomyTermUsage", workflowArgs{"term_id": term["term_id"], "locale": "en"})
		w.call("listTaxonomyAliases", workflowArgs{"term_id": term["term_id"], "locale": "en"})
		w.call("listTaxonomyTranslations", workflowArgs{"term_id": term["term_id"]})
		for _, name := range strings.Fields("listReadingTargets listNavigationMenus list_reusable_sections") {
			w.call(name, workflowArgs{"locale": "en"})
		}
	})
	t.Run("Forms", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		unused := w.call("save_public_form", workflowArgs{"key": "unused", "title": "Enquiries", "type_id": typeID, "locale": "en", "field_ids": []any{venueID}, "enabled": false, "expected_version": 0})
		w.call("delete_public_form", workflowArgs{"key": "unused", "expected_version": unused["version"]})
		form := w.call("save_public_form", workflowArgs{"key": "booking", "title": "Book a workshop", "type_id": typeID, "locale": "en", "field_ids": []any{venueID, seatsID}, "enabled": true, "expected_version": 0})
		w.call("list_public_forms", nil)
		submission := workflowArgs{"key": "booking", "version": form["version"], "submission_id": uuid.NewString(), "fields": map[string]string{venueID.(string): "East Studio", seatsID.(string): "12"}}
		receipt := w.call("submit_public_form", submission)
		if replay := w.call("submit_public_form", submission); replay["submission_id"] != receipt["submission_id"] {
			t.Fatal("form retry created a duplicate")
		}
		w.call("getFormSubmission", workflowArgs{"form_key": "booking", "submission_id": receipt["submission_id"]})
		w.call("createDraftFromFormSubmission", workflowArgs{"form_key": "booking", "submission_id": receipt["submission_id"], "title": "East studio", "slug": "east-studio", "locale": "en"})
	})
	t.Run("Navigation", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		unused := w.call("saveNavigationMenu", workflowArgs{"key": "unused", "locale": "en", "name": "Unused menu", "entries": []workflowArgs{{"label": "Studio", "url": "/studio"}}, "if_match": `"0"`})
		w.call("deleteNavigationMenu", workflowArgs{"key": "unused", "locale": "en", "if_match": unused["etag"]})
		w.call("saveNavigationMenu", workflowArgs{"key": "workshops", "locale": "en", "name": "Workshop menu", "entries": []workflowArgs{{"label": "Field notes", "content_id": id}}, "if_match": `"0"`})
		w.call("getNavigationMenu", workflowArgs{"key": "workshops", "locale": "en"})
		w.call("getNavigationLocations", workflowArgs{"locale": "en"})
		w.call("assignNavigationLocations", workflowArgs{"locale": "en", "assignments": []workflowArgs{{"location": "primary", "menu_key": "workshops", "expected_menu_key": ""}}})
	})
	t.Run("Redirects", func(t *testing.T) {
		w := mcpWorkflow{t, cs}
		w.call("set_article_redirect", workflowArgs{"content_id": id, "path": "/workshop-notes", "status": 301, "expected_version": published["version"]})
		redirects := w.call("list_article_redirects", articleArgs)["page"].(workflowArgs)
		w.call("delete_article_redirect", workflowArgs{"content_id": id, "path": "/workshop-notes", "expected_version": redirects["version"]})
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
		pattern := w.call("create_block_pattern", workflowArgs{"title": "Workshop announcement", "document": doc})
		w.call("list_block_patterns", nil)
		saved := pattern["pattern"].(workflowArgs)
		w.call("rename_block_pattern", workflowArgs{"pattern_id": saved["id"], "title": "Field notes announcement", "expected_version": saved["version"]})
		renamed := w.call("get_block_pattern", workflowArgs{"pattern_id": saved["id"]})["pattern"].(workflowArgs)
		w.call("delete_block_pattern", workflowArgs{"pattern_id": saved["id"], "expected_version": renamed["version"]})
	})
}
