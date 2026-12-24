#!/bin/bash
# Builds Stillframe's web server with a fake relay and two fake frames inside.
# It cannot reach a real frame. usage: build.sh <stillframe checkout> <output> [stillframe-family]
# Needs go in PATH. The checkout is copied, not changed.
set -euo pipefail
cmd="${3:-stillframe-web}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
cp -r "$1/transport" "$work/"
cp "$here/library.go" "$work/transport/internal/frameo/frameotest/fakelibrary.go"
cp "$here/relay.go" "$work/transport/mobile/fakerelay.go"
cp "$here/fake.go" "$work/transport/cmd/$cmd/fake.go"
out="$(realpath -m "$2")"
cd "$work/transport" && CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -buildvcs=false -o "$out" ./cmd/$cmd
