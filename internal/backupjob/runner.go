// Package backupjob manages asynchronous, single-flight backup jobs for the
// admin desk and remote MCP without ever exposing database DSNs or credentials.
package backupjob

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var (
	ErrDisabled  = errors.New("backup directory is not configured")
	ErrBusy      = errors.New("a backup is already running")
	ErrNotFound  = errors.New("backup job or bundle not found")
	ErrInvalid   = errors.New("invalid backup name or label")
	ErrPreflight = errors.New("database backup tools are unavailable")
)

var (
	labelPattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)
	bundleNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

const (
	maxRetainedJobs = 20
	backupTimeout   = 30 * time.Minute
)

// Config holds the server-owned parameters required to execute a backup bundle.
type Config struct {
	SiteID          uuid.UUID
	Engine          storage.Engine
	DSN             string
	BackupDir       string
	PrivateFilesDir string
	ThemesDir       string
	Modules         []backup.Module
	AllowDownload   bool
}

// Job tracks one asynchronous backup run.
type Job struct {
	ID             string     `json:"id"`
	Bundle         string     `json:"bundle"`
	State          string     `json:"state"` // running | complete | failed
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Error          string     `json:"error,omitempty"`
	InventoryBytes int64      `json:"inventory_bytes,omitempty"`
}

// PreflightResult summarizes whether the host can take backups right now.
type PreflightResult struct {
	Ready  bool   `json:"ready"`
	Engine string `json:"engine,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Runner serializes backup execution per site process.
type Runner struct {
	cfg Config

	allowDownload atomic.Bool

	mu          sync.Mutex
	activeJobID string
	jobs        map[string]*Job
	order       []string
}

// New constructs a backup job runner for the given server configuration.
func New(cfg Config) *Runner {
	r := &Runner{
		cfg:  cfg,
		jobs: make(map[string]*Job),
	}
	r.allowDownload.Store(cfg.AllowDownload)
	return r
}

func (r *Runner) BackupDir() string          { return r.cfg.BackupDir }
func (r *Runner) SiteID() uuid.UUID          { return r.cfg.SiteID }
func (r *Runner) AllowDownload() bool        { return r != nil && r.allowDownload.Load() }
func (r *Runner) SetAllowDownload(allow bool) {
	if r != nil {
		r.allowDownload.Store(allow)
	}
}

// Preflight verifies that backup-dir and native database dump tools are ready.
func (r *Runner) Preflight() PreflightResult {
	if r == nil || r.cfg.BackupDir == "" {
		return PreflightResult{Ready: false, Detail: "Start Pressprout with --backup-dir (PRESSPROUT_BACKUP_DIR) to enable backups."}
	}
	if r.cfg.DSN == "" {
		return PreflightResult{Ready: false, Engine: string(r.cfg.Engine), Detail: "Database connection parameters are unavailable for live backups."}
	}
	if err := backup.CheckNativeTools(r.cfg.Engine, r.cfg.DSN, false); err != nil {
		return PreflightResult{Ready: false, Engine: string(r.cfg.Engine), Detail: err.Error()}
	}
	return PreflightResult{Ready: true, Engine: string(r.cfg.Engine)}
}

// Start launches a single-flight asynchronous backup bundle creation.
func (r *Runner) Start(ctx context.Context, label string) (Job, error) {
	if r == nil || r.cfg.BackupDir == "" {
		return Job{}, ErrDisabled
	}
	label = strings.TrimSpace(label)
	if label != "" && !labelPattern.MatchString(label) {
		return Job{}, fmt.Errorf("%w: label must start with a letter or digit and use only letters, digits, hyphens, or underscores (up to 48 characters)", ErrInvalid)
	}
	preflight := r.Preflight()
	if !preflight.Ready {
		return Job{}, fmt.Errorf("%w: %s", ErrPreflight, preflight.Detail)
	}
	if err := os.MkdirAll(r.cfg.BackupDir, 0o700); err != nil {
		return Job{}, fmt.Errorf("prepare backup directory: %w", err)
	}

	r.mu.Lock()
	if r.activeJobID != "" {
		r.mu.Unlock()
		return Job{}, ErrBusy
	}
	now := time.Now().UTC()
	bundle := "backup-" + now.Format("20060102-150405Z")
	if label != "" {
		bundle += "-" + label
	}
	outputDir := filepath.Join(r.cfg.BackupDir, bundle)
	if _, err := os.Stat(outputDir); err == nil {
		bundle += "-" + uuid.NewString()[:6]
		outputDir = filepath.Join(r.cfg.BackupDir, bundle)
	}
	job := &Job{
		ID:        uuid.NewString(),
		Bundle:    bundle,
		State:     "running",
		StartedAt: now,
	}
	r.activeJobID = job.ID
	r.jobs[job.ID] = job
	r.order = append(r.order, job.ID)
	if len(r.order) > maxRetainedJobs {
		evict := r.order[0]
		r.order = r.order[1:]
		if evict != r.activeJobID {
			delete(r.jobs, evict)
		}
	}
	snapshot := *job
	r.mu.Unlock()

	runCtx := context.WithoutCancel(ctx)
	go r.execute(runCtx, job.ID, outputDir)
	return snapshot, nil
}

func (r *Runner) execute(parent context.Context, jobID, outputDir string) {
	ctx, cancel := context.WithTimeout(parent, backupTimeout)
	defer cancel()

	err := backup.Create(ctx, outputDir, r.cfg.PrivateFilesDir, r.cfg.ThemesDir, r.cfg.SiteID, r.cfg.Engine, r.cfg.Modules, func(w io.Writer) error {
		return backup.DumpDatabase(ctx, r.cfg.Engine, r.cfg.DSN, w)
	})
	var inventoryBytes int64
	if err == nil {
		if bundles, _, listErr := backup.ListBundles(context.Background(), r.cfg.BackupDir, 500); listErr == nil {
			base := filepath.Base(outputDir)
			for _, b := range bundles {
				if b.Name == base && b.Summary != nil {
					inventoryBytes = b.Summary.InventoryBytes
					break
				}
			}
		}
	}
	finished := time.Now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	if job, ok := r.jobs[jobID]; ok {
		job.FinishedAt = &finished
		job.InventoryBytes = inventoryBytes
		if err != nil {
			job.State = "failed"
			job.Error = sanitizeError(err)
		} else {
			job.State = "complete"
		}
	}
	if r.activeJobID == jobID {
		r.activeJobID = ""
	}
}

func sanitizeError(err error) string {
	msg := err.Error()
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

// Get returns a copy of one backup job by ID.
func (r *Runner) Get(id string) (Job, bool) {
	if r == nil {
		return Job{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	job, ok := r.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *job, true
}

// Active returns the currently running job, if any.
func (r *Runner) Active() *Job {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeJobID == "" {
		return nil
	}
	if job, ok := r.jobs[r.activeJobID]; ok {
		cp := *job
		return &cp
	}
	return nil
}

// Recent returns recent jobs newest first.
func (r *Runner) Recent() []Job {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Job, 0, len(r.order))
	for i := len(r.order) - 1; i >= 0; i-- {
		if job, ok := r.jobs[r.order[i]]; ok {
			out = append(out, *job)
		}
	}
	return out
}

// ValidBundleName validates a single-segment backup directory name.
func ValidBundleName(name string) bool {
	return bundleNamePattern.MatchString(name) && !strings.Contains(name, "..")
}

// DeleteBundle deletes one named bundle directory inside BackupDir safely using os.Root.
func (r *Runner) DeleteBundle(name string) error {
	if r == nil || r.cfg.BackupDir == "" {
		return ErrDisabled
	}
	if !ValidBundleName(name) {
		return ErrInvalid
	}
	r.mu.Lock()
	if r.activeJobID != "" {
		if job, ok := r.jobs[r.activeJobID]; ok && job.Bundle == name {
			r.mu.Unlock()
			return ErrBusy
		}
	}
	r.mu.Unlock()

	root, err := os.OpenRoot(r.cfg.BackupDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrInvalid
	}
	return root.RemoveAll(name)
}

// StreamArchive writes a .tar.gz archive of a single validated bundle inside BackupDir.
func (r *Runner) StreamArchive(w io.Writer, name string) error {
	if r == nil || r.cfg.BackupDir == "" {
		return ErrDisabled
	}
	if !ValidBundleName(name) {
		return ErrInvalid
	}
	root, err := os.OpenRoot(r.cfg.BackupDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrInvalid
	}

	gz := gzip.NewWriter(w)
	defer func() { _ = gz.Close() }()
	tw := tar.NewWriter(gz)
	defer func() { _ = tw.Close() }()

	subFS := root.FS()
	var paths []string
	if err := fs.WalkDir(subFS, name, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		paths = append(paths, p)
		return nil
	}); err != nil {
		return err
	}
	sort.Strings(paths)
	for _, p := range paths {
		fi, err := fs.Stat(subFS, p)
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(p)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			f, err := subFS.Open(p)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tw, f)
			_ = f.Close()
			if copyErr != nil {
				return copyErr
			}
		}
	}
	return nil
}
