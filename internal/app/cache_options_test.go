package app

import (
	"context"
	"io"
	"testing"

	"github.com/urfave/cli/v3"
)

func TestServePublicCacheOptions(t *testing.T) {
	t.Setenv("PRESSPROUT_HTML_RENDER_SLOTS", "3")
	cmd := serveCommand(io.Discard)
	cmd.Action = func(_ context.Context, c *cli.Command) error {
		o := publicCacheOptions(c)
		if o.RenderSlots != 3 || o.MaxEntries != 20 || o.MaxBytes != 10000 || o.MaxEntryBytes != 2000 || o.MaxFills != 4 || !o.Disable {
			t.Fatal("public cache settings ignored")
		}
		if err := o.Validate(); err != nil {
			t.Fatal(err)
		}
		o.RenderSlots = -1
		if o.Validate() == nil {
			t.Fatal("negative render slots accepted")
		}
		return nil
	}
	root := rootCommand(io.Discard, nil, nil)
	root.Commands = []*cli.Command{cmd}
	if err := root.Run(t.Context(), []string{"pressprout", "serve", "--html-cache-entries=20", "--html-cache-bytes=10000", "--html-cache-entry-bytes=2000", "--html-cache-fills=4", "--disable-html-cache"}); err != nil {
		t.Fatal(err)
	}
}
