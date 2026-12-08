// docs-content converts checked authored documentation into ordinary content
// packages. It does not connect to a site or publish content.
package main

import (
	jsonv2 "encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/docpackages"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, output, diagnostics io.Writer) error {
	flags := flag.NewFlagSet("docs-content", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	bundleFile := flags.String("bundle", "", "checked documentation bundle file")
	sourceDir := flags.String("source-dir", "", "documentation source directory")
	sourceCommit := flags.String("source-commit", "", "exact 40-hex source declaration for source-dir")
	schemaFile := flags.String("schema", "", "real exported destination schema file")
	sourceID := flags.String("source-id", "", "stable repository namespace UUID")
	topic := flags.String("topic", "", "one documentation topic")
	anchor := flags.String("anchor-locale", "", "existing or new anchor language")
	phase := flags.String("phase", "", "anchor or editions")
	localeList := flags.String("locales", "", "optional comma-separated non-anchor locales for editions")
	receiptFile := flags.String("anchor-receipt", "", "native single-entry apply receipt for editions")
	outputDir := flags.String("output-dir", "", "new output directory")
	releaseReady := flags.Bool("release-ready", false, "require the complete bundle's declared release-ready statuses")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *schemaFile == "" || *sourceID == "" || *topic == "" || *anchor == "" || *outputDir == "" {
		return errors.New("schema, source-id, topic, anchor-locale, phase and output-dir are required")
	}
	if (*bundleFile == "") == (*sourceDir == "") || *bundleFile != "" && *sourceCommit != "" || *sourceDir != "" && *sourceCommit == "" {
		return errors.New("supply either bundle or source-dir with source-commit")
	}
	source, err := uuid.Parse(*sourceID)
	if err != nil || source == uuid.Nil || !strings.EqualFold(source.String(), *sourceID) {
		return errors.New("source-id must be a nonzero canonical UUID")
	}
	mode := docbundle.Draft
	if *releaseReady {
		mode = docbundle.ReleaseReady
	}
	var bundle docbundle.Bundle
	if *sourceDir != "" {
		bundle, err = docbundle.LoadSource(*sourceDir, mode, *sourceCommit)
	} else {
		var raw []byte
		raw, err = readRegular(*bundleFile, docbundle.MaxBundleBytes)
		if err == nil {
			bundle, err = docbundle.Decode(raw)
		}
		if err == nil {
			err = docbundle.Validate(bundle, mode)
		}
	}
	if err != nil {
		return fmt.Errorf("documentation: %w", err)
	}
	raw, err := readRegular(*schemaFile, storage.MaxSchemaTransferBytes)
	if err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	var schema storage.SchemaEnvelope
	if err = jsonv2.Unmarshal(raw, &schema, jsonv2.RejectUnknownMembers(true)); err != nil {
		return errors.New("invalid schema export")
	}
	var receipt *storage.ContentPromotionReceipt
	if *receiptFile != "" {
		raw, err = readRegular(*receiptFile, 1<<20)
		if err != nil {
			return fmt.Errorf("anchor receipt: %w", err)
		}
		receipt = new(storage.ContentPromotionReceipt)
		if err = jsonv2.Unmarshal(raw, receipt, jsonv2.RejectUnknownMembers(true)); err != nil {
			return errors.New("invalid anchor receipt")
		}
	}
	var locales []string
	if *localeList != "" {
		for _, locale := range strings.Split(*localeList, ",") {
			if locale == "" || strings.TrimSpace(locale) != locale {
				return errors.New("locales must be comma-separated canonical tags")
			}
			locales = append(locales, locale)
		}
	}
	built, err := docpackages.Build(docpackages.Options{SourceID: source, Schema: schema, Bundle: bundle, Topic: *topic, AnchorLocale: *anchor, Phase: *phase, Locales: locales, AnchorReceipt: receipt, ReleaseReady: *releaseReady})
	if err != nil {
		return err
	}
	packageJSON, targetsJSON, err := docpackages.Encode(built)
	if err != nil {
		return err
	}
	if err = writeOutput(*outputDir, packageJSON, targetsJSON); err != nil {
		return err
	}
	return nil
}

// readRegular rejects aliases and files that change while opening. Its limit is
// checked before allocation and again while reading.
func readRegular(name string, limit int64) ([]byte, error) {
	before, err := os.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > limit {
		return nil, errors.New("expected a bounded regular file")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errors.New("input changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errors.New("input exceeds its size bound")
	}
	after, err := os.Lstat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		return nil, errors.New("input changed while reading")
	}
	return raw, nil
}

// writeOutput owns only a directory it creates exclusively and the two files
// beneath its rooted handle. Failure cleanup does not recurse or touch peers.
func writeOutput(dir string, packageJSON, targetsJSON []byte) (result error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("create new output directory: %w", err)
	}
	created, err := os.Lstat(dir)
	if err != nil || !created.IsDir() || created.Mode()&os.ModeSymlink != 0 {
		return errors.New("output directory changed after creation")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if current, e := os.Lstat(dir); e == nil && os.SameFile(created, current) {
			_ = os.Remove(dir)
		}
		return err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(created, opened) {
		_ = root.Close()
		return errors.New("output directory changed while opening")
	}
	owned := make(map[string]os.FileInfo)
	cleanup := func(open *os.Root) {
		for name, identity := range owned {
			current, e := open.Lstat(name)
			if e == nil && os.SameFile(identity, current) {
				if e = open.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
					result = errors.Join(result, e)
				}
			}
		}
	}
	defer func() {
		if result != nil {
			cleanup(root)
		}
		closeErr := root.Close()
		if closeErr != nil && result == nil {
			result = closeErr
			// A close failure after successful writes still reports failure. Reopen
			// only the same directory and remove only the files this call created.
			if current, e := os.Lstat(dir); e == nil && os.SameFile(created, current) {
				if reopened, e := os.OpenRoot(dir); e == nil {
					if actual, e := reopened.Stat("."); e == nil && os.SameFile(created, actual) {
						cleanup(reopened)
					}
					result = errors.Join(result, reopened.Close())
				}
			}
		} else {
			result = errors.Join(result, closeErr)
		}
		if result != nil {
			if current, e := os.Lstat(dir); e == nil && os.SameFile(created, current) {
				if e = os.Remove(dir); e != nil && !errors.Is(e, os.ErrNotExist) {
					result = errors.Join(result, e)
				}
			}
		}
	}()
	for _, item := range []struct {
		name string
		raw  []byte
	}{{"package.json", packageJSON}, {"targets.json", targetsJSON}} {
		file, err := root.OpenFile(item.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		identity, statErr := file.Stat()
		if statErr != nil {
			return errors.Join(statErr, file.Close())
		}
		owned[item.name] = identity
		n, writeErr := file.Write(item.raw)
		if writeErr == nil && n != len(item.raw) {
			writeErr = io.ErrShortWrite
		}
		if err = errors.Join(writeErr, file.Close()); err != nil {
			return err
		}
	}
	return nil
}
