package themes

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

const scaffoldStarterManifest = `{"id":"pressprout.starter","version":"1.1.0","theme_api":"^1.0.0"}`

func TestScaffoldRejectsInvalidAndReservedIDs(t *testing.T) {
	source := fstest.MapFS{"theme.json": {Data: []byte(scaffoldStarterManifest)}}
	for _, id := range []string{"", "Studio.Journal", "studio journal", "../journal", "con.journal", "studio.journál", "pressprout.starter"} {
		t.Run(id, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "journal")
			if err := Scaffold(source, id, output); err == nil {
				t.Fatal("accepted invalid or reserved ID")
			}
			if _, err := os.Lstat(output); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected output: %v", err)
			}
		})
	}
}

func TestScaffoldRefusesExistingDestinations(t *testing.T) {
	source := fstest.MapFS{"theme.json": {Data: []byte(scaffoldStarterManifest)}}
	base := t.TempDir()
	file := filepath.Join(base, "existing-file")
	if err := os.WriteFile(file, []byte("keep this file"), 0o600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(base, "existing-directory")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{file, directory} {
		if err := Scaffold(source, "studio.journal", output); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("scaffold over %q: %v", output, err)
		}
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "keep this file" {
		t.Fatalf("existing file changed to %q: %v", got, err)
	}
	if got, err := os.ReadDir(directory); err != nil || len(got) != 0 {
		t.Fatalf("existing directory changed to %v: %v", got, err)
	}
}

func TestScaffoldDeconflictsConcurrentRuns(t *testing.T) {
	source := fstest.MapFS{"theme.json": {Data: []byte(scaffoldStarterManifest)}}
	output := filepath.Join(t.TempDir(), "journal")
	results := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			results <- Scaffold(source, "studio.journal", output)
		}()
	}
	close(start)
	var successes, collisions int
	for range 2 {
		result := <-results
		switch {
		case result == nil:
			successes++
		case errors.Is(result, fs.ErrExist):
			collisions++
		default:
			t.Fatal(result)
		}
	}
	if successes != 1 || collisions != 1 {
		t.Fatalf("got %d successful runs and %d collisions", successes, collisions)
	}
	if _, err := os.Stat(filepath.Join(output, "theme.json")); err != nil {
		t.Fatal(err)
	}
}

func TestScaffoldCleansIncompleteOutput(t *testing.T) {
	source := fstest.MapFS{
		"theme.json":         {Data: []byte(scaffoldStarterManifest)},
		"assets/reading.css": {Data: []byte("article {}")},
		"unavailable":        {Mode: fs.ModeSymlink},
	}
	base := t.TempDir()
	output := filepath.Join(base, "journal")
	if err := Scaffold(source, "studio.journal", output); err == nil {
		t.Fatal("accepted unsupported source entry")
	}
	if got, err := os.ReadDir(base); err != nil || len(got) != 0 {
		t.Fatalf("incomplete output left behind: %v, %v", got, err)
	}
	missingParent := filepath.Join(base, "missing", "journal")
	if err := Scaffold(source, "studio.journal", missingParent); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("scaffold with missing parent: %v", err)
	}
}
