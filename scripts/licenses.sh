#!/usr/bin/env bash
# DP-3: licences of everything that ships must be on the allowlist.
# Checks the core binary's Go packages and the UI's npm runtime dependencies.
# (Z2M's GPL-3.0 is allowed as the separately bundled process; it is checked
# with the packaging work, not here.)
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PWD/.tools/bin:$PATH"

GO_ALLOWED=MIT,BSD-2-Clause,BSD-3-Clause,Apache-2.0,ISC,MPL-2.0,Unlicense
NPM_ALLOWED='MIT;BSD-2-Clause;BSD-3-Clause;Apache-2.0;ISC;MPL-2.0;Unlicense'

echo "DP-3 Go (cmd/thin-ha)"
go-licenses check ./cmd/thin-ha --allowed_licenses="$GO_ALLOWED"

echo "DP-3 npm (web runtime dependencies)"
node tools/ci/node_modules/license-checker-rseidelsohn/bin/license-checker-rseidelsohn \
  --start web --production --excludePrivatePackages --onlyAllow "$NPM_ALLOWED" --summary
