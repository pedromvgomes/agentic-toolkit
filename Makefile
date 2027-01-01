# Convenience targets for local agtk builds. Release builds go through
# source/toolkit/.goreleaser.yaml, which holds the release build matrix.

VERSION := $(shell git describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X go.vipengele.org/cli/core/buildinfo.version=$(VERSION)

# Neither module is at the root, so every go invocation is run in one of them:
# GO in agtk's, LIB in the library's. -o and -coverprofile paths stay absolute,
# because a relative one would be read against the module directory rather than
# the directory make ran in.
GO := go -C source/toolkit
LIB := go -C source/agentic-toolkit
MODULE_DIRS := source/toolkit source/agentic-toolkit

# The binary `make build` writes; a caller may point it elsewhere.
BIN ?= $(CURDIR)/bin/agtk

.PHONY: build install test fmt vet check generate logo

# toleo writes the workspace, which git ignores. Without one, agtk builds against
# the released library its go.mod requires, not the one in this tree. Every target
# that builds or tests uses it, except install, which makes its own.
go.work:
	@command -v toleo >/dev/null 2>&1 || { \
	  echo "go.work is missing: install toleo (https://github.com/pedromvgomes/toleo) and run make again" >&2; exit 1; \
	}
	toleo init

build: go.work
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/agtk

# Needs only Go and make. It builds against the library in this tree through a
# workspace in a temporary directory, and neither reads nor writes go.work here.
install:
	@tmp=$$(mktemp -d) || exit 1; \
	trap 'rm -f "$$tmp/go.work" "$$tmp/go.work.sum"; rmdir "$$tmp"' EXIT; \
	trap 'exit 1' HUP INT TERM; \
	export GOWORK="$$tmp/go.work"; \
	go work init $(MODULE_DIRS:%="$(CURDIR)/%") && \
	$(GO) install -ldflags "$(LDFLAGS)" ./cmd/agtk

# -count=1: tests read files outside the module, which Go's test cache does not track.
test: go.work
	$(GO) test -count=1 ./...
	$(LIB) test -count=1 ./...

# gofmt takes the modules, not the root: from the root it also reads, and
# rewrites, Go files inside the Worker's installed npm packages.
fmt:
	gofmt -s -w $(MODULE_DIRS)

# The generated schema docs land in docs/, outside the module, so the
# generator finds the repo root by .git rather than by go.mod.
generate: go.work
	$(GO) generate ./...

vet: go.work
	$(GO) vet ./...
	$(LIB) vet ./...

check: fmt vet test
	@unformatted=$$(gofmt -s -l $(MODULE_DIRS)); \
	if [ -n "$$unformatted" ]; then \
	  echo "gofmt -s -l $(MODULE_DIRS) is not clean:"; echo "$$unformatted"; exit 1; \
	fi

# The white plate is injected ahead of the artwork rather than kept in a second
# SVG, so the mark's paths have one copy and the two cannot drift. Needs
# rsvg-convert (brew install librsvg).
logo:
	sed 's|<title>|<rect width="1024" height="1024" rx="230" fill="#FFFFFF"/><title>|' \
	  assets/agtk-bot-mark.svg | rsvg-convert -w 1024 -h 1024 -o assets/agtk-bot-logo.png
