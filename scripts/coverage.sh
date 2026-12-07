#!/bin/sh
# Runs the unit tests and fails when the covered share of statements is below a floor.
#
#   coverage.sh <floor percent> <regex of files not counted> [go test packages...]
#
# Run it from a module root. The floor only ever goes up.
set -eu
floor=$1
skip=$2
shift 2

profile=$(mktemp)
trap 'rm -f "$profile" "$profile.counted"' EXIT
go test -coverprofile="$profile" "$@"
grep -Ev "$skip" "$profile" >"$profile.counted"
total=$(go tool cover -func="$profile.counted" | awk '$1 == "total:" { sub("%", "", $NF); print $NF }')
echo "unit coverage: $total% (floor $floor%)"
awk -v total="$total" -v floor="$floor" 'BEGIN { exit !(total + 0 >= floor + 0) }'
