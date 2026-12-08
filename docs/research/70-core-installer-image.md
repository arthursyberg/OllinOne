# Core installer image, TUI, LUKS+TPM2, QEMU+swtpm test (ticket #22, also #23/#25)

Sources: mkosi man page (raw.githubusercontent.com/systemd/mkosi/main/mkosi/resources/man/mkosi.1.md, main = "28~devel", last release in pyproject **27.1**), `systemd-cryptenroll --help` (systemd 255), swtpm/QEMU man pages, proxy.golang.org.
**Environment limits found:** this session's proxy blocks every Debian host (deb.debian.org, snapshot.debian.org, security.debian.org, cdimage, wiki, freedesktop.org docs) and github.com for systemd/mkosi (raw.githubusercontent.com works). There is **no /dev/kvm** and no vmx/svm. So no Debian image can be built here; parts marked ✅ were run here, ⚠ are from docs/knowledge and must be verified in CI.

## Feasibility inside a CI container (summary)

| step | this sandbox | GitHub Actions `ubuntu-24.04` runner |
|---|---|---|
| Build Debian image (mkosi / live-build) | ❌ Debian mirrors blocked by proxy | ✅ (root, loop devices, network) |
| swtpm + tpm2-tools | ✅ installed from Ubuntu archive (swtpm 0.7.3) and used | ✅ `apt install swtpm swtpm-tools` |
| LUKS2 format + `systemd-cryptenroll` TPM2 + recovery key **on an image file** against swtpm | ✅ works without device-mapper | ✅ |
| TPM unseal | ✅ `systemd-cryptsetup attach` acquired the key from swtpm, then failed only at device-mapper ("Operation not supported") | VM only |
| QEMU q35 + OVMF + swtpm boot | ✅ TCG (no KVM): OVMF booted to PXE in <60 s, made 133 TPM commands | ✅ with KVM (⚠ needs udev rule: `echo 'KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"' \| sudo tee /etc/udev/rules.d/99-kvm4all.rules; sudo udevadm control --reload-rules; sudo udevadm trigger --name-match=kvm`) |
| Full install + reboot test | possible only under TCG: expect 30–90 min (Docker pulls + apt in emulation) | ✅ ~10–20 min with KVM |

→ Seam 2 test should run in GitHub Actions (or any host with KVM), not in the agent sandbox. In the sandbox, agents can develop/unit-test the installer program (TUI logic, answer-file parsing, partition planning) and the LUKS/TPM enrollment steps against image files + swtpm.

## Image build: recommend mkosi (⚠ verify config against pinned mkosi version)

Why mkosi over live-build: declarative, builds GPT disk images with systemd-repart offline (no loop devices needed), first-class `Snapshot=` (snapshot.debian.org) + `SourceDateEpoch=` + `Seed=` for reproducibility, `mkosi vm` with `TPM=yes`/`Firmware=uefi-secure-boot`, subimages (`mkosi.images/`) for "installer + target rootfs payload". live-build makes a hybrid ISO and is Debian's official live tool (Debian live images are reproducible), but is shell-hook driven and has no VM/TPM tooling; Ubuntu's `live-build` package (3.0~a57) is an old fork – useless for building Debian.

Pin the tool: install mkosi from a release tag (`pipx install git+https://github.com/systemd/mkosi@v27.1` or the Debian trixie package ⚠ version) and use `ToolsTree=default` so the build tools themselves come from a pinned distro snapshot.

Layout sketch (`core/`):
```
core/mkosi.conf                 # shared
core/mkosi.images/target/mkosi.conf   # the installed OS (rootfs payload)
core/mkosi.images/installer/mkosi.conf # live USB with TUI; Dependencies=target; copies target output in
core/mkosi.seed                 # fixed UUID → deterministic partition UUIDs
```
```ini
# core/mkosi.conf  (section placement checked against the 28~devel man page; not built here)
[Distribution]
Distribution=debian
Release=trixie                 # Debian 13 = stable in Dec 2026
Architecture=x86-64
Snapshot=<from `mkosi latest-snapshot`, committed; bump via PR>
Repositories=main,contrib,non-free-firmware   # firmware for OptiPlex NICs (e.g. Realtek/Intel)

[Output]
Seed=<fixed uuid>              # or mkosi.seed file

[Content]
SourceDateEpoch=<commit timestamp>

[Build]
ToolsTree=default

# core/mkosi.images/installer/mkosi.conf
[Output]
Format=disk                    # GPT image, dd-able to a USB stick
[Content]
Bootable=yes
Bootloader=systemd-boot        # or grub for widest firmware compat; shim for Secure Boot
Packages=linux-image-amd64 systemd systemd-boot cryptsetup systemd-cryptsetup tpm2-tools
         dosfstools e2fsprogs gdisk util-linux firmware-linux-free firmware-realtek firmware-misc-nonfree
         iproute2 ca-certificates
ExtraTrees=../../build/ollinone-installer:/usr/local/bin/ollinone-installer   # Go TUI binary
Autologin=yes                  # installer runs on tty1 via a getty override/service
[Runtime]
TPM=yes
Firmware=uefi                  # uefi-secure-boot for SB testing
Removable=yes
```
Payload: the installer image carries the target rootfs (mkosi `target` subimage, `Format=tar` or `disk`) and pre-saved platform container images (`docker save` tarballs, digest-pinned) → offline-capable install and deterministic CI. Spec says "pull the platform containers" – pulling at install is fine too, but makes Seam 2 depend on registry access; decision.

Reproducibility check in CI: build twice (different runners) and compare `sha256sum`; investigate diffs with `diffoscope`. Bit-identical disk images need SOURCE_DATE_EPOCH + Seed + snapshot; expect a few iterations.

## Installer program (TUI)

Go binary, same repo. Libraries compatible with Go 1.24:
- `github.com/charmbracelet/huh` **v1.0.1** (go 1.23) – forms (select disk, confirm, inputs, notes) on `github.com/charmbracelet/bubbletea` **v1.3.11** (go 1.24.0). Bubbletea v2.2.0 / `charm.land/bubbletea/v2` need go 1.26.
- or `github.com/rivo/tview` v0.42.0 (go 1.18).
- QR in terminal: `github.com/mdp/qrterminal/v3` v3.2.1 (go 1.20).
Structure: pure `plan := Plan(answers, probedDisks)` → `Apply(plan)` executor; the TUI only fills `answers`. Unattended mode reads the same answers struct from a file → TUI and CI share all logic.

Steps the executor runs (⚠ commands standard, not run here end-to-end):
1. List disks: `lsblk -J -b -o NAME,SIZE,MODEL,SERIAL,TRAN,RM,TYPE` – exclude the boot USB (match by `findmnt /run/…` / `RM=1`). Show model+size+existing partitions, require typing the disk name/“ERASE” to confirm.
2. Partition with `sfdisk` or `systemd-repart --empty=force --definitions=…` : ESP (1 GiB, vfat), root (ext4, e.g. 30 GiB), data (rest, LUKS2).
3. Root: extract target rootfs, write `/etc/fstab`, `/etc/hostname`, systemd-networkd `.network` (DHCP default, static option), install bootloader (`bootctl install --esp-path=…` or grub-install), generate machine-id on first boot.
4. Data: `cryptsetup luksFormat --type luks2 --batch-mode --key-file <tmpkey> /dev/<data>` → `systemd-cryptenroll --unlock-key-file=<tmpkey> --recovery-key` (capture the printed key → Recovery Kit) → TPM: `systemd-cryptenroll --unlock-key-file=<tmpkey> --tpm2-device=auto --tpm2-pcrs=7` → `systemd-cryptenroll --unlock-key-file=<tmpkey> --wipe-slot=password` (✅ the enroll/recovery/wipe sequence verified here on an image file; `PASSWORD=` env also works instead of `--unlock-key-file`). No TPM (`/sys/class/tpm/tpm0` absent or `systemd-cryptenroll --tpm2-device=list` empty): enroll an Admin-chosen passphrase instead and say so plainly.
5. `/etc/crypttab`: `ollinone-data UUID=<luks-uuid> none tpm2-device=auto,discard` (no-TPM: `none` → prompted on console). Mount at `/var/lib/ollinone`; put Docker's `data-root` there too (`/etc/docker/daemon.json`), so App Data, DBs and images are all encrypted.
6. Recovery key → file on the data disk readable only by the Hub, which shows it in first-run Recovery Kit and deletes it after the Admin confirms (#22 AC "added to the Recovery Kit").
7. Install Docker (from the payload debs or Debian's `docker.io`), load/pull platform images, enable `ollinone.service` (compose up), unattended-upgrades enabled.
8. Print Hub URL + QR, power off/reboot.

Only the **data partition** being LUKS means unlocking happens in the booted system via `systemd-cryptsetup-generator` + crypttab – **no initramfs TPM support needed**. (Debian's initramfs-tools cryptroot hook does not handle `tpm2-device=`; encrypting root would need dracut or mkosi-initrd.) Decision: root unencrypted (OS only) vs full-disk.

## TPM PCR policy (security decision)

`--tpm2-pcrs=7` (Secure Boot state; default) survives kernel updates → unattended reboots after upgrades keep working. **But without Secure Boot enabled, PCR 7 is the same for any boot medium**, so a thief can boot their own Linux and unseal the key → "stolen server reveals nothing" fails. Options: (a) require Secure Boot (Debian shim/grub/kernel are MS-signed; OptiPlex ships with MS keys) and bind PCR 7; (b) add PCR 4/9/11 binding and reseal after each kernel update (fragile); (c) systemd-pcrlock (systemd ≥255) or signed PCR policies with UKIs (`--tpm2-public-key`) – most robust, more work. Recommend (a) + optional TPM PIN off. Observed: swtpm without firmware warns "none of the selected PCRs are valid… PCR policy effectively unenforced" – in QEMU+OVMF PCRs are measured.

## Seam 2 VM test recipe

```sh
# vTPM (state dir per test run; keep it across the reboot!)
mkdir -p $T/tpm && swtpm_setup --tpm2 --tpmstate $T/tpm --create-ek-cert --create-platform-cert --overwrite
swtpm socket --tpm2 --tpmstate dir=$T/tpm --ctrl type=unixio,path=$T/tpm/sock --daemon   # one swtpm per QEMU run; restart it for the 2nd boot
cp /usr/share/OVMF/OVMF_VARS_4M.fd $T/vars.fd          # (.ms.fd pair for Secure Boot with MS keys)
qemu-img create -f qcow2 $T/target.qcow2 64G
qemu-system-x86_64 -machine q35,accel=kvm:tcg -cpu max -m 4096 -smp 4 \
  -drive if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd \
  -drive if=pflash,format=raw,file=$T/vars.fd \
  -chardev socket,id=chrtpm,path=$T/tpm/sock -tpmdev emulator,id=tpm0,chardev=chrtpm -device tpm-crb,tpmdev=tpm0 \
  -device qemu-xhci -drive if=none,id=stick,format=raw,file=installer.img,readonly=on -device usb-storage,drive=stick,removable=on \
  -drive if=virtio,format=qcow2,file=$T/target.qcow2 \
  -netdev user,id=n0,hostfwd=tcp:127.0.0.1:$PORT-:443 -device virtio-net-pci,netdev=n0 \
  -smbios type=11,value=io.systemd.credential.binary:ollinone.answers=$(base64 -w0 answers.json) \
  -display none -serial file:$T/install.log -no-reboot
```
✅ verified here: the OVMF/pflash/swtpm/tpm-crb part (TCG). ⚠ not verified: usb-storage boot of the image, credential passing.
- Answer file delivery: systemd credentials via SMBIOS type 11 (`io.systemd.credential:NAME=value` / `.binary:` base64) or `-fw_cfg name=opt/io.systemd.credentials/ollinone.answers,file=answers.json`; installer reads `$CREDENTIALS_DIRECTORY/ollinone.answers` (service with `ImportCredential=ollinone.answers`) or `/run/credentials/@system/`. Fallback: a second small FAT disk labelled `OLLINONE-ANSWERS`. Real sticks: same file on the stick's data partition.
- After install VM powers off (`-no-reboot`) → start again **without** the stick, same vars.fd and same swtpm state → expect unattended unlock; poll `https://127.0.0.1:$PORT` with `--resolve hub.<domain>:$PORT:127.0.0.1` until Hub answers.
- "Disk is encrypted" check without guest access: `qemu-img convert -O raw target.qcow2 t.raw`, `sfdisk -J t.raw` → data partition start sector, then check LUKS magic `LUKS\xba\xbe` at that offset (`dd bs=512 skip=<start> count=1 | head -c 6 | xxd`). No root/loop needed.
- Negative check: wipe/replace TPM state (new swtpm dir) → boot must stop at the passphrase prompt (serial log shows "Please enter passphrase").
- Use `-serial file:` + log scraping for progress; give the installer a machine-readable final line (e.g. `OLLINONE-INSTALL-DONE url=…`).
- Dell OptiPlex: real-hardware manual check (Secure Boot on, TPM 2.0 enabled in BIOS, UEFI only).
