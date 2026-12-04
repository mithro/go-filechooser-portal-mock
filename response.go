// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Portal response codes, as defined for the org.freedesktop.portal.Request
// "Response" signal.
const (
	Success   uint32 = 0
	Cancelled uint32 = 1
	Ended     uint32 = 2 // the request ended some other way; treated as a failure
)

// Response is what the portal hands back to an application that opened a file
// dialog: a response code plus the selected URIs.
//
// Prefer the constructors over building values directly:
//
//	filechooser.Select("/path/to/extension") // success, one path
//	filechooser.Select(pathA, pathB)         // success, multiple paths
//	filechooser.Cancel()                     // user cancelled
//	filechooser.Fail()                       // request failed
type Response struct {
	Code uint32
	URIs []string
	// Extra holds additional keys for the Response signal's results dict
	// (for example "choices" or "current_filter"). A key named "uris"
	// replaces URIs.
	Extra map[string]dbus.Variant
}

// Succeeded reports whether the response carries a selection.
func (r Response) Succeeded() bool { return r.Code == Success }

// Select returns a success response selecting one or more filesystem paths.
// Relative paths are resolved against the current working directory.
func Select(paths ...string) (Response, error) {
	if len(paths) == 0 {
		return Response{}, errors.New("filechooser: Select requires at least one path")
	}
	uris := make([]string, 0, len(paths))
	for _, path := range paths {
		uri, err := PathToURI(path)
		if err != nil {
			return Response{}, err
		}
		uris = append(uris, uri)
	}
	return Response{Code: Success, URIs: uris}, nil
}

// SelectURIs returns a success response selecting one or more pre-formed URIs.
func SelectURIs(uris ...string) (Response, error) {
	if len(uris) == 0 {
		return Response{}, errors.New("filechooser: SelectURIs requires at least one URI")
	}
	return Response{Code: Success, URIs: append([]string(nil), uris...)}, nil
}

// Cancel returns a response indicating the user cancelled the dialog.
func Cancel() Response { return Response{Code: Cancelled} }

// Fail returns a response indicating the request failed.
func Fail() Response { return Response{Code: Ended} }

// PathToURI returns an absolute, percent-encoded file:// URI for path.
//
// Relative paths are resolved against the current working directory, matching
// what a real file chooser returns. Every byte outside the RFC 3986 unreserved
// set (and "/") is percent-encoded, which is the same encoding Python's
// pathlib.Path.as_uri produces.
func PathToURI(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("filechooser: resolving %q: %w", path, err)
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString("file://")
	for i := 0; i < len(abs); i++ {
		c := abs[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '_', c == '.', c == '-', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String(), nil
}
