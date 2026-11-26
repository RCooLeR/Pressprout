package themes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundledthemes "pressprout/themes"
)

func TestInstallStarterMatchesSource(t *testing.T) {
	repo, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := repo.InstallStarter()
	if err != nil {
		t.Fatal(err)
	}
	// Existing installations and pinned previews refer to the exact release
	// bytes. A template or asset edit must ship under a new theme version.
	const starter110Digest = "920e617da9fc2889268272e53d657ad51bb8355ce941f1d2385ee84e52716e5b"
	if bundled.ID != "pressprout.starter" || bundled.Version != "1.1.0" || bundled.Digest != starter110Digest {
		t.Fatalf("unexpected starter identity: %+v", bundled.Reference)
	}

	source := filepath.Join("..", "..", "themes", "starter-1.1.0")
	fromDisk, err := repo.Install(source)
	if err != nil || fromDisk.Reference != bundled.Reference {
		t.Fatalf("source install = %+v, %v; want %+v", fromDisk.Reference, err, bundled.Reference)
	}
	repeated, err := repo.InstallStarter()
	if err != nil || repeated.Reference != bundled.Reference {
		t.Fatalf("second starter install = %+v, %v; want %+v", repeated.Reference, err, bundled.Reference)
	}
}

func TestInstallStarterRejectsSameVersionWithDifferentBytes(t *testing.T) {
	source := t.TempDir()
	if err := os.CopyFS(source, bundledthemes.Starter()); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(source, "theme.json")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	installed, err := repo.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.InstallStarter(); err == nil || !strings.Contains(err.Error(), "a different package is already installed") {
		t.Fatalf("starter collision error = %v", err)
	}
	verified, err := repo.Validate(installed.Reference)
	if err != nil || verified.Reference != installed.Reference {
		t.Fatalf("release after collision = %+v, %v; want %+v", verified.Reference, err, installed.Reference)
	}
}
