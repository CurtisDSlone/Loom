#!/usr/bin/env bash
# Format-check and vet a Go file read from stdin. Prints OK, or the diagnostics.
#
# Deterministic and offline: gofmt parses, go vet type-checks. Neither reaches the network, so a
# check never fails for a reason the model could not have fixed.
set -uo pipefail

work="$(mktemp -d "${TMPDIR:-/tmp}/loom_go_XXXXXX")"
trap 'rm -rf "$work"' EXIT

# Strip a UTF-8 byte-order mark and a fenced code block, if the model left either in.
sed -e '1s/^\xEF\xBB\xBF//' > "$work/in.txt"
if grep -q '^```' "$work/in.txt"; then
  sed -n '/^```/,/^```/p' "$work/in.txt" | sed '1d;$d' > "$work/main.go"
else
  cp "$work/in.txt" "$work/main.go"
fi

if ! grep -qE '^[[:space:]]*package[[:space:]]+[a-z]' "$work/main.go"; then
  # vet needs a package clause; saying so beats a confusing parse error.
  echo "error: the code has no package clause (start with 'package main')"
  exit 1
fi

out="$(gofmt -e "$work/main.go" 2>&1 >/dev/null)"
if [ -n "$out" ]; then
  echo "${out//$work\//}"
  exit 1
fi

cd "$work" || exit 1
cat > go.mod <<'MOD'
module loomcheck

go 1.26
MOD
out="$(go vet ./... 2>&1)"
status=$?
if [ $status -ne 0 ]; then
  echo "${out//$work\//}"
  exit 1
fi
echo OK
