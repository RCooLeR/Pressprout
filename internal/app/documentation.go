package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/urfave/cli/v3"
	"pressprout/internal/docbundle"
)

type documentationReceipt struct {
	SoftwareRelease string `json:"software_release"`
	DocsRevision    int64  `json:"docs_revision"`
	SourceCommit    string `json:"source_commit"`
	SHA256          string `json:"sha256"`
	Topics          int    `json:"topics"`
	Editions        int    `json:"editions"`
	RequiredLocales int    `json:"required_locales"`
	ReleaseReady    bool   `json:"release_ready"`
	ReviewBasis     string `json:"review_basis"`
}

func documentationCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "docs", Usage: "Validate and bundle release documentation without a database"}
	for _, name := range []string{"validate", "bundle"} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, Usage: "Release documentation JSON file"},
			&cli.BoolFlag{Name: "release-ready", Usage: "Require approved editions in every supported interface language"},
		}
		if name == "bundle" {
			flags = append(flags, &cli.StringFlag{Name: "output", Required: true, Usage: "New canonical documentation bundle file"})
		}
		command.Commands = append(command.Commands, &cli.Command{
			Name: name, Flags: flags,
			Action: func(_ context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("documentation commands do not accept positional arguments")
				}
				bundle, err := readDocumentationFile(c.String("file"))
				if err != nil {
					return err
				}
				mode := docbundle.Draft
				if c.Bool("release-ready") {
					mode = docbundle.ReleaseReady
				}
				canonical, err := docbundle.CanonicalJSON(bundle, mode)
				if err != nil {
					return err
				}
				if c.Name == "bundle" {
					if err := saveDocumentationBundle(c.String("output"), canonical); err != nil {
						return err
					}
				}
				sum := sha256.Sum256(canonical)
				return json.NewEncoder(output).Encode(documentationReceipt{
					SoftwareRelease: bundle.SoftwareRelease, DocsRevision: bundle.DocsRevision,
					SourceCommit: bundle.SourceCommit, SHA256: hex.EncodeToString(sum[:]),
					Topics: len(bundle.Topics), Editions: len(bundle.Editions), RequiredLocales: len(bundle.RequiredLocales),
					ReleaseReady: docbundle.Validate(bundle, docbundle.ReleaseReady) == nil,
					ReviewBasis:  "declared-statuses",
				})
			},
		})
	}
	return command
}

func readDocumentationFile(name string) (docbundle.Bundle, error) {
	file, err := os.Open(name)
	if err != nil {
		return docbundle.Bundle{}, fmt.Errorf("open documentation file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > docbundle.MaxBundleBytes {
		return docbundle.Bundle{}, errors.New("documentation input must be a regular file within the bundle size limit")
	}
	raw, err := io.ReadAll(io.LimitReader(file, docbundle.MaxBundleBytes+1))
	if err != nil {
		return docbundle.Bundle{}, fmt.Errorf("read documentation file: %w", err)
	}
	return docbundle.Decode(raw)
}

func saveDocumentationBundle(name string, raw []byte) error {
	// Publish a fully written sibling with an atomic, no-clobber hard link.
	// A filesystem without hard-link support fails without exposing a partial bundle.
	file, err := os.CreateTemp(filepath.Dir(name), ".pressprout-docs-*")
	if err != nil {
		return fmt.Errorf("create temporary documentation bundle: %w", err)
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(raw)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write documentation bundle: %w", err)
	}
	if err := os.Link(file.Name(), name); err != nil {
		return fmt.Errorf("publish documentation bundle without overwriting: %w", err)
	}
	return nil
}
