package app

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise the CLI lifecycle as well as both HTTP origins. The 404 monitor is
// the desk setting (Analytics settings), on by default. Each enabled process
// contributes a batch on shutdown. Its successor must see that batch before
// accepting new hits, even when the monitor is off.
func TestNotFoundMonitorCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	dir := t.TempDir()
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	dsnFile := filepath.Join(dir, "dsn")
	check(os.WriteFile(dsnFile, []byte(dsn), 0600))
	engine := os.Getenv("PRESSPROUT_TEST_ENGINE")
	base := []string{"pressprout", "--engine", engine, "--dsn-file", dsnFile}
	password := uuid.NewString()
	identity := access.New(store)
	_, err := identity.CreateUser(ctx, site, "operator", password, access.Admin, "", true)
	check(err)
	// The report needs the SEO capability, which editors hold; a publisher has none.
	_, err = identity.CreateUser(ctx, site, "publisher", password, access.Publisher, "", false)
	check(err)
	operator, err := identity.SignIn(ctx, site, "operator", password)
	check(err)
	publisher, err := identity.SignIn(ctx, site, "publisher", password)
	check(err)

	const publicHost, adminHost = "articles.localhost", "desk.localhost"
	const reportURL = "/api/v1/reports/not-found"
	serve := func(enabled bool, completedBatches int64) {
		t.Helper()
		args := append(base, "serve", "--site-id", site.String(), "--host-id", host.String(),
			"--listen", "127.0.0.1:0", "--ops-listen", "127.0.0.1:0", "--themes-dir", dir,
			"--public-origin", "http://"+publicHost, "--admin-origin", "http://"+adminHost)
		setting, err := store.GetAnalyticsSetting(ctx, site)
		check(err)
		if setting.NotFoundMonitor != enabled {
			_, err = store.SetAnalyticsSetting(ctx, site, setting.Version, storage.AnalyticsSetting{NotFoundMonitor: enabled})
			check(err)
		}
		lifetime, stop := context.WithCancel(ctx)
		reader, writer := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := Run(lifetime, args, writer)
			writer.CloseWithError(err)
			done <- err
		}()
		defer func() {
			stop()
			reader.Close()
			if err := <-done; err != nil {
				t.Errorf("serve shutdown: %v", err)
			}
		}()
		scanner := bufio.NewScanner(reader)
		if !scanner.Scan() {
			t.Fatalf("serve did not start: %v", scanner.Err())
		}
		address, ok := strings.CutPrefix(scanner.Text(), "Public HTTP listening on ")
		if !ok || !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "Operations HTTP listening on ") {
			t.Fatal("serve did not announce both listeners")
		}
		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		request := func(method, host, path, token string, want int) []byte {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, method, "http://"+address+path, nil)
			check(err)
			req.Host = host
			if token != "" {
				req.AddCookie(&http.Cookie{Name: "pressprout_dev", Value: token})
			}
			resp, err := client.Do(req)
			check(err)
			defer resp.Body.Close()
			if resp.StatusCode != want {
				t.Fatalf("%s %s returned %d, want %d", method, host, resp.StatusCode, want)
			}
			body, err := io.ReadAll(resp.Body)
			check(err)
			return body
		}
		request("GET", adminHost, reportURL, "", 401)
		request("GET", adminHost, reportURL, publisher.Token, 403)
		body := request("GET", adminHost, reportURL, operator.Token, 200)
		var report struct {
			Enabled bool                  `json:"enabled"`
			Items   []storage.NotFoundHit `json:"items"`
		}
		check(json.Unmarshal(body, &report))
		if report.Enabled != enabled {
			t.Fatalf("report enabled = %t, serving instance enabled = %t", report.Enabled, enabled)
		}
		if completedBatches == 0 {
			if len(report.Items) != 0 {
				t.Fatal("new site already had recorded misses")
			}
		} else if len(report.Items) != 2 || report.Items[0].Path != "/old-guide" || report.Items[0].Hits != 2*completedBatches ||
			report.Items[1].Path != "/another-guide" || report.Items[1].Hits != completedBatches || report.Items[0].LastSeen.IsZero() {
			t.Fatalf("history after %d completed monitor batches: %+v", completedBatches, report.Items)
		}
		request("GET", publicHost, "/old-guide?source=never-store", "", 404)
		request("HEAD", publicHost, "/old-guide/", "", 404)
		request("GET", publicHost, "/another-guide", "", 404)
		request("GET", publicHost, "/credentialed", publisher.Token, 404)
		request("GET", publicHost, "/download/example", "", 404)
		request("GET", publicHost, reportURL, "", 404)
		request("GET", "other.localhost", "/wrong-origin", "", 404)
	}
	serve(true, 0)
	serve(true, 1)
	serve(false, 2)
	after, err := store.NotFoundReport(ctx, site, host, 10)
	check(err)
	if len(after) != 2 || after[0].Hits != 4 || after[1].Hits != 2 {
		t.Fatalf("disabled server wrote observations: %+v", after)
	}

	// Use a past clock to create genuine old buckets. Reading with that same
	// clock after worker --once distinguishes physical cleanup from a date filter.
	past := time.Now().UTC().AddDate(0, 0, -31)
	history, err := storage.Open(ctx, storage.Engine(engine), dsn, storage.WithClock(func() time.Time { return past }))
	check(err)
	defer history.Close()
	otherSite := uuid.New()
	old := []storage.NotFoundHit{{Path: "/retired", Hits: 3, LastSeen: past}}
	for _, id := range []uuid.UUID{site, otherSite} {
		check(history.RecordNotFound(ctx, id, host, old))
	}
	check(Run(ctx, append(base, "worker", "--site-id", site.String(), "--once"), io.Discard))
	expired, err := history.NotFoundReport(ctx, site, host, 1)
	check(err)
	other, err := history.NotFoundReport(ctx, otherSite, host, 1)
	check(err)
	if len(expired) != 0 || len(other) != 1 || other[0].Hits != 3 {
		t.Fatal("worker did not expire only the requested site's old observations")
	}
}
