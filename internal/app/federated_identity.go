package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/federationidentity"
)

func federationCommand(output io.Writer) *cli.Command {
	bindingCommand := func(name, usage string) *cli.Command {
		link := name == "link"
		return &cli.Command{
			Name: name, Usage: usage,
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "site-id", Required: true},
				&cli.StringFlag{Name: "user-id", Required: true},
				&cli.StringFlag{Name: "issuer", Required: true},
				&cli.StringFlag{Name: "subject-file", Required: true, Usage: "Local file with the exact subject bytes and no line ending"},
			},
			Action: func(ctx context.Context, command *cli.Command) error {
				if command.NArg() != 0 {
					return errors.New("federation commands take named options only")
				}
				site, err := scheduleUUID(command, "site-id")
				if err != nil {
					return err
				}
				user, err := scheduleUUID(command, "user-id")
				if err != nil {
					return err
				}
				issuer := command.String("issuer")
				if !federationidentity.ValidIssuer(issuer) {
					return errors.New("invalid issuer URL")
				}
				subject, err := readBoundedTextFile(command.String("subject-file"), 255)
				if err != nil || !federationidentity.ValidSubject(subject) {
					return errors.New("subject file must contain the exact subject as 1 to 255 ASCII characters, without a line ending")
				}
				store, err := openCommandStore(ctx, command)
				if err != nil {
					return err
				}
				defer store.Close()
				if err := store.CheckReady(ctx); err != nil {
					return err
				}
				if link {
					err = store.LinkFederatedIdentity(ctx, site, user, issuer, subject)
				} else {
					err = store.UnlinkFederatedIdentity(ctx, site, user, issuer, subject)
				}
				if err != nil {
					return err
				}
				return json.NewEncoder(output).Encode(map[string]any{"site_id": site, "user_id": user, "linked": link})
			},
		}
	}
	return &cli.Command{Name: "federation", Usage: "Manage local account links for federated sign-in", Commands: []*cli.Command{
		bindingCommand("link", "Link an existing local account to a provider identity"),
		bindingCommand("unlink", "Remove a pinned provider identity link and revoke local sessions"),
	}}
}
