// Command site runs Pressprout with this site's compiled module.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/RCooLeR/Pressprout/pkg/host"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := host.Run(ctx, os.Args, os.Stdout, register); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
