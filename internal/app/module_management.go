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

func moduleManagementCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "data", Usage: "Read or change a compiled module's private owned aggregate as a site operator"}
	for _, name := range []string{"read", "run"} {
		flags := []cli.Flag{installedSiteFlag(), &cli.StringFlag{Name: "actor-id", Required: true}, &cli.StringFlag{Name: "record-id", Required: true}}
		if name == "read" {
			flags = append(flags, &cli.StringFlag{Name: "aggregate", Required: true})
		} else {
			flags = append(flags, &cli.StringFlag{Name: "command", Required: true}, &cli.Int64Flag{Name: "expected-version", Required: true}, &cli.StringFlag{Name: "request-id", Required: true}, &cli.StringFlag{Name: "file", Required: true, Usage: "Private management payload JSON"})
		}
		command.Commands = append(command.Commands, &cli.Command{Name: name, Flags: flags, Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("module data commands accept named flags only")
			}
			actor, err := scheduleUUID(c, "actor-id")
			if err != nil {
				return err
			}
			record, err := scheduleUUID(c, "record-id")
			if err != nil {
				return err
			}
			site, err := optionalUUID(c, "site-id")
			if err != nil {
				return err
			}
			var in storage.ModuleManagementRequest
			if c.Name == "run" {
				request, err := scheduleUUID(c, "request-id")
				if err != nil {
					return err
				}
				payload, err := readDocumentationBytes(c.String("file"), extension.MaxAggregateBytes)
				if err != nil {
					return err
				}
				in = storage.ModuleManagementRequest{Command: c.String("command"), RecordID: record, RequestID: request, ExpectedVersion: c.Int64("expected-version"), Payload: payload}
				if in.ExpectedVersion < 0 {
					return storage.ErrInvalid
				}
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if site == uuid.Nil {
				identity, err := installedIdentity(ctx, store, "--site-id")
				if err != nil {
					return err
				}
				site = identity.SiteID
			}
			service := modules.NewManagementService(commandRegistry(c), store)
			authority := storage.ModuleManagementAuthority{SiteID: site, ActorID: actor}
			if c.Name == "read" {
				data, err := service.Read(ctx, authority, c.String("aggregate"), record)
				if err != nil {
					return err
				}
				return json.NewEncoder(output).Encode(data)
			}
			receipt, err := service.Run(ctx, authority, in)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(receipt)
		}})
	}
	return command
}
