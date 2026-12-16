// Package backupjob manages asynchronous, single-flight backup jobs for the
// admin desk and remote MCP without ever exposing database DSNs or credentials.
package backupjob

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var (
	ErrUnexpected = errors.New("unexpected contents in backup folder")
	ErrDisabled   = errors.New("backup directory is not configured")
	ErrBusy       = errors.New("a backup is already running")
	ErrNotFound   = errors.New("backup job or bundle not found")
	ErrInvalid    = errors.New("invalid backup name or label")
	ErrForbidden  = errors.New("backup bundle belongs to another site")
	ErrPreflight  = errors.New("database backup tools are unavailable")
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
	SiteID        uuid.UUID
	Engine        storage.Engine
	DSN           string
	BackupDir     string
	Create        func(context.Context, string) error
	AllowDownload bool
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

func (r *Runner) BackupDir() string   { return r.cfg.BackupDir }
func (r *Runner) SiteID() uuid.UUID   { return r.cfg.SiteID }
func (r *Runner) AllowDownload() bool { return r != nil && r.allowDownload.Load() }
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
	if r.cfg.DSN == "" || r.cfg.Create == nil {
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

	err := r.cfg.Create(ctx, outputDir)
	var inventoryBytes int64
	if err == nil {
		var root *os.Root
		root, err = os.OpenRoot(r.cfg.BackupDir)
		if err == nil {
			var summary backup.Summary
			summary, err = backup.ReadSummary(ctx, root, filepath.Base(outputDir))
			root.Close()
			if err == nil && summary.SiteID != r.cfg.SiteID {
				err = ErrForbidden
			}
			inventoryBytes = summary.InventoryBytes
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

func (r *Runner) validateOwnedBundle(ctx context.Context, name string) (*backup.Bundle, error) {
	if r == nil || r.cfg.BackupDir == "" {
		return nil, ErrDisabled
	}
	if !ValidBundleName(name) {
		return nil, ErrInvalid
	}
	r.mu.Lock()
	if r.activeJobID != "" {
		if job, ok := r.jobs[r.activeJobID]; ok && job.Bundle == name {
			r.mu.Unlock()
			return nil, ErrBusy
		}
	}
	r.mu.Unlock()

	root, err := os.OpenRoot(r.cfg.BackupDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrInvalid
	}
	bundle, err := backup.Open(ctx, filepath.Join(r.cfg.BackupDir, name))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if r.cfg.SiteID == uuid.Nil || bundle.SiteID != r.cfg.SiteID {
		return nil, ErrForbidden
	}
	return bundle, nil
}

// VerifyBundle reads all listed payloads even when archive downloads are off.
func (r *Runner) VerifyBundle(ctx context.Context, name string) error {
	bundle, err := r.validateOwnedBundle(ctx, name)
	if err != nil {
		return err
	}
	return bundle.VerifyPayloads(ctx)
}

// ValidateArchive verifies that name is a complete, validated backup bundle
// owned by this site and returns its inventory member metadata before streaming.
func (r *Runner) ValidateArchive(ctx context.Context, name string) ([]backup.Member, error) {
	bundle, err := r.validateOwnedBundle(ctx, name)
	if err != nil {
		return nil, err
	}
	members, err := bundle.Members(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return members, nil
}

// DeleteBundle deletes one named complete bundle directory owned by this site inside BackupDir safely using os.Root.
func (r *Runner) DeleteBundle(name string) error {
	members, err := r.ValidateArchive(context.Background(), name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.cfg.BackupDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// Check the whole tree before deleting anything. Never recursively remove
	// entries that might appear after inspection.
	allowed := map[string]bool{".": true, backup.PrivateDirectory: true, backup.ThemesDirectory: true}
	for _, m := range members {
		allowed[m.Path] = false
		for dir := path.Dir(m.Path); dir != "."; dir = path.Dir(dir) {
			allowed[dir] = true
		}
	}
	bundle, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer bundle.Close()
	var paths []string
	err = fs.WalkDir(bundle.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dir, ok := allowed[p]
		if !ok || dir != d.IsDir() || (!dir && !d.Type().IsRegular()) {
			return ErrUnexpected
		}
		if p != "." {
			paths = append(paths, filepath.FromSlash(p))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range slices.Backward(paths) {
		if err := bundle.Remove(p); err != nil {
			return err
		}
	}
	return root.Remove(name)
}

// StreamArchive writes a .tar.gz archive of a single validated, site-owned bundle's inventory members inside BackupDir.
func (r *Runner) StreamArchive(w io.Writer, name string) error {
	members, err := r.ValidateArchive(context.Background(), name)
	if err != nil {
		return err
	}
	return r.StreamArchiveMembers(w, name, members)
}

// StreamArchiveMembers writes a .tar.gz archive containing only pre-validated
// bundle members from name inside BackupDir.
func (r *Runner) StreamArchiveMembers(w io.Writer, name string, members []backup.Member) error {
	if r == nil || r.cfg.BackupDir == "" {
		return ErrDisabled
	}
	if !ValidBundleName(name) {
		return ErrInvalid
	}
	bundleRoot, err := os.OpenRoot(filepath.Join(r.cfg.BackupDir, name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	defer func() { _ = bundleRoot.Close() }()

	gz := gzip.NewWriter(w)

	tw := tar.NewWriter(gz)

	for _, member := range members {
		rel := filepath.FromSlash(member.Path)
		fi, err := bundleRoot.Lstat(rel)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() || fi.Size() != member.Size {
			return ErrInvalid
		}
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(filepath.Join(name, rel))
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := bundleRoot.Open(rel)
		if err != nil {
			return err
		}
		hash := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tw, hash), f)
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return err
		}
		if n != member.Size || hex.EncodeToString(hash.Sum(nil)) != member.SHA256 {
			return ErrInvalid
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
