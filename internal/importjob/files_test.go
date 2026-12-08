package importjob

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

func writeZip(t *testing.T, root *os.Root, entries map[string]string, symlink string) {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for name, body := range entries {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		writer.Write([]byte(body))
	}
	if symlink != "" {
		header := &zip.FileHeader{Name: symlink}
		header.SetMode(fs.ModeSymlink | 0o777)
		writer, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		writer.Write([]byte("../../etc/passwd"))
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(UploadsZip, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newJobRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	base, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { base.Close() })
	site, job := uuid.New(), uuid.New()
	root, err := jobRoot(base, site, job, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, filepath.Join(dir, site.String(), job.String())
}

func TestUnpackUploadsStripsTheUploadsFolder(t *testing.T) {
	root, dir := newJobRoot(t)
	writeZip(t, root, map[string]string{
		"wp-content/uploads/2026/11/seed.jpg": "jpeg", "wp-content/uploads/2026/11/soil.png": "png",
		"wp-content/uploads/__MACOSX/._seed.jpg": "", "wp-content/uploads/2026/": "",
	}, "")
	var progress int
	if err := unpackUploads(root, func(done, total int) { progress = done }); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "uploads", "2026", "11", "seed.jpg")); err != nil || string(body) != "jpeg" {
		t.Fatalf("unpacked file: %q %v", body, err)
	}
	if progress == 0 {
		t.Fatal("no progress reported")
	}
	if _, err := os.Stat(filepath.Join(dir, UploadsZip)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the ZIP stayed after unpacking")
	}
	// A second run (a resumed job) finds the marker and keeps the files.
	if err := unpackUploads(root, nil); err != nil {
		t.Fatal(err)
	}
	uploads, err := root.OpenRoot(uploadsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer uploads.Close()
	file, err := openUpload(uploads, "2026/11/soil.png")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	for relative, want := range map[string]error{
		"2026/11/missing.png": importer.ErrOfflineAttachmentMissing,
		"../outside.png":      importer.ErrOfflineAttachmentUnsafePath,
		"2026/11":             importer.ErrOfflineAttachmentNotRegular,
		`2026\11\seed.jpg`:    importer.ErrOfflineAttachmentUnsafePath,
	} {
		if _, err := openUpload(uploads, relative); !errors.Is(err, want) {
			t.Errorf("%q: got %v, want %v", relative, err, want)
		}
	}
}

func TestUnpackUploadsRefusesUnsafeArchives(t *testing.T) {
	for name, entries := range map[string]map[string]string{
		"zip slip":      {"uploads/../../escape.txt": "x"},
		"absolute":      {"/etc/passwd": "x"},
		"backslash":     {`2026\11\a.jpg`: "x"},
		"drive":         {"C:/a.jpg": "x"},
		"dot segment":   {"2026/./a.jpg": "x"},
		"control bytes": {"2026/a\x01.jpg": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			root, dir := newJobRoot(t)
			writeZip(t, root, entries, "")
			if err := unpackUploads(root, nil); !errors.Is(err, ErrUploadsArchive) {
				t.Fatalf("accepted: %v", err)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(dir)), "escape.txt")); err == nil {
				t.Fatal("an entry escaped the job folder")
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		root, _ := newJobRoot(t)
		writeZip(t, root, map[string]string{"2026/a.jpg": "x"}, "2026/link.jpg")
		if err := unpackUploads(root, nil); !errors.Is(err, ErrUploadsArchive) {
			t.Fatalf("accepted a link: %v", err)
		}
	})
	t.Run("not a zip", func(t *testing.T) {
		root, _ := newJobRoot(t)
		if err := root.WriteFile(UploadsZip, []byte("not a zip"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := unpackUploads(root, nil); !errors.Is(err, ErrUploadsArchive) {
			t.Fatalf("accepted: %v", err)
		}
	})
}
