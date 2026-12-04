// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

const prog = "filechooser-portal"

const usageLine = "usage: " + prog + " [-h] [--cancel | --error] [--bus ADDRESS | --isolated-bus]\n" +
	"                          [--portal-version N] [--response-delay-ms MS]\n" +
	"                          [--ready-fd FD] [--log FILE] [-v] [-q] [-V]\n" +
	"                          [PATH ...]\n"

var helpText = usageLine + `
Mock xdg-desktop-portal FileChooser service: answer native file dialogs with
a preset path for headless/CI testing.

positional arguments:
  PATH                  path(s) returned as the selection (success response)

options:
  -h, --help            show this help message and exit
  --cancel              respond as though the user cancelled the dialog
  --error               respond as though the request failed
  --bus ADDRESS         D-Bus session address to publish on (default:
                        $DBUS_SESSION_BUS_ADDRESS)
  --isolated-bus        start a private dbus-daemon and print its address to
                        stdout
  --portal-version N    FileChooser version to advertise (default ` + strconv.FormatUint(uint64(filechooser.DefaultVersion), 10) + `)
  --response-delay-ms MS
                        delay before emitting the Response signal (default ` + strconv.FormatInt(filechooser.DefaultResponseDelay.Milliseconds(), 10) + `)
  --ready-fd FD         write a line to this file descriptor once the portal
                        is ready
  --log FILE            also write logs to FILE
  -v, --verbose         -v for info, -vv for debug logging
  -q, --quiet           log only errors
  -V, --version         show program's version number and exit

examples:
  filechooser-portal /abs/path/to/extension
  filechooser-portal --isolated-bus /abs/path/to/dir
  filechooser-portal --cancel
`

// options is the parsed command line.
type options struct {
	paths           []string
	cancel          bool
	fail            bool
	bus             string
	isolatedBus     bool
	portalVersion   uint32
	responseDelayMS int
	readyFD         int // -1 when not given
	logFile         string
	verbose         int
	quiet           bool
	help            bool
	version         bool
}

// parseArgs parses the command line the way the Python implementation's
// argparse does: options and PATH arguments may be interleaved, "--opt=value"
// and "--opt value" are both accepted, short flags may be bundled ("-vv"), and
// everything after a bare "--" is a PATH.
func parseArgs(args []string) (options, error) {
	opts := options{
		portalVersion:   filechooser.DefaultVersion,
		responseDelayMS: int(filechooser.DefaultResponseDelay.Milliseconds()),
		readyFD:         -1,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			opts.paths = append(opts.paths, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg, "=")
			// next fetches the option's value, from "=value" or the next
			// argument.
			next := func() (string, error) {
				if hasValue {
					return value, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("argument %s: expected one argument", name)
				}
				i++
				return args[i], nil
			}
			if err := opts.setLong(name, hasValue, next); err != nil {
				return opts, err
			}
		case len(arg) > 1 && arg[0] == '-':
			for _, flag := range arg[1:] {
				switch flag {
				case 'v':
					opts.verbose++
				case 'q':
					opts.quiet = true
				case 'h':
					opts.help = true
				case 'V':
					opts.version = true
				default:
					return opts, fmt.Errorf("unrecognized arguments: %s", arg)
				}
			}
		default:
			opts.paths = append(opts.paths, arg)
		}
	}
	if opts.help || opts.version {
		return opts, nil
	}
	if opts.cancel && opts.fail {
		return opts, errors.New("argument --error: not allowed with argument --cancel")
	}
	if opts.bus != "" && opts.isolatedBus {
		return opts, errors.New("argument --isolated-bus: not allowed with argument --bus")
	}
	modes := 0
	for _, set := range []bool{len(opts.paths) > 0, opts.cancel, opts.fail} {
		if set {
			modes++
		}
	}
	if modes != 1 {
		return opts, errors.New("provide one or more PATH arguments, or --cancel / --error")
	}
	return opts, nil
}

func (opts *options) setLong(name string, hasValue bool, next func() (string, error)) error {
	flags := map[string]*bool{
		"--cancel":       &opts.cancel,
		"--error":        &opts.fail,
		"--isolated-bus": &opts.isolatedBus,
		"--quiet":        &opts.quiet,
		"--help":         &opts.help,
		"--version":      &opts.version,
	}
	if flag, ok := flags[name]; ok {
		if hasValue {
			return fmt.Errorf("argument %s: ignored explicit argument", name)
		}
		*flag = true
		return nil
	}
	if name == "--verbose" {
		if hasValue {
			return fmt.Errorf("argument %s: ignored explicit argument", name)
		}
		opts.verbose++
		return nil
	}

	integer := func(min, max int64) (int64, error) {
		text, err := next()
		if err != nil {
			return 0, err
		}
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("argument %s: invalid int value: %q", name, text)
		}
		if n < min || n > max {
			return 0, fmt.Errorf("argument %s: %d is out of range", name, n)
		}
		return n, nil
	}
	const maxInt32 = 1<<31 - 1
	var err error
	switch name {
	case "--bus":
		opts.bus, err = next()
		if err == nil && opts.bus == "" {
			err = errors.New("argument --bus: address must not be empty")
		}
	case "--log":
		opts.logFile, err = next()
	case "--portal-version":
		var n int64
		n, err = integer(0, 1<<32-1)
		opts.portalVersion = uint32(n)
	case "--response-delay-ms":
		var n int64
		n, err = integer(0, maxInt32)
		opts.responseDelayMS = int(n)
	case "--ready-fd":
		var n int64
		n, err = integer(0, maxInt32)
		opts.readyFD = int(n)
	default:
		return fmt.Errorf("unrecognized arguments: %s", name)
	}
	return err
}
