# Convenience targets for local agtk builds. Release builds go through
# .goreleaser.yaml when a release's notes merge (see .github/workflows/auto-release.yml).

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X go.vipengele.org/cli/core/buildinfo.version=$(VERSION)

# The module lives under source/toolkit, so every go invocation is run there.
# -o and -coverprofile paths stay absolute, because a relative one would be
# read against the module directory rather than the directory make ran in.
GO := go -C source/toolkit

# The binary `make build` writes; a caller may point it elsewhere.
BIN ?= $(CURDIR)/bin/agtk

.PHONY: build install test fmt vet check generate logo

build:
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/agtk

install:
	$(GO) install -ldflags "$(LDFLAGS)" ./cmd/agtk

test:
	$(GO) test ./...

fmt:
	gofmt -s -w .

# The generated schema docs land in definitions/, outside the module, so the
# generator finds the repo root by .git rather than by go.mod.
generate:
	$(GO) generate ./...

vet:
	$(GO) vet ./...

check: fmt vet test
	@unformatted=$$(gofmt -s -l .); \
	if [ -n "$$unformatted" ]; then \
	  echo "gofmt -s -l . is not clean:"; echo "$$unformatted"; exit 1; \
	fi

# The white plate is injected ahead of the artwork rather than kept in a second
# SVG, so the mark's paths have one copy and the two cannot drift. Needs
# rsvg-convert (brew install librsvg).
logo:
	sed 's|<title>|<rect width="1024" height="1024" rx="230" fill="#FFFFFF"/><title>|' \
	  assets/agtk-bot-mark.svg | rsvg-convert -w 1024 -h 1024 -o assets/agtk-bot-logo.png
