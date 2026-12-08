package app

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestThemeInstallStarterCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repository")
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(t.Context(), append([]string{"pressprout", "theme", "install", "--themes-dir", dir}, args...), &out)
	}
	for _, args := range [][]string{
		nil,
		{"--source", "missing", "--starter"},
		{"--source", "missing", "--starter=false"},
		{"--source="},
		{"--source=", "--starter"},
		{"--starter=false"},
	} {
		if err := run(args...); err == nil || !strings.Contains(err.Error(), "specify exactly one") {
			t.Fatalf("theme install %v error = %v", args, err)
		}
	}
	if err := run("--starter"); err != nil {
		t.Fatal(err)
	}
	var release themes.Release
	if err := json.Unmarshal(out.Bytes(), &release); err != nil {
		t.Fatal(err)
	}
	if release.ID != "pressprout.starter" || release.Version != "1.3.0" || len(release.Digest) != 64 {
		t.Fatalf("unexpected starter release: %+v", release.Reference)
	}
}
