package importjob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Config sets up the import worker of one site.
type Config struct {
	Store  *storage.Store
	SiteID uuid.UUID
	// Dir holds the uploaded files of unfinished jobs; it is created when missing.
	Dir string
	// PrivateFilesDir receives imported attachments; empty means the server cannot import them.
	PrivateFilesDir string
	// Lease is how long a job stays claimed without a renewal (default one minute).
	Lease time.Duration
	// Idle is how often the worker looks for work when nobody wakes it (default 15 seconds).
	Idle time.Duration
}

// Runner is the import worker: it claims one job at a time, renews its lease while it runs and
// records the outcome. Several servers can share a database; only one of them runs a site's job.
type Runner struct {
	cfg    Config
	base   *os.Root
	worker uuid.UUID
	wake   chan struct{}
}

// New opens the import directory.
func New(cfg Config) (*Runner, error) {
	if cfg.Store == nil || cfg.SiteID == uuid.Nil || cfg.Dir == "" {
		return nil, errors.New("the import worker needs a store, a site and an import directory")
	}
	if cfg.Lease <= 0 {
		cfg.Lease = time.Minute
	}
	if cfg.Idle <= 0 {
		cfg.Idle = 15 * time.Second
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, errors.New("could not create the import directory")
	}
	base, err := os.OpenRoot(cfg.Dir)
	if err != nil {
		return nil, errors.New("could not open the import directory")
	}
	return &Runner{cfg: cfg, base: base, worker: uuid.New(), wake: make(chan struct{}, 1)}, nil
}

// Close releases the import directory; call it after Run returned.
func (r *Runner) Close() error { return r.base.Close() }

// Attachments reports whether jobs can import files from an uploads ZIP.
func (r *Runner) Attachments() bool { return r.cfg.PrivateFilesDir != "" }

// Files creates the directory of a new job for its uploaded files.
func (r *Runner) Files(job uuid.UUID) (*os.Root, error) {
	return jobRoot(r.base, r.cfg.SiteID, job, true)
}

// Remove deletes a job's files.
func (r *Runner) Remove(job uuid.UUID) error {
	return r.base.RemoveAll(filepath.Join(r.cfg.SiteID.String(), job.String()))
}

// Wake makes the worker look for a job now.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run works until ctx ends. A job interrupted by shutdown keeps its lease, which expires, so the
// next server start resumes it.
func (r *Runner) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-r.wake:
		}
		// Jobs wait while the import module is off.
		for ctx.Err() == nil && r.cfg.Store.ModuleOn(ctx, builtinmodules.Import) {
			job, err := r.cfg.Store.ClaimImportJob(ctx, r.cfg.SiteID, r.worker, r.cfg.Lease)
			if err != nil {
				break
			}
			r.run(ctx, job)
		}
		timer.Reset(r.cfg.Idle)
	}
}

// errStopRequested ends a run an operator stopped.
var errStopRequested = errors.New("import stopped by an operator")

func (r *Runner) run(ctx context.Context, job storage.ImportJob) {
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var phase atomic.Value
	phase.Store("importing")
	var done, total atomic.Int64
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		ticker := time.NewTicker(r.cfg.Lease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-ticker.C:
			}
			stop, err := r.cfg.Store.RenewImportJob(ctx, r.cfg.SiteID, job.JobID, r.worker, r.cfg.Lease, phase.Load().(string), done.Load(), total.Load())
			switch {
			case errors.Is(err, storage.ErrConflict):
				cancel(storage.ErrConflict)
				return
			case stop:
				cancel(errStopRequested)
				return
			}
		}
	}()
	report, runErr := r.importJob(work, job, &phase, &done, &total)
	cancel(nil)
	<-renewed
	if ctx.Err() != nil || errors.Is(context.Cause(work), storage.ErrConflict) {
		return // shutdown or a lost lease: the next claim resumes the job
	}
	_, _ = r.cfg.Store.RenewImportJob(ctx, r.cfg.SiteID, job.JobID, r.worker, r.cfg.Lease, phase.Load().(string), done.Load(), total.Load())
	state, problem := storage.ImportCompleted, ""
	switch {
	case errors.Is(context.Cause(work), errStopRequested):
		state = storage.ImportStopped
	case errors.Is(runErr, importer.ErrUnreconciled):
		problem = "The import finished, and some items need you to reconcile them; the report lists them."
	case runErr != nil:
		state, problem = storage.ImportFailed, withoutPaths(runErr).Error()
	}
	var raw []byte
	if report != nil {
		raw = boundedReport(*report)
	}
	if err := r.cfg.Store.FinishImportJob(ctx, r.cfg.SiteID, job.JobID, r.worker, state, raw, problem); err == nil && state == storage.ImportCompleted {
		_ = r.Remove(job.JobID)
	}
}

func (r *Runner) importJob(ctx context.Context, job storage.ImportJob, phase *atomic.Value, done, total *atomic.Int64) (*importer.Report, error) {
	files, err := jobRoot(r.base, r.cfg.SiteID, job.JobID, false)
	if err != nil {
		return nil, errors.New("the uploaded files of this import are gone; start a new import")
	}
	defer files.Close()
	if job.HasUploads {
		if !r.Attachments() {
			return nil, errors.New("this server has no private files directory, so it cannot import attachments")
		}
		phase.Store("unpacking")
		err := unpackUploads(files, func(n, all int) { done.Store(int64(n)); total.Store(int64(all)) })
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	phase.Store("importing")
	done.Store(0)
	source, err := files.Open(SourceFile)
	if err != nil {
		return nil, errors.New("the uploaded export of this import is gone; start a new import")
	}
	defer source.Close()
	var acf []byte
	if raw, err := files.ReadFile(ACFFile); err == nil {
		acf = raw
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	rawMapping, err := files.ReadFile(MappingFile)
	if err != nil {
		return nil, errors.New("the mapping of this import is gone; start a new import")
	}
	mapping, err := importer.ReadMapping(bytes.NewReader(rawMapping))
	if err != nil {
		return nil, err
	}
	maxWXRBytes := r.cfg.Store.Limits().MaxWXRImportBytes()
	if inventory, err := importer.InspectWordPressWithOptions(source, nil, nil, importer.Options{MaxWXRBytes: maxWXRBytes}); err == nil {
		total.Store(int64(inventory.Items))
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	opts := importer.Options{SiteID: r.cfg.SiteID, ActorID: job.ActorID, HostID: job.HostID, Publish: job.Publish, MaxWXRBytes: maxWXRBytes,
		Progress: func(items int) { done.Add(int64(items)) }}
	if opts.Gardens, err = importer.LoadGardenTargets(ctx, r.cfg.Store, r.cfg.SiteID, job.PathTemplates && job.Publish); err != nil {
		return nil, err
	}
	if opts.HostID != uuid.Nil {
		if opts.Languages, err = r.cfg.Store.LanguageLayout(ctx, r.cfg.SiteID, opts.HostID); err != nil {
			return nil, err
		}
	}
	if job.PathTemplates && job.Publish {
		opts.SuggestPath = r.cfg.Store.PathSuggester(ctx, r.cfg.SiteID, opts.HostID)
	}
	if job.HasUploads {
		uploads, err := files.OpenRoot(uploadsDir)
		if err != nil {
			return nil, err
		}
		defer uploads.Close()
		private, err := os.OpenRoot(r.cfg.PrivateFilesDir)
		if err != nil {
			return nil, errors.New("could not open the private files directory")
		}
		defer private.Close()
		attachGarden := opts.HostID
		if mapping.Garden != "" {
			if g, gErr := r.cfg.Store.GardenByKey(ctx, r.cfg.SiteID, mapping.Garden); gErr == nil {
				attachGarden = g.GardenID
			}
		}
		opts.FeaturedImages, opts.InlineImages = true, true
		opts.ImportAttachment = func(ctx context.Context, externalID int64, relative string) (storage.PrivateFileVersion, bool, error) {
			file, err := openUpload(uploads, relative)
			if err != nil {
				return storage.PrivateFileVersion{}, false, err
			}
			defer file.Close()
			version, created, err := downloads.ImportWordPressAttachmentToGarden(ctx, private, r.cfg.Store, r.cfg.SiteID, attachGarden, mapping.SourceKey, externalID, path.Base(relative), file)
			return version, created, withoutPaths(err)
		}
	}
	var acfReader io.Reader
	if acf != nil {
		acfReader = bytes.NewReader(acf)
	}
	report, err := importer.Apply(ctx, r.cfg.Store, unnamed{source}, acfReader, mapping, opts)
	return &report, err
}

// boundedReport keeps a report within storage's limit, dropping item details first.
func boundedReport(report importer.Report) []byte {
	raw, err := json.Marshal(report)
	if err == nil && len(raw) <= storage.MaxImportReportBytes {
		return raw
	}
	report.OmittedDetails += len(report.Details)
	report.Details = []importer.ItemResult{}
	raw, err = json.Marshal(report)
	if err != nil || len(raw) > storage.MaxImportReportBytes {
		return nil
	}
	return raw
}

// unnamed hides the job file's server path from errors that reach the desk.
type unnamed struct{ file *os.File }

func (u unnamed) Read(p []byte) (int, error) {
	n, err := u.file.Read(p)
	return n, withoutPaths(err)
}

func (u unnamed) Seek(offset int64, whence int) (int64, error) {
	n, err := u.file.Seek(offset, whence)
	return n, withoutPaths(err)
}

func withoutPaths(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("file %s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("file %s: %w", linkErr.Op, linkErr.Err)
	}
	return err
}
