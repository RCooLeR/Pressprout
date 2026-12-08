package backupjob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestValidBundleNameAndDeleteAndArchive(t *testing.T) {
	if ValidBundleName("../escape") || ValidBundleName("a/b") || ValidBundleName("") {
		t.Fatalf("expected invalid bundle names to be rejected")
	}
	if !ValidBundleName("backup-20261208-100000Z") {
		t.Fatalf("expected valid bundle name to be accepted")
	}

	dir := t.TempDir()
	bundle := filepath.Join(dir, "backup-sample")
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "manifest.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := New(Config{BackupDir: dir, AllowDownload: true})
	var buf bytes.Buffer
	if err := runner.StreamArchive(&buf, "backup-sample"); err != nil {
		t.Fatalf("StreamArchive failed: %v", err)
	}
	gz, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name == "backup-sample/manifest.json" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected manifest.json in tar.gz stream")
	}

	if err := runner.DeleteBundle("backup-sample"); err != nil {
		t.Fatalf("DeleteBundle failed: %v", err)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("expected bundle directory to be removed")
	}
}
