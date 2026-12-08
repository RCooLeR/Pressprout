package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

func documentationReleaseCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "verify-release", Usage: "Check a complete canonical bundle against its local software release tag",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, Usage: "Canonical release documentation bundle"},
			&cli.StringFlag{Name: "repository", Required: true, Usage: "Local software Git repository (no fetch or tag creation)"},
			&cli.StringFlag{Name: "expected-sha256", Usage: "Expected SHA-256 from the bundle receipt"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("docs verify-release does not accept positional arguments")
			}
			expected := c.String("expected-sha256")
			if c.IsSet("expected-sha256") {
				decoded, err := hex.DecodeString(expected)
				if err != nil || len(decoded) != 32 || strings.ToLower(expected) != expected {
					return errors.New("expected-sha256 must be exactly 64 lowercase hexadecimal characters")
				}
			}
			raw, err := readDocumentationBytes(c.String("file"), docbundle.MaxBundleBytes)
			if err != nil {
				return err
			}
			bundle, err := docbundle.Decode(raw)
			if err != nil {
				return err
			}
			canonical, err := docbundle.CanonicalJSON(bundle, docbundle.ReleaseReady)
			if err != nil {
				return err
			}
			if bundle.SoftwareRelease == "next" {
				return errors.New("verify-release requires a stable software release")
			}
			if !bytes.Equal(raw, canonical) {
				return errors.New("verify-release requires exact canonical bundle bytes; package the source with docs bundle first")
			}
			receipt := documentationReport(bundle, canonical)
			if c.IsSet("expected-sha256") && receipt.SHA256 != expected {
				return errors.New("documentation bundle does not match expected-sha256")
			}
			tag := "refs/tags/" + bundle.SoftwareRelease
			commit, err := documentationTagCommit(ctx, c.String("repository"), tag)
			if err != nil {
				return err
			}
			if commit != bundle.SourceCommit {
				return errors.New("software release tag does not match the bundle source_commit")
			}
			return json.NewEncoder(output).Encode(struct {
				documentationReceipt
				Tag   string `json:"software_tag"`
				Basis string `json:"software_source_basis"`
			}{receipt, tag, "local-tag-target"})
		}}
}

// Only a commit-valued local tag is resolved. This never fetches, writes a ref,
// checks out content, executes project hooks, or treats Git trust as prose review.
func documentationTagCommit(ctx context.Context, repository, tag string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "git", "--no-pager", "-C", repository,
		"rev-parse", "--verify", "--end-of-options", tag+"^{commit}")
	command.Env = documentationGitEnvironment()
	command.WaitDelay = time.Second
	var result documentationGitOutput
	command.Stdout = &result
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("resolve local documentation release tag: %w", ctx.Err())
		}
		return "", errors.New("could not resolve the software release tag in the local Git repository")
	}
	commit := strings.TrimSpace(result.String())
	decoded, err := hex.DecodeString(commit)
	if err != nil || len(decoded) != 20 || strings.ToLower(commit) != commit {
		return "", errors.New("software release tag did not resolve to a supported 40-hex commit")
	}
	return commit, nil
}

func documentationGitEnvironment() []string {
	environment := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			environment = append(environment, entry)
		}
	}
	return append(environment, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_NO_REPLACE_OBJECTS=1")
}

type documentationGitOutput struct{ bytes.Buffer }

func (output *documentationGitOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > 256 {
		return 0, errors.New("unexpectedly large documentation tag result")
	}
	return output.Buffer.Write(data)
}
