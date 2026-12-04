// SPDX-License-Identifier: Apache-2.0

package filechooser_test

// End-to-end D-Bus round-trip tests: the test process acts as the client.
//
// These exercise the real OpenFile/SaveFile -> Response signal flow over a
// private bus. They need no X display and no browser, only dbus-daemon.

import (
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

const testDelay = 30 * time.Millisecond

func needDBusDaemon(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not on PATH")
	}
}

func serve(t *testing.T, handler filechooser.Handler, opts ...filechooser.Option) *filechooser.Server {
	t.Helper()
	needDBusDaemon(t)
	opts = append([]filechooser.Option{filechooser.WithResponseDelay(testDelay)}, opts...)
	server, err := filechooser.ServeIsolated(handler, opts...)
	if err != nil {
		t.Fatalf("ServeIsolated: %v", err)
	}
	t.Cleanup(func() { server.Close() })
	return server
}

func mustSelect(t *testing.T, paths ...string) filechooser.Response {
	t.Helper()
	response, err := filechooser.Select(paths...)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func mustURI(t *testing.T, path string) string {
	t.Helper()
	uri, err := filechooser.PathToURI(path)
	if err != nil {
		t.Fatal(err)
	}
	return uri
}

type client struct {
	t       *testing.T
	conn    *dbus.Conn
	signals chan *dbus.Signal
}

func connect(t *testing.T, address string) *client {
	t.Helper()
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return &client{t: t, conn: conn, signals: make(chan *dbus.Signal, 16)}
}

func (c *client) portal() dbus.BusObject {
	return c.conn.Object(filechooser.BusName, filechooser.ObjectPath)
}

type result struct {
	handle dbus.ObjectPath
	code   uint32
	uris   []string
	raw    map[string]dbus.Variant
}

// roundtrip drives one file-dialog request the way Chrome does: call the
// method, then subscribe to Response on the handle that came back. Subscribing
// only after the call is what makes the portal's response delay necessary.
func (c *client) roundtrip(method string, options map[string]dbus.Variant) result {
	c.t.Helper()
	if options == nil {
		options = map[string]dbus.Variant{}
	}
	var handle dbus.ObjectPath
	err := c.portal().Call(filechooser.FileChooserInterface+"."+method, 0, "", "Select", options).Store(&handle)
	if err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
	match := []dbus.MatchOption{
		dbus.WithMatchObjectPath(handle),
		dbus.WithMatchInterface(filechooser.RequestInterface),
		dbus.WithMatchMember("Response"),
	}
	if err := c.conn.AddMatchSignal(match...); err != nil {
		c.t.Fatalf("AddMatch: %v", err)
	}
	defer c.conn.RemoveMatchSignal(match...)
	c.conn.Signal(c.signals)
	defer c.conn.RemoveSignal(c.signals)

	timeout := time.After(6 * time.Second) // safety net so we never hang
	for {
		select {
		case sig := <-c.signals:
			if sig.Path != handle || sig.Name != filechooser.RequestInterface+".Response" {
				continue
			}
			res := result{handle: handle}
			if err := dbus.Store(sig.Body, &res.code, &res.raw); err != nil {
				c.t.Fatalf("decoding Response %v: %v", sig.Body, err)
			}
			uris, ok := res.raw["uris"].Value().([]string)
			if !ok {
				c.t.Fatalf("results[uris] = %#v, want []string", res.raw["uris"])
			}
			res.uris = uris
			return res
		case <-timeout:
			c.t.Fatalf("no Response on %s within 6s", handle)
		}
	}
}

func TestOpenFileReturnsSelectedPath(t *testing.T) {
	target := filepath.Join(t.TempDir(), "extension dir") // space: percent-encoding
	server := serve(t, filechooser.Static(mustSelect(t, target)))
	got := connect(t, server.BusAddress).roundtrip("OpenFile", nil)
	if want := []string{mustURI(t, target)}; got.code != filechooser.Success || !reflect.DeepEqual(got.uris, want) {
		t.Errorf("got code=%d uris=%v, want code=0 uris=%v", got.code, got.uris, want)
	}
	if !strings.Contains(got.uris[0], "%20") {
		t.Errorf("uri %q is not percent-encoded", got.uris[0])
	}
}

func TestSaveFileReturnsSelectedPath(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out.txt") // need not exist for a save dialog
	server := serve(t, filechooser.Static(mustSelect(t, target)))
	got := connect(t, server.BusAddress).roundtrip("SaveFile", nil)
	if want := []string{mustURI(t, target)}; got.code != filechooser.Success || !reflect.DeepEqual(got.uris, want) {
		t.Errorf("got code=%d uris=%v, want code=0 uris=%v", got.code, got.uris, want)
	}
}

func TestMultiplePathsAreReturnedInOrder(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	server := serve(t, filechooser.Static(mustSelect(t, first, second)))
	got := connect(t, server.BusAddress).roundtrip("OpenFile", nil)
	want := []string{mustURI(t, first), mustURI(t, second)}
	if got.code != filechooser.Success || !reflect.DeepEqual(got.uris, want) {
		t.Errorf("got code=%d uris=%v, want code=0 uris=%v", got.code, got.uris, want)
	}
}

func TestCancelReportsCodeOne(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()))
	got := connect(t, server.BusAddress).roundtrip("OpenFile", nil)
	if got.code != 1 || len(got.uris) != 0 {
		t.Errorf("got code=%d uris=%v, want code=1 and no uris", got.code, got.uris)
	}
}

func TestFailReportsCodeTwo(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Fail()))
	got := connect(t, server.BusAddress).roundtrip("OpenFile", nil)
	if got.code != 2 || len(got.uris) != 0 {
		t.Errorf("got code=%d uris=%v, want code=2 and no uris", got.code, got.uris)
	}
}

func TestHandlerErrorAndPanicReportCodeTwo(t *testing.T) {
	server := serve(t, func(req filechooser.Request) (filechooser.Response, error) {
		if req.Method == "SaveFile" {
			panic("boom")
		}
		return filechooser.Response{}, errors.New("no idea")
	})
	c := connect(t, server.BusAddress)
	for _, method := range []string{"OpenFile", "SaveFile"} {
		if got := c.roundtrip(method, nil); got.code != 2 {
			t.Errorf("%s: code=%d, want 2", method, got.code)
		}
	}
}

// A single long-lived portal must answer many dialogs correctly. This also
// guards the per-request export/unexport cleanup: if retiring a finished
// request broke the connection, later requests would fail.
func TestRepeatedRequestsOnOnePortal(t *testing.T) {
	target := filepath.Join(t.TempDir(), "extension")
	server := serve(t, filechooser.Static(mustSelect(t, target)))
	c := connect(t, server.BusAddress)
	seen := map[dbus.ObjectPath]bool{}
	for i := 0; i < 3; i++ {
		got := c.roundtrip("OpenFile", nil)
		if got.code != 0 || !reflect.DeepEqual(got.uris, []string{mustURI(t, target)}) {
			t.Fatalf("request %d: code=%d uris=%v", i, got.code, got.uris)
		}
		if seen[got.handle] {
			t.Fatalf("handle %s reused", got.handle)
		}
		seen[got.handle] = true
	}
}

func TestHandlerSeesTheRequest(t *testing.T) {
	requests := make(chan filechooser.Request, 1)
	server := serve(t, func(req filechooser.Request) (filechooser.Response, error) {
		requests <- req
		return filechooser.Cancel(), nil
	})
	c := connect(t, server.BusAddress)
	c.roundtrip("SaveFile", map[string]dbus.Variant{"directory": dbus.MakeVariant(true)})
	req := <-requests
	if req.Method != "SaveFile" || req.Title != "Select" || req.ParentWindow != "" {
		t.Errorf("unexpected request %+v", req)
	}
	if req.Sender != c.conn.Names()[0] {
		t.Errorf("Sender = %q, want %q", req.Sender, c.conn.Names()[0])
	}
	if directory, _ := req.Options["directory"].Value().(bool); !directory {
		t.Errorf("Options = %v, want directory=true", req.Options)
	}
}

func TestExtraResultsAreIncluded(t *testing.T) {
	response := mustSelect(t, "/opt/x")
	response.Extra = map[string]dbus.Variant{"writable": dbus.MakeVariant(true)}
	server := serve(t, filechooser.Static(response))
	got := connect(t, server.BusAddress).roundtrip("OpenFile", nil)
	if writable, _ := got.raw["writable"].Value().(bool); !writable {
		t.Errorf("results = %v, want writable=true", got.raw)
	}
}

func TestHandleTokenGivesTheSpecRequestPath(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()))
	c := connect(t, server.BusAddress)
	unique := c.conn.Names()[0] // e.g. ":1.5"
	want := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
		strings.ReplaceAll(strings.TrimPrefix(unique, ":"), ".", "_") + "/tok_1")

	got := c.roundtrip("OpenFile", map[string]dbus.Variant{"handle_token": dbus.MakeVariant("tok_1")})
	if got.handle != want {
		t.Errorf("handle = %s, want %s", got.handle, want)
	}

	// A token that could not be part of an object path is ignored, not fatal.
	got = c.roundtrip("OpenFile", map[string]dbus.Variant{"handle_token": dbus.MakeVariant("../bad token")})
	if !strings.HasPrefix(string(got.handle), "/org/freedesktop/portal/desktop/request/") || strings.Contains(string(got.handle), "bad") {
		t.Errorf("handle for invalid token = %s", got.handle)
	}
}

func TestDuplicateLiveHandleTokenDoesNotCollide(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()), filechooser.WithResponseDelay(time.Second))
	c := connect(t, server.BusAddress)
	options := map[string]dbus.Variant{"handle_token": dbus.MakeVariant("same")}
	var first, second dbus.ObjectPath
	for _, handle := range []*dbus.ObjectPath{&first, &second} {
		if err := c.portal().Call(filechooser.FileChooserInterface+".OpenFile", 0, "", "t", options).Store(handle); err != nil {
			t.Fatal(err)
		}
	}
	if first == second {
		t.Errorf("two live requests share the handle %s", first)
	}
}

func TestRequestObjectIsRetiredAfterResponse(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()), filechooser.WithResponseDelay(300*time.Millisecond))
	c := connect(t, server.BusAddress)

	var handle dbus.ObjectPath
	if err := c.portal().Call(filechooser.FileChooserInterface+".OpenFile", 0, "", "t", map[string]dbus.Variant{}).Store(&handle); err != nil {
		t.Fatal(err)
	}
	request := c.conn.Object(filechooser.BusName, handle)
	if err := request.Call(filechooser.RequestInterface+".Close", 0).Err; err != nil {
		t.Fatalf("Close on a live request: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := request.Call(filechooser.RequestInterface+".Close", 0).Err
		if err != nil {
			break // the object is gone
		}
		if time.Now().After(deadline) {
			t.Fatal("request object still answers 5s after its Response was due")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestVersionProperty(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()), filechooser.WithVersion(7))
	version, err := connect(t, server.BusAddress).portal().GetProperty(filechooser.FileChooserInterface + ".version")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := version.Value().(uint32); !ok || got != 7 {
		t.Errorf("version = %#v, want uint32 7", version.Value())
	}
}

func TestSettings(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()), filechooser.WithColorScheme(1))
	portal := connect(t, server.BusAddress).portal()

	read := func(namespace, key string) uint32 {
		t.Helper()
		var value dbus.Variant
		if err := portal.Call(filechooser.SettingsInterface+".Read", 0, namespace, key).Store(&value); err != nil {
			t.Fatal(err)
		}
		got, ok := value.Value().(uint32)
		if !ok {
			t.Fatalf("Read(%s, %s) = %#v, want a uint32", namespace, key, value.Value())
		}
		return got
	}
	if got := read("org.freedesktop.appearance", "color-scheme"); got != 1 {
		t.Errorf("color-scheme = %d, want 1", got)
	}
	if got := read("org.example", "anything"); got != 0 {
		t.Errorf("unknown key = %d, want 0", got)
	}

	var all map[string]map[string]dbus.Variant
	if err := portal.Call(filechooser.SettingsInterface+".ReadAll", 0, []string{"org.freedesktop.appearance"}).Store(&all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Errorf("ReadAll = %v, want empty", all)
	}
}

func TestIntrospection(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()))
	var xml string
	err := connect(t, server.BusAddress).portal().Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xml)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"org.freedesktop.portal.FileChooser", "OpenFile", "SaveFile",
		"name='parent_window'", "org.freedesktop.portal.Settings", "ReadAll",
		"<property name='version' type='u' access='read'/>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("introspection XML lacks %q", want)
		}
	}
}

func TestSecondPortalOnTheSameBusFails(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()))
	second, err := filechooser.Serve(server.BusAddress, filechooser.Static(filechooser.Cancel()))
	if err == nil {
		second.Close()
		t.Fatal("second portal on one bus: want an error, got none")
	}
	if !strings.Contains(err.Error(), "already has an owner") {
		t.Errorf("error = %v, want it to say the name is taken", err)
	}
}

func TestServerNoticesTheBusGoingAway(t *testing.T) {
	needDBusDaemon(t)
	session, err := filechooser.StartSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	server, err := filechooser.Serve(session.Address, filechooser.Static(filechooser.Cancel()))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	session.Close()
	select {
	case <-server.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed 5s after the bus was stopped")
	}
}

func TestCloseCancelsPendingRequestsAndIsIdempotent(t *testing.T) {
	server := serve(t, filechooser.Static(filechooser.Cancel()), filechooser.WithResponseDelay(time.Hour))
	c := connect(t, server.BusAddress)
	var handle dbus.ObjectPath
	if err := c.portal().Call(filechooser.FileChooserInterface+".OpenFile", 0, "", "t", map[string]dbus.Variant{}).Store(&handle); err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := server.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	select {
	case <-server.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed after Close")
	}
}

func TestEnvPointsAtThePortalBus(t *testing.T) {
	t.Setenv(filechooser.BusAddressEnv, "unix:path=/nonexistent/original")
	server := serve(t, filechooser.Static(filechooser.Cancel()))
	var found []string
	for _, kv := range server.Env() {
		if strings.HasPrefix(kv, filechooser.BusAddressEnv+"=") {
			found = append(found, kv)
		}
	}
	if want := []string{filechooser.BusAddressEnv + "=" + server.BusAddress}; !reflect.DeepEqual(found, want) {
		t.Errorf("Env bus entries = %v, want %v", found, want)
	}
}
