#!/usr/bin/env bash
# G-15 / TS-3: statement coverage of the core packages is at least 80 %.
# Reads a Go cover profile (default coverage.out, from `make test`).
# Packages without statements yet (doc.go only) do not count.
set -euo pipefail

profile=${1:-coverage.out}
min=${COVER_MIN:-80}
core='^github[.]com/stavhadas/thin-ha/internal/(automation|scheduler|adapter|store|history|state|registry|service|auth|backup|update)/'

awk -v core="$core" -v min="$min" '
  NR == 1 { next } # mode line
  {
    file = substr($1, 1, index($1, ":") - 1)
    if (file !~ core) next
    key = $1                        # a block can appear once per test binary
    stmts[key] = $2
    if ($3 > 0) hit[key] = 1
  }
  END {
    for (k in stmts) { total += stmts[k]; if (k in hit) covered += stmts[k] }
    if (total == 0) {
      print "G-15 coverage: no core statements yet (pass)"
      exit 0
    }
    pct = 100 * covered / total
    printf "G-15 coverage: %.1f%% of %d core statements (minimum %d%%)\n", pct, total, min
    exit (pct + 0.0001 < min) ? 1 : 0
  }
' "$profile"
