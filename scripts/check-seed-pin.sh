#!/bin/sh
# Fails, naming both pins, when the golangci-lint version pinned in sandbox/seed's CI differs from
# the one pin ynf's own builds read, .golangci-lint-version. The seeded repository stands alone and cannot
# read that file, so its pin is a second copy that this check keeps honest.
# Usage: check-seed-pin.sh [PIN_FILE [SEED_CI_FILE]]
set -eu
pin_file=${1:-.golangci-lint-version}
seed_ci=${2:-sandbox/seed/.github/workflows/ci.yml}
want=$(tr -d '[:space:]' <"$pin_file")
# The version: line that follows the golangci-lint-action step's uses: line.
got=$(awk '
  /uses:[[:space:]]*golangci\/golangci-lint-action/ { inaction = 1; next }
  inaction && /^[[:space:]]*version:/ { sub(/^[[:space:]]*version:[[:space:]]*/, ""); print; exit }
  inaction && /^[[:space:]]*-[[:space:]]/ { exit }
' "$seed_ci" | tr -d '[:space:]"'"'")
if [ -z "$got" ]; then
  echo "seed pin: found no golangci-lint version in $seed_ci" >&2
  exit 1
fi
if [ "$got" != "$want" ]; then
  echo "seed pin: golangci-lint differs: $seed_ci pins $got, $pin_file pins $want; make them the same" >&2
  exit 1
fi
