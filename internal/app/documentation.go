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
	"github.com/RCooLeR/Pressprout/internal/docbundle"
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
	command := &cli.Command{Name: "docs", Usage: "Validate, package and import release documentation"}
	for _, name := range []string{"validate", "bundle"} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "file", Usage: "Release documentation JSON file (exclusive with source-dir)"},
			&cli.StringFlag{Name: "source-dir", Usage: "Authored source directory containing catalog.json"},
			&cli.StringFlag{Name: "source-commit", Usage: "Exact software commit described by source-dir"},
			&cli.BoolFlag{Name: "release-ready", Usage: "Require approved editions in every language declared in required_locales"},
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
				mode := docbundle.Draft
				if c.Bool("release-ready") {
					mode = docbundle.ReleaseReady
				}
				bundle, err := loadDocumentationInput(c, mode)
				if err != nil {
					return err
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
				return json.NewEncoder(output).Encode(documentationReport(bundle, canonical))
			},
		})
	}
	command.Commands = append(command.Commands, documentationFactsCommand(output), documentationReleaseCommand(output))
	command.Commands = append(command.Commands, documentationImportCommands(output)...)
	return command
}

func documentationReport(bundle docbundle.Bundle, canonical []byte) documentationReceipt {
	sum := sha256.Sum256(canonical)
	return documentationReceipt{
		SoftwareRelease: bundle.SoftwareRelease, DocsRevision: bundle.DocsRevision,
		SourceCommit: bundle.SourceCommit, SHA256: hex.EncodeToString(sum[:]),
		Topics: len(bundle.Topics), Editions: len(bundle.Editions), RequiredLocales: len(bundle.RequiredLocales),
		ReleaseReady: docbundle.Validate(bundle, docbundle.ReleaseReady) == nil,
		ReviewBasis:  "declared-statuses",
	}
}

func loadDocumentationInput(c *cli.Command, mode docbundle.Mode) (docbundle.Bundle, error) {
	file, directory, commit := c.String("file"), c.String("source-dir"), c.String("source-commit")
	if (file == "") == (directory == "") {
		return docbundle.Bundle{}, errors.New("provide exactly one of file or source-dir")
	}
	if directory != "" {
		if commit == "" {
			return docbundle.Bundle{}, errors.New("source-dir requires source-commit")
		}
		return docbundle.LoadSource(directory, mode, commit)
	}
	if c.IsSet("source-commit") {
		return docbundle.Bundle{}, errors.New("source-commit applies only to source-dir; a bundle already declares its software source")
	}
	return readDocumentationFile(file)
}

func documentationFactsCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "facts", Usage: "Validate a topic facts packet and compute its canonical pin",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, Usage: "Topic facts JSON file"},
			&cli.StringFlag{Name: "topic", Required: true, Usage: "Stable documentation topic ID"},
		},
		Action: func(_ context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("docs facts does not accept positional arguments")
			}
			raw, err := readDocumentationBytes(c.String("file"), docbundle.MaxFactsBytes)
			if err != nil {
				return err
			}
			digest, err := docbundle.FactsFingerprint(raw, c.String("topic"))
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(struct {
				TopicID string `json:"topic_id"`
				Digest  string `json:"facts_sha256"`
				Basis   string `json:"evidence_basis"`
			}{c.String("topic"), digest, "declared-evidence"})
		}}
}

func readDocumentationFile(name string) (docbundle.Bundle, error) {
	raw, err := readDocumentationBytes(name, docbundle.MaxBundleBytes)
	if err != nil {
		return docbundle.Bundle{}, err
	}
	return docbundle.Decode(raw)
}

func readDocumentationBytes(name string, limit int64) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open documentation file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("documentation input must be a regular file within its size limit")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read documentation file: %w", err)
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("documentation input exceeds its size limit")
	}
	return raw, nil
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
