#!/bin/bash
# Builds the installer image inside a pinned Debian stable container.
#
#   core/image/build-in-docker.sh [output dir] [platform compose file]
#
# The platform compose file defaults to deploy/compose.yaml, the Hub's.
# Set SNAPSHOT (e.g. 20261201T000000Z) to build from another Debian snapshot.
set -euo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
out=$(realpath -m "${1:-$repo/out}")
compose=$(realpath "${2:-$repo/deploy/compose.yaml}")
[ -f "$compose" ] || { echo "No platform compose file at $compose" >&2; exit 1; }
mkdir -p "$out"

# debian:trixie, pinned so the build tools are the same every time.
image=debian:trixie@sha256:3cda3ca472ce45507a5109c6a3907093e24d9ae67d55954c9a07a45665dafba2

docker run --rm --privileged \
	--volume "$repo:/src:ro" \
	--volume "$out:/out" \
	--volume "$compose:/platform/compose.yaml:ro" \
	--env SNAPSHOT --env MIRROR --env SECURITY_MIRROR \
	--env GOFLAGS=-mod=readonly --env GOCACHE=/tmp/go-cache --env GOPATH=/tmp/go \
	"$image" /src/core/image/build.sh /src /out /platform/compose.yaml
