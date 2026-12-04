// SPDX-License-Identifier: Apache-2.0

package filechooser_test

import (
	"fmt"
	"os/exec"

	filechooser "github.com/mithro/go-filechooser-portal-mock"
)

// Start a portal on a private bus and run an application against it.
func ExampleServeIsolated() {
	answer, err := filechooser.Select("/abs/path/to/extension")
	if err != nil {
		panic(err)
	}
	server, err := filechooser.ServeIsolated(filechooser.Static(answer))
	if err != nil {
		panic(err)
	}
	defer server.Close()

	app := exec.Command("google-chrome", "--ozone-platform=x11")
	app.Env = server.Env() // DBUS_SESSION_BUS_ADDRESS points at the mock
	// app.Start() ... drive the application; its file dialogs are answered.
}

func ExamplePathToURI() {
	uri, _ := filechooser.PathToURI("/opt/my extension")
	fmt.Println(uri)
	// Output: file:///opt/my%20extension
}
