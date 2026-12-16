package httpapi

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestEditorialReviewHTTPContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("editorial review HTTP contract requires a disposable database")
	}
	ctx := t.Context()
	database, dsn := os.Getenv("PRESSPROUT_TEST_DATABASE"), os.Getenv("PRESSPROUT_TEST_DSN")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if database == "pressprout_review_fixture" && engine == "" {
		engine = storage.PostgreSQL
	}
	if database != "pressprout_review_fixture" && database != "pressprout_editorial_qa" && !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(database) {
		t.Fatal("expected a dedicated disposable editorial review database")
	}
	switch engine {
	case storage.PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != database || len(cfg.Fallbacks) != 0 {
			t.Fatal("expected a disposable loopback PostgreSQL connection")
		}
	case storage.MySQL, storage.MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil || cfg.Net != "tcp" || cfg.DBName != database {
			t.Fatal("expected a disposable MySQL-family test connection")
		}
		if host, _, err := net.SplitHostPort(cfg.Addr); err != nil || host != "127.0.0.1" {
			t.Fatal("expected a loopback MySQL-family test connection")
		}
	default:
		t.Fatal("unsupported editorial review test engine")
	}
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "review", Label: "Review"}))
	identity := access.New(store)
	password := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "review-admin", password, access.Admin, "", true)
	must(err)
	create := func(username string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, username, password, role, locale, false)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return id, session.Token
	}
	author, authorCookie := create("review-author", access.Translator, "en")
	reviewer, reviewerCookie := create("review-publisher", access.Publisher, "")
	_, otherCookie := create("review-other-locale", access.Translator, "uk")
	item, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: typ, OwnerID: author, EditorID: author, Locale: "en", Title: "Review this draft", Slug: "review",
		Body: []byte(`[{"type":"paragraph","text":"Original draft"}]`),
	})
	must(err)
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	serve := func(t *testing.T, method, path, token, tag string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(raw))
		req.Header.Set("Origin", origin.String())
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		}
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s = HTTP %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
		if res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("editorial review response was cacheable")
		}
		return res
	}
	request := func(method, path, token, tag string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return serve(t, method, path, token, tag, body, status)
	}

	path := "/api/v1/content/" + item.ContentID.String()
	request(http.MethodGet, "/api/v1/reviews", "", "", nil, 401)
	var choices struct {
		Items []storage.EditorialReviewer
	}
	must(json.Unmarshal(request(http.MethodGet, path+"/reviewers", authorCookie, "", nil, 200).Body.Bytes(), &choices))
	seenReviewer := false
	for _, choice := range choices.Items {
		if choice.ID == author {
			t.Fatal("review requester was offered as an assignee")
		}
		seenReviewer = seenReviewer || choice.ID == reviewer && choice.Username == "review-publisher"
	}
	if !seenReviewer {
		t.Fatal("eligible reviewer missing from assignee options")
	}
	request(http.MethodGet, path+"/reviewers", otherCookie, "", nil, 404)

	submission := map[string]any{"revision": item.Revision, "reviewer_id": reviewer, "note": "Review requested"}
	request(http.MethodPost, path+"/reviews", authorCookie, "", submission, 428)
	created := request(http.MethodPost, path+"/reviews", authorCookie, versionTag(item.Version), submission, 201)
	var review storage.EditorialReview
	must(json.Unmarshal(created.Body.Bytes(), &review))
	if review.Revision != item.Revision || review.State != "pending" || review.CanDecide || !review.CanComment ||
		review.ReviewerID == nil || *review.ReviewerID != reviewer || created.Header().Get("ETag") != versionTag(1) {
		t.Fatalf("unexpected review request: %+v", review)
	}
	request(http.MethodGet, path+"/reviews", otherCookie, "", nil, 404)
	var queue struct {
		Items []storage.EditorialReview
	}
	must(json.Unmarshal(request(http.MethodGet, "/api/v1/reviews?pending=true", otherCookie, "", nil, 200).Body.Bytes(), &queue))
	if len(queue.Items) != 0 {
		t.Fatal("review queue disclosed a draft outside the reader's locale")
	}
	must(json.Unmarshal(request(http.MethodGet, "/api/v1/reviews?assigned_to_me=true&pending=true", reviewerCookie, "", nil, 200).Body.Bytes(), &queue))
	if len(queue.Items) != 1 || queue.Items[0].ID != review.ID || !queue.Items[0].CanDecide {
		t.Fatalf("assigned reviewer did not receive an actionable review: %+v", queue.Items)
	}

	commentPath := path + "/reviews/1/comments"
	commentRequest := uuid.New()
	commentBody := map[string]any{"request_id": commentRequest, "body": "Context for the reviewer"}
	request(http.MethodPost, commentPath, otherCookie, "", commentBody, 404)
	request(http.MethodPost, commentPath, authorCookie, "", map[string]any{"body": "Missing request identity"}, 422)
	comment := request(http.MethodPost, commentPath, authorCookie, "", commentBody, 201)
	retry := request(http.MethodPost, commentPath, authorCookie, "", commentBody, 201)
	if !bytes.Equal(comment.Body.Bytes(), retry.Body.Bytes()) {
		t.Fatal("retry did not return the same stored comment")
	}
	request(http.MethodPost, commentPath, authorCookie, "", map[string]any{"request_id": commentRequest, "body": "Different body"}, 409)
	request(http.MethodPost, commentPath, reviewerCookie, "", map[string]any{"request_id": uuid.New(), "body": "Reviewer context"}, 201)
	request(http.MethodGet, commentPath, otherCookie, "", nil, 404)
	var comments struct {
		Items []storage.EditorialReviewComment
		Next  uuid.UUID
	}
	firstPage := request(http.MethodGet, commentPath+"?limit=1", reviewerCookie, "", nil, 200)
	must(json.Unmarshal(firstPage.Body.Bytes(), &comments))
	if len(comments.Items) != 1 || comments.Items[0].AuthorID != author || comments.Next != comments.Items[0].ID {
		t.Fatalf("unexpected first comment page: %+v", comments)
	}
	cursor := comments.Next
	comments.Next = uuid.Nil
	nextPage := request(http.MethodGet, commentPath+"?limit=1&after="+cursor.String(), authorCookie, "", nil, 200)
	must(json.Unmarshal(nextPage.Body.Bytes(), &comments))
	if len(comments.Items) != 1 || comments.Items[0].AuthorID != reviewer || comments.Next != uuid.Nil {
		t.Fatalf("unexpected second comment page: %+v", comments)
	}

	publication := map[string]any{"revision": item.Revision, "path": "/en/review-fixture", "visibility": "public"}
	held := request(http.MethodPost, path+"/publication", reviewerCookie, versionTag(item.Version), publication, 409)
	if !bytes.Contains(held.Body.Bytes(), []byte(`"urn:pressprout:problem:review_required"`)) {
		t.Fatal("missing stable publication review gate problem type")
	}
	schedule := map[string]any{
		"revision": item.Revision, "path": "/en/review-fixture", "visibility": "public",
		"due_at": time.Now().UTC().Add(time.Hour), "timezone": "UTC", "expected_generation": 0,
	}
	heldSchedule := request(http.MethodPut, path+"/schedule", reviewerCookie, versionTag(item.Version), schedule, 409)
	if !bytes.Contains(heldSchedule.Body.Bytes(), []byte(`"urn:pressprout:problem:review_required"`)) {
		t.Fatal("schedule could bypass the editorial review gate")
	}
	decisionPath := path + "/reviews/1/decision"
	decision := map[string]any{"decision": "approved", "note": "Approved on the requested revision"}
	request(http.MethodPost, decisionPath, authorCookie, versionTag(review.Version), decision, 403)
	request(http.MethodPost, decisionPath, reviewerCookie, versionTag(review.Version), map[string]any{"decision": "changes_requested"}, 422)
	stale := request(http.MethodPost, decisionPath, reviewerCookie, versionTag(review.Version+1), decision, 412)
	if stale.Header().Get("ETag") != versionTag(review.Version) {
		t.Fatal("stale decision did not return the current review version")
	}
	assignmentPath := path + "/reviews/1/assignment"
	replacement, replacementCookie := create("review-replacement", access.Publisher, "en")
	_, nonRequesterCookie := create("review-non-requester", access.Editor, "en")
	release := map[string]any{}
	assign := map[string]any{"reviewer_id": replacement}
	request(http.MethodPost, assignmentPath, authorCookie, "", release, 428)
	request(http.MethodPost, assignmentPath, nonRequesterCookie, versionTag(1), release, 403)
	request(http.MethodPost, assignmentPath, authorCookie, versionTag(1), map[string]any{"reviewer_id": author}, 403)
	request(http.MethodPost, assignmentPath, authorCookie, versionTag(1), release, 200)
	request(http.MethodPost, decisionPath, reviewerCookie, versionTag(1), decision, 412)
	request(http.MethodPost, assignmentPath, authorCookie, versionTag(1), assign, 412)
	assigned := request(http.MethodPost, assignmentPath, authorCookie, versionTag(2), assign, 200)
	var updatedReview storage.EditorialReview
	must(json.Unmarshal(assigned.Body.Bytes(), &updatedReview))
	if updatedReview.ID != review.ID || updatedReview.ReviewerID == nil || *updatedReview.ReviewerID != replacement || updatedReview.Version != 3 || updatedReview.RequestNote != review.RequestNote {
		t.Fatal("assignment replaced the original review")
	}
	request(http.MethodPost, decisionPath, reviewerCookie, versionTag(3), decision, 403)
	must(json.Unmarshal(request(http.MethodGet, commentPath, replacementCookie, "", nil, 200).Body.Bytes(), &comments))
	if len(comments.Items) != 2 || comments.Items[0].ID != cursor {
		t.Fatal("handover lost review comments")
	}
	approved := request(http.MethodPost, decisionPath, replacementCookie, versionTag(3), decision, 200)
	must(json.Unmarshal(approved.Body.Bytes(), &review))
	if review.State != "approved" || review.CanDecide || review.Version != 4 || review.DecidedByUsername != "review-replacement" || approved.Header().Get("ETag") != versionTag(4) {
		t.Fatalf("unexpected review decision: %+v", review)
	}
	request(http.MethodPost, assignmentPath, authorCookie, versionTag(4), release, 409)
	_, err = store.EraseSiteAccount(ctx, site, replacement)
	must(err)
	must(json.Unmarshal(request(http.MethodGet, path+"/reviews", authorCookie, "", nil, 200).Body.Bytes(), &queue))
	if len(queue.Items) != 1 || queue.Items[0].DecidedByUsername != "Erased account" {
		t.Fatal("erased decision maker was not anonymized")
	}
	published := request(http.MethodPost, path+"/publication", reviewerCookie, versionTag(item.Version), publication, 200)
	draft := map[string]any{"title": "New revision needs review", "slug": "review", "body": json.RawMessage(item.Body)}
	updated := request(http.MethodPut, path, authorCookie, published.Header().Get("ETag"), draft, 200)
	publication["revision"] = 2
	held = request(http.MethodPost, path+"/publication", reviewerCookie, updated.Header().Get("ETag"), publication, 409)
	if !bytes.Contains(held.Body.Bytes(), []byte(`"urn:pressprout:problem:review_required"`)) {
		t.Fatal("approval of the earlier revision unlocked the newer draft")
	}
	submission["revision"] = 2
	delete(submission, "reviewer_id")
	request(http.MethodPost, path+"/reviews", authorCookie, updated.Header().Get("ETag"), submission, 201)
	changes := request(http.MethodPost, path+"/reviews/2/decision", reviewerCookie, versionTag(1),
		map[string]any{"decision": "changes_requested", "note": "Clarify the opening paragraph"}, 200)
	var returned storage.EditorialReview
	must(json.Unmarshal(changes.Body.Bytes(), &returned))
	if returned.ReviewerID != nil || returned.DecidedByUsername != "review-publisher" || returned.State != "changes_requested" || returned.DecisionNote != "Clarify the opening paragraph" || returned.CanDecide {
		t.Fatalf("unexpected returned review: %+v", returned)
	}
	draft["title"] = "Requested changes applied"
	resubmitted := request(http.MethodPut, path, authorCookie, updated.Header().Get("ETag"), draft, 200)
	submission["revision"] = 3
	request(http.MethodPost, path+"/reviews", authorCookie, resubmitted.Header().Get("ETag"), submission, 201)

	t.Run("private publication password", func(t *testing.T) {
		request := func(method, path, token, tag string, body any, status int) *httptest.ResponseRecorder {
			t.Helper()
			return serve(t, method, path, token, tag, body, status)
		}
		fixture, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typ, OwnerID: author, EditorID: author, Locale: "en", Title: "Private edition", Slug: "private",
			Body: item.Body,
		})
		if err != nil {
			t.Fatal(err)
		}
		articlePath := "/api/v1/content/" + fixture.ContentID.String()
		publicationPath := articlePath + "/publication"
		passwordPath := publicationPath + "/password"
		secret := map[string]string{"password": uuid.NewString()}
		status := func(response *httptest.ResponseRecorder, expected string) string {
			t.Helper()
			tag := response.Header().Get("ETag")
			if tag == "" || string(bytes.TrimSpace(response.Body.Bytes())) != expected {
				t.Fatal("expected a strong article version and password status with no secret material")
			}
			return tag
		}
		request(http.MethodGet, passwordPath, "", "", nil, 401)
		request(http.MethodGet, passwordPath, otherCookie, "", nil, 404)
		request(http.MethodGet, passwordPath, authorCookie, "", nil, 403)
		request(http.MethodPut, passwordPath, authorCookie, versionTag(fixture.Version), secret, 403)
		request(http.MethodPut, passwordPath, reviewerCookie, versionTag(fixture.Version), secret, 409)
		private := map[string]any{"revision": fixture.Revision, "path": "/en/private-edition", "visibility": "private"}
		initial := request(http.MethodPost, publicationPath, reviewerCookie, versionTag(fixture.Version), private, 200).Header().Get("ETag")
		status(request(http.MethodGet, passwordPath, reviewerCookie, "", nil, 200), `{"enabled":false}`)
		request(http.MethodPut, passwordPath, reviewerCookie, "", secret, 428)
		request(http.MethodPut, passwordPath, reviewerCookie, "W/"+initial, secret, 412)
		request(http.MethodPut, passwordPath, reviewerCookie, initial, map[string]string{"password": "short"}, 400)
		enabled := status(request(http.MethodPut, passwordPath, reviewerCookie, initial, secret, 200), `{"enabled":true}`)
		if enabled == initial {
			t.Fatal("password policy change did not advance article version")
		}
		request(http.MethodDelete, passwordPath, reviewerCookie, initial, nil, 412)
		removed := status(request(http.MethodDelete, passwordPath, reviewerCookie, enabled, nil, 200), `{"enabled":false}`)
		retry := status(request(http.MethodDelete, passwordPath, reviewerCookie, removed, nil, 200), `{"enabled":false}`)
		if removed == enabled || retry != removed {
			t.Fatal("removing password protection did not advance the article version exactly once")
		}
		var latest article
		if err := json.Unmarshal(request(http.MethodGet, articlePath, reviewerCookie, "", nil, 200).Body.Bytes(), &latest); err != nil {
			t.Fatal(err)
		}
		if latest.Visibility == nil || *latest.Visibility != "private" || latest.DraftRevision != fixture.Revision ||
			latest.PublishedRevision == nil || *latest.PublishedRevision != fixture.Revision {
			t.Fatal("password management changed the draft or the private publication")
		}
		enabled = status(request(http.MethodPut, passwordPath, reviewerCookie, removed, secret, 200), `{"enabled":true}`)
		request(http.MethodPost, publicationPath, reviewerCookie, enabled, private, 200)
		status(request(http.MethodGet, passwordPath, reviewerCookie, "", nil, 200), `{"enabled":false}`)
	})
}
