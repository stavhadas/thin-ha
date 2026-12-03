#!/usr/bin/env bash
# The budgets job (cicd.md §2.1): G-13 manifest, G-14 LOC, DP-3 licences,
# go mod verify and the core binary size. Needs `make build-arm64` first.
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PWD/.tools/bin:$PATH"

LOC_LIMIT=25000
BINARY=bin/linux-arm64/thin-ha
BINARY_LIMIT_MB=40

node tools/ci/deps.mjs

# G-14: core Go code, excluding tests, the test kit, the simulator and the UI.
loc=$(cloc --quiet --csv --include-lang=Go --not-match-f='_test\.go$' --exclude-dir=testkit cmd internal |
  awk -F, '$2 == "Go" { print $5 }')
loc=${loc:-0}
echo "G-14 ${loc}/${LOC_LIMIT} lines of core Go code"
if ((loc > LOC_LIMIT)); then
  echo "FAIL G-14: over budget; going over needs a recorded decision" >&2
  exit 1
fi

scripts/licenses.sh

go mod verify

size=$(stat -c %s "$BINARY")
echo "core binary $((size / 1024 / 1024)) MB ($size bytes), limit ${BINARY_LIMIT_MB} MB"
if ((size > BINARY_LIMIT_MB * 1024 * 1024)); then
  echo "FAIL core binary over ${BINARY_LIMIT_MB} MB" >&2
  exit 1
fi
