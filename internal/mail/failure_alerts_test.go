package mail

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMailFailureAlertSinkConfigurationAndRedirect(t *testing.T) {
	site := uuid.New()
	dir := t.TempDir()
	settings := filepath.Join(dir, "alerts.json")
	write := func(data map[string]any) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{
		"http://site.example/alerts", "http://localhost/alerts", "https://private@example.test/alerts",
		"https://example.test/alerts?secret=hidden", "https://example.test/alerts#hidden", "//example.test/alerts",
	} {
		write(map[string]any{"version": 1, "site_id": site, "endpoint": invalid})
		if _, err := LoadFailureAlerts(settings, site); err == nil || strings.ContainsAny(err.Error(), "@?#") {
			t.Fatalf("invalid sink endpoint was accepted or exposed: %v", err)
		}
	}
	write(map[string]any{"version": 1, "site_id": site, "endpoint": "https://example.test/alerts", "token_file": ""})
	if _, err := LoadFailureAlerts(settings, site); err == nil {
		t.Fatal("explicit empty authentication file silently disabled authentication")
	}
	var calls atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/repost", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	write(map[string]any{"version": 1, "site_id": site, "endpoint": redirect.URL})
	alerts, err := LoadFailureAlerts(settings, site)
	if err != nil {
		t.Fatal(err)
	}
	if alerts.post(t.Context(), storage.MailFailureAlert{SiteID: site, ID: uuid.New()}) || calls.Load() != 0 {
		t.Fatal("redirect was followed or counted as a sink acknowledgement")
	}
}
