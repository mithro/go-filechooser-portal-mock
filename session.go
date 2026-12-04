// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Session is a private (isolated) D-Bus session bus.
//
// You cannot own org.freedesktop.portal.Desktop on a real session bus, so the
// mock portal has to run on a private one. A Session is a short-lived
// dbus-daemon started for that purpose.
type Session struct {
	// Address is the value to assign to DBUS_SESSION_BUS_ADDRESS.
	Address string

	cmd     *exec.Cmd
	release func()
	exited  chan struct{}
	once    sync.Once
}

// StartSession starts a private session dbus-daemon. Close it when done.
func StartSession() (*Session, error) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		return nil, errors.New("filechooser: dbus-daemon not found on PATH; install it (e.g. `apt install dbus`)")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("filechooser: creating pipe: %w", err)
	}
	defer reader.Close()

	// --nofork keeps the daemon as our child; --print-address writes the bus
	// address as the first line of stdout. stderr is inherited so daemon
	// diagnostics stay visible and never block on a full pipe.
	args := []string{"--session", "--print-address", "--nofork"}
	if listen := listenAddress(os.Getenv("XDG_RUNTIME_DIR")); listen != "" {
		args = append(args, "--address="+listen)
	}
	cmd := exec.Command(daemon, args...)
	cmd.Stdout = writer
	cmd.Stderr = os.Stderr
	release, err := startChild(cmd)
	// Close our copy of the write end either way: once the daemon is the only
	// writer, its exit shows up as EOF instead of a read that never returns.
	writer.Close()
	if err != nil {
		return nil, fmt.Errorf("filechooser: starting dbus-daemon: %w", err)
	}
	s := &Session{cmd: cmd, release: release, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()

	line, _ := bufio.NewReader(reader).ReadString('\n')
	s.Address = strings.TrimSpace(line)
	if s.Address == "" {
		_ = s.Close()
		return nil, errors.New("filechooser: dbus-daemon exited without printing a bus address")
	}
	return s, nil
}

// Close stops the bus: SIGTERM, then SIGKILL if it has not gone within five
// seconds. It is safe to call more than once.
func (s *Session) Close() error {
	s.once.Do(func() {
		_ = s.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-s.exited:
		case <-time.After(5 * time.Second):
			_ = s.cmd.Process.Kill()
			<-s.exited
		}
		s.release()
	})
	return nil
}

// Done is closed when the dbus-daemon process has exited.
func (s *Session) Done() <-chan struct{} { return s.exited }

const maxRuntimeDirLen = 107 - len("/dbus-XXXXXXXXXX")

// listenAddress returns the address a private bus should listen on, or "" to
// leave it to dbus-daemon's own configuration.
//
// The stock session configuration puts the socket in /tmp. The user's runtime
// directory is the better home when there is one: it is private to the user,
// and it is where session-lifetime sockets are meant to live.
func listenAddress(runtimeDir string) string {
	if info, err := os.Stat(runtimeDir); runtimeDir == "" || err != nil || !info.IsDir() {
		return ""
	}
	// A Unix socket path is limited to 107 bytes, and the daemon appends
	// "/dbus-" plus ten random characters. In a directory too deep for that it
	// would fail to start, so leave it to its default instead.
	if len(runtimeDir) > maxRuntimeDirLen {
		return ""
	}
	// D-Bus address values may only carry these bytes unescaped.
	const hex = "0123456789abcdef"
	var b strings.Builder
	b.WriteString("unix:dir=")
	for i := 0; i < len(runtimeDir); i++ {
		c := runtimeDir[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '-', c == '_', c == '/', c == '.', c == '\\', c == '*':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String()
}
