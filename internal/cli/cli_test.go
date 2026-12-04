// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

func run(t *testing.T, args ...string) (status int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = Run(context.Background(), args, &out, &errOut)
	return status, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		status, stdout, _ := run(t, flag)
		if status != 0 || !strings.Contains(stdout, "filechooser-portal") || !strings.Contains(stdout, "FileChooser") {
			t.Errorf("%s: status=%d stdout=%q", flag, status, stdout)
		}
	}
}

func TestVersion(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	Version = "0.1"
	status, stdout, _ := run(t, "--version")
	if status != 0 || stdout != "filechooser-portal 0.1\n" {
		t.Errorf("status=%d stdout=%q", status, stdout)
	}
	Version = ""
	if _, stdout, _ = run(t, "-V"); !regexp.MustCompile(`^filechooser-portal \S+\n$`).MatchString(stdout) {
		t.Errorf("unstamped version output = %q", stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	t.Setenv(filechooser.BusAddressEnv, "")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no answer mode", []string{"--bus", "unix:path=/nonexistent"}, "PATH"},
		{"cancel and error", []string{"--cancel", "--error"}, "not allowed with"},
		{"path and cancel", []string{"/x", "--cancel"}, "PATH"},
		{"bus and isolated bus", []string{"--bus", "x", "--isolated-bus", "/x"}, "not allowed with"},
		{"no bus at all", []string{"/x"}, "no D-Bus session"},
		{"unknown option", []string{"--nope", "/x"}, "unrecognized arguments: --nope"},
		{"unknown short option", []string{"-x", "/x"}, "unrecognized arguments: -x"},
		{"missing value", []string{"/x", "--bus"}, "expected one argument"},
		{"bad integer", []string{"/x", "--portal-version", "four"}, "invalid int value"},
		{"negative delay", []string{"/x", "--response-delay-ms", "-5"}, "out of range"},
		{"value on a flag", []string{"--cancel=yes"}, "ignored explicit argument"},
	}
	for _, tc := range cases {
		status, stdout, stderr := run(t, tc.args...)
		if status != 2 || stdout != "" || !strings.Contains(stderr, tc.want) || !strings.HasPrefix(stderr, "usage: ") {
			t.Errorf("%s: status=%d stdout=%q stderr=%q, want status 2 and %q", tc.name, status, stdout, stderr, tc.want)
		}
	}
}

func TestParseArgs(t *testing.T) {
	opts, err := parseArgs([]string{
		"/a", "--isolated-bus", "--portal-version=3", "/b", "-vv", "--response-delay-ms", "250",
		"--ready-fd", "7", "--log", "x.log", "--", "--literal",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := options{
		paths: []string{"/a", "/b", "--literal"}, isolatedBus: true, portalVersion: 3,
		responseDelayMS: 250, readyFD: 7, logFile: "x.log", verbose: 2,
	}
	if !reflect.DeepEqual(opts, want) {
		t.Errorf("parseArgs = %+v\nwant        %+v", opts, want)
	}

	opts, err = parseArgs([]string{"--cancel", "-q", "--bus=unix:path=/x"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.cancel || !opts.quiet || opts.bus != "unix:path=/x" || opts.readyFD != -1 ||
		opts.portalVersion != filechooser.DefaultVersion || opts.responseDelayMS != 100 {
		t.Errorf("parseArgs = %+v", opts)
	}
}

func TestUnreachableBusExitsOne(t *testing.T) {
	status, stdout, stderr := run(t, "--bus", "unix:path=/nonexistent/bus", "/x")
	if status != 1 || stdout != "" || !strings.Contains(stderr, "ERROR") {
		t.Errorf("status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

// TestIsolatedBusEndToEnd runs the whole command the way a harness would:
// read the bus address and the readiness sentinel from stdout, drive a dialog
// as a D-Bus client, then stop it.
func TestIsolatedBusEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not on PATH")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "my extension")
	logPath := filepath.Join(dir, "portal.log")
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyRead.Close()
	// Run closes the fd it is given, as a child process would close its own
	// copy, so hand it a duplicate and drop ours.
	readyFD, err := syscall.Dup(int(readyWrite.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	readyWrite.Close()

	stdoutRead, stdoutWrite := io.Pipe()
	var stderr bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exited := make(chan int, 1)
	go func() {
		// Paths before options: the order the Python serve() helper uses.
		status := Run(ctx, []string{
			target, "--isolated-bus", "--response-delay-ms", "30", "-v",
			"--log", logPath, "--ready-fd", strconv.Itoa(readyFD),
		}, stdoutWrite, &stderr)
		stdoutWrite.Close()
		exited <- status
	}()

	lines := bufio.NewReader(stdoutRead)
	readLine := func() string {
		t.Helper()
		got := make(chan string, 1)
		go func() {
			line, _ := lines.ReadString('\n')
			got <- line
		}()
		select {
		case line := <-got:
			return strings.TrimSuffix(line, "\n")
		case <-time.After(10 * time.Second):
			t.Fatalf("no stdout line within 10s; stderr: %s", stderr.String())
			return ""
		}
	}
	first := readLine()
	address, ok := strings.CutPrefix(first, BusAddressPrefix)
	if !ok || address == "" {
		t.Fatalf("first stdout line = %q, want %s<address>; stderr: %s", first, BusAddressPrefix, stderr.String())
	}
	if second := readLine(); second != ReadySentinel {
		t.Fatalf("second stdout line = %q, want %q", second, ReadySentinel)
	}
	// Run closed its copy of the ready fd, so this read ends at EOF.
	// The deadline turns a leaked copy (say, one inherited by the dbus-daemon)
	// into a failure instead of a hang.
	readyRead.SetReadDeadline(time.Now().Add(10 * time.Second))
	if ready, err := io.ReadAll(readyRead); err != nil || string(ready) != "READY\n" {
		t.Errorf("ready fd carried %q (err %v), want \"READY\\n\"", ready, err)
	}

	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(filechooser.RequestInterface)); err != nil {
		t.Fatal(err)
	}
	var handle dbus.ObjectPath
	err = conn.Object(filechooser.BusName, filechooser.ObjectPath).
		Call(filechooser.FileChooserInterface+".OpenFile", 0, "", "Pick", map[string]dbus.Variant{}).Store(&handle)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(5 * time.Second)
	for answered := false; !answered; {
		select {
		case sig := <-signals:
			// The bus sends its own signals (NameAcquired) down the same
			// connection; only the request's Response is of interest.
			if sig.Name != filechooser.RequestInterface+".Response" {
				continue
			}
			var code uint32
			var results map[string]dbus.Variant
			if err := dbus.Store(sig.Body, &code, &results); err != nil {
				t.Fatal(err)
			}
			wantURI, _ := filechooser.PathToURI(target)
			if sig.Path != handle || code != 0 || !reflect.DeepEqual(results["uris"].Value(), []string{wantURI}) {
				t.Errorf("Response on %s: code=%d results=%v; want %s code=0 uris=[%s]", sig.Path, code, results, handle, wantURI)
			}
			answered = true
		case <-timeout:
			t.Fatal("no Response within 5s")
		}
	}

	cancel()
	select {
	case status := <-exited:
		if status != 0 {
			t.Errorf("exit status after cancel = %d, want 0; stderr: %s", status, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return within 10s of cancellation")
	}
	// The private bus must be gone along with the command.
	if late, err := dbus.Connect(address); err == nil {
		late.Close()
		t.Error("private bus still accepts connections after Run returned")
	}

	if !strings.Contains(stderr.String(), "[filechooser-portal] WARNING: path does not exist") ||
		!strings.Contains(stderr.String(), "[filechooser-portal] INFO: OpenFile") {
		t.Errorf("stderr lacks the expected log lines: %s", stderr.String())
	}
	logged, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(logged), "INFO Response") {
		t.Errorf("log file (err %v) lacks the Response line: %s", err, logged)
	}
}
