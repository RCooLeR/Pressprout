package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/themes"
	bundledthemes "github.com/RCooLeR/Pressprout/themes"
)

func TestThemeInstallExpectedDigestCommands(t *testing.T) {
	for _, starter := range []bool{false, true} {
		name := "source"
		if starter {
			name = "starter"
		}
		t.Run(name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "not-created", "repository")
			source := t.TempDir()
			if err := os.CopyFS(source, bundledthemes.Starter()); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			run := func(command string, flags ...string) error {
				output.Reset()
				return Run(t.Context(), append([]string{"pressprout", "theme", command, "--themes-dir", directory}, flags...), &output)
			}
			if err := run("inspect", "--source", source); err != nil {
				t.Fatal(err)
			}
			var report themes.Inspection
			if err := json.Unmarshal(output.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			args := []string{"--source", source}
			if starter {
				args = []string{"--starter"}
			}
			for _, pin := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), "not-a-digest", strings.Repeat("0", 64)} {
				err := run("install", append(append([]string{}, args...), "--expected-digest="+pin)...)
				if err == nil || output.Len() != 0 {
					t.Fatalf("invalid/mismatched pin %q produced success: %v %s", pin, err, &output)
				}
				if _, err := os.Stat(filepath.Dir(directory)); !os.IsNotExist(err) {
					t.Fatal("rejected CLI pin created repository")
				}
			}
			if err := run("install", append(args, "--expected-digest", report.Release.Digest)...); err != nil {
				t.Fatal(err)
			}
			var release themes.Release
			if err := json.Unmarshal(output.Bytes(), &release); err != nil || release.Reference != report.Release.Reference {
				t.Fatalf("pinned CLI receipt: %s %v", &output, err)
			}
			if err := run("install", append(args, "--expected-digest", report.Release.Digest)...); err != nil {
				t.Fatalf("idempotent CLI: %v", err)
			}
		})
	}
}

func TestThemeInstallExpectedRejectsChangedReviewedSource(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "not-created", "repository")
	source := t.TempDir()
	if err := os.CopyFS(source, bundledthemes.Starter()); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "theme", "inspect", "--source", source, "--themes-dir", directory}, &output); err != nil {
		t.Fatal(err)
	}
	var report themes.Inspection
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(source, "theme.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	err = Run(t.Context(), []string{"pressprout", "theme", "install", "--source", source, "--themes-dir", directory, "--expected-digest", report.Release.Digest}, &output)
	if err == nil || !strings.Contains(err.Error(), "does not match expected digest") || output.Len() != 0 {
		t.Fatalf("changed reviewed source: %v %s", err, &output)
	}
	if _, err := os.Stat(filepath.Dir(directory)); !os.IsNotExist(err) {
		t.Fatal("changed source created repository")
	}
	// Omitting the optional pin retains the established installation contract.
	if err := Run(t.Context(), []string{"pressprout", "theme", "install", "--source", source, "--themes-dir", directory}, &output); err != nil {
		t.Fatalf("legacy install: %v", err)
	}
}
