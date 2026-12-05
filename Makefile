# filechooser-portal developer tasks.
#
# Tests keep their temporary files under ./_tmp, never the RAM-backed /tmp.
# The leading _ makes go ignore it, so ./... never picks up another go
# process's temporary packages there.

GO ?= go
export TMPDIR := $(CURDIR)/_tmp
export GOTMPDIR := $(CURDIR)/_tmp

.PHONY: test test-packaging vet fmt-check build

test: | _tmp
	$(GO) test -race -count=1 -timeout 120s ./...

# The release job's asset naming (see packaging/release-assets.sh).
test-packaging: | _tmp
	sh packaging/release-assets-test.sh
	sh packaging/release-assets-test-test.sh

vet:
	$(GO) vet ./...

fmt-check:
	test -z "$$(gofmt -l .)"

build: | _tmp
	$(GO) build -o filechooser-portal ./cmd/filechooser-portal

_tmp:
	mkdir -p _tmp
