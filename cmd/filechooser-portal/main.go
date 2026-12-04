// SPDX-License-Identifier: Apache-2.0

// Command filechooser-portal is a mock xdg-desktop-portal FileChooser service:
// it answers native file dialogs with a preset path for headless/CI testing.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/mithro/go-filechooser-portal-mock/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	status := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}
