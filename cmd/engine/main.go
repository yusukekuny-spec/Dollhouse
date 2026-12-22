// Command engine sets up an AI engine that suits this computer and gives every
// engine the same few commands.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"dollhouse/engine/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Main(ctx, os.Args[1:]))
}
