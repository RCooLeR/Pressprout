package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func postmarkEventKeyFlag() cli.Flag {
	return &cli.StringFlag{Name: "postmark-event-key-file", Usage: "Independent 64-hex recipient correlation key for Postmark events", Sources: cli.EnvVars("PRESSPROUT_POSTMARK_EVENT_KEY_FILE")}
}
func usePostmarkEventKey(c *cli.Command, store *storage.Store) error {
	path := c.String("postmark-event-key-file")
	if path == "" {
		return nil
	}
	key, err := mail.LoadPostmarkEventKey(path)
	if err != nil {
		return err
	}
	store.UsePostmarkEventKey(key)
	return nil
}

func postmarkEventCommand(output io.Writer) *cli.Command {
	siteFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}
	}
	expected := func() cli.Flag { return &cli.Int64Flag{Name: "expected-generation", Required: true} }
	return &cli.Command{Name: "postmark-events", Usage: "Manage local Postmark webhook activation", Commands: []*cli.Command{
		{Name: "status", Flags: []cli.Flag{siteFlag()}, Action: func(ctx context.Context, c *cli.Command) error {
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			source, err := store.PostmarkSource(ctx, site)
			if errors.Is(err, storage.ErrNotFound) {
				return json.NewEncoder(output).Encode(map[string]any{"generation": 0, "enabled": false})
			}
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(source)
		}},
		{Name: "arm", Flags: []cli.Flag{siteFlag(), expected(), &cli.Int64Flag{Name: "server-id", Required: true}, &cli.StringFlag{Name: "stream", Value: "outbound"}, &cli.StringFlag{Name: "username", Required: true}, &cli.StringFlag{Name: "password-file", Required: true}}, Action: func(ctx context.Context, c *cli.Command) error {
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			key, err := mail.LoadPostmarkEventKey(c.String("postmark-event-key-file"))
			if err != nil {
				return err
			}
			fingerprint, err := mail.PostmarkAuthFingerprintFromFile(c.String("username"), c.String("password-file"))
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			source, err := store.SetPostmarkEventSource(ctx, site, c.Int64("expected-generation"), true, c.Int64("server-id"), c.String("stream"), key, fingerprint)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(source)
		}},
		{Name: "disarm", Flags: []cli.Flag{siteFlag(), expected()}, Action: func(ctx context.Context, c *cli.Command) error {
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			source, err := store.DisarmPostmarkEventSource(ctx, site, c.Int64("expected-generation"))
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(source)
		}},
	}}
}
