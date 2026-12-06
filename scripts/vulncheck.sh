#!/bin/sh
# Checks doorman for known vulnerabilities with govulncheck, run inside the
# Go image the Dockerfile builds with. govulncheck checks the standard library
# of the Go it runs under, so this matches the Go in the shipped binary.
set -eu
cd "$(dirname "$0")/.."

image=$(sed -n 's/^FROM --platform=\$BUILDPLATFORM \(golang[^ ]*\) AS build$/\1/p' Dockerfile)
if [ -z "$image" ]; then
  echo "vulncheck: could not find the golang build image in Dockerfile" >&2
  exit 1
fi

echo "govulncheck using ${image%%@*}"
exec docker run --rm -v "$PWD:/src:ro" -w /src -e GOFLAGS=-buildvcs=false "$image" \
  go tool govulncheck ./...
