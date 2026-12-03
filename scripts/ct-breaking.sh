#!/usr/bin/env bash
# CT-5: no breaking change against the last release tag (contracts.md §6).
# - OpenAPI: oasdiff breaking, failing on ERR-level changes.
# - JSON Schemas: every valid example of the last release must still validate.
# Skips with a notice when there is no v* tag yet.
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PWD/.tools/bin:$PATH"

if ! tag=$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null); then
  echo "::notice::CT-5 skipped: no release tag yet"
  exit 0
fi

old=$(mktemp -d)
trap 'rm -rf "$old"' EXIT
git archive "$tag" api schemas | tar -x -C "$old"

echo "CT-5 against $tag"
oasdiff breaking "$old/api/openapi.yaml" api/openapi.yaml --fail-on ERR
CT_VALID_ONLY=1 node tools/ci/schemas.mjs schemas "$old/schemas/examples"
