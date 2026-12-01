// Command commerce-site explicitly links the optional catalog foundation.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"pressprout/modules/commerce/catalog"
	"pressprout/pkg/host"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := host.Run(ctx, os.Args, os.Stdout, catalog.Register); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
