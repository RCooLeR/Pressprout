package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const backupReaderPath = "/en/backup-reader-edition"

func passwordFixtureHandler(t *testing.T, ctx context.Context, store *storage.Store, site, host uuid.UUID, themesDir string) http.Handler {
	t.Helper()
	h, err := siteHandler(ctx, site, host, store, siteConfig{
		public: readerFixtureOrigin, themesDir: themesDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The same policy survives the native dump while successful unlocks from a
// source installation expire at each restore boundary.
func prepareArticlePasswordBackup(t *testing.T, ctx context.Context, source *storage.Store, site, host, kind, actor uuid.UUID, themesDir string) func(*storage.Store, string) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const title = "Private edition retained through native recovery"
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, Locale: "en",
		Title: title, Slug: "backup-reader-edition", OwnerID: actor, EditorID: actor, Body: []byte("[]")})
	check(err)
	change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host,
		Path: backupReaderPath, Revision: draft.Revision, Visibility: "private"})
	check(err)
	change.ExpectedVersion++
	password := uuid.NewString()
	verifier, err := access.NewPasswordVerifier(password)
	check(err)
	check(source.SetArticlePassword(ctx, change, verifier))
	savedGate, err := source.ArticlePasswordPolicy(ctx, site, host, backupReaderPath)
	check(err)
	var earlierCookies []*http.Cookie
	unlock := func(h http.Handler) {
		t.Helper()
		response := readerRequest(t, h, http.MethodPost, backupReaderPath, password, readerFixtureOrigin, "", nil, http.StatusSeeOther)
		cookies := response.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("protected edition unlock did not issue one reader cookie")
		}
		page := readerRequest(t, h, http.MethodGet, backupReaderPath, "", "", "", cookies[0], http.StatusOK)
		if !strings.Contains(page.Body.String(), title) {
			t.Fatal("new reader cookie failed to open the retained edition")
		}
		earlierCookies = append(earlierCookies, cookies[0])
	}
	unlock(passwordFixtureHandler(t, ctx, source, site, host, themesDir))

	return func(restored *storage.Store, restoredThemes string) {
		t.Helper()
		epoch, err := restored.RuntimeEpoch(ctx)
		check(err)
		gate, err := restored.ArticlePasswordPolicy(ctx, site, host, backupReaderPath)
		check(err)
		expected := savedGate
		expected.Epoch = epoch
		if epoch == uuid.Nil || gate != expected {
			t.Fatal("restored edition changed its retained policy or failed to bind the new epoch")
		}
		if _, _, err := restored.ResolvePublic(ctx, site, host, backupReaderPath); !errors.Is(err, storage.ErrNotFound) {
			t.Fatal("restored edition escaped its private publication scope")
		}
		h := passwordFixtureHandler(t, ctx, restored, site, host, restoredThemes)
		for _, cookie := range earlierCookies {
			locked := readerRequest(t, h, http.MethodGet, backupReaderPath, "", "", "", cookie, http.StatusOK)
			if strings.Contains(locked.Body.String(), title) || !strings.Contains(locked.Body.String(), `type="password"`) {
				t.Fatal("restore accepted a reader cookie from an earlier installation")
			}
		}
		unlock(h)
	}
}
