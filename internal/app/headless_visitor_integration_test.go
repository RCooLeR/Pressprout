package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestHeadlessVisitorWorkflowsNative uses an explicitly provisioned disposable
// CMS and a separate browser origin. Its control routes exist only in this test.
func TestHeadlessVisitorWorkflowsNative(t *testing.T) {
	browser := os.Getenv("PRESSPROUT_TEST_VISITOR_BROWSER")
	if browser == "" {
		t.Skip("requires the private visitor Chromium fixture")
	}
	engine, dsn := ManagedTestDatabase(t)
	if engine != storage.PostgreSQL {
		t.Skip("focused visitor fixture uses PostgreSQL")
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
	defer store.Close()
	counts, err := sql.Open("pgx", dsn)
	must(err)
	defer counts.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "visitor", Key: "story", Label: "Story"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en", SiteProfile: storage.SiteProfile{SiteTitle: "Visitor Reading Room", Tagline: "Read, respond and join the conversation"}}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"A story from the local native CMS."}}]}`)
	story, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Letters from the reading room", Slug: "letters", Body: body})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: story.ContentID, ActorID: actor, ExpectedVersion: story.Version}, HostID: host, Revision: story.Revision, Path: "/en/letters", Visibility: "public"})
	must(err)
	_, err = store.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{SiteID: site, ContentID: story.ContentID, ActorID: actor, CommentsOpen: true})
	must(err)
	must(store.SubmitDiscussion(ctx, storage.DiscussionSubmission{SiteID: site, HostID: host, ContentID: story.ContentID, RequestID: uuid.New(), AuthorName: "The editor", Body: "What stayed with you after reading?", ClientIP: netip.MustParseAddr("192.0.2.40")}))
	pending, err := store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: story.ContentID, Status: storage.DiscussionPending})
	must(err)
	_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: story.ContentID, ID: pending.Comments[0].ID, ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: pending.Comments[0].Version})
	must(err)
	for index := 1; index <= 5; index++ {
		must(store.SubmitDiscussion(ctx, storage.DiscussionSubmission{SiteID: site, HostID: host, ContentID: story.ContentID, RequestID: uuid.New(), AuthorName: fmt.Sprintf("Reader %d", index), Body: fmt.Sprintf("A note from reader %d.", index), ClientIP: netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", 50+index))}))
		page, err := store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: story.ContentID, Status: storage.DiscussionPending})
		must(err)
		value := page.Comments[0]
		_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: story.ContentID, ID: value.ID, ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: value.Version})
		must(err)
	}
	formType, reference, name, amount, followup, channel, topics, details, note := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	channels, err := storage.NewFieldChoices([]storage.FieldChoice{{Value: "", Label: "No contact"}, {Value: "mail", Label: "By mail"}})
	must(err)
	choices, err := storage.NewFieldChoices([]storage.FieldChoice{{Value: "", Label: "No topic"}, {Value: "field", Label: "Field notes"}})
	must(err)
	condition, err := storage.NewFieldConditions([][]storage.FieldPredicate{{{Controller: channel, Operator: storage.FieldEqual, Value: "mail"}}})
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: formType, Namespace: "visitor", Key: "response", Label: "Reader response", Fields: []storage.FieldDefinition{
		{ID: reference, Key: "reference", Label: "Reference number", Kind: "integer", Required: true},
		{ID: name, Key: "name", Label: "Name", Kind: "text", Required: true, MaxLength: 8},
		{ID: amount, Key: "amount", Label: "Precise amount", Kind: "decimal"},
		{ID: followup, Key: "followup", Label: "Follow-up", Kind: "boolean"},
		{ID: channel, Key: "channel", Label: "Contact preference", Kind: "text", Choices: channels},
		{ID: topics, Key: "topics", Label: "Topics", Kind: "json", ChoiceList: true, Choices: choices},
		{ID: details, Key: "details", Label: "Mail details", Kind: "text", Required: true, Conditions: condition},
		{ID: note, Key: "note", Label: "Short note", Kind: "text", MaxLength: 1},
	}}))
	definition := storage.FormDefinition{Key: "reading-note", Title: "Share a reading note", Locale: "en", TypeID: formType, FieldIDs: []uuid.UUID{reference, name, amount, followup, channel, topics, details, note}, Enabled: true, NotifyFrom: "desk@example.test", NotifyTo: "review@example.test"}
	formVersion, err := store.SaveForm(ctx, site, 0, definition)
	must(err)
	frontend, api := httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil)
	defer frontend.Close()
	defer api.Close()
	frontendOrigin, apiOrigin := "http://"+frontend.Listener.Addr().String(), "http://"+api.Listener.Addr().String()
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	native, err := siteHandler(ctx, site, host, store, siteConfig{public: apiOrigin, themesDir: t.TempDir(), publicContentAPIOrigins: []string{frontendOrigin}, publicFormOrigins: []string{frontendOrigin}, publicDiscussionOrigins: []string{frontendOrigin}})
	must(err)
	var dropForm, dropComment, delayMore atomic.Bool
	var refusedCredentials atomic.Int32
	api.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visitor := r.Method == "POST" && (strings.HasPrefix(r.URL.Path, "/_pressprout/forms/") || strings.HasPrefix(r.URL.Path, httpserver.DiscussionPrefix))
		if (visitor || strings.HasPrefix(r.URL.Path, httpserver.ContentAPIPath+"/")) && (r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "") {
			refusedCredentials.Add(1)
			http.Error(w, "visitor forwarded credentials", 400)
			return
		}
		if r.URL.Path == httpserver.ContentAPIPath+"/discussion" && r.URL.Query().Get("after") != "" && delayMore.CompareAndSwap(true, false) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		drop := visitor && (strings.HasPrefix(r.URL.Path, "/_pressprout/forms/") && dropForm.Load() || strings.HasPrefix(r.URL.Path, httpserver.DiscussionPrefix) && dropComment.Load())
		if drop {
			recorded := httptest.NewRecorder()
			native.ServeHTTP(recorded, r)
			if recorded.Code == 200 {
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
				return
			}
			for key, values := range recorded.Header() {
				w.Header()[key] = values
			}
			w.WriteHeader(recorded.Code)
			_, _ = w.Write(recorded.Body.Bytes())
			return
		}
		native.ServeHTTP(w, r)
	})
	api.Start()
	public, err := filepath.Abs(filepath.Join("..", "..", "examples", "frontends", "reading-room-react", "public"))
	must(err)
	files := http.FileServer(http.Dir(public))
	frontend.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/config.js" {
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprintf(w, "window.PRESSPROUT_PUBLIC_ORIGIN=%q;window.PRESSPROUT_PUBLIC_FORM_KEY=%q;", apiOrigin, definition.Key)
			return
		}
		if r.URL.Path == "/__fixture/state" && r.Method == "GET" {
			receipts, err := store.FormReceipts(ctx, site, definition.Key, uuid.Nil, 100)
			if err != nil {
				http.Error(w, "fixture receipt read failed", 500)
				return
			}
			pending, err := store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: story.ContentID, Status: storage.DiscussionPending})
			if err != nil {
				http.Error(w, "fixture pending read failed", 500)
				return
			}
			var mail int
			if err := counts.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_intents WHERE site_id=$1", site.String()).Scan(&mail); err != nil {
				http.Error(w, "fixture intent read failed", 500)
				return
			}
			valid := map[string]bool{}
			if len(receipts) == 1 {
				values, err := store.FormSubmission(ctx, site, definition.Key, receipts[0].ID)
				if err != nil {
					http.Error(w, "fixture value check failed", 500)
					return
				}
				for _, value := range values {
					switch value.FieldID {
					case reference:
						valid["exact_integer"] = value.Integer != nil && *value.Integer == 9223372036854775807
					case name:
						valid["unicode_characters"] = value.Text != nil && utf8.RuneCountInString(*value.Text) == 8
					case amount:
						valid["exact_decimal"] = value.Decimal != nil && *value.Decimal == "12345678901234567890123456.123456789012"
					case followup:
						valid["explicit_false"] = value.Boolean != nil && !*value.Boolean
					case channel:
						valid["empty_choice"] = value.Text != nil && *value.Text == ""
					case topics:
						valid["choice_tokens"] = string(value.JSON) == `["","field"]`
					case note:
						valid["single_codepoint"] = value.Text != nil && *value.Text == "😀"
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"form_receipts": len(receipts), "pending_comments": len(pending.Comments), "mail_intents": mail, "credentials_refused": refusedCredentials.Load(), "value_checks": valid})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/__fixture/") {
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			var err error
			switch r.URL.Path {
			case "/__fixture/delay-more":
				delayMore.Store(true)
			case "/__fixture/allow-form":
				dropForm.Store(false)
			case "/__fixture/allow-comment":
				dropComment.Store(false)
			case "/__fixture/drop-form":
				dropForm.Store(true)
			case "/__fixture/drop-comment":
				dropComment.Store(true)
			case "/__fixture/change-form":
				definition.Title = "Share a reading note, updated"
				formVersion, err = store.SaveForm(ctx, site, formVersion, definition)
			case "/__fixture/approve-next":
				var page storage.DiscussionPage
				page, err = store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: story.ContentID, Status: storage.DiscussionPending})
				if err == nil && len(page.Comments) == 1 {
					value := page.Comments[0]
					_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: story.ContentID, ID: value.ID, ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: value.Version})
				} else if err == nil {
					http.Error(w, "unexpected fixture moderation count", 409)
					return
				}
			case "/__fixture/hide-reader-five", "/__fixture/hide-reader-four":
				author := "Reader 5"
				if r.URL.Path == "/__fixture/hide-reader-four" {
					author = "Reader 4"
				}
				var page storage.DiscussionPage
				page, err = store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: story.ContentID, Status: storage.DiscussionApproved, Limit: 100})
				if err == nil {
					found := false
					for _, value := range page.Comments {
						if value.AuthorName == author {
							_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: story.ContentID, ID: value.ID, ActorID: actor, Status: storage.DiscussionSpam, ExpectedVersion: value.Version})
							found = true
							break
						}
					}
					if !found {
						http.Error(w, "fixture parent missing", 409)
						return
					}
				}
			case "/__fixture/throttle":
				_, err = store.SetDiscussionRatePolicy(ctx, site, 0, 1, 1)
			case "/__fixture/close-thread":
				var policy storage.DiscussionPolicy
				policy, err = store.GetDiscussionPolicy(ctx, site, story.ContentID)
				if err == nil {
					_, err = store.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{SiteID: site, ContentID: story.ContentID, ActorID: actor, ExpectedVersion: policy.Version, CommentsOpen: false})
				}
			case "/__fixture/withdraw":
				var current storage.ContentStatus
				current, err = store.ContentStatus(ctx, site, story.ContentID)
				if err == nil {
					err = store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: story.ContentID, ActorID: actor, ExpectedVersion: current.Version})
				}
			default:
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "fixture control failed", 500)
				return
			}
			w.WriteHeader(204)
			return
		}
		files.ServeHTTP(w, r)
	})
	frontend.Start()
	command := exec.CommandContext(ctx, "node", browser)
	command.Env = append(os.Environ(), "READER_FRONTEND="+frontendOrigin, "READER_API="+apiOrigin)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("visitor browser failed: %v\n%s", err, output)
	}
	t.Log(strings.TrimSpace(string(output)))
}
