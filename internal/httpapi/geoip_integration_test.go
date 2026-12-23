package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/geoip"
)

// Removing the managed license key reports success only once the file is gone.
func TestGeoIPLicenseKeyRemovalContract(t *testing.T) {
	ctx, store, site := t.Context(), editorialAITestStore(t), uuid.New()
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "secrets", "maxmind.key")
	updater, err := geoip.NewUpdater(geoip.NewDatabase(filepath.Join(dir, "city.mmdb")), geoip.UpdaterConfig{Enabled: true, AccountID: "1234", LicenseKeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{store: store, siteID: site, geoIPUpdater: updater, geoIPLicenseKeyFile: keyFile, geoIPLicenseKeyWritable: true}
	remove := func(status int) (string, geoIPView) {
		t.Helper()
		res := httptest.NewRecorder()
		api.deleteGeoIPLicenseKey(res, httptest.NewRequestWithContext(ctx, http.MethodDelete, "/", nil),
			access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin})
		if res.Code != status {
			t.Fatalf("removal answered %d, want %d: %s", res.Code, status, res.Body)
		}
		var view geoIPView
		if status == http.StatusOK {
			if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
		}
		return res.Body.String(), view
	}

	// The secrets folder is not there yet: nothing to remove.
	remove(http.StatusOK)

	// Something at the path that cannot be removed. A directory with a file in
	// it fails for every user, also for root in a container.
	if err := os.MkdirAll(filepath.Join(keyFile, "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := updater.Configure(geoip.UpdaterConfig{Enabled: true, AccountID: "1234"}); err != nil {
		t.Fatal(err)
	}
	if body, _ := remove(http.StatusInternalServerError); !strings.Contains(body, "secret-delete-failed") || strings.Contains(body, dir) {
		t.Fatalf("failed removal: %s", body)
	}
	if !updater.Status().Enabled {
		t.Fatal("updates were turned off although the key was not removed")
	}

	if err := os.RemoveAll(keyFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("test-license-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !updater.Status().LicenseKeyConfigured {
		t.Fatal("test key is not readable")
	}
	for range 2 {
		_, view := remove(http.StatusOK)
		if view.LicenseKeySource != "none" || view.Updater == nil || view.Updater.LicenseKeyConfigured || view.Updater.Enabled {
			t.Fatalf("state after removal: %+v", view)
		}
	}
	if _, err := os.Lstat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("key file after removal: %v", err)
	}
}
