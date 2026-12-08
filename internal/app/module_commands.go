package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func moduleCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "module", Usage: "Inspect compiled modules and manage their installation state"}
	for _, sub := range []struct{ name, usage string }{
		{"list", "Print the compiled module manifests in activation order"},
		{"check", "Validate the compiled module graph and handler bindings"},
	} {
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage,
			Action: func(_ context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("module commands accept no positional arguments")
				}
				registry := commandRegistry(c)
				if c.Name == "check" {
					return json.NewEncoder(output).Encode(map[string]any{
						"extension_api": extension.HostVersion, "valid": true, "modules": len(registry.Manifests()),
					})
				}
				return json.NewEncoder(output).Encode(registry.Manifests())
			}})
	}
	command.Commands = append(command.Commands, moduleStateCommands(output)...)
	command.Commands = append(command.Commands, moduleManagementCommand(output))
	command.Commands = append(command.Commands, moduleProjectionCommand(output, false), moduleProjectionCommand(output, true))
	return command
}

func moduleProjectionCommand(output io.Writer, rebuild bool) *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
		&cli.StringFlag{Name: "consumer", Usage: "Registered module consumer", Required: true},
	}
	command := &cli.Command{Name: "projection", Usage: "Read a module projection for currently public content"}
	if rebuild {
		command.Name, command.Usage = "rebuild", "Rebuild one page of projections from live publications"
		flags = append(flags,
			&cli.StringFlag{Name: "after", Usage: "Resume after this content UUID"},
			&cli.IntFlag{Name: "limit", Value: 50, Usage: "Maximum articles, from 1 to 100"})
	} else {
		flags = append(flags, &cli.StringFlag{Name: "content-id", Usage: "Content UUID", Required: true})
	}
	command.Flags = flags
	command.Action = func(ctx context.Context, c *cli.Command) error {
		if c.NArg() != 0 {
			return errors.New("module commands accept flags only")
		}
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		registry := commandRegistry(c)
		spec, found := registry.Consumer(c.String("consumer"))
		if !found {
			return storage.ErrNotFound
		}
		store, err := scheduleStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		if err := store.ExpectModulePackages(registry.Packages()); err != nil {
			return err
		}
		if rebuild {
			var after uuid.UUID
			if c.String("after") != "" {
				after, err = scheduleUUID(c, "after")
				if err != nil {
					return err
				}
			}
			value, err := modules.Rebuild(ctx, store, registry, spec.ID, site, after, c.Int("limit"))
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(value)
		}
		id, err := scheduleUUID(c, "content-id")
		if err != nil {
			return err
		}
		owner, _ := registry.ConsumerOwner(spec.ID)
		value, err := store.ReadOwnedModuleProjection(ctx, owner, spec.ProjectionStorage == extension.OwnedProjectionStorage, site, id, spec.ID, spec.ContentType, spec.ProjectionVersion)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(value)
	}
	return command
}
