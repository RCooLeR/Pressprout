package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/themes"
	bundledthemes "github.com/RCooLeR/Pressprout/themes"
)

func TestThemeScaffoldCreatesEditableInstallablePackage(t *testing.T) {
	base := t.TempDir()
	directory := filepath.Join(base, "Journal Theme")
	var output bytes.Buffer
	err := themeCommand(&output).Run(t.Context(), []string{"theme", "scaffold", "--id", "studio.journal", "--output", directory})
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		ID      string `json:"id"`
		Version string `json:"version"`
		Output  string `json:"output"`
	}
	if err := json.Unmarshal(output.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.ID != "studio.journal" || receipt.Version != "1.0.0" || receipt.Output != directory {
		t.Fatalf("unexpected receipt %+v", receipt)
	}
	starter := bundledthemes.Starter()
	err = fs.WalkDir(starter, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == "theme.json" {
			return err
		}
		want, err := fs.ReadFile(starter, path)
		if err != nil {
			return err
		}
		got, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(path)))
		if err == nil && !bytes.Equal(got, want) {
			t.Errorf("scaffold changed starter file %q", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	stylesheet := filepath.Join(directory, "assets", "reading.css")
	file, err := os.OpenFile(stylesheet, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("\n/* Author customization */\n")
	if closeErr := file.Close(); writeErr != nil || closeErr != nil {
		t.Fatalf("edit stylesheet: %v, close: %v", writeErr, closeErr)
	}
	repo, err := themes.Open(filepath.Join(base, "installed"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := repo.Install(directory)
	if err != nil {
		t.Fatal(err)
	}
	if release.ID != receipt.ID || release.Version != receipt.Version || release.Parent != nil {
		t.Fatalf("unexpected installed release %+v", release)
	}
}

func TestThemeScaffoldRejectsPositionalArguments(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "journal")
	var output bytes.Buffer
	err := themeCommand(&output).Run(t.Context(), []string{"theme", "scaffold", "--id", "studio.journal", "--output", directory, "another-directory"})
	if err == nil {
		t.Fatal("accepted unexpected positional argument")
	}
	if _, err := os.Lstat(directory); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected output: %v", err)
	}
}
