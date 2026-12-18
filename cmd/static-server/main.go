// SPDX-License-Identifier: Apache-2.0

// Command static-server is a small, hardened server for static sites and
// single page apps: `serve`, `check`, `healthcheck` and `version`.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/ostendorf-cloud/static-server/internal/cli"
)

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

func main() {
	// The first signal starts a clean shutdown. After it the default action is
	// back, so a second signal ends the process at once.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-ctx.Done()
		stop()
	}()
	code := cli.Run(ctx, os.Args[1:], cli.Process{
		Environ: os.Environ(), Stdout: os.Stdout, Stderr: os.Stderr, Version: version, Revision: revision,
		Terminal: cli.IsTerminal(os.Stdout),
	})
	stop()
	os.Exit(code)
}
