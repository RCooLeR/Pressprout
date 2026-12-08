package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

func documentationRepository(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("release provenance check needs Git")
	}
	directory := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		command := exec.CommandContext(t.Context(), "git", append([]string{"-C", directory}, args...)...)
		command.Env = documentationGitEnvironment()
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("disposable Git fixture failed: %v: %s", err, output)
		}
		return strings.TrimSpace(string(output))
	}
	run("init", "--quiet", "--object-format=sha1")
	run("-c", "user.name=Documentation Test", "-c", "user.email=docs@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath="+directory,
		"commit", "--allow-empty", "--quiet", "-m", "Software fixture")
	commit := run("rev-parse", "HEAD")
	run("tag", "v0.1.0")
	return directory, commit
}

func documentationReleaseFixture(t *testing.T, commit, release string) string {
	t.Helper()
	raw, err := os.ReadFile(documentationFixture(t, true))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := docbundle.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	bundle.SourceCommit, bundle.SoftwareRelease = commit, release
	canonical, err := docbundle.CanonicalJSON(bundle, docbundle.ReleaseReady)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "bundle.json")
	if err := os.WriteFile(name, canonical, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestDocumentationReleaseVerification(t *testing.T) {
	repository, commit := documentationRepository(t)
	bundle := documentationReleaseFixture(t, commit, "v0.1.0")
	checked, err := runDocumentation(t, "validate", "--file", bundle, "--release-ready")
	if err != nil {
		t.Fatal(err)
	}
	// An inherited Git environment must not redirect verification to another repo.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "alias.rev-parse")
	t.Setenv("GIT_CONFIG_VALUE_0", "!exit 1")
	var output bytes.Buffer
	err = Run(t.Context(), []string{"pressprout", "docs", "verify-release", "--file", bundle,
		"--repository", repository, "--expected-sha256", checked.SHA256}, &output)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		documentationReceipt
		Tag   string `json:"software_tag"`
		Basis string `json:"software_source_basis"`
	}
	if err := json.Unmarshal(output.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.documentationReceipt != checked || receipt.Tag != "refs/tags/v0.1.0" ||
		receipt.Basis != "local-tag-target" || receipt.ReviewBasis != "declared-statuses" {
		t.Fatalf("incorrect release verification receipt: %+v", receipt)
	}
}

func TestDocumentationReleaseVerificationRefusesMismatches(t *testing.T) {
	repository, commit := documentationRepository(t)
	canonical := documentationReleaseFixture(t, commit, "v0.1.0")
	noncanonical := documentationReleaseFixture(t, commit, "v0.1.0")
	file, err := os.OpenFile(noncanonical, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, file, repository string
		extra                  []string
	}{
		{"wrong source", documentationReleaseFixture(t, strings.Repeat("a", 40), "v0.1.0"), repository, nil},
		{"missing tag", documentationReleaseFixture(t, commit, "v0.2.0"), repository, nil},
		{"next release", documentationReleaseFixture(t, commit, "next"), repository, nil},
		{"unapproved inventory", documentationFixture(t, false), repository, nil},
		{"not canonical", noncanonical, repository, nil},
		{"not a repository", canonical, t.TempDir(), nil},
		{"wrong fingerprint", canonical, repository, []string{"--expected-sha256", strings.Repeat("b", 64)}},
		{"bad fingerprint", canonical, repository, []string{"--expected-sha256", "abc"}},
		{"empty fingerprint", canonical, repository, []string{"--expected-sha256", ""}},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := []string{"verify-release", "--file", test.file, "--repository", test.repository}
			if _, err := runDocumentation(t, append(args, test.extra...)...); err == nil {
				t.Fatal("accepted an invalid release")
			}
		})
	}
}
