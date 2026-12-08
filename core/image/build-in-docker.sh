#!/bin/bash
# Builds the installer image inside a pinned Debian stable container.
#
#   core/image/build-in-docker.sh [output dir] [platform dir]
#
# The platform dir (compose.yaml and the files it uses) defaults to deploy/,
# the Hub's. Only compose.yaml, caddy/ and release.env are taken from it;
# release.env, which the Release workflow writes, pins the platform's images
# to that Release.
# Set SNAPSHOT (e.g. 20261201T000000Z) to build from another Debian snapshot.
set -euo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
out=$(realpath -m "${1:-$repo/out}")
src=$(realpath "${2:-$repo/deploy}")
[ -f "$src/compose.yaml" ] || { echo "No compose.yaml in $src" >&2; exit 1; }
mkdir -p "$out"
platform=$(mktemp -d)
trap 'rm -rf "$platform"' EXIT
cp "$src/compose.yaml" "$platform/"
[ ! -d "$src/caddy" ] || cp -r "$src/caddy" "$platform/"
[ ! -f "$src/release.env" ] || cp "$src/release.env" "$platform/"

# debian:trixie, pinned so the build tools are the same every time.
image=debian:trixie@sha256:3cda3ca472ce45507a5109c6a3907093e24d9ae67d55954c9a07a45665dafba2

docker run --rm --privileged \
	--volume "$repo:/src:ro" \
	--volume "$out:/out" \
	--volume "$platform:/platform:ro" \
	--env SNAPSHOT --env MIRROR --env SECURITY_MIRROR \
	--env GOFLAGS=-mod=readonly --env GOCACHE=/tmp/go-cache --env GOPATH=/tmp/go \
	"$image" /src/core/image/build.sh /src /out /platform
