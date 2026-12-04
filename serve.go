// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// BusAddressEnv is the environment variable applications read to find the
// session bus.
const BusAddressEnv = "DBUS_SESSION_BUS_ADDRESS"

// Server is a running mock portal started by [Serve] or [ServeIsolated].
type Server struct {
	// BusAddress is the address of the bus the portal is on. Applications
	// under test must use the same one.
	BusAddress string

	portal  *Portal
	conn    *dbus.Conn
	session *Session // nil unless this server owns a private bus
	once    sync.Once
}

// Serve connects to the bus at busAddress and serves a portal on it. It
// returns once the portal owns its bus name and is ready to answer.
//
// Unlike the Python implementation this runs in-process: godbus reads the bus
// from its own goroutine, so no subprocess or main loop is needed.
func Serve(busAddress string, handler Handler, opts ...Option) (*Server, error) {
	if busAddress == "" {
		return nil, errors.New("filechooser: no bus address; use ServeIsolated to start a private bus")
	}
	conn, err := dbus.Connect(busAddress)
	if err != nil {
		return nil, fmt.Errorf("filechooser: connecting to %s: %w", busAddress, err)
	}
	portal := New(handler, opts...)
	if err := portal.Attach(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return &Server{BusAddress: busAddress, portal: portal, conn: conn}, nil
}

// ServeIsolated starts a private bus and serves a portal on it. Closing the
// server tears the bus down too.
func ServeIsolated(handler Handler, opts ...Option) (*Server, error) {
	session, err := StartSession()
	if err != nil {
		return nil, err
	}
	server, err := Serve(session.Address, handler, opts...)
	if err != nil {
		session.Close()
		return nil, err
	}
	server.session = session
	return server, nil
}

// Env returns a copy of the process environment that points applications at
// this portal's bus, ready to assign to exec.Cmd.Env.
func (s *Server) Env() []string {
	prefix := BusAddressEnv + "="
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, prefix) {
			env = append(env, kv)
		}
	}
	return append(env, prefix+s.BusAddress)
}

// Done is closed when the portal's bus connection is gone, whether because
// Close was called or because the bus went away underneath it.
func (s *Server) Done() <-chan struct{} { return s.conn.Context().Done() }

// Close stops the portal, and its private bus if it owns one. It is safe to
// call more than once.
func (s *Server) Close() error {
	var err error
	s.once.Do(func() {
		s.portal.Detach()
		err = s.conn.Close()
		if s.session != nil {
			s.session.Close()
		}
	})
	return err
}
