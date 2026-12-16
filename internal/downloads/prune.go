package downloads

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// DefaultPruneGrace is how long `media prune` waits after the last record
// naming a blob went away before it deletes the bytes.
const DefaultPruneGrace = 30 * 24 * time.Hour

// MinPruneGrace keeps an operator typo from pruning blobs that a database
// backup taken minutes ago still names.
const MinPruneGrace = 24 * time.Hour

const quarantinePrefix = ".prune-"

// PruneOptions selects what a prune run may delete.
type PruneOptions struct {
	// Grace is the minimum time since a blob lost its last reference and
	// since its file was written or reused.
	Grace time.Duration
	// Apply deletes eligible blobs. Quarantine recovery runs either way.
	Apply bool
	// Mirror, when set, prunes the private S3 mirror's copies too.
	Mirror *S3Mirror
	// Now overrides the clock in tests.
	Now func() time.Time
}

// PruneCount is a number of files and their total size.
type PruneCount struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (c *PruneCount) add(size int64) { c.Files++; c.Bytes += size }

// PruneScope reports one store: the local private directory or the mirror.
type PruneScope struct {
	// Deleted counts what an applied run deleted, or what a dry run would.
	Deleted PruneCount `json:"deleted"`
	// Referenced counts blobs a live record still names; they always stay.
	Referenced PruneCount `json:"referenced"`
	// Waiting counts unreferenced blobs still inside the grace period.
	Waiting PruneCount `json:"waiting"`
	// Unclocked counts unreferenced blobs without a release time: left by an
	// interrupted import, or released before release times were kept. An
	// applied run starts their grace period now.
	Unclocked PruneCount `json:"unclocked"`
	// Skipped counts eligible blobs left in place because they changed while
	// the run looked at them (referenced again, rewritten, or in use).
	Skipped PruneCount `json:"skipped"`
}

// PruneReport is the outcome of one run.
type PruneReport struct {
	Applied      bool          `json:"applied"`
	Cutoff       time.Time     `json:"cutoff"`
	Local        PruneScope    `json:"local"`
	Mirror       *PruneScope   `json:"mirror,omitempty"`
	Grace        time.Duration `json:"-"`
	GraceSeconds int64         `json:"grace_seconds"`
	// Recovered counts files an interrupted earlier run had set aside and
	// that this run put back under their content address.
	Recovered int64 `json:"recovered"`
}

// Prune deletes content-addressed originals and renditions from the private
// files directory, and their copies in the private S3 mirror, once no record
// has named them for the grace period. It never deletes a blob a live record
// names: each deletion moves the file aside, checks the database again and
// puts the file back if anything changed. It only considers top-level files
// named by a SHA-256 digest, so backup bundles, staging files and anything
// else in the directory stay. The database must be ready (not mid-restore).
func Prune(ctx context.Context, dir string, store *storage.Store, options PruneOptions) (PruneReport, error) {
	now := time.Now
	if options.Now != nil {
		now = options.Now
	}
	if options.Grace < MinPruneGrace {
		return PruneReport{}, fmt.Errorf("%w: the grace period must be at least %s", storage.ErrInvalid, MinPruneGrace)
	}
	if err := store.CheckReady(ctx); err != nil {
		return PruneReport{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return PruneReport{}, err
	}
	defer root.Close()
	started := now().UTC()
	report := PruneReport{Applied: options.Apply, Grace: options.Grace, GraceSeconds: int64(options.Grace / time.Second), Cutoff: started.Add(-options.Grace)}
	if report.Recovered, err = recoverQuarantine(ctx, root); err != nil {
		return report, err
	}
	// A release time is shared across all sites and both stores.
	releases := make(pruneReleases)
	if options.Mirror != nil {
		scope, err := pruneMirror(ctx, root, store, options.Mirror, report.Cutoff, started, options.Apply, releases)
		report.Mirror = &scope
		if err != nil {
			return report, err
		}
	}
	report.Local, err = pruneLocal(ctx, root, store, report.Cutoff, started, options.Apply, releases)
	if err == nil && options.Apply {
		err = releases.forget(ctx, root, store)
	}
	return report, err
}

// A zero time marks a retained mirror copy, regardless of listing order.
type pruneReleases map[string]time.Time

func (r pruneReleases) deleted(checksum string, at time.Time) {
	if previous, seen := r[checksum]; !seen {
		r[checksum] = at
	} else if !previous.Equal(at) {
		r[checksum] = time.Time{}
	}
}

func (r pruneReleases) forget(ctx context.Context, root *os.Root, store *storage.Store) error {
	batch := make(map[string]time.Time)
	for checksum, at := range r {
		if at.IsZero() {
			continue
		}
		if _, err := root.Lstat(checksum); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		batch[checksum] = at
		if len(batch) == storage.MaxPrivateBlobBatch {
			if err := store.ForgetPrivateBlobReleases(ctx, batch); err != nil {
				return err
			}
			clear(batch)
		}
	}
	return store.ForgetPrivateBlobReleases(ctx, batch)
}

type localBlob struct {
	checksum string
	size     int64
	modified time.Time
}

func pruneLocal(ctx context.Context, root *os.Root, store *storage.Store, cutoff, started time.Time, apply bool, releases pruneReleases) (PruneScope, error) {
	var scope PruneScope
	dir, err := root.Open(".")
	if err != nil {
		return scope, err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return scope, err
		}
		names, err := dir.Readdirnames(storage.MaxPrivateBlobBatch)
		if errors.Is(err, io.EOF) {
			return scope, nil
		}
		if err != nil {
			return scope, err
		}
		var batch []localBlob
		for _, name := range names {
			if !blobName(name) {
				continue
			}
			info, err := root.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return scope, err
			}
			if info.Mode().IsRegular() {
				batch = append(batch, localBlob{checksum: name, size: info.Size(), modified: info.ModTime().UTC()})
			}
		}
		if err := pruneLocalBatch(ctx, root, store, batch, cutoff, started, apply, releases, &scope); err != nil {
			return scope, err
		}
	}
}

func pruneLocalBatch(ctx context.Context, root *os.Root, store *storage.Store, batch []localBlob, cutoff, started time.Time, apply bool, releases pruneReleases, scope *PruneScope) error {
	if len(batch) == 0 {
		return nil
	}
	checksums := make([]string, len(batch))
	for i, blob := range batch {
		checksums[i] = blob.checksum
	}
	states, err := store.PrivateBlobStates(ctx, checksums)
	if err != nil {
		return err
	}
	var unclocked []string
	for _, blob := range batch {
		state := states[blob.checksum]
		switch {
		case state.Referenced:
			scope.Referenced.add(blob.size)
		case state.ReleasedAt == nil:
			scope.Unclocked.add(blob.size)
			unclocked = append(unclocked, blob.checksum)
		case state.ReleasedAt.After(cutoff) || blob.modified.After(cutoff):
			scope.Waiting.add(blob.size)
		case !apply:
			scope.Deleted.add(blob.size)
		default:
			deleted, err := deleteLocalBlob(ctx, root, store, blob.checksum, cutoff)
			if err != nil {
				return err
			}
			if deleted {
				scope.Deleted.add(blob.size)
				releases.deleted(blob.checksum, *state.ReleasedAt)
			} else {
				scope.Skipped.add(blob.size)
			}
		}
	}
	if !apply {
		return nil
	}
	return store.ObservePrivateBlobs(ctx, unclocked, started)
}

// deleteLocalBlob moves the blob aside under a unique name first, so a
// concurrent import that installs the same bytes creates a fresh file
// instead of reusing the one being deleted. Then it checks the database and
// the file time again and puts the file back if either changed.
func deleteLocalBlob(ctx context.Context, root *os.Root, store *storage.Store, checksum string, cutoff time.Time) (bool, error) {
	aside := quarantinePrefix + uuid.NewString()
	if err := root.Rename(checksum, aside); err != nil {
		// Gone already, or held open (Windows refuses to rename a file in use).
		return false, nil
	}
	referenced, err := store.PrivateBlobReferenced(ctx, checksum)
	if err != nil {
		return false, errors.Join(err, restoreAside(root, aside, checksum))
	}
	info, err := root.Lstat(aside)
	if err != nil || referenced || info.ModTime().After(cutoff) {
		return false, restoreAside(root, aside, checksum)
	}
	if err := root.Remove(aside); err != nil {
		return false, errors.Join(err, restoreAside(root, aside, checksum))
	}
	return true, nil
}

// restoreAside puts a set-aside blob back under its content address. If an
// import installed the same bytes meanwhile, the set-aside copy just goes.
func restoreAside(root *os.Root, aside, checksum string) error {
	if err := root.Link(aside, checksum); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("put %s back under its address (a later prune retries): %w", aside, err)
	}
	return root.Remove(aside)
}

// recoverQuarantine puts back blobs an interrupted run set aside: each is
// hashed and linked under its digest again, then the set-aside name goes.
// The normal checks then decide about it like any other blob.
func recoverQuarantine(ctx context.Context, root *os.Root) (int64, error) {
	dir, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	var recovered int64
	for {
		names, err := dir.Readdirnames(100)
		if errors.Is(err, io.EOF) {
			return recovered, nil
		}
		if err != nil {
			return recovered, err
		}
		for _, name := range names {
			suffix, found := strings.CutPrefix(name, quarantinePrefix)
			if id, parseErr := uuid.Parse(suffix); !found || parseErr != nil || id.String() != suffix {
				continue
			}
			checksum, err := hashFile(ctx, root, name)
			if err != nil {
				return recovered, err
			}
			if err := restoreAside(root, name, checksum); err != nil {
				return recovered, err
			}
			recovered++
		}
	}
}

func hashFile(ctx context.Context, root *os.Root, name string) (string, error) {
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, checkedReader{ctx, file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func pruneMirror(ctx context.Context, root *os.Root, store *storage.Store, mirror *S3Mirror, cutoff, started time.Time, apply bool, releases pruneReleases) (PruneScope, error) {
	var scope PruneScope
	token := ""
	for {
		objects, next, err := mirror.listObjects(ctx, token)
		if err != nil {
			return scope, err
		}
		for start := 0; start < len(objects); start += storage.MaxPrivateBlobBatch {
			batch := objects[start:min(start+storage.MaxPrivateBlobBatch, len(objects))]
			if err := pruneMirrorBatch(ctx, root, store, mirror, batch, cutoff, started, apply, releases, &scope); err != nil {
				return scope, err
			}
		}
		if next == "" {
			return scope, nil
		}
		token = next
	}
}

func pruneMirrorBatch(ctx context.Context, root *os.Root, store *storage.Store, mirror *S3Mirror, batch []mirrorObject, cutoff, started time.Time, apply bool, releases pruneReleases, scope *PruneScope) error {
	checksums := make([]string, 0, len(batch))
	for _, object := range batch {
		checksums = append(checksums, object.Checksum)
	}
	states, err := store.PrivateBlobStates(ctx, uniqueStrings(checksums))
	if err != nil {
		return err
	}
	var unclocked []string
	for _, object := range batch {
		used, err := store.SiteBlobReferenced(ctx, object.Site, object.Checksum)
		if err != nil {
			return err
		}
		state := states[object.Checksum]
		switch {
		case used:
			scope.Referenced.add(object.Size)
		case state.ReleasedAt == nil:
			scope.Unclocked.add(object.Size)
			unclocked = append(unclocked, object.Checksum)
		case state.ReleasedAt.After(cutoff) || object.LastModified.After(cutoff):
			scope.Waiting.add(object.Size)
		case !apply:
			scope.Deleted.add(object.Size)
		default:
			if err := mirror.deleteObject(ctx, object.Site, object.Checksum); err != nil {
				return err
			}
			// An import that found this copy already present may have
			// registered its version just now: put the copy back.
			used, err := store.SiteBlobReferenced(ctx, object.Site, object.Checksum)
			if err != nil {
				return err
			}
			if used {
				scope.Skipped.add(object.Size)
				releases[object.Checksum] = time.Time{}
				version := storage.PrivateFileVersion{Checksum: object.Checksum, Size: object.Size}
				if err := mirror.upload(ctx, root, object.Site, version); err != nil {
					return fmt.Errorf("restore the mirror copy of %s for site %s: %w", object.Checksum, object.Site, err)
				}
				continue
			}
			scope.Deleted.add(object.Size)
			releases.deleted(object.Checksum, *state.ReleasedAt)
			continue
		}
		if apply {
			releases[object.Checksum] = time.Time{}
		}
	}
	if !apply {
		return nil
	}
	return store.ObservePrivateBlobs(ctx, uniqueStrings(unclocked), started)
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := values[:0:0]
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			unique = append(unique, value)
		}
	}
	return unique
}
