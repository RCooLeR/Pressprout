package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func wordPressEventFeedSourceFlag() cli.Flag {
	return &cli.StringFlag{Name: "wordpress-event-feed-source", Usage: "Serve the separate captured WordPress Event subscription for this source key",
		Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_EVENT_FEED_SOURCE")}
}

func wordPressEventFeedBaseFlag() cli.Flag {
	return &cli.StringFlag{Name: "wordpress-event-feed-base", Usage: "Original WordPress site path for the Event subscription (defaults to /)",
		Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_EVENT_FEED_BASE")}
}

func wordpressFeedsCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "feeds", Usage: "Validate or import identities from captured WordPress RSS 2.0 and Atom feeds",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "wxr", Required: true, Usage: "Local WordPress WXR 1.2 file from the same source"},
			&cli.StringFlag{Name: "rss", Required: true, Usage: "Local snapshot of the WordPress RSS 2.0 posts feed"},
			&cli.StringFlag{Name: "atom", Required: true, Usage: "Local snapshot of the WordPress Atom posts feed"},
			&cli.BoolFlag{Name: "apply", Usage: "Store captured feed identities after offline validation"},
			&cli.StringFlag{Name: "site-id", Usage: "Destination site UUID for apply"},
			&cli.StringFlag{Name: "host-id", Usage: "Destination public host UUID for apply"},
			&cli.StringFlag{Name: "type-id", Usage: "Destination posts type UUID for apply"},
			&cli.StringFlag{Name: "source-key", Usage: "Same source_key used for the article import"},
			&cli.BoolFlag{Name: "events", Usage: "Capture a separate WordPress Event subscription"},
			&cli.StringFlag{Name: "event-field-map", Usage: "Local reviewed public Event field and term mapping JSON"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return runWordPressFeeds(ctx, c, output) },
	}
}

func runWordPressFeeds(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply feed import files through --wxr, --rss and --atom")
	}
	apply := c.Bool("apply")
	events := c.Bool("events")
	var eventMap storage.WordPressEventFeedMapping
	if c.IsSet("event-field-map") {
		if !events {
			return errors.New("--event-field-map requires --events")
		}
		raw, err := readBoundedTextFile(c.String("event-field-map"), 16<<10)
		if err != nil {
			return errors.New("read local Event feed mapping")
		}
		if eventMap, err = storage.DecodeWordPressEventFeedMapping([]byte(raw)); err != nil {
			return errors.New("invalid Event feed mapping")
		}
	} else if events && apply {
		return errors.New("Event feed apply requires --event-field-map")
	}
	var snapshot storage.WordPressFeedImport
	if apply {
		var err error
		if snapshot.SiteID, err = scheduleUUID(c, "site-id"); err != nil {
			return err
		}
		if snapshot.HostID, err = scheduleUUID(c, "host-id"); err != nil {
			return err
		}
		if snapshot.TypeID, err = scheduleUUID(c, "type-id"); err != nil {
			return err
		}
		snapshot.SourceKey = c.String("source-key")
		if !storage.ValidWordPressSourceKey(snapshot.SourceKey) {
			return errors.New("supply the article import's source_key through --source-key")
		}
	}

	wxr, err := os.Open(c.String("wxr"))
	if err != nil {
		return errors.New("could not open local WXR file")
	}
	defer wxr.Close()
	rss, err := os.Open(c.String("rss"))
	if err != nil {
		return errors.New("could not open local RSS snapshot")
	}
	defer rss.Close()
	atom, err := os.Open(c.String("atom"))
	if err != nil {
		return errors.New("could not open local Atom snapshot")
	}
	defer atom.Close()

	read := importer.ReadWordPressFeeds
	if events {
		read = importer.ReadWordPressEventFeeds
	}
	feedID, items, receipt, err := read(ctx, wxr, rss, atom)
	if err != nil {
		return err
	}
	if apply {
		store, err := openContentStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		snapshot.AtomFeedID, snapshot.Items = feedID, items
		if events {
			err = store.ImportWordPressEventFeed(ctx, snapshot, eventMap)
		} else {
			err = store.ImportWordPressFeed(ctx, snapshot)
		}
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(output).Encode(struct {
		importer.WordPressFeedReceipt
		Applied bool `json:"applied"`
	}{receipt, apply})
}
