# thin-HA build entry points. CI runs these same targets (docs/cicd.md).
# Needs GNU make and a POSIX shell: Linux, macOS or WSL.

GO       ?= go
PKG      := github.com/stavhadas/thin-ha
# The version comes from an exact v* tag on HEAD; untagged builds are 0.0.0-dev (versioning.md §9).
VERSION  ?= $(shell v=$$(git describe --tags --exact-match --match 'v*' 2>/dev/null) && echo "$${v\#v}" || echo 0.0.0-dev)
COMMIT   ?= $(shell git rev-parse --short=7 HEAD 2>/dev/null || echo unknown)
LDFLAGS  := -s -w -X $(PKG)/internal/version.Version=$(VERSION) -X $(PKG)/internal/version.Commit=$(COMMIT)
GOBUILD  := CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

# Pinned dev tools (DP-2). CI installs the same versions.
GOLANGCI_LINT_VERSION := v2.15.0

NPM      ?= npm
WEB      := web

.PHONY: all build build-arm64 test test-integration lint fmt clean web web-deps web-check web-e2e

all: lint test build

## web-deps: install the pinned frontend dependencies (package-lock.json)
web-deps:
	cd $(WEB) && $(NPM) ci --no-fund --no-audit

## web: build the UI into internal/web/dist, the directory the core embeds
web:
	cd $(WEB) && $(NPM) run build
	touch internal/web/dist/.gitkeep

## web-check: type check, lint, unit tests, generated API types, literal-text rule, bundle budget
web-check: web
	cd $(WEB) && $(NPM) run check && $(NPM) run lint && $(NPM) test
	cd $(WEB) && $(NPM) run gen:api && git diff --exit-code -- src/api/schema.d.ts
	cd $(WEB) && $(NPM) run size

## web-e2e: Playwright and axe against the core binary with the UI embedded
web-e2e: web build
	cd $(WEB) && $(NPM) run e2e

## build: core binary for this machine -> bin/thin-ha
build:
	$(GOBUILD) -o bin/thin-ha ./cmd/thin-ha

## build-arm64: core binary for the Pi -> bin/linux-arm64/thin-ha
build-arm64:
	GOOS=linux GOARCH=arm64 $(GOBUILD) -o bin/linux-arm64/thin-ha ./cmd/thin-ha

## test: unit tests with the race detector and a coverage profile
test:
	$(GO) test -race -coverprofile=coverage.out ./...

## test-integration: the whole core with the broker and simulator (build tag "integration")
test-integration:
	$(GO) test -race -tags integration -count=1 ./internal/testkit/...

## lint: golangci-lint with .golangci.yml
lint:
	golangci-lint run ./...

## fmt: apply gofmt and goimports
fmt:
	golangci-lint fmt

clean:
	rm -rf bin coverage.out
