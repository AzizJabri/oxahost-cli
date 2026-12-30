// Command oxahost manages Oxahost domains and DNS records.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/AzizJabri/oxahost-cli/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
