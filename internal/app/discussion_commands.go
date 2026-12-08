package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Every serving node reads the site's limits from SQL so an operator can
// change them during a busy discussion without restarting any process.
func discussionCommand(output io.Writer) *cli.Command {
	limits := &cli.Command{Name: "limits", Usage: "Inspect or edit the site's ten-minute visitor submission limits"}
	for _, action := range []string{"show", "set"} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		if action == "set" {
			flags = append(flags,
				&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Version returned by limits show"},
				&cli.IntFlag{Name: "client", Required: true, Usage: "Accepted comments per client bucket, 1 to 255"},
				&cli.IntFlag{Name: "site", Required: true, Usage: "Total accepted comments, from the client limit to 100000"})
		}
		limits.Commands = append(limits.Commands, &cli.Command{Name: action, Flags: flags, Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("discussion limits accepts flags only")
			}
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			db, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer db.Close()
			var policy storage.DiscussionRatePolicy
			if c.Name == "set" {
				policy, err = db.SetDiscussionRatePolicy(ctx, site, c.Int64("expected-version"), c.Int("client"), c.Int("site"))
			} else {
				policy, err = db.GetDiscussionRatePolicy(ctx, site)
			}
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(policy)
		}})
	}
	return &cli.Command{Name: "discussion", Usage: "Manage native article discussion", Commands: []*cli.Command{limits}}
}
