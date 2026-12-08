package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestAccountErasureCLIContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("account erasure requires a disposable database")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "story", Namespace: "library", Label: "Stories"}))
	dsnFile := filepath.Join(t.TempDir(), "database.dsn")
	check(os.WriteFile(dsnFile, []byte(dsn), 0600))
	run := func(command string, args ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		params := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "user", command, "--site-id", site.String()}
		err := Run(ctx, append(params, args...), &out)
		return out.Bytes(), err
	}
	const login = "retiring-editor"
	identity := access.New(store)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "privacy-operator", password, access.Admin, "", true)
	check(err)
	author, err := identity.CreateUser(ctx, site, login, password, access.Editor, "", false)
	check(err)
	raw, err := run("lookup", "--username", strings.ToUpper(login))
	check(err)
	var lookedUp struct {
		UserID   uuid.UUID `json:"user_id"`
		Username string    `json:"username"`
	}
	check(json.Unmarshal(raw, &lookedUp))
	if lookedUp.UserID != author || lookedUp.Username != login {
		t.Fatal("the lookup did not resolve the current site account")
	}
	if _, err := run("erase", "--user-id", admin.String(), "--confirm-erasure"); !errors.Is(err, storage.ErrLastAdministrator) {
		t.Fatalf("last administrator protection returned %v", err)
	}
	if _, err := run("erase", "--user-id", author.String()); err == nil {
		t.Fatal("erasure proceeded without explicit confirmation")
	}

	snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: author, EditorID: author,
		Locale: "en", Title: "Retained field notes", Slug: "field-notes", Body: []byte("[]")})
	check(err)
	review, err := store.SubmitEditorialReview(ctx, storage.EditorialReviewRequest{SiteID: site, ContentID: snap.ContentID, ActorID: author,
		ReviewerID: admin, Revision: snap.Revision, ExpectedVersion: snap.Version, Note: "Verify the field notes."})
	check(err)
	note, err := store.AppendEditorialReviewComment(ctx, storage.EditorialReviewCommentInput{SiteID: site, ContentID: snap.ContentID,
		Revision: snap.Revision, ActorID: author, RequestID: uuid.New(), Body: "The date is correct."})
	check(err)
	session, err := identity.SignIn(ctx, site, login, password)
	check(err)
	const desk, preview = "https://desk.example", "https://preview.example"
	handler, err := siteHandler(ctx, site, host, store, siteConfig{admin: desk, public: "https://public.example", preview: preview, themesDir: t.TempDir()})
	check(err)
	request := func(method, target, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if strings.HasPrefix(target, desk+"/") {
			r.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
			r.Header.Set("Origin", desk)
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("request on %s returned %d, want %d", r.URL.Host, w.Code, status)
		}
		return w
	}
	issued := request(http.MethodPost, desk+"/api/v1/content/"+snap.ContentID.String()+"/previews", `{"revision":1}`, http.StatusCreated)
	var link struct{ URL string }
	check(json.Unmarshal(issued.Body.Bytes(), &link))
	if !strings.HasPrefix(link.URL, preview+"/") || !strings.Contains(request(http.MethodGet, link.URL, "", http.StatusOK).Body.String(), snap.Title) {
		t.Fatal("the author's preview was unavailable before erasure")
	}

	erase := func() storage.AccountErasure {
		t.Helper()
		body, err := run("erase", "--user-id", author.String(), "--confirm-erasure")
		check(err)
		var receipt storage.AccountErasure
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		check(decoder.Decode(&receipt))
		return receipt
	}
	receipt := erase()
	if receipt.SiteID != site || receipt.UserID != author || receipt.ErasedAt.IsZero() {
		t.Fatal("erasure returned an incomplete receipt")
	}
	request(http.MethodGet, desk+"/api/v1/session/export", "", http.StatusUnauthorized)
	request(http.MethodGet, link.URL, "", http.StatusNotFound)
	if _, err := run("lookup", "--username", login); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("erased login still resolves: %v", err)
	}
	if _, err := identity.SignIn(ctx, site, login, password); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("erased login still authenticates: %v", err)
	}
	if err := identity.RecoverUser(ctx, site, login, uuid.NewString()); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("password recovery restored an erased login: %v", err)
	}
	history, err := store.EditorialReviews(ctx, storage.EditorialReviewQuery{SiteID: site, ActorID: admin, ContentID: snap.ContentID, Limit: 2})
	check(err)
	comments, err := store.EditorialReviewComments(ctx, storage.EditorialReviewCommentQuery{SiteID: site, ActorID: admin, ContentID: snap.ContentID, Revision: 1, Limit: 2})
	check(err)
	if len(history) != 1 || history[0].ID != review.ID || history[0].RequesterID != author || history[0].RequesterUsername != "Erased account" ||
		len(comments) != 1 || comments[0].ID != note.ID || comments[0].AuthorID != author || comments[0].AuthorUsername != "Erased account" || comments[0].Body != note.Body {
		t.Fatal("erasure changed the retained review history or exposed the old login")
	}
	// A repeated request targets the old immutable ID even after another
	// person has legitimately obtained the released login.
	newUser, err := identity.CreateUser(ctx, site, login, password, access.Translator, "uk", false)
	check(err)
	if newUser == author || erase() != receipt {
		t.Fatal("repeating erasure changed its subject or original receipt")
	}
	newSession, err := identity.SignIn(ctx, site, login, password)
	check(err)
	current, err := identity.ExportAccount(ctx, site, newSession.Token)
	check(err)
	if current.UserID != newUser || current.Locale != "uk" {
		t.Fatal("erasure retry changed the new account")
	}
}
