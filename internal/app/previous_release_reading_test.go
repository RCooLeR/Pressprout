package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

func seedPreviousReleaseReading(t *testing.T, previous string, engine storage.Engine, credential string,
	actor, legacyHost uuid.UUID, operatorSession string, run func(string, ...string) []byte) func(string) {
	t.Helper()
	const (
		legacyPath   = "/en/legacy-start"
		selectedPath = "/uk/new-start"
		archivePath  = "/_pressprout/en/archive"
		campaign     = "?utm_source=email"
		publicHost   = "public.example"
		deskHost     = "desk.example"
		settingsPath = "/api/v1/site/reading"
	)
	work := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(work, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	create := func(host uuid.UUID, locale, slug, path, title string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		draft, err := json.Marshal(storage.CreateDraftInput{SiteID: demoType.SiteID, TypeID: demoType.TypeID,
			ContentID: id, OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Slug: slug, Body: json.RawMessage(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		run(previous, "content", "create", "--file", write(slug+"-draft.json", draft))
		publish, err := json.Marshal(storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: id, ActorID: actor, ExpectedVersion: 1},
			HostID:            host, Revision: 1, Path: path, Visibility: "public",
		})
		if err != nil {
			t.Fatal(err)
		}
		run(previous, "content", "publish", "--file", write(slug+"-publication.json", publish))
		return id
	}
	otherHost := uuid.New()
	create(legacyHost, "en", "legacy-start", legacyPath, "Legacy start")
	selected := create(otherHost, "uk", "new-start", selectedPath, "Нова головна")
	csv := write("legacy-root.csv", []byte("Origin,Target,Type,Format\n/,"+legacyPath+",307,plain\n"))
	var report struct {
		Outcomes map[string]int `json:"outcomes"`
	}
	raw := run(previous, "import", "wordpress", "redirects", "--provider", "yoast", "--csv", csv,
		"--apply", "--site-id", demoType.SiteID.String(), "--host-id", legacyHost.String(), "--actor-id", actor.String())
	if err := json.Unmarshal(raw, &report); err != nil || report.Outcomes["created"] != 1 {
		t.Fatal("retained CLI did not import a legacy redirect at the root")
	}
	checkRoot := func(t *testing.T, binary string, host uuid.UUID, status int, path string) {
		t.Helper()
		call := releaseDesk(t, binary, engine, credential, host, "")
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, root := range []string{"/", "/" + campaign} {
				header, body := call(method, publicHost, root, "", "", "", status)
				if header.Get("Location") != "https://"+publicHost+path || method == http.MethodHead && len(body) != 0 {
					t.Fatalf("%s %s did not retain its redirect location or HEAD behavior", method, root)
				}
			}
		}
	}
	if !t.Run("prior_root_redirect", func(t *testing.T) {
		checkRoot(t, previous, legacyHost, http.StatusTemporaryRedirect, legacyPath)
	}) {
		t.FailNow()
	}
	return func(current string) {
		if !t.Run("candidate_preserves_legacy_root_redirect", func(t *testing.T) {
			checkRoot(t, current, legacyHost, http.StatusTemporaryRedirect, legacyPath)
		}) {
			t.FailNow()
		}
		if !t.Run("candidate_configures_a_second_host", func(t *testing.T) {
			call := releaseDesk(t, current, engine, credential, otherHost, operatorSession)
			var initial storage.ReadingSettings
			header, body := call(http.MethodGet, deskHost, settingsPath, "", "", "", http.StatusOK)
			if err := json.Unmarshal(body, &initial); err != nil || header.Get("ETag") != `"0"` ||
				initial.Version != 0 || initial.DefaultLocale != "en" || len(initial.Locales) != 1 ||
				initial.Locales[0].Locale != "en" || initial.Locales[0].ContentID != nil {
				t.Fatal("the second host did not start with the English archive at version zero")
			}
			// The default language's latest articles are served at / itself.
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				for _, suffix := range []string{"", campaign} {
					header, body := call(method, publicHost, "/"+suffix, "", "", "", http.StatusOK)
					if header.Get("Content-Language") != "en" || header.Get("Location") != "" || method == http.MethodHead && len(body) != 0 {
						t.Fatalf("%s root did not list the English articles with campaign %q", method, suffix)
					}
				}
			}
			call(http.MethodGet, publicHost, archivePath+campaign, "", "", "", http.StatusOK)
			patch := `{"default_locale":"uk","locales":[{"locale":"en"},{"locale":"uk","content_id":"` + selected.String() + `"}]}`
			header, body = call(http.MethodPut, deskHost, settingsPath, patch, `"0"`, "", http.StatusOK)
			var updated storage.ReadingSettings
			if err := json.Unmarshal(body, &updated); err != nil || header.Get("ETag") != `"1"` ||
				updated.Version != 1 || updated.DefaultLocale != "uk" || len(updated.Locales) != 2 ||
				updated.Locales[1].ContentID == nil || *updated.Locales[1].ContentID != selected {
				t.Fatal("the second host did not retain its two locale settings")
			}
			// Ukrainian, now the default, lives at / and English at /en; /uk is no home.
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				header, _ := call(method, publicHost, "/", "", "", "", http.StatusFound)
				if header.Get("Location") != "https://"+publicHost+selectedPath {
					t.Fatalf("%s / did not select the configured homepage", method)
				}
				if header, _ := call(method, publicHost, "/en", "", "", "", http.StatusOK); header.Get("Content-Language") != "en" {
					t.Fatalf("%s /en did not list the English articles", method)
				}
				call(method, publicHost, "/uk", "", "", "", http.StatusNotFound)
			}
		}) {
			t.FailNow()
		}
	}
}
