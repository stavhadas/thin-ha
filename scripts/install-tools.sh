#!/usr/bin/env bash
# Installs the pinned build and CI tools (DP-2) into .tools/bin.
# Go tools are verified by the Go checksum database; downloaded binaries by
# the sha256 recorded here. CI runs this same script (Linux x86_64).
set -euo pipefail

GOLANGCI_LINT_VERSION=v2.15.0
OASDIFF_VERSION=v1.41.0
GO_LICENSES_VERSION=v2.0.1
LYCHEE_VERSION=0.24.2
LYCHEE_SHA256=1f4e0ef7f6554a6ed33dd7ac144fb2e1bbed98598e7af973042fc5cd43951c9a
CLOC_VERSION=2.12
CLOC_SHA256=621592d34f835ef178115a1643f15ebc8e73ec1d47b5484c46376fc15b78f03e

root=$(cd "$(dirname "$0")/.." && pwd)
bin="$root/.tools/bin"
stamps="$root/.tools/stamps"
mkdir -p "$bin" "$stamps"

# installed NAME VERSION: true if this exact version is already installed.
installed() { [[ -f "$stamps/$1" && $(cat "$stamps/$1") == "$2" ]]; }
mark() { echo "$2" >"$stamps/$1"; echo "installed $1 $2"; }

go_tool() { # name module version
  installed "$1" "$3" && return
  GOBIN="$bin" go install "$2@$3"
  mark "$1" "$3"
}

download() { # url sha256 dest
  curl -fsSL --retry 3 -o "$3" "$1"
  echo "$2  $3" | sha256sum -c --quiet -
}

go_tool golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint "$GOLANGCI_LINT_VERSION"
go_tool oasdiff github.com/oasdiff/oasdiff "$OASDIFF_VERSION"
go_tool go-licenses github.com/google/go-licenses/v2 "$GO_LICENSES_VERSION"

if ! installed lychee "$LYCHEE_VERSION"; then
  tmp=$(mktemp -d)
  download "https://github.com/lycheeverse/lychee/releases/download/lychee-v$LYCHEE_VERSION/lychee-x86_64-unknown-linux-gnu.tar.gz" \
    "$LYCHEE_SHA256" "$tmp/lychee.tar.gz"
  tar -xzf "$tmp/lychee.tar.gz" -C "$tmp"
  install -m 0755 "$(find "$tmp" -type f -name lychee | head -1)" "$bin/lychee"
  rm -rf "$tmp"
  mark lychee "$LYCHEE_VERSION"
fi

if ! installed cloc "$CLOC_VERSION"; then
  download "https://github.com/AlDanial/cloc/releases/download/v$CLOC_VERSION/cloc-$CLOC_VERSION.pl" \
    "$CLOC_SHA256" "$bin/cloc"
  chmod 0755 "$bin/cloc"
  mark cloc "$CLOC_VERSION"
fi
