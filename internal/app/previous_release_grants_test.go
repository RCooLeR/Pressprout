package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Create both accounts through the retained CLI. The active session and scoped
// grant must survive migration even when no operator has changed the grant.
func seedPreviousReleaseGrant(t *testing.T, engine storage.Engine, dsn, dsnFile, previous string,
	run func(string, ...string) []byte, articleID uuid.UUID, from int64, editorSession *string) func(*storage.Store, int64) {
	t.Helper()
	ctx, site := t.Context(), demoType.SiteID
	password := uuid.NewString()
	credential := filepath.Join(t.TempDir(), "account-password")
	if err := os.WriteFile(credential, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	create := func(username, role string, scope ...string) uuid.UUID {
		t.Helper()
		args := []string{"user", "create", "--site-id", site.String(), "--username", username, "--role", role, "--password-file", credential}
		run(previous, append(args, scope...)...)
		var result struct {
			ID uuid.UUID `json:"user_id"`
		}
		data := run(previous, "user", "lookup", "--site-id", site.String(), "--username", username)
		if err := json.Unmarshal(data, &result); err != nil || result.ID == uuid.Nil {
			t.Fatal("prior CLI did not return its account's identity")
		}
		return result.ID
	}
	operator := create("upgrade-grant-operator", "admin")
	const login = "upgrade-grant-translator"
	subject := create(login, "translator", "--locale", "uk", "--content-id", articleID.String())
	priorStore, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	session, err := access.New(priorStore).SignIn(ctx, site, login, password)
	if err != nil {
		t.Fatal("could not establish the pre-upgrade translator session")
	}
	var checkGuides func(*storage.Store)
	var checkProposal func(*storage.Store, storage.EditorialMCPBinding)
	if from >= 153 {
		checkProposal = seedPreviousReleaseProposal(t, previous, engine, dsnFile, session.Token, articleID)
	}
	if from >= 152 {
		checkGuides = prepareWritingGuideBackup(t, ctx, priorStore, site, operator)
	}
	if editorSession != nil {
		operatorSession, err := access.New(priorStore).SignIn(ctx, site, "upgrade-grant-operator", password)
		if err != nil {
			t.Fatal("could not establish the pre-upgrade operator session")
		}
		*editorSession = operatorSession.Token
	}
	priorStore.Close()
	return func(current *storage.Store, to int64) {
		t.Helper()
		actual, err := access.New(current).Authenticate(ctx, site, session.Token)
		if err != nil || actual.UserID != subject || actual.Role != access.Translator || actual.Locale != "uk" || actual.ContentID != articleID {
			t.Fatal("upgrading changed the translator's existing session or grant")
		}
		accounts, err := current.ListManagedSiteUsers(ctx, site, operator, "", login, 2)
		if err != nil || len(accounts) != 1 || accounts[0].UserID != subject || accounts[0].Version != 1 {
			t.Fatalf("upgraded user directory did not retain the account ID and version: %v", err)
		}
		changes, err := current.ManagedUserGrantHistory(ctx, site, operator, subject, 0, 1)
		if err != nil || len(changes) != 0 {
			t.Fatalf("upgrading created an audit event for a pre-existing grant: %v", err)
		}
		t.Log("pre-upgrade session, Ukrainian article grant and account version preserved; managed audit history starts empty")
		if from < 162 && to >= 162 {
			// Legacy articles acquire private focus data lazily on the first edit.
			focus, err := current.ArticleSEOFocus(ctx, site, articleID, subject)
			if err != nil || focus.Version != 0 || focus.Phrases == nil || len(focus.Phrases) != 0 {
				t.Fatalf("unexpected focus state on the upgraded article: %v", err)
			}
			phrases := []string{"відкрита бібліотека", "відкритої бібліотеки"}
			focus, err = current.SetArticleSEOFocus(ctx, site, articleID, subject, 0, phrases)
			if err != nil || focus.Version != 1 || !slices.Equal(focus.Phrases, phrases) {
				t.Fatalf("the pre-upgrade translator could not set focus phrases: %v", err)
			}
			t.Log("upgraded Ukrainian article acquired private focus phrases through its existing translator grant")
		}
		if checkGuides == nil {
			return
		}
		checkGuides(current)
		secret, err := base64.RawURLEncoding.Strict().DecodeString(session.Token)
		if err != nil {
			t.Fatal("prior session token was not base64url")
		}
		status, err := current.ContentStatus(ctx, site, articleID)
		if err != nil {
			t.Fatal(err)
		}
		binding := storage.EditorialMCPBinding{SiteID: site, ActorID: subject, ContentID: articleID,
			SessionDigest: sha256.Sum256(secret), Version: status.Version, DraftRevision: status.DraftRevision}
		if checkProposal != nil {
			checkProposal(current, binding)
		} else if _, err := current.InspectEditorialMCP(ctx, binding); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("upgrade created an unsolicited connection: %v", err)
		}
		connection, token, err := current.IssueEditorialMCP(ctx, binding, storage.EditorialMCPScope{ShareText: true})
		if err != nil {
			t.Fatalf("pre-upgrade scoped session could not issue a connection: %v", err)
		}
		draft, err := current.ReadEditorialMCP(ctx, site, token)
		if err != nil || draft.DraftRevision != status.DraftRevision || draft.Locale != "uk" || draft.Title == "" {
			t.Fatalf("new connection could not read the upgraded draft: %v", err)
		}
		if err := current.RevokeEditorialMCP(ctx, binding, connection.ID); err != nil {
			t.Fatal(err)
		}
		t.Log("writing guides survived, and the scoped session opted in to a new draft connection")
	}
}
