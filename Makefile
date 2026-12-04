# filechooser-portal developer tasks.
#
# Tests keep their temporary files under ./tmp, never the RAM-backed /tmp.

GO ?= go
export TMPDIR := $(CURDIR)/tmp
export GOTMPDIR := $(CURDIR)/tmp

.PHONY: test vet fmt-check build

test: | tmp
	$(GO) test -race -count=1 -timeout 120s ./...

vet:
	$(GO) vet ./...

fmt-check:
	test -z "$$(gofmt -l .)"

build: | tmp
	$(GO) build -o filechooser-portal ./cmd/filechooser-portal

tmp:
	mkdir -p tmp
