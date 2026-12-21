package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Exercise the actual candidate, including the archived version receipt and
// the commands used by a web container and a worker. No running site is needed.
func TestLinuxPackage(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_LINUX_PACKAGE") != "1" {
		t.Skip("set PRESSPROUT_TEST_LINUX_PACKAGE=1 on Linux to build the candidate")
	}
	run := func(dir, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, data)
		}
	}
	out := filepath.Join(t.TempDir(), "candidate")
	run(filepath.Join("..", ".."), "bash", "scripts/package-linux.sh", out)
	archive := "pressprout-linux-" + runtime.GOARCH + ".tar.gz"
	run(out, "sha256sum", "-c", archive+".sha256")
	// Packaging the same revision outside the checkout must be independent of
	// build time, output directory and the parent directory's permissions.
	second := filepath.Join(t.TempDir(), "second candidate")
	run(filepath.Join("..", ".."), "bash", "scripts/package-linux.sh", second)
	run(out, "cmp", archive, filepath.Join(second, archive))
	unpacked := t.TempDir()
	run(unpacked, "tar", "-xzf", filepath.Join(out, archive))
	run(unpacked, "sha256sum", "-c", "SHA256SUMS")
	run(unpacked, "./pressprout", "serve", "--help")
	run(unpacked, "./pressprout", "worker", "--help")
	raw, err := os.ReadFile(filepath.Join(unpacked, "version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var receipt binaryVersion
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.OS != "linux" || receipt.Arch != runtime.GOARCH || len(receipt.SHA256) != 64 || receipt.CoreSchema == 0 || receipt.ExtensionAPI == "" {
		t.Fatalf("invalid package metadata: %v", err)
	}
}
