package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func contentPackageCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "package", Usage: "Export selected revisions or promote reviewed drafts locally"}
	for _, mode := range []string{"export", "preview", "apply"} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID for this installation"},
			&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Site user with the required editorial scope"},
		}
		if mode == "export" {
			flags = append(flags, &cli.StringFlag{Name: "selections", Required: true, Usage: "JSON array of source content IDs and exact revisions"},
				&cli.StringFlag{Name: "output", Required: true, Usage: "New local content package file"})
		} else {
			flags = append(flags, &cli.StringFlag{Name: "file", Required: true, Usage: "Portable content package JSON"},
				&cli.StringFlag{Name: "targets", Required: true, Usage: "JSON array of explicit destination type, locale, and optional target article"},
				&cli.StringFlag{Name: "host-id", Usage: "Destination host for optional proposed route checks"})
		}
		if mode == "apply" {
			flags = append(flags, &cli.StringFlag{Name: "request-id", Required: true, Usage: "Stable UUID for retries"},
				&cli.StringFlag{Name: "expected-plan", Required: true, Usage: "Fingerprint from the reviewed destination preview"})
		}
		command.Commands = append(command.Commands, &cli.Command{Name: mode, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error { return runContentPackage(ctx, c, output) }})
	}
	return command
}

func readContentPackageFile[T any](name string, target *T) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, storage.MaxContentPackageBytes+1))
	if err != nil || len(data) > storage.MaxContentPackageBytes {
		return storage.ErrInvalid
	}
	if err = jsonv2.Unmarshal(data, target, jsonv2.RejectUnknownMembers(true)); err != nil {
		return storage.ErrInvalid
	}
	return nil
}

func runContentPackage(ctx context.Context, c *cli.Command, output io.Writer) error {
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return err
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if c.Name == "export" {
		var selections []storage.ContentPackageSelection
		if err := readContentPackageFile(c.String("selections"), &selections); err != nil {
			return err
		}
		artifact, err := store.ExportContentPackage(ctx, site, actor, selections)
		if err != nil {
			return err
		}
		name := c.String("output")
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err := errors.Join(json.NewEncoder(file).Encode(artifact), file.Close()); err != nil {
			return errors.Join(err, os.Remove(name))
		}
		return json.NewEncoder(output).Encode(struct {
			Entries int `json:"entries"`
		}{len(artifact.Entries)})
	}
	in := storage.ContentPromotionInput{SiteID: site, ActorID: actor}
	if err := readContentPackageFile(c.String("file"), &in.Package); err != nil {
		return err
	}
	if err := readContentPackageFile(c.String("targets"), &in.Targets); err != nil {
		return err
	}
	if c.IsSet("host-id") {
		in.HostID, err = scheduleUUID(c, "host-id")
		if err != nil {
			return err
		}
	}
	if c.Name == "preview" {
		plan, err := store.PlanContentPromotion(ctx, in)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(plan)
	}
	request, err := scheduleUUID(c, "request-id")
	if err != nil {
		return err
	}
	receipt, err := store.ApplyContentPromotion(ctx, in, request, c.String("expected-plan"))
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(receipt)
}
