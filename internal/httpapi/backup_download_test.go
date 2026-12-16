package httpapi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A backup archive holds every file of the site, so it may take longer than
// the server's limit for a whole response.
func TestBackupDownloadOutlivesWriteTimeout(t *testing.T) {
	site, folder := uuid.New(), t.TempDir()
	dump := make([]byte, 32<<20)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(dump) // Random bytes do not compress.
	err := backup.Create(t.Context(), filepath.Join(folder, "nightly"), "", "", site, storage.PostgreSQL, []backup.Module{}, func(w io.Writer) error {
		_, err := w.Write(dump)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{backupJobs: backupjob.New(backupjob.Config{SiteID: site, BackupDir: folder, AllowDownload: true})}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("name", "nightly")
		api.downloadBackupArchive(w, r, access.Principal{UserID: uuid.New(), SiteID: site, Role: access.Admin})
	}))
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Start()
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal(response.Status)
	}
	var archive bytes.Buffer
	for err == nil {
		_, err = io.CopyN(&archive, response.Body, 4<<20)
		time.Sleep(100 * time.Millisecond)
	}
	if err != io.EOF {
		t.Fatalf("the archive was cut short after %d bytes: %v", archive.Len(), err)
	}
	compressed, err := gzip.NewReader(&archive)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for files := tar.NewReader(compressed); ; {
		header, err := files.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Size == int64(len(dump)) {
			got, err := io.ReadAll(files)
			if err != nil || !bytes.Equal(got, dump) {
				t.Fatalf("the archived database dump differs: %v", err)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("the archive has no database dump")
	}
}

func TestBackupDownloadAbortsOnChangedPayload(t *testing.T) {
	site, folder := uuid.New(), t.TempDir()
	dir := filepath.Join(folder, "nightly")
	dump := make([]byte, 256<<10)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(dump)
	if err := backup.Create(t.Context(), dir, "", "", site, storage.PostgreSQL, []backup.Module{}, func(w io.Writer) error {
		_, err := w.Write(dump)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dump[len(dump)-1] ^= 1
	if err := os.WriteFile(filepath.Join(dir, "database.dump"), dump, 0600); err != nil {
		t.Fatal(err)
	}
	api := &API{backupJobs: backupjob.New(backupjob.Config{SiteID: site, BackupDir: folder, AllowDownload: true})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("name", "nightly")
		api.downloadBackupArchive(w, r, access.Principal{UserID: uuid.New(), SiteID: site, Role: access.Admin})
	}))
	defer server.Close()
	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	n, err := io.Copy(io.Discard, response.Body)
	if response.StatusCode != http.StatusOK || n == 0 || err == nil {
		t.Fatalf("expected interrupted transfer, got %s, %d bytes, %v", response.Status, n, err)
	}
}
