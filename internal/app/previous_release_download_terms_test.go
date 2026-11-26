package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// A recipient who already holds a grant must follow the active package terms
// immediately after upgrade, including when the package has exhausted its quota.
func seedPreviousReleaseDownloadTerms(t *testing.T, previous string, engine storage.Engine, credential string, host uuid.UUID, session string, run func(string, ...string) []byte) func(string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const payload = "Original private file, retained across the upgrade."
	site := demoType.SiteID.String()
	private := t.TempDir()
	download := func(binary, command string, out any, args ...string) {
		t.Helper()
		raw := run(binary, append([]string{"download", command, "--site-id", site}, args...)...)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var file storage.PrivateFileVersion
	download(previous, "import", &file, "--private-files-dir", private, "--file", write("report.txt", payload))
	var pack struct {
		ID string `json:"package_id"`
	}
	download(previous, "package", &pack, "--label", "Retained report", "--version-id", file.ID.String(), "--quota", "1")
	var grant storage.DownloadGrant
	tokenFile := filepath.Join(dir, "token")
	download(previous, "grant", &grant, "--package-id", pack.ID, "--version-id", file.ID.String(), "--ttl", "1h",
		"--grant-key-file", write("grant-key", uuid.NewString()), "--idempotency-key", "retained-report", "--token-file", tokenFile)
	raw, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))
	path := "/download/" + grant.ID.String()
	const public = "public.example"
	if !t.Run("previous_release_delivers_the_existing_grant", func(t *testing.T) {
		req := releaseDesk(t, previous, engine, credential, host, session, "--private-files-dir", private)
		_, data := req("GET", public, path, "", "", token, 200)
		if string(data) != payload {
			t.Fatal("prior release returned different file contents")
		}
	}) {
		t.FailNow()
	}
	var operator struct {
		ID string `json:"user_id"`
	}
	if err = json.Unmarshal(run(previous, "user", "lookup", "--site-id", site, "--username", "upgrade-grant-operator"), &operator); err != nil {
		t.Fatal(err)
	}
	return func(candidate string) {
		t.Run("retained_grant_observes_terms_edits", func(t *testing.T) {
			req := releaseDesk(t, candidate, engine, credential, host, session, "--private-files-dir", private)
			endpoint := "/api/v1/downloads/packages/" + pack.ID + "/terms"
			const desk = "desk.example"
			header, _ := req("GET", desk, endpoint, "", "", "", 200)
			if header.Get("ETag") != `"0"` {
				t.Fatal("existing package did not start at version zero")
			}
			req("GET", public, path, "", "", token, 200)
			const text = "Збережіть посилання на автора.\nCredit the author.\n"
			var saved storage.DownloadPackageTerms
			download(candidate, "set-terms", &saved, "--package-id", pack.ID, "--actor-id", operator.ID,
				"--expected-version", "0", "--terms-file", write("terms.txt", text))
			if saved.Version != 1 || saved.Text != text {
				t.Fatal("CLI did not preserve the original terms")
			}
			req("GET", public, path, "", "", "", 404)
			header, _ = req("HEAD", public, path, "", "", token, 428)
			if header.Get("ETag") != "" || header.Get("Content-Disposition") != "" {
				t.Fatal("pending agreement disclosed private file metadata")
			}
			view := path + "/terms"
			_, raw := req("GET", public, view, "", "", token, 200)
			var state storage.DownloadGrantTerms
			if err := json.Unmarshal(raw, &state); err != nil || state.Text != text || state.Version != 1 || state.Accepted {
				t.Fatal("recipient could not inspect the exact pending version")
			}
			for range 2 {
				req("POST", public, view, `{"version":1,"accepted":true}`, "", token, 200)
			}
			_, data := req("GET", public, path, "", "", token, 200)
			if string(data) != payload {
				t.Fatal("accepted grant returned different file contents")
			}
			req("PUT", desk, endpoint, `{"text":"Updated terms"}`, `"1"`, "", 200)
			header, raw = req("PUT", desk, endpoint, `{"text":"stale"}`, `"1"`, "", 412)
			if err := json.Unmarshal(raw, &saved); err != nil || header.Get("ETag") != `"2"` || saved.Text != "Updated terms" {
				t.Fatal("stale operator did not receive the current terms")
			}
			req("POST", public, view, `{"version":1,"accepted":true}`, "", token, 412)
			req("GET", public, path, "", "", token, http.StatusPreconditionRequired)
			req("PUT", desk, endpoint, `{"text":""}`, `"2"`, "", 200)
			req("GET", public, path, "", "", token, 200)
			download(candidate, "terms", &saved, "--package-id", pack.ID, "--version", "1")
			if saved.Version != 1 || saved.Text != text || saved.Acceptances != 1 {
				t.Fatal("history did not retain exactly one acceptance")
			}
		})
	}
}
