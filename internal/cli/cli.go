// SPDX-License-Identifier: Apache-2.0

// Package cli implements the filechooser-portal command.
//
// Its command line and its stdout handshake are deliberately the same as the
// Python implementation's (https://github.com/mithro/filechooser-portal-mock),
// so that a harness written for one can run the other.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

const (
	// ReadySentinel is printed to stdout once the portal owns the bus name: a
	// machine-readable readiness handshake for whoever started the process.
	ReadySentinel = "FILECHOOSER_PORTAL_READY"
	// BusAddressPrefix starts the stdout line that carries the address of a
	// self-started private bus (only printed with --isolated-bus).
	BusAddressPrefix = filechooser.BusAddressEnv + "="
)

// Version is the release version; set at build time with
// -ldflags "-X github.com/mithro/go-filechooser-portal-mock/internal/cli.Version=1.2".
var Version = ""

func versionString() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "0+unknown"
}

// Run executes the command and returns its exit status: 0 after a clean
// shutdown (ctx cancelled), 1 if the portal could not run or lost its bus,
// 2 for a usage error.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	switch {
	case opts.help:
		fmt.Fprint(stdout, helpText)
		return 0
	case opts.version:
		fmt.Fprintf(stdout, "%s %s\n", prog, versionString())
		return 0
	}
	usageError := func(err error) int {
		fmt.Fprintf(stderr, "%s%s: error: %v\n", usageLine, prog, err)
		return 2
	}
	if err != nil {
		return usageError(err)
	}
	busAddress := opts.bus
	if busAddress == "" && !opts.isolatedBus {
		busAddress = os.Getenv(filechooser.BusAddressEnv)
		if busAddress == "" {
			return usageError(fmt.Errorf("no D-Bus session: use --isolated-bus, --bus ADDRESS, or set %s",
				filechooser.BusAddressEnv))
		}
	}

	var logFile io.Writer
	if opts.logFile != "" {
		file, err := os.OpenFile(opts.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintf(stderr, "%s: error: opening log file: %v\n", prog, err)
			return 1
		}
		defer file.Close()
		logFile = file
	}
	log := newLogger(opts, stderr, logFile)

	var answer filechooser.Response
	switch {
	case opts.cancel:
		answer = filechooser.Cancel()
	case opts.fail:
		answer = filechooser.Fail()
	default:
		for _, path := range opts.paths {
			if _, err := os.Stat(path); err != nil {
				log.Warn("path does not exist (returning it anyway)", "path", path)
			}
		}
		if answer, err = filechooser.Select(opts.paths...); err != nil {
			log.Error(err.Error())
			return 1
		}
	}

	// The ready fd arrives inheritable (that is how we got it), and Go does
	// not close inherited descriptors when it execs a child. Without this the
	// private dbus-daemon would hold a copy open, and a harness waiting for
	// EOF on its end would wait for as long as the bus lives.
	if opts.readyFD >= 0 {
		syscall.CloseOnExec(opts.readyFD)
	}

	var sessionDone <-chan struct{}
	if opts.isolatedBus {
		session, err := filechooser.StartSession()
		if err != nil {
			log.Error(err.Error())
			return 1
		}
		defer session.Close()
		sessionDone = session.Done()
		busAddress = session.Address
		fmt.Fprintf(stdout, "%s%s\n", BusAddressPrefix, busAddress)
	}

	server, err := filechooser.Serve(busAddress, filechooser.Static(answer),
		filechooser.WithVersion(opts.portalVersion),
		filechooser.WithResponseDelay(time.Duration(opts.responseDelayMS)*time.Millisecond),
		filechooser.WithLogger(log),
	)
	if err != nil {
		log.Error(err.Error())
		return 1
	}
	defer server.Close()

	// Serve returned, so the name is owned: the portal is ready.
	if opts.readyFD >= 0 {
		if err := signalReadyFD(opts.readyFD); err != nil {
			log.Warn("failed to signal readiness", "fd", opts.readyFD, "err", err)
		}
	}
	fmt.Fprintln(stdout, ReadySentinel)

	select {
	case <-ctx.Done():
		log.Info("stopping portal")
		return 0
	case <-server.Done():
		log.Error("lost the D-Bus connection; stopping portal")
		return 1
	case <-sessionDone:
		log.Error("the private dbus-daemon exited; stopping portal")
		return 1
	}
}

func signalReadyFD(fd int) error {
	file := os.NewFile(uintptr(fd), "ready-fd")
	if file == nil {
		return fmt.Errorf("fd %d is not a valid file descriptor", fd)
	}
	_, err := file.WriteString("READY\n")
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	return err
}
