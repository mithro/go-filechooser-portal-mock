// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// logHandler writes "[filechooser-portal] LEVEL: message key=value" lines to
// stderr and, if a log file was asked for, timestamped copies to it. Logs
// never go to stdout: that is reserved for the readiness handshake.
type logHandler struct {
	level  slog.Level
	stderr io.Writer
	file   io.Writer // nil when --log was not given

	mu *sync.Mutex
}

func newLogger(opts options, stderr, file io.Writer) *slog.Logger {
	level := slog.LevelWarn
	switch {
	case opts.quiet:
		level = slog.LevelError
	case opts.verbose >= 2:
		level = slog.LevelDebug
	case opts.verbose == 1:
		level = slog.LevelInfo
	}
	return slog.New(&logHandler{level: level, stderr: stderr, file: file, mu: new(sync.Mutex)})
}

func (h *logHandler) Enabled(_ context.Context, level slog.Level) bool { return level >= h.level }

func (h *logHandler) Handle(_ context.Context, record slog.Record) error {
	var line strings.Builder
	line.WriteString(record.Message)
	record.Attrs(func(attr slog.Attr) bool {
		fmt.Fprintf(&line, " %s=%v", attr.Key, attr.Value.Resolve().Any())
		return true
	})
	// Normalise slog's "WARN" to the Python implementation's "WARNING".
	level := record.Level.String()
	if record.Level == slog.LevelWarn {
		level = "WARNING"
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := fmt.Fprintf(h.stderr, "[%s] %s: %s\n", prog, level, line.String())
	if h.file != nil {
		when := record.Time
		if when.IsZero() {
			when = time.Now()
		}
		if _, ferr := fmt.Fprintf(h.file, "%s %s %s\n", when.Format("2006-01-02 15:04:05.000"), level, line.String()); err == nil {
			err = ferr
		}
	}
	return err
}

// The portal attaches no persistent attributes or groups, so these are
// identity operations.
func (h *logHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *logHandler) WithGroup(string) slog.Handler      { return h }
