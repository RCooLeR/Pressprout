package geoip

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func buildMMDBTarGz(t *testing.T, edition string, mmdbBytes []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name: edition + "_20261208/" + edition + ".mmdb",
		Mode: 0o644,
		Size: int64(len(mmdbBytes)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(mmdbBytes); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]) + "  " + edition + "_20261208.tar.gz\n"
}

func TestUpdaterDownloadsVerifiesSkipsUnchangedAndReconfigures(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "GeoLite2-City.mmdb")
	keyPath := filepath.Join(dir, "maxmind.key")
	if err := os.WriteFile(keyPath, []byte("test-license-key-12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mmdbV1 := buildSyntheticCityMMDB(t, "UA", "Ukraine", "Україна", "30", "Kyiv", "Київ")
	archiveV1, checksumV1 := buildMMDBTarGz(t, "GeoLite2-City", mmdbV1)
	releaseTime := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)

	var headHits, getHits atomic.Int32
	var badChecksum atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "123456" || pass != "test-license-key-12345" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/geoip/databases/GeoLite2-City/download" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Last-Modified", releaseTime.Format(http.TimeFormat))
		if r.Method == http.MethodHead {
			headHits.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		switch r.URL.Query().Get("suffix") {
		case "tar.gz.sha256":
			if badChecksum.Load() {
				_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  bad.tar.gz\n"))
				return
			}
			_, _ = w.Write([]byte(checksumV1))
		case "tar.gz":
			getHits.Add(1)
			_, _ = w.Write(archiveV1)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	db := NewDatabase(dbPath)
	if db.Info().Loaded {
		t.Fatalf("expected unloaded database before first download")
	}

	updater, err := NewUpdater(db, UpdaterConfig{
		Enabled:        false,
		LicenseKeyFile: keyPath,
		Origin:         srv.URL,
		Client:         srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updater.LicenseKeyConfigured() {
		t.Fatalf("expected license key to be detected")
	}

	// Reconfigure dynamically (as the Desk UI does).
	if err := updater.Configure(UpdaterConfig{
		Enabled:   true,
		AccountID: "123456",
		Edition:   "GeoLite2-City",
		Interval:  6 * time.Hour,
	}); err != nil {
		t.Fatal(err)
	}

	updated, err := updater.Check(t.Context())
	if err != nil || !updated {
		t.Fatalf("first Check failed: updated=%v err=%v", updated, err)
	}
	if !db.Info().Loaded {
		t.Fatalf("expected database to be loaded after Check")
	}
	loc := db.LookupString("203.0.113.7", "en")
	if loc.CountryCode != "UA" || loc.City != "Kyiv" {
		t.Fatalf("unexpected lookup after download: %+v", loc)
	}

	// Second check with unchanged Last-Modified must skip downloading the archive.
	updated, err = updater.Check(t.Context())
	if err != nil || updated {
		t.Fatalf("expected unchanged skip: updated=%v err=%v", updated, err)
	}
	if headHits.Load() != 2 || getHits.Load() != 1 {
		t.Fatalf("expected 2 HEADs and 1 GET, got head=%d get=%d", headHits.Load(), getHits.Load())
	}

	// Bad checksum on newer release must fail without corrupting the loaded database.
	releaseTime = releaseTime.Add(6 * time.Hour)
	badChecksum.Store(true)
	if updated, err := updater.Check(t.Context()); err == nil || updated {
		t.Fatalf("expected checksum mismatch error, got updated=%v err=%v", updated, err)
	}
	if loc := db.LookupString("203.0.113.7", "en"); loc.CountryCode != "UA" {
		t.Fatalf("existing database should stay intact after failed checksum: %+v", loc)
	}

	// Wrong account ID must return ErrCredentials.
	badChecksum.Store(false)
	if err := updater.Configure(UpdaterConfig{Enabled: true, AccountID: "999999", Edition: "GeoLite2-City", Interval: 6 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, err := updater.Check(t.Context()); !errors.Is(err, ErrCredentials) {
		t.Fatalf("expected ErrCredentials, got %v", err)
	}
}
