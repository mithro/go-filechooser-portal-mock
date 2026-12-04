// SPDX-License-Identifier: Apache-2.0

// Example: a portal with dynamic, per-request behaviour.
//
// The filechooser-portal command answers every dialog with the same preset
// path. When the answer has to depend on the request, write a Handler like
// the one below and serve it yourself.
//
//	go run ./examples/dynamic /path/to/extension [/path/to/upload]
//
// It prints the bus address and a readiness line, then serves until
// interrupted. Point your application at the printed DBUS_SESSION_BUS_ADDRESS.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

// titleAware answers differently depending on what the dialog is asking for.
func titleAware(extensionPath, uploadPath string) filechooser.Handler {
	return func(req filechooser.Request) (filechooser.Response, error) {
		if req.Method == "SaveFile" {
			// Always "save" to the upload path in this toy example.
			return filechooser.Select(uploadPath)
		}
		title := strings.ToLower(req.Title)
		switch {
		case strings.Contains(title, "extension"), strings.Contains(title, "unpacked"):
			return filechooser.Select(extensionPath)
		case strings.Contains(title, "upload"), strings.Contains(title, "choose file"):
			return filechooser.Select(uploadPath)
		}
		// Unknown dialog: behave as if the user cancelled.
		return filechooser.Cancel(), nil
	}
}

func main() {
	extensionPath := "/path/to/extension"
	if len(os.Args) > 1 {
		extensionPath = os.Args[1]
	}
	uploadPath := extensionPath
	if len(os.Args) > 2 {
		uploadPath = os.Args[2]
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	server, err := filechooser.ServeIsolated(titleAware(extensionPath, uploadPath), filechooser.WithLogger(logger))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer server.Close()
	// ServeIsolated returns once the portal owns its name, so it is ready.
	fmt.Printf("%s=%s\n", filechooser.BusAddressEnv, server.BusAddress)
	fmt.Println("FILECHOOSER_PORTAL_READY")

	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-interrupted:
	case <-server.Done():
		fmt.Fprintln(os.Stderr, "lost the D-Bus connection")
	}
}
