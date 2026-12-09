# thin-HA build entry points. CI runs these same targets (docs/cicd.md).
# Needs GNU make and a POSIX shell: Linux, macOS or WSL.

GO       ?= go
NPM      ?= npm
PKG      := github.com/stavhadas/thin-ha
WEB      := web
# The version comes from an exact v* tag on HEAD; untagged builds are 0.0.0-dev (versioning.md §9).
VERSION  ?= $(shell v=$$(git describe --tags --exact-match --match 'v*' 2>/dev/null) && echo "$${v\#v}" || echo 0.0.0-dev)
COMMIT   ?= $(shell git rev-parse --short=7 HEAD 2>/dev/null || echo unknown)
LDFLAGS  := -s -w -X $(PKG)/internal/version.Version=$(VERSION) -X $(PKG)/internal/version.Commit=$(COMMIT)
GOBUILD  := CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

# Pinned tools (DP-2) are installed into .tools/bin by `make tools`.
export PATH := $(CURDIR)/.tools/bin:$(PATH)

.PHONY: all tools ci-deps build build-arm64 test test-integration cover-gate lint fmt clean \
        web web-deps web-check web-e2e ct ct-schemas ct-openapi ct-routes ct-breaking ct-links \
        budgets bench-ci bench-load package-dev print-version

all: lint test build

## tools: install the pinned Go and CI tools into .tools/bin
tools:
	scripts/install-tools.sh

## ci-deps: install the pinned Node CI tools (tools/ci)
ci-deps:
	cd tools/ci && $(NPM) ci --no-fund --no-audit

# ---- Go ----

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

## cover-gate: G-15, core packages >= 80 % (after `make test`)
cover-gate:
	scripts/cover-gate.sh coverage.out

## lint: golangci-lint with .golangci.yml
lint:
	golangci-lint run ./...

## fmt: apply gofmt and goimports
fmt:
	golangci-lint fmt

# ---- Web ----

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

# ---- Contracts (contracts.md §6) ----

## ct: CT-1, CT-2, CT-3, CT-5 and CT-7. CT-4 and CT-6 arrive in M1.
ct: ct-schemas ct-openapi ct-routes ct-breaking ct-links

ct-schemas:
	node tools/ci/schemas.mjs

ct-openapi:
	tools/ci/node_modules/.bin/redocly lint --config tools/ci/redocly.yaml api/openapi.yaml

ct-routes:
	$(GO) run ./tools/routes | node tools/ci/routes.mjs

ct-breaking:
	scripts/ct-breaking.sh

ct-links:
	lychee --offline --include-fragments --no-progress \
	  --exclude-path node_modules --exclude-path '^\.tools' --exclude-path '^spikes' \
	  './**/*.md'

# ---- Budgets and benchmarks ----

## budgets: G-13, G-14, DP-3 licences, go mod verify, binary size
budgets: build-arm64
	scripts/budgets.sh

## package-dev: unsigned -dev package for the Pi -> dist/thin-ha_<version>_linux-arm64.tar.gz
package-dev:
	packaging/build-dev.sh

print-version:
	@echo $(VERSION)

## bench-ci: CI proxies for G-01, G-04, G-05, G-06 (real numbers come from the rig) plus the G-19 placeholder
bench-ci: build
	@for b in startup footprint latency-command latency-automation authscan; do bench/$$b || exit 1; done

## bench-load: G-07 write rate (home-50, 20 min) and the G-22 scale smoke (load-150); nightly and before a release
bench-load: build
	@for b in writes scale; do bench/$$b || exit 1; done

clean:
	rm -rf bin dist coverage.out
