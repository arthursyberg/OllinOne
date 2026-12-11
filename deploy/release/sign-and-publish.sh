#!/usr/bin/env bash
# Signs a draft Release and publishes it, so Cores install it (see
# docs/RELEASING.md). Run it on the computer that holds the release key.
#
#   sign-and-publish.sh <version> [secret key file]
#
# It works in a new folder of its own, so it can never pick up the
# release.json or signature of another version. It checks the signature with
# the key Cores trust before uploading it, and again as Cores download it
# once published. Running it again for the same version is safe.
#
# Needs gh (signed in), minisign, jq and curl.
set -euo pipefail

version=${1:?usage: sign-and-publish.sh <version> [secret key file]}
version=${version#v}
key=${2:-$HOME/.minisign/ollinone.key}
repo=arthursyberg/OllinOne
here=$(cd "$(dirname "$0")" && pwd)
trusted=$(sed -n 's/^OLLINONE_RELEASE_KEY=//p' "$here/../../core/image/core-overlay/etc/ollinone/update.env")
latest=https://github.com/$repo/releases/latest/download
# How long to wait for GitHub to serve the new files: it caches old ones.
tries=${OLLINONE_PUBLISH_TRIES:-30} pause=${OLLINONE_PUBLISH_PAUSE:-10}

die() { echo "$*" >&2; exit 1; }

[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die "version $version is not MAJOR.MINOR.PATCH"
[[ -f $key ]] || die "no secret key at $key"
[[ -n $trusted ]] || die "OLLINONE_RELEASE_KEY is empty: no Core would accept this Release"
for tool in gh minisign jq curl; do
	command -v "$tool" >/dev/null || die "$tool is not installed"
done

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"

# Always name the signature file: minisign 2 writes and reads .minisig2 by
# default, but Cores fetch .minisig.
verify() { minisign -V -Q -P "$trusted" -m "$1" -x "$2" >/dev/null 2>&1; }

gh release download "v$version" -R "$repo" --pattern release.json
[[ $(jq -r .release release.json) == "$version" ]] || die "the draft's release.json is for $(jq -r .release release.json), not $version"
jq -e '(.images | length) > 0 and all(.images[]; test("@sha256:[0-9a-f]{64}$"))' release.json >/dev/null ||
	die "not every image in release.json is pinned by digest"

jq -r '"OllinOne \(.release)\n\nWhat Admins will read:\n\n\(.notes)\n\nImages:", (.images | to_entries[] | "  \(.key)  \(.value)")' release.json
printf '\nSign this and publish it to every Core? [y/N] '
read -r answer
[[ $answer == [yY] ]] || die "Nothing was signed or published."

minisign -S -s "$key" -m release.json -x release.json.minisig
verify release.json release.json.minisig || die "the signature does not verify with the key Cores trust: was $key the right key? Nothing was published."

gh release upload "v$version" release.json.minisig -R "$repo" --clobber
gh release edit "v$version" -R "$repo" --draft=false --latest >/dev/null

echo "Published. Checking what Cores download..."
mkdir live
for ((i = 1; i <= tries; i++)); do
	if curl -fsSL -o live/release.json "$latest/release.json" &&
		curl -fsSL -o live/release.json.minisig "$latest/release.json.minisig" &&
		cmp -s release.json live/release.json && verify live/release.json live/release.json.minisig; then
		echo "OllinOne $version is live, and its signature verifies."
		exit 0
	fi
	((i == tries)) || sleep "$pause"
done
die "Published, but GitHub does not serve a release.json and signature that verify yet. Cores refuse it until it does. Run this again to check."
