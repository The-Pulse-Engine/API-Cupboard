#!/usr/bin/env bash
set -euo pipefail

check="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-gofmt.sh"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"

printf 'package example\n\nfunc example() {}\n' > formatted.go
bash "$check"

mkdir nested
printf 'package example\nfunc one( ){}\n' > unformatted.go
printf 'package nested\nfunc two( ){}\n' > nested/unformatted.go
if output=$(bash "$check" 2>&1); then
  echo 'The format check accepted unformatted files' >&2
  exit 1
fi
output=${output//\\/\/}
grep -Fxq 'unformatted.go' <<< "$output"
grep -Fxq 'nested/unformatted.go' <<< "$output"
if grep -Fxq 'formatted.go' <<< "$output"; then
  echo 'The format check reported a formatted file' >&2
  exit 1
fi
