package app

import (
	"context"
	"encoding/json"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func outboxCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "outbox", Usage: "Inspect or replay local outbox deliveries"}
	for _, sub := range []struct {
		name, usage string
	}{
		{"event", "Inspect a committed publication event and its consumer deliveries"},
		{"status", "Inspect an event's delivery state"},
		{"replay", "Reset a failed delivery for the worker"},
		{"failures", "List failed deliveries for replay"},
		{"journal", "List recent recorded publication transitions"},
	} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		if sub.name == "journal" || sub.name == "failures" {
			if sub.name == "failures" {
				flags = append(flags, &cli.StringFlag{Name: "after", Usage: "Cursor returned as next_after by the previous page"})
			} else {
				flags = append(flags, &cli.StringFlag{Name: "after", Usage: "Continue after the last entry using recorded_at,event_id"})
			}
			flags = append(flags, &cli.IntFlag{Name: "limit", Value: 20, Usage: "Number of entries, from 1 to 100"})
		} else {
			flags = append(flags, &cli.StringFlag{Name: "event-id", Usage: "Event UUID", Required: true})
			if sub.name == "event" {
				flags = append(flags, &cli.StringFlag{Name: "after", Usage: "Consumer cursor returned by the previous page"})
			} else {
				flags = append(flags, &cli.StringFlag{Name: "consumer", Value: storage.PublicationJournalConsumer, Usage: "Registered consumer name"})
			}
		}
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error {
				return runOutboxCommand(ctx, c, output)
			}})
	}
	return command
}

func runOutboxCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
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
	if c.Name == "failures" {
		page, err := store.FailedOutboxDeliveries(ctx, siteID, c.String("after"), c.Int("limit"))
		if err != nil {
			return err
		}
		return encoder.Encode(page)
	}
	if c.Name == "journal" {
		entries, err := store.PublicationJournalAfter(ctx, siteID, c.String("after"), c.Int("limit"))
		if err != nil {
			return err
		}
		return encoder.Encode(entries)
	}
	eventID, err := scheduleUUID(c, "event-id")
	if err != nil {
		return err
	}
	if c.Name == "event" {
		status, err := store.PublicationEventStatus(ctx, siteID, eventID, c.String("after"))
		if err != nil {
			return err
		}
		return encoder.Encode(status)
	}
	var delivery storage.OutboxDelivery
	consumer := c.String("consumer")
	if c.Name == "replay" {
		if consumer == storage.PublicationJournalConsumer {
			delivery, err = store.ReplayOutboxDelivery(ctx, siteID, eventID, consumer)
		} else {
			registry := commandRegistry(c)
			owner, ok := registry.ConsumerOwner(consumer)
			if !ok {
				return storage.ErrNotFound
			}
			if err := store.ExpectModulePackages(registry.Packages()); err != nil {
				return err
			}
			delivery, err = store.ReplayOwnedOutboxDelivery(ctx, owner, siteID, eventID, consumer)
		}
	} else {
		delivery, err = store.OutboxDeliveryStatus(ctx, siteID, eventID, consumer)
	}
	if err != nil {
		return err
	}
	return encoder.Encode(delivery)
}
