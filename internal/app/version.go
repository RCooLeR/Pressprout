package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/urfave/cli/v3"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
	"pressprout/pkg/extension"
)

type binaryVersion struct {
	Version      string `json:"version"`
	GoVersion    string `json:"go_version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	CoreSchema   int    `json:"core_schema"`
	ThemeAPI     string `json:"theme_api"`
	ExtensionAPI string `json:"extension_api"`
	Revision     string `json:"revision,omitempty"`
	Modified     *bool  `json:"modified,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

func versionCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "version", Usage: "Identify this executable and its supported contracts",
		Flags: []cli.Flag{&cli.BoolFlag{Name: "sha256", Usage: "Also hash the executable file"}},
		Action: func(_ context.Context, command *cli.Command) error {
			if command.NArg() != 0 {
				return errors.New("version accepts no positional arguments")
			}
			report := compiledVersion()
			if command.Bool("sha256") {
				digest, err := executableSHA256()
				if err != nil {
					return err
				}
				report.SHA256 = digest
			}
			return json.NewEncoder(output).Encode(report)
		}}
}

// Build metadata is optional for local binaries. Report only version fields,
// as arbitrary build flags can contain operator-specific paths.
func compiledVersion() binaryVersion {
	report := binaryVersion{
		Version: "(devel)", GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		CoreSchema: storage.RequiredSchemaVersion(), ThemeAPI: themes.HostVersion, ExtensionAPI: extension.HostVersion,
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" {
			report.Version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				report.Revision = setting.Value
			case "vcs.modified":
				modified := setting.Value == "true"
				report.Modified = &modified
			}
		}
	}
	return report
}

func executableSHA256() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		// Keep identifying this image if a deployment replaces its path.
		path = "/proc/self/exe"
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
