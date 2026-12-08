package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func formCommand(output io.Writer) *cli.Command {
	root := &cli.Command{Name: "form", Usage: "Configure public submissions and inspect private receipts"}
	root.Commands = append(root.Commands, formNotificationCommand(output))
	for _, name := range []string{"set", "show", "receipts", "submission"} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		if name == "set" {
			flags = append(flags, &cli.StringFlag{Name: "file", Required: true, Usage: "Form definition JSON file"},
				&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current form version, zero to create"})
		} else {
			flags = append(flags, &cli.StringFlag{Name: "key", Required: true, Usage: "Stable form key"})
		}
		if name == "receipts" {
			flags = append(flags, &cli.IntFlag{Name: "limit", Value: 20}, &cli.StringFlag{Name: "after", Usage: "Previous submission UUID"})
		}
		if name == "submission" {
			flags = append(flags, &cli.StringFlag{Name: "id", Required: true, Usage: "Submission UUID"})
		}
		root.Commands = append(root.Commands, &cli.Command{Name: name, Flags: flags, Action: func(ctx context.Context, c *cli.Command) error {
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			db, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer db.Close()
			enc := json.NewEncoder(output)
			switch c.Name {
			case "set":
				f, err := os.Open(c.String("file"))
				if err != nil {
					return err
				}
				defer f.Close()
				const maxDefinition = 64 << 10
				b, err := io.ReadAll(io.LimitReader(f, maxDefinition+1))
				if err != nil {
					return err
				}
				if len(b) > maxDefinition {
					return errors.New("form definition exceeds 64 KiB")
				}
				var def storage.FormDefinition
				if err = jsonv2.Unmarshal(b, &def, jsonv2.RejectUnknownMembers(true)); err != nil {
					return errors.New("invalid form definition JSON")
				}
				version, err := db.SaveForm(ctx, site, c.Int64("expected-version"), def)
				if err != nil {
					return err
				}
				return enc.Encode(map[string]any{"key": def.Key, "version": version})
			case "show":
				def, version, err := db.FormStatus(ctx, site, c.String("key"))
				if err != nil {
					return err
				}
				return enc.Encode(map[string]any{"version": version, "definition": def})
			case "receipts":
				var after uuid.UUID
				if c.String("after") != "" {
					after, err = scheduleUUID(c, "after")
					if err != nil {
						return err
					}
				}
				items, err := db.FormReceipts(ctx, site, c.String("key"), after, c.Int("limit"))
				if err != nil {
					return err
				}
				return enc.Encode(items)
			default:
				id, err := scheduleUUID(c, "id")
				if err != nil {
					return err
				}
				values, err := db.FormSubmission(ctx, site, c.String("key"), id)
				if err != nil {
					return err
				}
				return enc.Encode(map[string]any{"submission_id": id, "values": values})
			}
		}})
	}
	return root
}

func formNotificationCommand(output io.Writer) *cli.Command {
	key := func() cli.Flag {
		return &cli.StringFlag{Name: "key", Required: true, Usage: "Stable notification action key"}
	}
	define := &cli.Command{Name: "define", Usage: "Retain a reusable version of a form notification", Flags: []cli.Flag{
		installedSiteFlag(), key(), &cli.StringFlag{Name: "file", Required: true, Usage: "JSON file with from, to and subject"},
		&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current action revision, zero to create"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		raw, err := readBoundedTextFile(c.String("file"), 8<<10)
		if err != nil {
			return err
		}
		var input struct {
			From    string `json:"from"`
			To      string `json:"to"`
			Subject string `json:"subject"`
		}
		if err := jsonv2.Unmarshal([]byte(raw), &input, jsonv2.RejectUnknownMembers(true)); err != nil {
			return errors.New("invalid notification action JSON")
		}
		db, err := scheduleStore(ctx, c)
		if err != nil {
			return err
		}
		defer db.Close()
		next, err := db.DefineFormNotification(ctx, site, c.Int64("expected-version"), storage.FormNotification{
			FormNotificationRef: storage.FormNotificationRef{Key: c.String("key")},
			From:                input.From, To: input.To, Subject: input.Subject,
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(next.FormNotificationRef)
	}}
	show := &cli.Command{Name: "show", Usage: "Inspect a retained notification configuration", Flags: []cli.Flag{
		installedSiteFlag(), key(), &cli.Int64Flag{Name: "version", Usage: "Exact action revision, zero for the latest"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		db, err := scheduleStore(ctx, c)
		if err != nil {
			return err
		}
		defer db.Close()
		action, err := db.FormNotification(ctx, site, c.String("key"), c.Int64("version"))
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(action)
	}}
	list := &cli.Command{Name: "list", Usage: "List current notification action revisions", Flags: []cli.Flag{
		installedSiteFlag(), &cli.StringFlag{Name: "after", Usage: "Exclusive action key cursor"},
		&cli.IntFlag{Name: "limit", Value: 20, Usage: "Page size from 1 to 100"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		limit := c.Int("limit")
		if limit < 1 || limit > 100 {
			return errors.New("limit must be between 1 and 100")
		}
		db, err := scheduleStore(ctx, c)
		if err != nil {
			return err
		}
		defer db.Close()
		items, err := db.ListFormNotifications(ctx, site, c.String("after"), limit+1)
		if err != nil {
			return err
		}
		page := struct {
			Items []storage.FormNotificationRef `json:"items"`
			Next  string                        `json:"next,omitempty"`
		}{Items: items}
		if len(items) > limit {
			page.Items, page.Next = items[:limit], items[limit-1].Key
		}
		return json.NewEncoder(output).Encode(page)
	}}
	return &cli.Command{Name: "notification", Usage: "Share versioned mail actions across forms", Commands: []*cli.Command{define, list, show}}
}
