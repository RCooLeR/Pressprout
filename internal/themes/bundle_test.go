package themes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundledthemes "github.com/RCooLeR/Pressprout/themes"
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
	const starter140Digest = "edf7a4b08be6585aed6b221fa6706a252491e5db1f5dc45de9e450aa74233736"
	if bundled.ID != "pressprout.starter" || bundled.Version != "1.4.0" || bundled.Digest != starter140Digest {
		t.Fatalf("unexpected starter identity: %+v", bundled.Reference)
	}

	source := filepath.Join("..", "..", "themes", "starter-1.4.0")
	fromDisk, err := repo.Install(source)
	if err != nil || fromDisk.Reference != bundled.Reference {
		t.Fatalf("source install = %+v, %v; want %+v", fromDisk.Reference, err, bundled.Reference)
	}
	repeated, err := repo.InstallStarter()
	if err != nil || repeated.Reference != bundled.Reference {
		t.Fatalf("second starter install = %+v, %v; want %+v", repeated.Reference, err, bundled.Reference)
	}

	// Previous releases stay installable from source, byte for byte,
	// beside the bundled one.
	const starter130Digest = "a1571541f5fd964d266166dbce75e359db3a42abac5b81fcb99c417acfa45ff8"
	previous130, err := repo.Install(filepath.Join("..", "..", "themes", "starter-1.3.0"))
	if err != nil || previous130.ID != "pressprout.starter" || previous130.Version != "1.3.0" || previous130.Digest != starter130Digest {
		t.Fatalf("starter 1.3.0 install = %+v, %v", previous130.Reference, err)
	}
	const starter120Digest = "c7cc8eb8f461f28ad80623d01e5bbfdb53767e5d3e0da373bd2034261d131fd1"
	previous, err := repo.Install(filepath.Join("..", "..", "themes", "starter-1.2.0"))
	if err != nil || previous.ID != "pressprout.starter" || previous.Version != "1.2.0" || previous.Digest != starter120Digest {
		t.Fatalf("starter 1.2.0 install = %+v, %v", previous.Reference, err)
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
