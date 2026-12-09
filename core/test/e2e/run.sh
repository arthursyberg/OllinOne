#!/bin/bash
# End-to-end test of the installer image (spec #5, seam 2).
#
# Boots the image in QEMU with UEFI Secure Boot and a virtual TPM, installs
# unattended from answers.txt, then boots the installed Core twice and checks
# each time that the data partition unlocked by itself, the Hub answers, and
# SSH lets in only the key the Hub wrote, without a password.
# Finally it checks on the disk image that the data partition is LUKS with a
# TPM and a recovery key, and that Docker's storage is on it.
#
#   sudo core/test/e2e/run.sh <installer.iso>
#
# Needs qemu-system-x86, ovmf, swtpm, cryptsetup, e2fsprogs, curl, python3 and
# an OpenSSH client.
# HUB_URL and HUB_EXPECT say how to recognise the Hub (default: the fixture).
set -euo pipefail

iso=$(realpath "$1")
here=$(cd "$(dirname "$0")" && pwd)
work=${WORK:-$(mktemp -d)}
HUB_URL=${HUB_URL:-http://127.0.0.1:8080/}
HUB_EXPECT=${HUB_EXPECT:-ollinone-e2e-hub ollinone-e2e.local,}
INSTALL_TIMEOUT=${INSTALL_TIMEOUT:-3600}
BOOT_TIMEOUT=${BOOT_TIMEOUT:-1200}
OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.secboot.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.ms.fd} # Microsoft keys enrolled
echo "Working in $work"

mkdir -p "$work/tpm"
cp "$OVMF_VARS" "$work/vars.fd"
truncate --size 40G "$work/disk.raw"

if [ -w /dev/kvm ]; then accel=(-accel kvm -cpu host); else accel=(-accel tcg -cpu max); echo "No KVM: this will be slow"; fi

fail() {
	echo "FAIL: $*" >&2
	for f in "$work"/serial-*.log; do echo "--- last lines of $f" >&2; tail -n 60 "$f" >&2 || true; done
	exit 1
}

# boot <name> [extra qemu args...]: starts the VM in the background.
boot() {
	local name=$1; shift
	swtpm socket --tpm2 --tpmstate dir="$work/tpm" --ctrl type=unixio,path="$work/swtpm.sock" \
		--terminate --daemon --log file="$work/swtpm.log"
	for _ in $(seq 50); do [ -S "$work/swtpm.sock" ] && break; sleep 0.1; done
	qemu-system-x86_64 -machine q35,smm=on "${accel[@]}" -m 4096 -smp 2 \
		-global driver=cfi.pflash01,property=secure,value=on \
		-drive if=pflash,format=raw,unit=0,readonly=on,file="$OVMF_CODE" \
		-drive if=pflash,format=raw,unit=1,file="$work/vars.fd" \
		-chardev socket,id=chrtpm,path="$work/swtpm.sock" \
		-tpmdev emulator,id=tpm0,chardev=chrtpm -device tpm-tis,tpmdev=tpm0 \
		-drive if=none,id=disk,format=raw,file="$work/disk.raw" -device virtio-blk-pci,drive=disk,bootindex=1 \
		-netdev user,id=net0,hostfwd=tcp:127.0.0.1:8080-:80,hostfwd=tcp:127.0.0.1:8443-:443,hostfwd=tcp:127.0.0.1:2222-:22 \
		-device virtio-net-pci,netdev=net0 \
		-qmp unix:"$work/qmp.sock",server=on,wait=off \
		-display none -serial file:"$work/serial-$name.log" -no-reboot \
		"$@" &
	qemu=$!
}

# wait_exit <seconds>: waits for the VM to power off.
wait_exit() {
	local deadline=$((SECONDS + $1))
	while kill -0 "$qemu" 2>/dev/null; do
		[ $SECONDS -lt $deadline ] || { kill "$qemu"; return 1; }
		sleep 5
	done
	wait "$qemu" || true
}

powerdown() {
	python3 - "$work/qmp.sock" <<'PY'
import json, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect(sys.argv[1]); f = s.makefile("rw")
f.readline()
for cmd in ("qmp_capabilities", "system_powerdown"):
    f.write(json.dumps({"execute": cmd}) + "\n"); f.flush(); f.readline()
PY
	wait_exit 300 || fail "the Core did not shut down"
}

check_hub() {
	local name=$1 deadline=$((SECONDS + BOOT_TIMEOUT))
	until body=$(curl --silent --insecure --max-time 10 "$HUB_URL") && [[ $body == *"$HUB_EXPECT"* ]]; do
		kill -0 "$qemu" 2>/dev/null || fail "$name: the VM stopped before the Hub answered"
		[ $SECONDS -lt $deadline ] || fail "$name: the Hub did not answer at $HUB_URL within ${BOOT_TIMEOUT}s"
		sleep 10
	done
	echo "PASS $name: the Hub answered: $body"
	banner=$(timeout 10 bash -c 'exec 3<>/dev/tcp/127.0.0.1/2222; head -c 7 <&3') || true
	[ "$banner" = "SSH-2.0" ] || fail "$name: SSH is not answering (got '$banner')"
	echo "PASS $name: SSH answers"
	check_ssh "$name"
}

# check_ssh: the key written where the Hub writes it logs in as root from
# the home network (QEMU's user network, 10.0.2.2), and no password ever
# can. The platform fixture writes the test-only key repair-key.pub.
check_ssh() {
	local name=$1 deadline=$((SECONDS + 120)) out
	local opts=(-p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=10 -o BatchMode=yes)
	install -m 600 "$here/repair-key" "$work/repair-key"
	# Only stdout is compared; ssh's own messages go to stderr.
	until out=$(ssh "${opts[@]}" -o IdentitiesOnly=yes -i "$work/repair-key" root@127.0.0.1 'id -un' 2>"$work/ssh.err") && [ "$out" = root ]; do
		[ $SECONDS -lt $deadline ] || fail "$name: the key the Hub wrote does not log in: $out $(cat "$work/ssh.err")"
		sleep 5
	done
	echo "PASS $name: the key the Hub wrote logs in as root"
	out=$(ssh "${opts[@]}" -o PubkeyAuthentication=no -o PreferredAuthentications=password,keyboard-interactive root@127.0.0.1 true 2>&1) &&
		fail "$name: logged in without the key"
	[[ $out == *"Permission denied (publickey)"* ]] || fail "$name: SSH offers more than key logins: $out"
	echo "PASS $name: SSH refuses password logins"
}

echo "== Install from the image, unattended"
boot install \
	-drive if=none,id=cd,media=cdrom,readonly=on,file="$iso" -device ide-cd,drive=cd,bootindex=0 \
	-fw_cfg name=opt/ollinone/answers,file="$here/answers.txt"
wait_exit "$INSTALL_TIMEOUT" || fail "the install did not finish within ${INSTALL_TIMEOUT}s"
grep -q OLLINONE-INSTALL-OK "$work/serial-install.log" || fail "the installer did not report success"
echo "PASS install: $(grep -a -o 'OLLINONE-INSTALL-OK.*' "$work/serial-install.log" | head -1)"

echo "== First boot of the Core"
boot first-boot
check_hub first-boot
powerdown

echo "== Reboot: the data partition must unlock unattended again"
boot reboot
check_hub reboot
powerdown

echo "== The disk"
loop=$(losetup --find --show --read-only --partscan "$work/disk.raw")
trap 'losetup --detach "$loop"' EXIT
udevadm settle || true
cryptsetup isLuks "${loop}p3" || fail "the data partition is not LUKS"
dump=$(cryptsetup luksDump "${loop}p3")
grep -q systemd-tpm2 <<<"$dump" || fail "the data partition has no TPM key"
grep -q systemd-recovery <<<"$dump" || fail "the data partition has no recovery key"
keyslots=$(sed -n '/^Keyslots:/,/^Tokens:/p' <<<"$dump" | grep -c -E '^  [0-9]+: luks2')
[ "$keyslots" -eq 2 ] || fail "expected 2 key slots (TPM and recovery key), found $keyslots"
on_system=$(debugfs -R "ls -p /var/lib/docker" "${loop}p2" 2>/dev/null | awk -F/ 'NF > 5 && $6 != "." && $6 != ".." { print $6 }')
[ -z "$on_system" ] || fail "Docker's storage is on the unencrypted system partition: $on_system"
echo "PASS disk: data partition is LUKS with TPM and recovery keys only; Docker storage is on it"
echo "All end-to-end checks passed."
