package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

func preparePatternRedirectBackup(t *testing.T, ctx context.Context, source *storage.Store, site, host, kind, actor uuid.UUID,
	origin, currentPath string) func(*storage.Store, string) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const activePrefix = "/en/backup-legacy"
	const withdrawnPrefix = "/en/backup-withdrawn"
	suffix := "/" + path.Base(currentPath)
	withdrawnPath := withdrawnPrefix + suffix
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Withdrawn backup fixture", Slug: "withdrawn-backup-fixture",
		Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	check(err)
	status, err := source.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision,
		Path: withdrawnPath, Visibility: "public"})
	check(err)
	status, err = source.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change.ExpectedVersion = status.Version
	check(source.Unpublish(ctx, change))

	rule := func(prefix string) storage.PatternRedirect {
		t.Helper()
		result, err := source.SetPatternRedirect(ctx, site, host, 0, storage.PatternRedirect{
			Source: prefix + "/*", Target: path.Dir(currentPath) + "/*", Status: http.StatusMovedPermanently})
		check(err)
		return result
	}
	active := rule(activePrefix)
	active.Status = http.StatusPermanentRedirect
	active, err = source.SetPatternRedirect(ctx, site, host, active.Version, active)
	check(err)
	withdrawn := rule(withdrawnPrefix)
	deleted := rule("/en/backup-deleted")
	check(source.RemovePatternRedirect(ctx, site, host, deleted.Source, deleted.Version))

	return func(restored *storage.Store, themesDir string) {
		t.Helper()
		check(restored.VerifyPatternRedirects(ctx))
		rules, err := restored.ListPatternRedirects(ctx, site, host, "/en/backup-deleted/*", 2)
		check(err)
		if len(rules) != 2 || rules[0] != active || rules[1] != withdrawn {
			t.Fatalf("restored pattern redirect versions = %+v", rules)
		}
		if err := restored.RemovePatternRedirect(ctx, site, host, deleted.Source, deleted.Version); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("deleted pattern accepted stale version: %v", err)
		}
		handler, err := siteHandler(ctx, site, host, restored, siteConfig{public: origin, themesDir: themesDir, patternRedirects: true})
		check(err)
		for _, want := range []struct {
			request, location string
			status            int
		}{
			{activePrefix + suffix, origin + currentPath, http.StatusPermanentRedirect},
			{withdrawnPath, "", http.StatusNotFound},
			{"/en/backup-deleted" + suffix, "", http.StatusNotFound},
		} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, origin+want.request, nil))
			if response.Code != want.status || response.Header().Get("Location") != want.location {
				t.Fatalf("restored path %s: HTTP %d location %q", want.request, response.Code, response.Header().Get("Location"))
			}
		}
		recreated, err := restored.SetPatternRedirect(ctx, site, host, 0, deleted)
		check(err)
		if recreated.Version != deleted.Version+2 {
			t.Fatalf("restored tombstone reused a pattern redirect version: %d", recreated.Version)
		}
	}
}
