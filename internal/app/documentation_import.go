package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
)

func documentationImportCommands(output io.Writer) []*cli.Command {
	var commands []*cli.Command
	for _, name := range []string{"plan", "apply"} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, Usage: "Canonical documentation bundle JSON"},
			installedSiteFlag(),
			&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Active unrestricted site operator UUID"},
			&cli.StringFlag{Name: "type-id", Required: true, Usage: "Existing destination content type UUID"},
			&cli.StringFlag{Name: "topic", Required: true, Usage: "One stable topic ID to import as drafts"},
			&cli.StringSliceFlag{Name: "locale", Usage: "Select supplied editions; omitted means all editions of this topic"},
			&cli.StringFlag{Name: "layout", Usage: "Initial layout for newly created editions only"},
			&cli.StringFlag{Name: "choices-file", Usage: "Reviewed locale-to-merge-path source/local choices JSON"},
		}
		usage := "Preview one topic's source/base/current reconciliation without changing drafts"
		if name == "apply" {
			usage = "Apply a reviewed one-topic draft plan; never publish or change menus"
			flags = append(flags,
				&cli.StringFlag{Name: "plan-sha256", Required: true, Usage: "Exact fingerprint from docs plan"},
				&cli.StringFlag{Name: "request-id", Required: true, Usage: "Stable request UUID for safe retry"})
		}
		commands = append(commands, &cli.Command{Name: name, Usage: usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error { return runDocumentationImport(ctx, c, output) }})
	}
	return commands
}

func runDocumentationImport(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("documentation imports accept named flags only")
	}
	bundle, err := readDocumentationFile(c.String("file"))
	if err != nil {
		return err
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return err
	}
	kind, err := scheduleUUID(c, "type-id")
	if err != nil {
		return err
	}
	site, err := optionalUUID(c, "site-id")
	if err != nil {
		return err
	}
	in := storage.DocumentationImportInput{SiteID: site, ActorID: actor, TypeID: kind, Bundle: bundle,
		TopicID: c.String("topic"), Locales: c.StringSlice("locale"), InitialLayoutKey: c.String("layout")}
	if c.IsSet("choices-file") {
		raw, err := readDocumentationBytes(c.String("choices-file"), storage.MaxDocumentationChoiceBytes)
		if err != nil {
			return err
		}
		if err := jsonv2.Unmarshal(raw, &in.Choices); err != nil || in.Choices == nil {
			return errors.New("choices-file must contain one unambiguous locale-to-choice object")
		}
	}
	var request uuid.UUID
	if c.Name == "apply" {
		request, err = scheduleUUID(c, "request-id")
		if err != nil {
			return err
		}
		if !documentationPlanDigest(c.String("plan-sha256")) {
			return errors.New("plan-sha256 must be a lowercase SHA-256 fingerprint")
		}
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.CheckReady(ctx); err != nil {
		return err
	}
	if site == uuid.Nil {
		identity, err := installedIdentity(ctx, store, "--site-id")
		if err != nil {
			return err
		}
		in.SiteID = identity.SiteID
	}
	if c.Name == "plan" {
		plan, err := store.PlanDocumentationImport(ctx, in)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(plan)
	}
	receipt, err := store.ApplyDocumentationImport(ctx, in, request, c.String("plan-sha256"))
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(receipt)
}

func documentationPlanDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, digit := range value {
		if !(digit >= 'a' && digit <= 'f') && !(digit >= '0' && digit <= '9') {
			return false
		}
	}
	return true
}
