package geoip

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultEdition is MaxMind's free City database.
	DefaultEdition = "GeoLite2-City"
	// DefaultUpdateInterval matches how often MaxMind suggests checking; a check is one HEAD
	// request and a download happens only when MaxMind publishes a newer release.
	DefaultUpdateInterval = 6 * time.Hour
	// MinUpdateInterval keeps checks well inside MaxMind's daily request limits.
	MinUpdateInterval = time.Hour
	// DefaultDownloadOrigin is MaxMind's database download service.
	DefaultDownloadOrigin = "https://download.maxmind.com"

	maxArchiveBytes   = 512 << 20
	maxChecksumBytes  = 1 << 10
	maxLicenseKeySize = 256
	checkTimeout      = 15 * time.Minute
)

var (
	editionPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	accountIDPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	sha256Pattern    = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// ErrCredentials reports that MaxMind refused the account ID or license key.
var ErrCredentials = errors.New("MaxMind refused the account ID or license key")

// UpdaterConfig selects the MaxMind account and edition an Updater downloads.
type UpdaterConfig struct {
	Enabled        bool
	AccountID      string
	LicenseKeyFile string
	Edition        string
	Interval       time.Duration
	// Origin and Client are for tests; production uses DefaultDownloadOrigin and a default client.
	Origin string
	Client *http.Client
}

// UpdateStatus is what the desk shows about automatic updates. It never holds credentials.
type UpdateStatus struct {
	Enabled              bool       `json:"enabled"`
	Edition              string     `json:"edition"`
	IntervalSeconds      int64      `json:"interval_seconds"`
	LicenseKeyConfigured bool       `json:"license_key_configured"`
	LastCheck            *time.Time `json:"last_check,omitempty"`
	LastUpdate           *time.Time `json:"last_update,omitempty"`
	ReleasedAt           *time.Time `json:"released_at,omitempty"`
	NextCheck            *time.Time `json:"next_check,omitempty"`
	LastError            string     `json:"last_error,omitempty"`
}

// Updater keeps a Database's file current from MaxMind's download service.
// Non-secret settings (Enabled, AccountID, Edition, Interval) can be updated live via Configure.
type Updater struct {
	db     *Database
	client *http.Client
	origin string
	notify chan struct{}

	run    sync.Mutex
	mu     sync.Mutex
	cfg    UpdaterConfig
	status UpdateStatus
}

// ValidateUpdaterConfig checks the settings without reading the license key.
func ValidateUpdaterConfig(cfg UpdaterConfig) error {
	if cfg.Edition != "" && !editionPattern.MatchString(cfg.Edition) {
		return errors.New("the MaxMind edition is an edition ID such as GeoLite2-City")
	}
	if cfg.Interval != 0 && cfg.Interval < MinUpdateInterval {
		return fmt.Errorf("the GeoIP update interval must be at least %s", MinUpdateInterval)
	}
	if cfg.AccountID != "" && !accountIDPattern.MatchString(cfg.AccountID) {
		return errors.New("the MaxMind account ID is a number")
	}
	if cfg.Enabled {
		if !accountIDPattern.MatchString(cfg.AccountID) {
			return errors.New("the MaxMind account ID is a number")
		}
		if strings.TrimSpace(cfg.LicenseKeyFile) == "" {
			return errors.New("a MaxMind license key file is required")
		}
	}
	return nil
}

// NewUpdater prepares automatic updates of db's file. It may start disabled and be enabled later
// through Configure from the Desk without restarting the server.
func NewUpdater(db *Database, cfg UpdaterConfig) (*Updater, error) {
	if db == nil {
		return nil, errors.New("automatic GeoIP updates need a database file path")
	}
	if err := ValidateUpdaterConfig(cfg); err != nil {
		return nil, err
	}
	cfg = normalizeUpdaterConfig(cfg)
	u := &Updater{
		db:     db,
		cfg:    cfg,
		client: cfg.Client,
		origin: strings.TrimRight(cfg.Origin, "/"),
		notify: make(chan struct{}, 1),
	}
	if u.client == nil {
		u.client = &http.Client{}
	}
	if u.origin == "" {
		u.origin = DefaultDownloadOrigin
	}
	u.status = UpdateStatus{
		Enabled:         cfg.Enabled,
		Edition:         cfg.Edition,
		IntervalSeconds: int64(cfg.Interval / time.Second),
	}
	if info, err := os.Stat(db.path); err == nil {
		released := info.ModTime().UTC()
		u.status.ReleasedAt = &released
	}
	return u, nil
}

func normalizeUpdaterConfig(cfg UpdaterConfig) UpdaterConfig {
	cfg.AccountID = strings.TrimSpace(cfg.AccountID)
	cfg.Edition = strings.TrimSpace(cfg.Edition)
	if cfg.Edition == "" {
		cfg.Edition = DefaultEdition
	}
	if cfg.Interval == 0 {
		cfg.Interval = DefaultUpdateInterval
	}
	return cfg
}

// Configure updates the runtime preferences (Enabled, AccountID, Edition, Interval) and wakes Run.
// Empty LicenseKeyFile keeps the existing configured path.
func (u *Updater) Configure(cfg UpdaterConfig) error {
	if u == nil {
		return errors.New("geoip updater is not initialized")
	}
	u.mu.Lock()
	if strings.TrimSpace(cfg.LicenseKeyFile) == "" {
		cfg.LicenseKeyFile = u.cfg.LicenseKeyFile
	}
	cfg.Origin = u.cfg.Origin
	cfg.Client = u.cfg.Client
	if err := ValidateUpdaterConfig(cfg); err != nil {
		u.mu.Unlock()
		return err
	}
	cfg = normalizeUpdaterConfig(cfg)
	wasEnabled := u.cfg.Enabled
	u.cfg = cfg
	u.status.Enabled = cfg.Enabled
	u.status.Edition = cfg.Edition
	u.status.IntervalSeconds = int64(cfg.Interval / time.Second)
	if !cfg.Enabled {
		u.status.NextCheck = nil
	} else if !wasEnabled {
		// Clear stale errors when freshly enabled so the UI reflects the new run.
		u.status.LastError = ""
	}
	u.mu.Unlock()
	u.signal()
	return nil
}

// Trigger wakes Run to perform a check if automatic updates are enabled.
func (u *Updater) Trigger() {
	if u != nil {
		u.signal()
	}
}

func (u *Updater) signal() {
	select {
	case u.notify <- struct{}{}:
	default:
	}
}

// LicenseKeyConfigured reports whether the configured license key file exists and holds a valid key.
func (u *Updater) LicenseKeyConfigured() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	path := u.cfg.LicenseKeyFile
	u.mu.Unlock()
	if strings.TrimSpace(path) == "" {
		return false
	}
	_, err := readLicenseKey(path)
	return err == nil
}

// Status returns a copy of the latest update state.
func (u *Updater) Status() UpdateStatus {
	if u == nil {
		return UpdateStatus{}
	}
	u.mu.Lock()
	st := u.status
	keyPath := u.cfg.LicenseKeyFile
	u.mu.Unlock()
	if strings.TrimSpace(keyPath) != "" {
		_, err := readLicenseKey(keyPath)
		st.LicenseKeyConfigured = err == nil
	}
	return st
}

// Run checks on schedule while Enabled is true, sleeping idle when disabled, until ctx ends.
// Failures are kept in Status and retried at the next interval; the loaded file stays in use.
func (u *Updater) Run(ctx context.Context) {
	if u == nil {
		return
	}
	for {
		u.mu.Lock()
		enabled := u.cfg.Enabled
		interval := u.cfg.Interval
		last := u.status.LastCheck
		u.mu.Unlock()

		if !enabled {
			u.setNext(nil)
			select {
			case <-ctx.Done():
				return
			case <-u.notify:
				continue
			}
		}

		wait := time.Duration(0)
		if last != nil {
			wait = max(0, interval-time.Since(*last))
		}
		next := time.Now().Add(wait).UTC()
		u.setNext(&next)

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-u.notify:
			timer.Stop()
			// Re-evaluate configuration; if enabled and never checked or freshly enabled, loop checks now.
			u.mu.Lock()
			stillEnabled := u.cfg.Enabled
			loaded := u.db.Info().Loaded
			u.mu.Unlock()
			if stillEnabled && !loaded {
				if _, err := u.Check(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "geoip database update failed", "error", err)
				}
			}
			continue
		case <-timer.C:
		}
		if _, err := u.Check(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "geoip database update failed", "error", err)
		}
	}
}

func (u *Updater) setNext(at *time.Time) {
	u.mu.Lock()
	u.status.NextCheck = at
	u.mu.Unlock()
}

// Check asks MaxMind for the release date and downloads, verifies and installs a newer file.
// It reports whether a new file was installed.
func (u *Updater) Check(ctx context.Context) (bool, error) {
	if u == nil {
		return false, errors.New("geoip updater is not configured")
	}
	u.run.Lock()
	defer u.run.Unlock()

	u.mu.Lock()
	cfg := u.cfg
	u.mu.Unlock()

	if !accountIDPattern.MatchString(cfg.AccountID) {
		return false, errors.New("configure a numeric MaxMind account ID before checking for updates")
	}
	if strings.TrimSpace(cfg.LicenseKeyFile) == "" {
		return false, errors.New("configure a MaxMind license key file before checking for updates")
	}

	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	released, updated, err := u.check(ctx, cfg)
	now := time.Now().UTC()
	u.mu.Lock()
	u.status.LastCheck = &now
	if err != nil {
		u.status.LastError = err.Error()
	} else {
		u.status.LastError = ""
		if !released.IsZero() {
			r := released.UTC()
			u.status.ReleasedAt = &r
		}
		if updated {
			u.status.LastUpdate = &now
		}
	}
	u.mu.Unlock()
	return updated, err
}

func (u *Updater) check(ctx context.Context, cfg UpdaterConfig) (time.Time, bool, error) {
	key, err := readLicenseKey(cfg.LicenseKeyFile)
	if err != nil {
		return time.Time{}, false, err
	}
	head, err := u.request(ctx, http.MethodHead, cfg, "tar.gz", key)
	if err != nil {
		return time.Time{}, false, err
	}
	head.Body.Close()
	released, _ := http.ParseTime(head.Header.Get("Last-Modified"))
	if current, err := os.Stat(u.db.path); err == nil && current.Mode().IsRegular() && !released.IsZero() && !released.After(current.ModTime()) {
		if !u.db.Info().Loaded {
			_ = u.db.Reload()
		}
		return released, false, nil
	}
	want, err := u.checksum(ctx, cfg, key)
	if err != nil {
		return time.Time{}, false, err
	}
	if err := u.install(ctx, cfg, key, want, released); err != nil {
		return time.Time{}, false, err
	}
	return released, true, nil
}

func (u *Updater) request(ctx context.Context, method string, cfg UpdaterConfig, suffix, key string) (*http.Response, error) {
	target := u.origin + "/geoip/databases/" + url.PathEscape(cfg.Edition) + "/download?suffix=" + url.QueryEscape(suffix)
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, err
	}
	// Go's http.Client drops Authorization when MaxMind redirects to its storage host.
	req.SetBasicAuth(cfg.AccountID, key)
	resp, err := u.client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("reach MaxMind: %w", urlErr.Err)
		}
		return nil, fmt.Errorf("reach MaxMind: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return resp, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		resp.Body.Close()
		return nil, ErrCredentials
	case resp.StatusCode == http.StatusTooManyRequests:
		resp.Body.Close()
		return nil, errors.New("MaxMind's daily download limit was reached; the next check retries")
	case resp.StatusCode == http.StatusNotFound:
		resp.Body.Close()
		return nil, fmt.Errorf("MaxMind has no edition %q for this account", cfg.Edition)
	default:
		resp.Body.Close()
		return nil, fmt.Errorf("MaxMind answered HTTP %d", resp.StatusCode)
	}
}

func (u *Updater) checksum(ctx context.Context, cfg UpdaterConfig, key string) ([]byte, error) {
	resp, err := u.request(ctx, http.MethodGet, cfg, "tar.gz.sha256", key)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBytes))
	if err != nil {
		return nil, fmt.Errorf("read the MaxMind checksum: %w", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 || !sha256Pattern.MatchString(fields[0]) {
		return nil, errors.New("MaxMind sent no SHA-256 checksum")
	}
	return hex.DecodeString(fields[0])
}

// install streams the archive once: the gzip reader sees the bytes the hash sees, and the
// extracted file replaces the database only after the whole archive matches the checksum.
func (u *Updater) install(ctx context.Context, cfg UpdaterConfig, key string, want []byte, released time.Time) (err error) {
	resp, err := u.request(ctx, http.MethodGet, cfg, "tar.gz", key)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dir := filepath.Dir(u.db.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create the GeoIP folder: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".geoip-*.mmdb")
	if err != nil {
		return fmt.Errorf("create a GeoIP download file: %w", err)
	}
	defer func() {
		if err != nil {
			temp.Close()
			os.Remove(temp.Name())
		}
	}()
	digest := sha256.New()
	body := &limitedReader{r: io.TeeReader(resp.Body, digest), left: maxArchiveBytes}
	if err := extractMMDB(body, temp, cfg.Edition); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return fmt.Errorf("read the MaxMind archive: %w", err)
	}
	if subtle.ConstantTimeCompare(digest.Sum(nil), want) != 1 {
		return errors.New("the MaxMind archive does not match its SHA-256 checksum")
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	raw, err := os.ReadFile(temp.Name())
	if err != nil {
		return err
	}
	if _, err := parseMMDB(raw); err != nil {
		return fmt.Errorf("the downloaded GeoIP database is not valid: %w", err)
	}
	if err := os.Chmod(temp.Name(), 0o644); err != nil {
		return err
	}
	if released.IsZero() {
		released = time.Now()
	}
	if err := os.Chtimes(temp.Name(), released, released); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), u.db.path); err != nil {
		return fmt.Errorf("install the GeoIP database: %w", err)
	}
	return u.db.Reload()
}

// extractMMDB copies the edition's .mmdb member, such as GeoLite2-City_20261205/GeoLite2-City.mmdb.
func extractMMDB(archive io.Reader, out io.Writer, edition string) error {
	unzipped, err := gzip.NewReader(archive)
	if err != nil {
		return fmt.Errorf("read the MaxMind archive: %w", err)
	}
	defer unzipped.Close()
	entries := tar.NewReader(unzipped)
	for {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the MaxMind archive has no %s.mmdb", edition)
		}
		if err != nil {
			return fmt.Errorf("read the MaxMind archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg || path.Base(header.Name) != edition+".mmdb" {
			continue
		}
		if header.Size <= 0 || header.Size > maxMMDBBytes {
			return errors.New("the GeoIP database in the archive must be up to 256 MiB")
		}
		if _, err := io.CopyN(out, entries, header.Size); err != nil {
			return fmt.Errorf("extract the GeoIP database: %w", err)
		}
		// Read to the end of the tar stream so the gzip trailer is checked.
		for {
			if _, err := entries.Next(); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return fmt.Errorf("read the MaxMind archive: %w", err)
			}
		}
	}
}

type limitedReader struct {
	r    io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errors.New("the MaxMind archive is larger than 512 MiB")
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

func readLicenseKey(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", errors.New("read the MaxMind license key file")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxLicenseKeySize+1))
	if err != nil || len(raw) > maxLicenseKeySize {
		return "", errors.New("the MaxMind license key file holds one key of up to 256 bytes")
	}
	key := strings.TrimSpace(string(raw))
	if key == "" || strings.ContainsAny(key, "\r\n\t ") {
		return "", errors.New("the MaxMind license key file holds one key of up to 256 bytes")
	}
	return key, nil
}
