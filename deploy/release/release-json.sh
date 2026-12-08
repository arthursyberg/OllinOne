#!/usr/bin/env bash
# Writes a Release's release.json (see core/README.md) to stdout.
#
#   release-json.sh <version> <hub image pinned by digest> [notes]
#
# PostgreSQL, Valkey and Caddy are the images deploy/compose.yaml names,
# pinned to the digest their registry serves now. Needs docker buildx.
set -euo pipefail

version=$1 hub=$2 notes=${3:-"OllinOne $1"}
here=$(cd "$(dirname "$0")" && pwd)
compose=$here/../compose.yaml

[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
	{ echo "version $version is not MAJOR.MINOR.PATCH" >&2; exit 1; }
[[ $hub == *@sha256:* ]] || { echo "hub image $hub is not pinned by digest" >&2; exit 1; }

# The default of ${VAR:-default} in compose.yaml.
default() { sed -n "s/.*\${$1:-\([^}]*\)}.*/\1/p" "$compose" | head -1; }

# pin returns image@sha256:<digest of the manifest list the registry serves>.
pin() {
	local image=$1
	if [[ $image == *@sha256:* ]]; then echo "$image"; return; fi
	local digest
	digest=$(docker buildx imagetools inspect "$image" | awk '/^Digest:/ {print $2; exit}')
	[[ $digest == sha256:* ]] || { echo "no digest for $image" >&2; exit 1; }
	echo "$image@$digest"
}

postgres=$(pin "$(default OLLINONE_POSTGRES_IMAGE)")
valkey=$(pin "$(default OLLINONE_VALKEY_IMAGE)")
caddy=$(pin "$(default OLLINONE_CADDY_IMAGE)")

jq -n --arg release "$version" --arg notes "$notes" \
	--arg hub "$hub" --arg postgres "$postgres" --arg valkey "$valkey" --arg caddy "$caddy" \
	'{release: $release, notes: $notes, images: {hub: $hub, postgres: $postgres, valkey: $valkey, caddy: $caddy}}'
