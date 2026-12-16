package backupjob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func createTestBundle(t *testing.T, dir string, site uuid.UUID) {
	t.Helper()
	err := backup.Create(t.Context(), dir, "", "", site, storage.PostgreSQL, []backup.Module{}, func(w io.Writer) error {
		_, err := io.WriteString(w, "-- synthetic sql dump\n")
		return err
	})
	if err != nil {
		t.Fatalf("backup.Create(%s): %v", dir, err)
	}
}

func TestRunnerOwnershipVerificationForDownloadAndDelete(t *testing.T) {
	root := t.TempDir()
	ownSite := uuid.New()
	otherSite := uuid.New()

	createTestBundle(t, filepath.Join(root, "own-bundle"), ownSite)
	createTestBundle(t, filepath.Join(root, "foreign-bundle"), otherSite)
	// Add a stray uninventoried file inside own-bundle to ensure archive only streams inventory members.
	if err := os.WriteFile(filepath.Join(root, "own-bundle", "stray-secret.txt"), []byte("should-not-stream"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-bundle directory (no manifest)
	if err := os.MkdirAll(filepath.Join(root, "unrelated-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated-dir", "notes.txt"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Incomplete bundle (.manifest present, no manifest.json)
	if err := os.MkdirAll(filepath.Join(root, "incomplete-bundle"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "incomplete-bundle", ".manifest"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := New(Config{
		SiteID:        ownSite,
		BackupDir:     root,
		AllowDownload: true,
	})

	// Foreign bundle must be refused for both download and delete.
	if err := runner.StreamArchive(io.Discard, "foreign-bundle"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("StreamArchive(foreign-bundle) = %v, want ErrForbidden", err)
	}
	if err := runner.DeleteBundle("foreign-bundle"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("DeleteBundle(foreign-bundle) = %v, want ErrForbidden", err)
	}
	if _, err := os.Stat(filepath.Join(root, "foreign-bundle", "manifest.json")); err != nil {
		t.Fatalf("foreign bundle should remain intact: %v", err)
	}

	// Non-bundle and incomplete directories must be refused for both download and delete.
	for _, name := range []string{"unrelated-dir", "incomplete-bundle"} {
		if err := runner.StreamArchive(io.Discard, name); !errors.Is(err, ErrInvalid) {
			t.Fatalf("StreamArchive(%s) = %v, want ErrInvalid", name, err)
		}
		if err := runner.DeleteBundle(name); !errors.Is(err, ErrInvalid) {
			t.Fatalf("DeleteBundle(%s) = %v, want ErrInvalid", name, err)
		}
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s should remain intact: %v", name, err)
		}
	}

	// Active bundle being written must return ErrBusy.
	runner.mu.Lock()
	runner.activeJobID = "job-1"
	runner.jobs["job-1"] = &Job{ID: "job-1", Bundle: "own-bundle", State: "running"}
	runner.mu.Unlock()
	if err := runner.DeleteBundle("own-bundle"); !errors.Is(err, ErrBusy) {
		t.Fatalf("DeleteBundle(active) = %v, want ErrBusy", err)
	}
	runner.mu.Lock()
	runner.activeJobID = ""
	runner.mu.Unlock()

	// Owned bundle streams ONLY validated inventory members (excluding stray-secret.txt).
	var archive bytes.Buffer
	if err := runner.StreamArchive(&archive, "own-bundle"); err != nil {
		t.Fatalf("StreamArchive(own-bundle): %v", err)
	}
	gz, err := gzip.NewReader(&archive)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var archived []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		archived = append(archived, hdr.Name)
		if strings.Contains(hdr.Name, "stray-secret") {
			t.Fatalf("archive included uninventoried file %q", hdr.Name)
		}
	}
	if len(archived) != 3 {
		t.Fatalf("expected 3 archive entries (database.dump, files.ndjson, manifest.json), got %v", archived)
	}

	if err := runner.DeleteBundle("own-bundle"); !errors.Is(err, ErrUnexpected) {
		t.Fatalf("unexpected file should block deletion: %v", err)
	}
	stray := filepath.Join(root, "own-bundle", "stray-secret.txt")
	if data, err := os.ReadFile(stray); err != nil || string(data) != "should-not-stream" {
		t.Fatalf("lost stray file: %v", err)
	}
	if err := runner.StreamArchive(io.Discard, "own-bundle"); err != nil {
		t.Fatalf("bundle damaged by refused deletion: %v", err)
	}
	if err := os.Remove(stray); err != nil {
		t.Fatal(err)
	}
	// Owned bundle can be deleted cleanly.
	if err := runner.DeleteBundle("own-bundle"); err != nil {
		t.Fatalf("DeleteBundle(own-bundle): %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "own-bundle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("own-bundle should be deleted, stat err=%v", err)
	}
}

func TestRunnerRequiresVerifiedCompletion(t *testing.T) {
	site := uuid.New()
	root := t.TempDir()
	for _, name := range []string{"failed", "missing", "foreign", "complete"} {
		t.Run(name, func(t *testing.T) {
			r := New(Config{SiteID: site, BackupDir: root, Create: func(_ context.Context, dir string) error {
				switch name {
				case "failed":
					return errors.New("missing referenced asset")
				case "foreign":
					createTestBundle(t, dir, uuid.New())
				case "complete":
					createTestBundle(t, dir, site)
				}
				return nil
			}})
			r.jobs[name] = &Job{ID: name, State: "running"}
			r.activeJobID = name
			r.execute(t.Context(), name, filepath.Join(root, name))
			job, ok := r.Get(name)
			if !ok || r.activeJobID != "" || job.FinishedAt == nil {
				t.Fatalf("job was not finalized: %+v", job)
			}
			if name == "complete" {
				if job.State != "complete" || job.InventoryBytes == 0 {
					t.Fatalf("expected valid inventory: %+v", job)
				}
			} else if job.State != "failed" || job.Error == "" {
				t.Fatalf("expected failure: %+v", job)
			}
		})
	}
}

func TestRunnerArchiveIntegrity(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, private := t.TempDir(), t.TempDir()
	site := uuid.New()
	blob := []byte("private bytes")
	digest := fmt.Sprintf("%x", sha256.Sum256(blob))
	check(os.WriteFile(filepath.Join(private, digest), blob, 0600))
	dir := filepath.Join(root, "bundle")
	check(backup.Create(t.Context(), dir, private, "", site, storage.PostgreSQL, []backup.Module{}, func(w io.Writer) error {
		_, err := io.WriteString(w, "dump")
		return err
	}))
	runner := New(Config{SiteID: site, BackupDir: root})
	var data bytes.Buffer
	check(runner.VerifyBundle(t.Context(), "bundle"))
	check(runner.StreamArchive(&data, "bundle"))
	gz, err := gzip.NewReader(&data)
	check(err)
	out := t.TempDir()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		check(err)
		if !filepath.IsLocal(h.Name) {
			t.Fatal(h.Name)
		}
		dest := filepath.Join(out, h.Name)
		check(os.MkdirAll(filepath.Dir(dest), 0700))
		content, err := io.ReadAll(tr)
		check(err)
		check(os.WriteFile(dest, content, 0600))
	}
	_, err = io.Copy(io.Discard, gz)
	check(err)
	check(gz.Close())
	bundle, err := backup.Open(t.Context(), filepath.Join(out, "bundle"))
	check(err)
	dump, err := bundle.Stage(t.Context(), filepath.Join(t.TempDir(), "stage"))
	check(err)
	check(dump.Close())

	reject := func() {
		t.Helper()
		data.Reset()
		if err := runner.VerifyBundle(t.Context(), "bundle"); err == nil {
			t.Fatal("damaged bundle passed verification")
		}
		if err := runner.StreamArchive(&data, "bundle"); err == nil {
			t.Fatal("damaged bundle accepted")
		}
		if gz, err := gzip.NewReader(&data); err == nil {
			defer gz.Close()
			if _, err := io.Copy(io.Discard, gz); err == nil {
				t.Fatal("damaged archive was finalized")
			}
		}
	}
	database := filepath.Join(dir, "database.dump")
	check(os.Remove(database))
	reject()
	check(os.WriteFile(database, []byte("edit"), 0600))
	reject()
	check(os.WriteFile(database, []byte("dump"), 0600))
	check(os.Remove(filepath.Join(dir, "private", digest)))
	reject()
}
