package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// securityCommand is the break-glass for an operator who blocked their own
// network and lost their desk session: list the site's IP rules and remove
// one by ID or network. Running servers apply the change within
// ipaccess.RefreshInterval.
func securityCommand(output io.Writer) *cli.Command {
	rules := &cli.Command{Name: "ip-rules", Usage: "List or remove the site's own IP allow and block entries"}
	for _, sub := range []struct{ name, usage string }{
		{"list", "List the site's IP allow and block entries, temporary blocks with their expiry"},
		{"remove", "Remove one entry by --rule-id or --network"},
	} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		if sub.name == "remove" {
			flags = append(flags,
				&cli.StringFlag{Name: "rule-id", Usage: "UUID of the entry to remove"},
				&cli.StringFlag{Name: "network", Usage: "Address or CIDR network of the entry to remove, such as 203.0.113.0/24"})
		}
		rules.Commands = append(rules.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error { return runIPRulesCommand(ctx, c, output) }})
	}
	return &cli.Command{Name: "security", Usage: "Repair the site's own access controls as a trusted local operator", Commands: []*cli.Command{rules}}
}

type ipRuleLine struct {
	ID        uuid.UUID  `json:"id"`
	Network   string     `json:"network"`
	Action    string     `json:"action"`
	Note      string     `json:"note,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func runIPRulesCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("security commands accept flags only")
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
	rules, err := store.IPRules(ctx, siteID)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	if c.Name == "list" {
		lines := make([]ipRuleLine, 0, len(rules))
		for _, rule := range rules {
			lines = append(lines, ipRuleLine{rule.ID, rule.Network.String(), rule.Action, rule.Note, rule.CreatedAt, rule.ExpiresAt})
		}
		return encoder.Encode(lines)
	}
	target := uuid.Nil
	switch {
	case c.String("rule-id") != "" && c.String("network") != "":
		return errors.New("name the entry by --rule-id or by --network, not both")
	case c.String("rule-id") != "":
		if target, err = scheduleUUID(c, "rule-id"); err != nil {
			return err
		}
	case c.String("network") != "":
		network, ok := storage.CanonicalIPNetwork(c.String("network"))
		if !ok {
			return errors.New("network must be an IP address or a CIDR network")
		}
		for _, rule := range rules {
			if rule.Network == network {
				target = rule.ID
			}
		}
		if target == uuid.Nil {
			return errors.New("no entry has this network")
		}
	default:
		return errors.New("name the entry to remove with --rule-id or --network")
	}
	if err = store.DeleteIPRule(ctx, siteID, target); err != nil {
		return err
	}
	return encoder.Encode(map[string]any{"removed": target, "applies_within_seconds": int(ipaccess.RefreshInterval / time.Second)})
}
