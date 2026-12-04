// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPathToURIIsAbsoluteAndEncoded(t *testing.T) {
	cases := map[string]string{
		"/opt/ext-a":         "file:///opt/ext-a",
		"/tmp/a directory":   "file:///tmp/a%20directory",
		"/a/b_c.d-e~f":       "file:///a/b_c.d-e~f",
		"/a/#frag?query":     "file:///a/%23frag%3Fquery",
		"/a/50%":             "file:///a/50%25",
		"/a/café":            "file:///a/caf%C3%A9",
		"/a/x:y@z&w=v+u,t;s": "file:///a/x%3Ay%40z%26w%3Dv%2Bu%2Ct%3Bs",
		"/a/../b/./c":        "file:///b/c",
	}
	for path, want := range cases {
		got, err := PathToURI(path)
		if err != nil {
			t.Fatalf("PathToURI(%q): %v", path, err)
		}
		if got != want {
			t.Errorf("PathToURI(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestPathToURIResolvesRelativePaths(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := PathToURI("some-relative-name")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := PathToURI(filepath.Join(cwd, "some-relative-name"))
	if got != want || !strings.HasPrefix(got, "file:///") {
		t.Errorf("PathToURI(relative) = %q, want %q", got, want)
	}
}

func TestSelectBuildsSuccessWithURIs(t *testing.T) {
	response, err := Select("/opt/ext-a", "/opt/ext-b")
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != Success || !response.Succeeded() {
		t.Errorf("code = %d, want Success", response.Code)
	}
	want := []string{"file:///opt/ext-a", "file:///opt/ext-b"}
	if !reflect.DeepEqual(response.URIs, want) {
		t.Errorf("URIs = %v, want %v", response.URIs, want)
	}
}

func TestSelectURIsPassthrough(t *testing.T) {
	response, err := SelectURIs("file:///already/a/uri")
	if err != nil {
		t.Fatal(err)
	}
	if !response.Succeeded() || !reflect.DeepEqual(response.URIs, []string{"file:///already/a/uri"}) {
		t.Errorf("unexpected response %+v", response)
	}
}

func TestSelectRequiresAtLeastOnePath(t *testing.T) {
	if _, err := Select(); err == nil {
		t.Error("Select() with no paths: want error")
	}
	if _, err := SelectURIs(); err == nil {
		t.Error("SelectURIs() with no URIs: want error")
	}
}

func TestCancelAndFail(t *testing.T) {
	if c := Cancel(); c.Code != Cancelled || len(c.URIs) != 0 || c.Succeeded() {
		t.Errorf("Cancel() = %+v", c)
	}
	if f := Fail(); f.Code != Ended || f.Succeeded() {
		t.Errorf("Fail() = %+v", f)
	}
}
