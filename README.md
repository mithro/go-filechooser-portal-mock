# go-filechooser-portal-mock

A mock [`xdg-desktop-portal`](https://flatpak.github.io/xdg-desktop-portal/)
**FileChooser** D-Bus service for automating native file dialogs in headless/CI
GUI and browser tests, as a single static Go binary.

It is a pure Go implementation of
[filechooser-portal-mock](https://github.com/mithro/filechooser-portal-mock)
(Python). The command line and the stdout handshake are the same, so a harness
written for one can run the other; what changes is that there is no Python,
PyGObject, pydbus or GLib to install.

When a modern application (Chromium, any GTK app) needs to open a file dialog,
it does not draw the dialog itself: it makes a D-Bus call to
`org.freedesktop.portal.Desktop`. In a headless or CI environment there is no
desktop portal to answer, so the application hangs or times out.

`filechooser-portal` **impersonates that portal**. It answers the
`OpenFile`/`SaveFile` call and emits a `Response` signal carrying a path you
choose, so the application proceeds exactly as if a human had picked it, with
no GUI, under `Xvfb`, in CI.

The flagship use case is loading an **unpacked Chrome extension** in an
automated test (`chrome://extensions` → "Load unpacked"), but it works for any
open/save file dialog routed through the portal.

```text
   app under test                 filechooser-portal
  ┌───────────────┐   OpenFile()  ┌───────────────────────┐
  │  Chrome /     │ ────────────► │  org.freedesktop      │
  │  GTK app      │               │  .portal.Desktop      │
  │               │ ◄──────────── │  (FileChooser mock)   │
  └───────────────┘   Response    └───────────────────────┘
        "user picked file:///path/you/configured"
```

## Install

On Debian and Raspberry Pi OS, from the apt repository (amd64, i386, arm64,
armhf and riscv64):

```
sudo install -d -m0755 /etc/apt/keyrings
curl -fsSL https://mith.ro/go-filechooser-portal-mock/go-filechooser-portal-mock.gpg | sudo tee /etc/apt/keyrings/go-filechooser-portal-mock.gpg > /dev/null
echo "deb [signed-by=/etc/apt/keyrings/go-filechooser-portal-mock.gpg] https://mith.ro/go-filechooser-portal-mock/trixie/ ./" \
  | sudo tee /etc/apt/sources.list.d/go-filechooser-portal-mock.list
sudo apt update
sudo apt install filechooser-portal-mock
```

The suites are `trixie`, `forky` and `sid`, plus `raspbian-trixie` and
`raspbian-forky`; use the one matching your system in the `deb` line.

The repository's signing key has the fingerprint
`14C0 2E7F 49F0 E41A 0A3A  949A 24F8 02DE 8D1D 3B78`.

Every push to `main` is a build: it publishes the packages to the apt
repository and creates a
[GitHub Release](https://github.com/mithro/go-filechooser-portal-mock/releases)
tagged `build-<version>`, which also carries a static binary per architecture
(`filechooser-portal-linux-<arch>`) and `SHA256SUMS`. The `vX.Y` tags are made
by hand.

Or with Go:

```bash
go install github.com/mithro/go-filechooser-portal-mock/cmd/filechooser-portal@latest
```

The only runtime dependency is `dbus-daemon` (Debian/Ubuntu: `apt install
dbus`; Fedora: `dnf install dbus-daemon`), and only for `--isolated-bus` /
`ServeIsolated`, which start a private bus. The binary itself needs no cgo and
no shared libraries.

A virtual X server (`Xvfb`) is only needed by the *application under test*. The
portal needs no display.

## Quick start

### Command line (works from any language / test harness)

```bash
# Start a portal on a private bus that answers every file dialog with a path:
filechooser-portal --isolated-bus /abs/path/to/extension
# -> prints:  DBUS_SESSION_BUS_ADDRESS=unix:path=...
#             FILECHOOSER_PORTAL_READY

# Other answers:
filechooser-portal --isolated-bus --cancel   # simulate the user cancelling
filechooser-portal --isolated-bus --error    # simulate a failed request
```

Point your application at the printed bus address
(`DBUS_SESSION_BUS_ADDRESS=...`) and it will receive that path when it opens a
file dialog. The `FILECHOOSER_PORTAL_READY` line lets you wait for readiness
instead of sleeping; `--ready-fd FD` writes `READY` to a file descriptor
instead, if stdout is inconvenient.

The process serves until it gets `SIGINT` or `SIGTERM` (exit status 0), and
exits with status 1 if it loses its bus. A private bus started with
`--isolated-bus` is stopped with it, including when the portal is killed
outright (Linux).

| Option | Meaning |
|--------|---------|
| `PATH ...` | path(s) returned as the selection |
| `--cancel` / `--error` | answer as a cancellation / a failed request instead |
| `--isolated-bus` | start a private `dbus-daemon` and print its address |
| `--bus ADDRESS` | use this bus (default: `$DBUS_SESSION_BUS_ADDRESS`) |
| `--portal-version N` | FileChooser version to advertise (default 4) |
| `--response-delay-ms MS` | delay before the `Response` signal (default 100) |
| `--ready-fd FD` | write `READY` to this descriptor once ready |
| `--log FILE`, `-v`, `-vv`, `-q` | logging (to stderr; never stdout) |

### Go

```go
import filechooser "github.com/mithro/go-filechooser-portal-mock"

answer, err := filechooser.Select("/abs/path/to/extension")
// ...
server, err := filechooser.ServeIsolated(filechooser.Static(answer))
// ...
defer server.Close() // stops the portal and its private bus

cmd := exec.Command("google-chrome", "--ozone-platform=x11")
cmd.Env = server.Env() // DBUS_SESSION_BUS_ADDRESS points at the mock
```

`ServeIsolated` returns once the portal owns its bus name, so there is nothing
to wait for. The portal runs in-process, on goroutines; no subprocess and no
main loop. In a test, `t.Cleanup(func() { server.Close() })` is all the
teardown there is.

Use `Serve(address, ...)` to put the portal on a bus you already have, or
`New` + `Portal.Attach` to put it on a `*dbus.Conn` you already hold.

## Dynamic behaviour

The command is intentionally static. For per-request logic, pass a `Handler`:

```go
handler := func(req filechooser.Request) (filechooser.Response, error) {
    if strings.Contains(strings.ToLower(req.Title), "extension") {
        return filechooser.Select("/abs/path/to/extension")
    }
    return filechooser.Cancel(), nil
}
server, err := filechooser.ServeIsolated(handler)
```

A `Request` carries the method (`OpenFile`/`SaveFile`), the caller's bus name,
the parent window, the title and the raw `options`. A handler that returns an
error, or panics, makes the portal answer with a failure rather than die. See
[`examples/dynamic`](examples/dynamic/main.go).

## What it implements

- `org.freedesktop.portal.FileChooser`: `OpenFile`, `SaveFile`, `version`
- `org.freedesktop.portal.Settings`: `Read`, `ReadAll` (minimal; Chrome probes
  `color-scheme` during portal availability checks)
- `org.freedesktop.portal.Request`: the `Response` signal and `Close`

Response codes follow the portal spec: `0` success, `1` cancelled, `2` ended.

See [`docs/protocol.md`](docs/protocol.md) for how the protocol works and how
this differs from the Python implementation.

## Limitations

- Linux / D-Bus only.
- One configured answer drives all requests of a running command; there is no
  IPC to change the answer of an already-running process. Use the Go API for
  dynamic behaviour.
- Implements the FileChooser portal, not the entire portal surface.

## Development

```bash
git clone https://github.com/mithro/go-filechooser-portal-mock
cd go-filechooser-portal-mock
make test        # go test -race, temp files under ./tmp
make build       # ./filechooser-portal
```

The round-trip tests act as a D-Bus client against the portal on a private bus.
They need `dbus-daemon` and nothing else: no display, no browser.

## License

[Apache-2.0](LICENSE).
