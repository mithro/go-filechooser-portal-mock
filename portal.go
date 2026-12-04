// SPDX-License-Identifier: Apache-2.0

// Package filechooser is a mock xdg-desktop-portal FileChooser D-Bus service
// for automating native file dialogs in headless/CI GUI and browser tests.
//
// It impersonates org.freedesktop.portal.Desktop: when an application
// (Chromium, any GTK app) asks the portal for a file dialog, the mock answers
// with a Response you configured instead of showing anything.
//
// The quickest way in is [ServeIsolated], which starts a private bus and a
// portal on it:
//
//	answer, _ := filechooser.Select("/abs/path/to/extension")
//	srv, err := filechooser.ServeIsolated(filechooser.Static(answer))
//	if err != nil { ... }
//	defer srv.Close()
//	cmd.Env = srv.Env() // DBUS_SESSION_BUS_ADDRESS points at the mock
package filechooser

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	// BusName is the well-known bus name of the real xdg-desktop-portal
	// service that this package mocks.
	BusName = "org.freedesktop.portal.Desktop"
	// ObjectPath is the object path of the portal "Desktop" object.
	ObjectPath dbus.ObjectPath = "/org/freedesktop/portal/desktop"

	// FileChooserInterface, SettingsInterface and RequestInterface are the
	// D-Bus interfaces the mock serves.
	FileChooserInterface = "org.freedesktop.portal.FileChooser"
	SettingsInterface    = "org.freedesktop.portal.Settings"
	RequestInterface     = "org.freedesktop.portal.Request"

	// DefaultVersion is the FileChooser interface version advertised by
	// default.
	DefaultVersion uint32 = 4
	// DefaultResponseDelay is the default pause between receiving a request
	// and emitting its Response signal. It gives the client time to subscribe
	// to the signal on the returned request handle; it is load-bearing, not a
	// hack -- see docs/protocol.md.
	DefaultResponseDelay = 100 * time.Millisecond
)

const introspectableInterface = "org.freedesktop.DBus.Introspectable"

const standardInterfacesXML = `
  <interface name='org.freedesktop.DBus.Introspectable'>
    <method name='Introspect'>
      <arg type='s' name='xml_data' direction='out'/>
    </method>
  </interface>
  <interface name='org.freedesktop.DBus.Peer'>
    <method name='Ping'/>
    <method name='GetMachineId'>
      <arg type='s' name='machine_uuid' direction='out'/>
    </method>
  </interface>`

const portalXML = introspect.IntrospectDeclarationString + `
<node>
  <interface name='org.freedesktop.portal.FileChooser'>
    <method name='OpenFile'>
      <arg type='s' name='parent_window' direction='in'/>
      <arg type='s' name='title' direction='in'/>
      <arg type='a{sv}' name='options' direction='in'/>
      <arg type='o' name='handle' direction='out'/>
    </method>
    <method name='SaveFile'>
      <arg type='s' name='parent_window' direction='in'/>
      <arg type='s' name='title' direction='in'/>
      <arg type='a{sv}' name='options' direction='in'/>
      <arg type='o' name='handle' direction='out'/>
    </method>
    <property name='version' type='u' access='read'/>
  </interface>
  <interface name='org.freedesktop.portal.Settings'>
    <method name='Read'>
      <arg type='s' name='namespace' direction='in'/>
      <arg type='s' name='key' direction='in'/>
      <arg type='v' name='value' direction='out'/>
    </method>
    <method name='ReadAll'>
      <arg type='as' name='namespaces' direction='in'/>
      <arg type='a{sa{sv}}' name='value' direction='out'/>
    </method>
  </interface>
  <interface name='org.freedesktop.DBus.Properties'>
    <method name='Get'>
      <arg type='s' name='interface_name' direction='in'/>
      <arg type='s' name='property_name' direction='in'/>
      <arg type='v' name='value' direction='out'/>
    </method>
    <method name='GetAll'>
      <arg type='s' name='interface_name' direction='in'/>
      <arg type='a{sv}' name='properties' direction='out'/>
    </method>
    <method name='Set'>
      <arg type='s' name='interface_name' direction='in'/>
      <arg type='s' name='property_name' direction='in'/>
      <arg type='v' name='value' direction='in'/>
    </method>
    <signal name='PropertiesChanged'>
      <arg type='s' name='interface_name'/>
      <arg type='a{sv}' name='changed_properties'/>
      <arg type='as' name='invalidated_properties'/>
    </signal>
  </interface>` + standardInterfacesXML + `
</node>
`

const requestXML = introspect.IntrospectDeclarationString + `
<node>
  <interface name='org.freedesktop.portal.Request'>
    <method name='Close'/>
    <signal name='Response'>
      <arg type='u' name='response'/>
      <arg type='a{sv}' name='results'/>
    </signal>
  </interface>` + standardInterfacesXML + `
</node>
`

// Request describes one OpenFile or SaveFile call made to the portal.
type Request struct {
	// Method is "OpenFile" or "SaveFile".
	Method string
	// Sender is the unique bus name of the calling application.
	Sender string
	// ParentWindow, Title and Options are the method's arguments. Options may
	// contain handle_token, multiple, directory, accept_label, filters, ...
	ParentWindow string
	Title        string
	Options      map[string]dbus.Variant
}

// A Handler decides the answer to one request. Returning an error (or
// panicking) makes the portal answer with [Fail].
//
// Handlers are called concurrently, one goroutine per request.
type Handler func(Request) (Response, error)

// Static returns a Handler that gives every request the same answer.
func Static(response Response) Handler {
	return func(Request) (Response, error) { return response, nil }
}

// An Option configures a [Portal].
type Option func(*Portal)

// WithVersion sets the FileChooser interface version to advertise.
func WithVersion(version uint32) Option {
	return func(p *Portal) { p.version = version }
}

// WithResponseDelay sets the pause before the Response signal is emitted.
func WithResponseDelay(delay time.Duration) Option {
	return func(p *Portal) { p.delay = delay }
}

// WithColorScheme sets the value Settings.Read reports for
// org.freedesktop.appearance color-scheme (0 no preference, 1 dark, 2 light).
func WithColorScheme(scheme uint32) Option {
	return func(p *Portal) { p.colorScheme = scheme }
}

// WithLogger sets where the portal logs. The default discards everything.
func WithLogger(logger *slog.Logger) Option {
	return func(p *Portal) {
		if logger != nil {
			p.log = logger
		}
	}
}

// Portal is the mock portal: the FileChooser interface plus a minimal
// Settings interface. Create one with [New] and put it on a bus with
// [Portal.Attach], or use [Serve] / [ServeIsolated] to do both.
type Portal struct {
	handler     Handler
	version     uint32
	delay       time.Duration
	colorScheme uint32
	log         *slog.Logger

	mu      sync.Mutex
	conn    *dbus.Conn
	count   uint64
	pending map[dbus.ObjectPath]*time.Timer // requests whose Response has not fired
}

// New returns a portal that asks handler for the answer to every request.
func New(handler Handler, opts ...Option) *Portal {
	p := &Portal{
		handler: handler,
		version: DefaultVersion,
		delay:   DefaultResponseDelay,
		log:     slog.New(slog.DiscardHandler),
		pending: make(map[dbus.ObjectPath]*time.Timer),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Attach exports the portal on conn and claims [BusName]. It returns once the
// name is owned, so a caller may treat a nil error as "ready".
//
// It fails rather than queueing if the name already has an owner: a mock that
// is silently not answering is worse than an error.
func (p *Portal) Attach(conn *dbus.Conn) error {
	if p.handler == nil {
		return errors.New("filechooser: portal has no handler")
	}
	p.mu.Lock()
	if p.conn != nil {
		p.mu.Unlock()
		return errors.New("filechooser: portal is already attached to a bus")
	}
	p.conn = conn
	p.mu.Unlock()

	// Export everything before claiming the name, so that no client can find
	// the name and then miss the objects behind it.
	if err := conn.Export(fileChooser{p}, ObjectPath, FileChooserInterface); err != nil {
		return fmt.Errorf("filechooser: exporting FileChooser: %w", err)
	}
	if err := conn.Export(settings{p}, ObjectPath, SettingsInterface); err != nil {
		return fmt.Errorf("filechooser: exporting Settings: %w", err)
	}
	props := prop.Map{FileChooserInterface: {
		"version": {Value: p.version, Writable: false, Emit: prop.EmitFalse},
	}}
	if _, err := prop.Export(conn, ObjectPath, props); err != nil {
		return fmt.Errorf("filechooser: exporting properties: %w", err)
	}
	if err := conn.Export(introspect.Introspectable(portalXML), ObjectPath, introspectableInterface); err != nil {
		return fmt.Errorf("filechooser: exporting introspection: %w", err)
	}

	reply, err := conn.RequestName(BusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fmt.Errorf("filechooser: requesting %s: %w", BusName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("filechooser: %s already has an owner on this bus "+
			"(is a real xdg-desktop-portal running? use an isolated bus)", BusName)
	}
	p.log.Info("portal ready", "name", BusName, "path", ObjectPath)
	return nil
}

// Detach cancels every request whose Response has not fired yet and stops
// answering new ones. It does not close the connection.
func (p *Portal) Detach() {
	p.mu.Lock()
	conn := p.conn
	p.conn = nil
	var cancelled []dbus.ObjectPath
	for handle, timer := range p.pending {
		if timer.Stop() {
			cancelled = append(cancelled, handle)
		}
		delete(p.pending, handle)
	}
	p.mu.Unlock()
	if conn == nil {
		return
	}
	for _, handle := range cancelled {
		unexportRequest(conn, handle)
	}
}

// fileChooser is the receiver exported as org.freedesktop.portal.FileChooser.
// A separate type keeps Portal's own exported methods off the bus.
type fileChooser struct{ p *Portal }

func (f fileChooser) OpenFile(sender dbus.Sender, parentWindow, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.p.dispatch("OpenFile", sender, parentWindow, title, options)
}

func (f fileChooser) SaveFile(sender dbus.Sender, parentWindow, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.p.dispatch("SaveFile", sender, parentWindow, title, options)
}

// settings is the receiver exported as org.freedesktop.portal.Settings.
type settings struct{ p *Portal }

// Read returns a Settings value. Only org.freedesktop.appearance color-scheme
// is meaningful; any other key returns uint32 0. A real portal raises NotFound
// for unknown keys, but returning 0 is enough for the probes applications make
// during portal-availability checks.
func (s settings) Read(namespace, key string) (dbus.Variant, *dbus.Error) {
	s.p.log.Debug("Settings.Read", "namespace", namespace, "key", key)
	if namespace == "org.freedesktop.appearance" && key == "color-scheme" {
		return dbus.MakeVariant(s.p.colorScheme), nil
	}
	return dbus.MakeVariant(uint32(0)), nil
}

func (s settings) ReadAll(namespaces []string) (map[string]map[string]dbus.Variant, *dbus.Error) {
	s.p.log.Debug("Settings.ReadAll", "namespaces", namespaces)
	return map[string]map[string]dbus.Variant{}, nil
}

// request is the receiver exported as org.freedesktop.portal.Request on each
// request handle.
type request struct {
	p      *Portal
	handle dbus.ObjectPath
}

// Close is the client asking to cancel; there is nothing to clean up in the
// mock, and the configured Response is still emitted.
func (r request) Close() *dbus.Error {
	r.p.log.Debug("Request.Close", "handle", r.handle)
	return nil
}

func (p *Portal) dispatch(method string, sender dbus.Sender, parentWindow, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	response := p.answer(Request{
		Method:       method,
		Sender:       string(sender),
		ParentWindow: parentWindow,
		Title:        title,
		Options:      options,
	})

	p.mu.Lock()
	defer p.mu.Unlock()
	conn := p.conn
	if conn == nil {
		return "", dbus.MakeFailedError(errors.New("portal is shutting down"))
	}
	handle := p.newHandleLocked(sender, options)
	p.log.Info(method, "parent", parentWindow, "title", title, "handle", handle)

	if err := conn.Export(request{p, handle}, handle, RequestInterface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	if err := conn.Export(introspect.Introspectable(requestXML), handle, introspectableInterface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.pending[handle] = time.AfterFunc(p.delay, func() { p.respond(conn, handle, response) })
	return handle, nil
}

// answer runs the handler, turning an error or a panic into a failed response
// so that one bad request cannot take the whole portal down.
func (p *Portal) answer(req Request) (response Response) {
	defer func() {
		if r := recover(); r != nil {
			p.log.Error("handler panicked; responding with error", "method", req.Method, "panic", r)
			response = Fail()
		}
	}()
	response, err := p.handler(req)
	if err != nil {
		p.log.Error("handler failed; responding with error", "method", req.Method, "err", err)
		return Fail()
	}
	return response
}

var handleTokenRE = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// newHandleLocked picks the object path for a new request.
//
// A client that passes a handle_token expects the request to live at
// .../request/SENDER/TOKEN (SENDER being its unique name without the leading
// ":" and with "." replaced by "_") and may already be subscribed there, so
// that path is used when it can be. Otherwise the mock makes up its own.
func (p *Portal) newHandleLocked(sender dbus.Sender, options map[string]dbus.Variant) dbus.ObjectPath {
	if token, ok := options["handle_token"].Value().(string); ok && sender != "" && handleTokenRE.MatchString(token) {
		name := strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
		handle := ObjectPath + "/request/" + dbus.ObjectPath(name) + "/" + dbus.ObjectPath(token)
		if _, busy := p.pending[handle]; !busy && handle.IsValid() {
			return handle
		}
	}
	p.count++
	return dbus.ObjectPath(fmt.Sprintf("%s/request/%d_%d", ObjectPath, os.Getpid(), p.count))
}

// respond emits the Response signal for one request and retires its object,
// so a long-running portal does not accumulate an export per dialog served.
func (p *Portal) respond(conn *dbus.Conn, handle dbus.ObjectPath, response Response) {
	uris := response.URIs
	if uris == nil {
		uris = []string{} // a nil slice must still marshal as an empty "as"
	}
	results := map[string]dbus.Variant{"uris": dbus.MakeVariant(uris)}
	for key, value := range response.Extra {
		results[key] = value
	}
	if err := conn.Emit(handle, RequestInterface+".Response", response.Code, results); err != nil {
		p.log.Error("failed to emit Response", "handle", handle, "err", err)
	} else {
		p.log.Info("Response", "handle", handle, "code", response.Code, "uris", uris)
	}
	unexportRequest(conn, handle)

	p.mu.Lock()
	delete(p.pending, handle)
	p.mu.Unlock()
}

func unexportRequest(conn *dbus.Conn, handle dbus.ObjectPath) {
	// Errors are impossible here: the path was valid when it was exported.
	_ = conn.Export(nil, handle, RequestInterface)
	_ = conn.Export(nil, handle, introspectableInterface)
}
