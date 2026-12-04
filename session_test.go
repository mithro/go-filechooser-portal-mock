// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestListenAddress(t *testing.T) {
	dir := shortDir(t)
	odd := filepath.Join(dir, "run dir,1")
	if err := os.Mkdir(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	if len(odd) > maxRuntimeDirLen {
		t.Skipf("%s is too deep to hold a socket", odd)
	}
	if got, want := listenAddress(dir), "unix:dir="+dir; got != want {
		t.Errorf("listenAddress(%q) = %q, want %q", dir, got, want)
	}
	if got, want := listenAddress(odd), "unix:dir="+dir+"/run%20dir%2c1"; got != want {
		t.Errorf("listenAddress(%q) = %q, want %q", odd, got, want)
	}
	deep := filepath.Join(dir, strings.Repeat("d", 120))
	if err := os.Mkdir(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, unusable := range []string{"", filepath.Join(dir, "absent"), deep} {
		if got := listenAddress(unusable); got != "" {
			t.Errorf("listenAddress(%q) = %q, want the daemon default", unusable, got)
		}
	}
}

// shortDir makes a directory with a short path: a socket path has to fit in
// 107 bytes, which t.TempDir (under a long TMPDIR) may not leave room for.
func shortDir(t *testing.T) string {
	t.Helper()
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "fcp")
	if err != nil {
		t.Skipf("no usable short directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// The bus socket goes in the runtime directory when there is one (even one
// with awkward characters in its name), and the bus still starts when there
// is none.
func TestSessionSocketLocation(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not on PATH")
	}
	runtimeDir := filepath.Join(shortDir(t), "run dir,1")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if len(runtimeDir) > maxRuntimeDirLen {
		t.Skipf("%s is too deep to hold a socket", runtimeDir)
	}
	// Last: a directory too deep for a socket must not stop the bus starting.
	deep := filepath.Join(t.TempDir(), strings.Repeat("d", 120))
	if err := os.Mkdir(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{runtimeDir, "", deep} {
		t.Setenv("XDG_RUNTIME_DIR", dir)
		session, err := StartSession()
		if err != nil {
			t.Fatalf("XDG_RUNTIME_DIR=%q: %v", dir, err)
		}
		conn, err := dbus.Connect(session.Address)
		if err != nil {
			t.Errorf("XDG_RUNTIME_DIR=%q: connecting to %s: %v", dir, session.Address, err)
		} else {
			conn.Close()
		}
		if dir == runtimeDir {
			sockets, _ := socketsIn(dir)
			if len(sockets) != 1 || !strings.Contains(session.Address, "run%20dir%2c1") {
				t.Errorf("address %s, sockets in runtime dir %v; want one socket there", session.Address, sockets)
			}
		}
		session.Close()
		select {
		case <-session.Done():
		default:
			t.Error("Done not closed after Close")
		}
		if dir == runtimeDir {
			if sockets, _ := socketsIn(dir); len(sockets) != 0 {
				t.Errorf("sockets left behind after Close: %v", sockets)
			}
		}
	}
}

// socketsIn lists the bus sockets in dir. The daemon also keeps a "dbus-1"
// directory of transient services in a runtime directory; that is not one.
func socketsIn(dir string) ([]string, error) {
	entries, err := filepath.Glob(filepath.Join(dir, "dbus-*"))
	var sockets []string
	for _, entry := range entries {
		if info, statErr := os.Stat(entry); statErr == nil && info.Mode()&os.ModeSocket != 0 {
			sockets = append(sockets, entry)
		}
	}
	return sockets, err
}
