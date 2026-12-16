package app

import (
	"context"
	"encoding/xml"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const backupNewsPublicationName = "Recovery News & Journal"

func prepareEditorialDiscoveryBackup(t *testing.T, ctx context.Context, source *storage.Store, repo *themes.Repository,
	engine storage.Engine, dsn string, installed storage.InstalledSite, actor uuid.UUID, origin string,
) (storage.ThemeState, func(*storage.Store, string, storage.ThemeState, http.Handler)) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := installed.SiteID, installed.HostID
	const menuKey = "recovered-editorial-links"
	design := themes.DefaultVisualDesign()
	design.Parts = &themes.VisualParts{
		HeaderCopy: map[string]string{"en": "Editorial header & news", "uk": "Редакційний заголовок"},
		FooterCopy: map[string]string{"en": "Editorial archive footer", "uk": "Підвал видання"},
		Menu:       &themes.VisualMenu{Key: menuKey, Placement: "footer"},
	}
	visual, err := repo.InstallVisual(site, design)
	check(err)
	// Activation checks the theme's required modules in the directory it was installed to, as
	// theme activate does. An earlier fixture's site handler attached its own empty theme directory.
	source.UseThemeModules(repo.RequiredModules)
	prior, err := source.SetTheme(ctx, site, 0, &visual.Reference)
	check(err)

	first := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	clock := first
	writer, err := storage.Open(ctx, engine, dsn, storage.WithClock(func() time.Time { return clock }))
	check(err)
	defer writer.Close()
	type article struct {
		locale, title, label, oldPath, path string
		id                                  uuid.UUID
		revision, generation                int64
	}
	news := []article{
		{locale: "en", title: "Recovered news dispatch", label: "Recovered English news link", path: "/en/news-recovery"},
		{locale: "uk", title: "Відновлені новини", label: "Відновлене українське посилання", path: "/uk/news-recovery"},
	}
	for index := range news {
		edition := &news[index]
		draft, err := writer.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: installed.PostTypeID,
			OwnerID: actor, EditorID: actor, Locale: edition.locale, Title: edition.title, Slug: "news-recovery",
			Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
		check(err)
		publication := storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
			HostID:            host, Revision: draft.Revision, Visibility: "public", Path: edition.path,
		}
		published, err := writer.Publish(ctx, publication)
		check(err)
		if !published.PublishedAt.Equal(first) {
			t.Fatalf("%s fixture did not publish at its original date", edition.locale)
		}
		edition.id, edition.revision, edition.generation = draft.ContentID, published.Revision, published.Generation
		_, err = source.SaveNavigationMenu(ctx, site, actor, edition.locale, menuKey, 0,
			[]storage.NavigationEntry{{Label: edition.label, ContentID: &edition.id}})
		check(err)
		if edition.locale == "en" {
			clock = first.Add(time.Hour)
			edition.oldPath, edition.path = edition.path, "/en/news-recovery-moved"
			publication.ExpectedVersion++
			publication.Path = edition.path
			published, err = writer.Publish(ctx, publication)
			check(err)
			if !published.PublishedAt.Equal(first) || published.Generation <= edition.generation {
				t.Fatal("moving an article must advance its generation and preserve its first publication date")
			}
			edition.generation = published.Generation
			clock = first
		}
	}
	get := func(handler http.Handler, path string, want int) string {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil))
		if response.Code != want {
			t.Fatalf("restored %s returned %d, want %d: %s", path, response.Code, want, response.Body)
		}
		return response.Body.String()
	}
	return prior, func(restored *storage.Store, themesDir string, expected storage.ThemeState, live http.Handler) {
		t.Helper()
		recovered, err := themes.Open(themesDir)
		check(err)
		state, err := restored.ThemeStatus(ctx, site)
		check(err)
		if expected.Active == nil || state.Active == nil || *state.Active != *expected.Active ||
			state.Previous == nil || *state.Previous != visual.Reference || state.Generation != expected.Generation {
			t.Fatalf("restored active and previous theme references differ: %+v", state)
		}
		_, err = recovered.Validate(*state.Active)
		check(err)
		reopened, err := recovered.VisualDesign(site, *state.Previous)
		check(err)
		if !reopened.Equal(design) {
			t.Fatalf("restored visual definition changed: %+v", reopened)
		}
		if _, err := recovered.VisualDesign(uuid.New(), *state.Previous); !errors.Is(err, themes.ErrVisualDesignNotFound) {
			t.Fatalf("restored visual theme crossed its site boundary: %v", err)
		}
		visualRenderer, err := recovered.Load(*state.Previous)
		check(err)
		pinnedVisual, err := httpserver.NewPublicWithThemes(site, host, origin, restored,
			func(context.Context) (*rendering.Renderer, error) { return visualRenderer, nil }, httpserver.PublicPageOptions{})
		check(err)
		rows, err := restored.NewsSitemapEntries(ctx, site, host, uuid.Nil, uuid.Nil)
		check(err)
		dates := make(map[string]time.Time, len(rows))
		for _, row := range rows {
			dates[row.Path] = row.PublishedAt
		}
		var index struct {
			Shards []struct {
				URL string `xml:"loc"`
			} `xml:"sitemap"`
		}
		check(xml.Unmarshal([]byte(get(live, "/sitemap-news.xml", http.StatusOK)), &index))
		if len(index.Shards) != 1 || !strings.HasPrefix(index.Shards[0].URL, origin+"/sitemap-news-") {
			t.Fatalf("restored site returned the wrong News shard index: %+v", index)
		}
		var shard struct {
			Entries []struct {
				Location string `xml:"loc"`
				News     struct {
					Date        string `xml:"publication_date"`
					Title       string `xml:"title"`
					Publication struct {
						Locale string `xml:"language"`
					} `xml:"publication"`
				} `xml:"news"`
			} `xml:"url"`
		}
		check(xml.Unmarshal([]byte(get(live, strings.TrimPrefix(index.Shards[0].URL, origin), http.StatusOK)), &shard))
		for _, edition := range news {
			status, err := restored.ContentStatus(ctx, site, edition.id)
			check(err)
			if status.PublishedRevision == nil || *status.PublishedRevision != edition.revision || status.Generation != edition.generation ||
				status.Path == nil || *status.Path != edition.path || status.Visibility == nil || *status.Visibility != "public" {
				t.Fatalf("restored %s article status changed: %+v", edition.locale, status)
			}
			for _, path := range []string{edition.path, "/_pressprout/" + edition.locale + "/archive"} {
				page := get(pinnedVisual, path, http.StatusOK)
				header, rest, haveHeader := strings.Cut(page, "</header>")
				_, footer, haveFooter := strings.Cut(rest, "<footer")
				if !haveHeader || !haveFooter || !strings.Contains(header, html.EscapeString(design.Parts.HeaderCopy[edition.locale])) ||
					strings.Contains(header, edition.label) || !strings.Contains(footer, design.Parts.FooterCopy[edition.locale]) ||
					!strings.Contains(footer, edition.label) || !strings.Contains(footer, `href="`+edition.path+`"`) {
					t.Fatalf("restored %s visual parts or managed links did not render for %s", edition.locale, path)
				}
			}
			if !dates[edition.path].Equal(first) || !dates[edition.oldPath].IsZero() {
				t.Fatalf("restored %s News ledger lost its original canonical date", edition.locale)
			}
			found := false
			for _, entry := range shard.Entries {
				if edition.oldPath != "" && entry.Location == origin+edition.oldPath {
					t.Fatal("restored News XML returned the retired canonical path")
				}
				if entry.Location == origin+edition.path {
					found = entry.News.Date == first.Format(time.RFC3339) &&
						entry.News.Title == edition.title && entry.News.Publication.Locale == edition.locale
				}
			}
			if !found {
				t.Fatalf("restored News XML lost the %s original date, language, title or current path", edition.locale)
			}
		}
	}
}
