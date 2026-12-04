# The FileChooser portal protocol, and this implementation of it

This document explains how the `org.freedesktop.portal.Desktop` **FileChooser**
flow works, how `filechooser-portal` impersonates it, and where the Go
implementation deliberately differs from the Python
[filechooser-portal-mock](https://github.com/mithro/filechooser-portal-mock) it
was ported from.

## What the portal is

Sandboxed and Wayland-aware applications do not draw their own file dialogs.
Instead they call the desktop **portal** over D-Bus, and a separate, trusted
process (`xdg-desktop-portal` plus a backend) shows the dialog and returns the
result. Chromium uses this for the file chooser, including the directory picker
behind **chrome://extensions → "Load unpacked"**.

In a headless or CI environment there is no portal backend, so the call hangs or
times out. This tool provides a portal that answers with a path you configured.

## The request/response pattern

The FileChooser methods do **not** return the chosen file directly. They follow
the portal's asynchronous request pattern:

1. The application calls
   `FileChooser.OpenFile(s parent_window, s title, a{sv} options)`
   (or `SaveFile`). The `options` dict may contain `handle_token`, `multiple`,
   `directory`, `accept_label`, `filters`, and so on.
2. The method **returns an object path**: a *Request* handle.
3. The portal performs the interaction, then emits
   `org.freedesktop.portal.Request.Response(u response, a{sv} results)`
   on that request object. For a successful file selection,
   `results["uris"]` is an array of `file://` URIs.
4. `response` is `0` (success), `1` (user cancelled), or `2` (ended some other
   way).

```text
 app                              portal (this mock)
  │  OpenFile(parent, title, opts)        │
  │ ─────────────────────────────────────►│  export Request object at <handle>
  │  ◄─────────────────────────────────── │  return <handle>
  │  (subscribe to Response on <handle>)  │
  │                                       │  (after a short delay)
  │  ◄─────────  Response(0, {uris:[…]}) ─│  emit signal, retire the object
```

### The subscription race: `handle_token` and the response delay

There is an inherent race: the client must be subscribed to the `Response`
signal before the portal emits it. The protocol's own answer is that the client
passes a `handle_token` in `options` and *predicts* the request path,

    /org/freedesktop/portal/desktop/request/SENDER/TOKEN

where `SENDER` is the client's unique bus name with the leading `:` removed and
`.` replaced by `_`, and subscribes there *before* making the call.

This implementation supports both kinds of client:

- If the request carries a usable `handle_token`, the Request object is created
  at exactly that predicted path, as a real portal would. Chrome does this: a
  request from Chrome 156 arrives with a token and is answered on
  `.../request/1_3/<TOKEN>`.
- Otherwise (no token, a token that is not `[A-Za-z0-9_]+`, or a token that
  collides with a request still in flight) it makes up a handle of its own,
  `.../request/<pid>_<n>`.

Either way it then waits **`response delay`** (default 100 ms) before emitting
`Response`. For a client that did not pre-subscribe, that pause is the only
thing giving it time to subscribe to the handle it was handed back, so the delay
is **load-bearing, not a hack**. It is kept for token-bearing requests too: it
costs little, and a mock that answers a "dialog" in zero time is less like the
real thing than one that takes a moment.

Once the signal has been emitted the Request object is unexported, so a
long-running portal does not accumulate one object per dialog it has served.

## Interfaces this mock serves

| Interface | Members | Notes |
|-----------|---------|-------|
| `org.freedesktop.portal.FileChooser` | `OpenFile`, `SaveFile`, `version` (property) | The core dialog methods. |
| `org.freedesktop.portal.Settings` | `Read`, `ReadAll` | Minimal. Chrome reads `org.freedesktop.appearance` `color-scheme` (and `accent-color`) at startup; without an answer the probe can stall. Unknown keys read as `uint32 0`. |
| `org.freedesktop.portal.Request` | `Close`, `Response` (signal) | One object per request; carries the result. `Close` is accepted and ignored. |
| `org.freedesktop.DBus.Properties`, `.Introspectable`, `.Peer` | | The standard ones, on the portal object. |

## Differences from the Python implementation

The wire behaviour was ported faithfully; a client written against the Python
portal gets the same handles-then-signal flow, the same response codes and
byte-identical `file://` URIs (the percent-encoding matches
`pathlib.Path.as_uri`). The differences are in how it runs.

**No GLib, no main loop, no subprocess.** The Python version's central finding
was that dbus-python fails to deliver method replies from a GLib main loop in
subprocess contexts, which is why it uses pydbus and why even its Python API
launches the portal as a separate process. None of that applies to
[godbus](https://github.com/godbus/dbus): it speaks the D-Bus wire protocol
itself, reads the socket from its own goroutine and runs each method call on a
new one. So the Go API serves in-process (`Serve`, `ServeIsolated`), and the
whole thing builds with `CGO_ENABLED=0` into a static binary.

**Readiness is the `RequestName` reply.** pydbus acquires the bus name
asynchronously, so the Python version polls `NameHasOwner` and signals readiness
when it turns true. Here every object is exported first, the name is requested
synchronously, and the functions return (and the command prints its sentinel)
only after the bus has confirmed ownership.

**A taken name is an error.** The name is requested with `DO_NOT_QUEUE`. If
`org.freedesktop.portal.Desktop` already has an owner (you pointed the mock at
a real session bus), it fails at once with a message saying so, instead of
queueing behind the real portal and never becoming ready.

**`handle_token` is honoured**, as described above. The Python version lists
this as a possible enhancement and always generates its own handle.

**The private bus cannot outlive the portal.** With `--isolated-bus` /
`ServeIsolated`, the `dbus-daemon` child is started with a parent-death signal
(Linux), so it is stopped even if the portal is `SIGKILL`ed and never gets to
clean up. In the other direction, the command exits with status 1 if its bus
goes away rather than sitting there serving nobody.

**The private bus socket lives in `$XDG_RUNTIME_DIR`.** `dbus-daemon`'s stock
session configuration listens in `/tmp`. When a runtime directory exists (and
its path is short enough to hold a socket, which is limited to 107 bytes) the
private bus is told to listen there instead; otherwise the daemon's default
applies.

**The ready fd is close-on-exec.** Python's `subprocess` closes inherited file
descriptors in children by default; Go's `os/exec` does not. Left alone, the
descriptor given to `--ready-fd` would be inherited by the private
`dbus-daemon`, and a harness waiting for EOF on its end of the pipe would wait
for as long as the bus lived. The command marks it close-on-exec first.

**Hooks are a function, not a subclass.** Python's `on_open_file` /
`on_save_file` overrides and its "answer may be a callable" become a single
`Handler func(Request) (Response, error)`. An error or a panic in a handler
becomes a code-2 response, as an exception does in Python.

## References

- xdg-desktop-portal FileChooser:
  <https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.FileChooser.html>
- The Request pattern:
  <https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.Request.html>
