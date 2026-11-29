package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"pressprout/internal/storage"
)

func roleCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "role", Usage: "Manage site custom roles as a trusted local operator"}
	for _, sub := range []struct{ name, usage string }{
		{"list", "List custom role definitions"},
		{"show", "Read one custom role definition"},
		{"set", "Create or replace a custom role definition"},
	} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true}}
		if sub.name == "list" {
			flags = append(flags, &cli.StringFlag{Name: "after", Usage: "Continue after a custom role ID"})
		} else {
			flags = append(flags, &cli.StringFlag{Name: "role", Usage: "Stable custom:<name> ID", Required: true})
		}
		if sub.name == "set" {
			flags = append(flags,
				&cli.StringFlag{Name: "label", Usage: "Display label", Required: true},
				&cli.Int64Flag{Name: "expected-version", Usage: "Current version, or 0 to create", Required: true},
				&cli.StringSliceFlag{Name: "capability", Usage: "Repeat for each capability: content.read_draft, content.edit, content.preview, content.publish, discussion.moderate, site.design_themes, site.manage_themes or forms.review"})
		}
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags, Action: func(ctx context.Context, c *cli.Command) error {
			return runRoleCommand(ctx, c, output)
		}})
	}
	return command
}

func runRoleCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("role commands accept flags only")
	}
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	store, err := scheduleStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	encoder := json.NewEncoder(output)
	switch c.Name {
	case "list":
		const limit = 100
		roles, err := store.SiteRoles(ctx, siteID, c.String("after"), limit+1)
		if err != nil {
			return err
		}
		var after string
		if len(roles) > limit {
			roles, after = roles[:limit], roles[limit-1].ID
		}
		return encoder.Encode(struct {
			Roles     []storage.RoleDefinition `json:"roles"`
			NextAfter string                   `json:"next_after,omitempty"`
		}{roles, after})
	case "show":
		role, err := store.SiteRole(ctx, siteID, c.String("role"))
		if err != nil {
			return err
		}
		return encoder.Encode(role)
	case "set":
		role, err := store.SetSiteRole(ctx, siteID, c.String("role"), c.String("label"), c.StringSlice("capability"), c.Int64("expected-version"))
		if err != nil {
			return err
		}
		return encoder.Encode(role)
	default:
		return storage.ErrInvalid
	}
}
