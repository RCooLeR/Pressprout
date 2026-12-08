package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestThemePreflightCommands(t *testing.T) {
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "theme", "capabilities"}, &output); err != nil {
		t.Fatal(err)
	}
	var capabilities struct {
		ThemeAPI string              `json:"theme_api"`
		Items    []themes.Capability `json:"capabilities"`
	}
	if err := json.Unmarshal(output.Bytes(), &capabilities); err != nil || capabilities.ThemeAPI != themes.HostVersion || len(capabilities.Items) == 0 {
		t.Fatalf("capabilities: %s %v", &output, err)
	}
	output.Reset()
	directory := filepath.Join(t.TempDir(), "repository")
	if err := Run(t.Context(), []string{"pressprout", "theme", "inspect", "--themes-dir", directory, "--source", filepath.Join("..", "..", "themes", "starter")}, &output); err != nil {
		t.Fatal(err)
	}
	var report themes.Inspection
	if err := json.Unmarshal(output.Bytes(), &report); err != nil || report.Installed || len(report.Release.Digest) != 64 || report.Parents == nil {
		t.Fatalf("inspection: %s %v", &output, err)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("preflight created repository")
	}
	output.Reset()
	if err := Run(t.Context(), []string{"pressprout", "theme", "inspect", "--themes-dir", directory, "--source", filepath.Join("..", "..", "themes", "starter-child")}, &output); err == nil || output.Len() != 0 {
		t.Fatal("missing parent produced a successful receipt")
	}
}
