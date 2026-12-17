package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/wrouesnel/badgeserv/pkg/entrypoint"
)

// exit ends the process. Tests replace it.
var exit = os.Exit //nolint:gochecknoglobals

func main() {
	// SIGINT and SIGTERM shut the server down gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	exitCode := entrypoint.Entrypoint(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	exit(exitCode)
}
