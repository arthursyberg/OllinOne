#!/bin/bash
# Builds the OllinOne installer image: a UEFI (Secure Boot capable) ISO that
# can be written as-is to a thumbstick.
#
# Runs as root inside the pinned Debian container started by
# build-in-docker.sh. Every Debian package comes from snapshot.debian.org at
# SNAPSHOT and every timestamp is clamped to it, so the same commit and
# SNAPSHOT give the same image, byte for byte.
#
#   build.sh <repo dir> <output dir> <platform dir>
#
# The platform dir holds compose.yaml and the files it refers to; the
# installer copies it to /opt/ollinone.
set -euo pipefail

repo=$(realpath "$1")
out=$(realpath "$2")
platform=$(realpath "$3")
here=$repo/core/image

SNAPSHOT=${SNAPSHOT:-20261201T000000Z}
SUITE=trixie
export SOURCE_DATE_EPOCH=$(date -u -d "${SNAPSHOT:0:4}-${SNAPSHOT:4:2}-${SNAPSHOT:6:2} ${SNAPSHOT:9:2}:${SNAPSHOT:11:2}:${SNAPSHOT:13:2}" +%s)
MIRROR=${MIRROR:-http://snapshot.debian.org/archive/debian/$SNAPSHOT}
SECURITY_MIRROR=${SECURITY_MIRROR:-http://snapshot.debian.org/archive/debian-security/$SNAPSHOT}
SOURCES=(
	"deb [check-valid-until=no] $MIRROR $SUITE main non-free-firmware"
	"deb [check-valid-until=no] $MIRROR $SUITE-updates main non-free-firmware"
	"deb [check-valid-until=no] $SECURITY_MIRROR $SUITE-security main non-free-firmware"
)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"

log() { printf '\n==> %s\n' "$*"; }

log "Build tools from the same snapshot"
rm -f /etc/apt/sources.list.d/*
printf '%s\n' "${SOURCES[@]}" >/etc/apt/sources.list
apt-get -o Acquire::Check-Valid-Until=false update -q
DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends \
	mmdebstrap squashfs-tools xorriso dosfstools mtools faketime zstd golang-go ca-certificates git

log "The installer"
(
	cd "$repo/core/installer"
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' \
		-o "$work/ollinone-installer" ./cmd/ollinone-installer
)

log "The updater"
(
	cd "$repo/core/updater"
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' \
		-o "$work/ollinone-update" ./cmd/ollinone-update
)

packages() { grep -v -e '^#' -e '^$' "$1" | paste -sd, -; }

# Overlay files are copied owned by root, whoever checked out the repo.
overlay() { echo "tar -C '$here/$1' --owner=0 --group=0 --numeric-owner -c . | tar -C \"\$1\" -x --numeric-owner"; }

cat >"$work/debian.sources" <<EOF
Types: deb
URIs: http://deb.debian.org/debian
Suites: $SUITE $SUITE-updates
Components: main non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

Types: deb
URIs: http://deb.debian.org/debian-security
Suites: $SUITE-security
Components: main non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
EOF

mmdebstrap_common=(
	--mode=root --variant=apt
	--aptopt='Acquire::Check-Valid-Until "false"'
	# Keep the overlay's settings where they replace a package's own.
	--dpkgopt='force-confdef' --dpkgopt='force-confold'
	--dpkgopt='path-exclude=/usr/share/doc/*'
	--dpkgopt='path-include=/usr/share/doc/*/copyright'
	--dpkgopt='path-exclude=/usr/share/man/*'
	--dpkgopt='path-exclude=/usr/share/locale/*'
)

# What a build leaves behind that would differ from one build to the next:
# apt's lists, and the build host's resolv.conf saved by systemd-resolved.
cleanup='rm -rf "$1"/var/lib/apt/lists/* "$1"/var/cache/apt/*.bin "$1"/etc/.resolv.conf.systemd-resolved.bak'

log "The Core (the system the installer puts on the disk)"
mmdebstrap "${mmdebstrap_common[@]}" \
	--include="$(packages "$here/packages-core.txt")" \
	--essential-hook="$(overlay core-overlay)" \
	--customize-hook='mv "$1/etc/issue.ollinone" "$1/etc/issue"' \
	--customize-hook='chroot "$1" systemctl enable systemd-networkd systemd-resolved ollinone.service' \
	--customize-hook='mkdir -p "$1/opt/ollinone" "$1/var/lib/ollinone"' \
	--customize-hook='rm -f "$1"/etc/ssh/ssh_host_*' \
	--customize-hook='rm -f "$1/etc/apt/sources.list"' \
	--customize-hook="upload '$work/debian.sources' /etc/apt/sources.list.d/debian.sources" \
	--customize-hook='echo ollinone >"$1/etc/hostname"' \
	--customize-hook="upload '$work/ollinone-update' /usr/local/sbin/ollinone-update" \
	--customize-hook='chmod 0755 "$1/usr/local/sbin/ollinone-update"' \
	--customize-hook="$cleanup" \
	"$SUITE" "$work/core.tar.zst" "${SOURCES[@]}"

log "The live system (runs the installer from the thumbstick)"
mmdebstrap "${mmdebstrap_common[@]}" \
	--include="$(packages "$here/packages-live.txt")" \
	--essential-hook="$(overlay live-overlay)" \
	--customize-hook="upload '$work/ollinone-installer' /usr/local/sbin/ollinone-installer" \
	--customize-hook='chmod 0755 "$1/usr/local/sbin/ollinone-installer"' \
	--customize-hook='chroot "$1" systemctl enable systemd-networkd systemd-resolved ollinone-installer.service getty@tty2.service' \
	--customize-hook='chroot "$1" systemctl mask getty@tty1.service docker.service docker.socket containerd.service' \
	--customize-hook='echo ollinone-installer >"$1/etc/hostname"' \
	--customize-hook="$cleanup" \
	"$SUITE" "$work/live" "${SOURCES[@]}"

# Per-file manifests, to find what differs when two builds do not match.
manifest() { (cd "$1" && find . \( -type f -o -type l \) -print0 | LC_ALL=C sort -z |
	xargs -0 stat -c '%n %a %u:%g %Y %s' ; find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum) >"$2"; }
mkdir "$work/core-tree"
tar --extract --zstd --file "$work/core.tar.zst" --directory "$work/core-tree" --numeric-owner --same-owner
manifest "$work/core-tree" "$out/manifest-core.txt"
rm -rf "$work/core-tree"
manifest "$work/live" "$out/manifest-live.txt"

log "The ISO"
iso=$work/iso
mkdir -p "$iso/live/platform" "$iso/boot/grub" "$iso/.disk" "$iso/EFI/boot"
cp "$work"/live/boot/vmlinuz-* "$iso/live/vmlinuz"
cp "$work"/live/boot/initrd.img-* "$iso/live/initrd.img"
rm -rf "$work"/live/boot/initrd.img-*
# mksquashfs keeps file times; clamp them like mmdebstrap's tarball does.
find "$work/live" -newermt "@$SOURCE_DATE_EPOCH" -exec touch --no-dereference --date="@$SOURCE_DATE_EPOCH" {} +
mksquashfs "$work/live" "$iso/live/filesystem.squashfs" -comp zstd -noappend -quiet -reproducible
rm -rf "$work/live"
mv "$work/core.tar.zst" "$iso/live/core.tar.zst"
cp -r "$platform/." "$iso/live/platform/"
cp "$here/iso/grub.cfg" "$iso/boot/grub/grub.cfg"
echo "OllinOne installer $SUITE $SNAPSHOT" >"$iso/.disk/info"

# Secure Boot chain from the Core's own packages: shim (signed by Microsoft)
# loads Debian's signed GRUB, which finds /.disk/info and reads
# /boot/grub/grub.cfg.
tar --extract --zstd --file "$iso/live/core.tar.zst" --directory "$work" --wildcards \
	'*usr/lib/shim/shimx64.efi.signed' '*usr/lib/shim/mmx64.efi.signed' \
	'*usr/lib/grub/x86_64-efi-signed/gcdx64.efi.signed'
cp "$work/usr/lib/shim/shimx64.efi.signed" "$iso/EFI/boot/bootx64.efi"
cp "$work/usr/lib/shim/mmx64.efi.signed" "$iso/EFI/boot/mmx64.efi"
cp "$work/usr/lib/grub/x86_64-efi-signed/gcdx64.efi.signed" "$iso/EFI/boot/grubx64.efi"

efi=$work/efi.img
fake=(faketime -f "@$(date -u -d "@$SOURCE_DATE_EPOCH" '+%Y-%m-%d %H:%M:%S')")
"${fake[@]}" mkfs.vfat -C -n OLLINONE -i 01110001 "$efi" 8192 >/dev/null
"${fake[@]}" mmd -i "$efi" ::/EFI ::/EFI/boot
"${fake[@]}" mcopy -i "$efi" "$iso"/EFI/boot/* ::/EFI/boot/

find "$iso" -exec touch --no-dereference --date="@$SOURCE_DATE_EPOCH" {} +
xorriso -as mkisofs -iso-level 3 -rational-rock -joliet -joliet-long \
	-volid OLLINONE -publisher "OllinOne" \
	--modification-date="$(date -u -d "@$SOURCE_DATE_EPOCH" +%Y%m%d%H%M%S00)" \
	-partition_offset 16 \
	-append_partition 2 0xef "$efi" -appended_part_as_gpt \
	-eltorito-alt-boot -e --interval:appended_partition_2:all:: -no-emul-boot \
	-output "$out/ollinone-installer.iso" "$iso"

(cd "$out" && sha256sum ollinone-installer.iso >ollinone-installer.iso.sha256)
# Hashes of the parts, to find what differs when two builds do not match.
(cd "$iso" && find . -type f -print0 | sort -z | xargs -0 sha256sum; sha256sum "$efi") >"$out/parts.sha256"
log "Built $out/ollinone-installer.iso"
cat "$out/ollinone-installer.iso.sha256"
