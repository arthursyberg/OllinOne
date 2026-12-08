package installer

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Files the image build puts on the thumbstick, next to the live system.
const (
	CoreArchive    = LiveMedium + "/live/core.tar.zst" // the installed system
	PlatformSource = LiveMedium + "/live/platform"     // compose.yaml and the files it uses
)

// Installer turns the machine into a Core according to the Admin's answers.
type Installer struct {
	Answers Answers
	Machine Machine
	Say     func(format string, args ...any) // progress for the Admin
	Log     io.Writer                        // every command and its output

	target  string
	keyFile string
	parts   [3]string // EFI, system, data
	layout  Layout
}

// Result is what the Admin needs once the install is done.
type Result struct {
	Address string // the Core's IPv4 address
	URL     string // where to open the Hub
}

// SystemSize is the unencrypted system partition; the rest of the disk is
// the encrypted data partition.
const SystemSize = "16G"

const (
	targetDir = "/target"
	keyFile   = "/run/ollinone-install.key"
	dockerDir = "/run/ollinone-docker"
)

// Run erases the chosen disk and installs the Core on it. It asks nothing:
// every decision was made in Answers.
func (in *Installer) Run() (Result, error) {
	in.target, in.keyFile = targetDir, keyFile
	defer in.cleanup()

	in.Say("Connecting to the network...\n")
	address, err := in.connect()
	if err != nil {
		return Result{}, err
	}
	steps := []struct {
		what string
		do   func() error
	}{
		{"Erasing and partitioning " + in.Answers.Disk, in.partition},
		{"Encrypting the disk", in.encrypt},
		{"Creating file systems", in.format},
		{"Copying OllinOne onto the disk", in.copySystem},
		{"Configuring this machine", func() error { return in.configure(address) }},
		{"Installing the boot loader", in.bootloader},
		{"Downloading the OllinOne platform (this can take a while)", in.pullPlatform},
		{"Finishing", in.finish},
	}
	for _, s := range steps {
		in.Say("%s...\n", s.what)
		fmt.Fprintf(in.Log, "\n== %s\n", s.what)
		if err := s.do(); err != nil {
			return Result{}, fmt.Errorf("%s: %w", strings.ToLower(s.what[:1])+s.what[1:], err)
		}
	}
	return Result{Address: address, URL: "https://" + address}, nil
}

// run executes a command, logging it and its output. Secrets go in env,
// never in args, so they never reach the log.
func (in *Installer) run(env []string, name string, args ...string) (string, error) {
	fmt.Fprintf(in.Log, "$ %s %s\n", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	// One writer for both streams, so exec copies them through a single
	// pipe instead of writing to out from two goroutines at once.
	var out bytes.Buffer
	w := io.MultiWriter(&out, in.Log)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(in.Log, "(%s: %v)\n", name, err)
		return out.String(), fmt.Errorf("%s failed: %w: %s", name, err, lastLines(out.String(), 5))
	}
	return out.String(), nil
}

func (in *Installer) runAll(cmds ...[]string) error {
	for _, c := range cmds {
		if _, err := in.run(nil, c[0], c[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// connect brings up the network the Admin chose in the live system, so the
// platform can be downloaded, and returns the Core's address.
func (in *Installer) connect() (string, error) {
	n := in.Answers.Network
	if n.Mode == Static {
		_, content := networkFile(n)
		// /run/systemd/network takes precedence over the live system's DHCP default.
		if err := os.MkdirAll("/run/systemd/network", 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile("/run/systemd/network/10-"+n.Interface+".network", []byte(content), 0o644); err != nil {
			return "", err
		}
		if err := in.runAll([]string{"networkctl", "reload"}, []string{"networkctl", "reconfigure", n.Interface}); err != nil {
			return "", err
		}
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		if addr := wiredAddress(n); addr != "" {
			return addr, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("no network address after 90 seconds: check the network cable and that your router hands out addresses")
		}
		time.Sleep(2 * time.Second)
	}
}

// wiredAddress is the first IPv4 address on a wired port (the chosen one
// when static), or "".
func wiredAddress(n Network) string {
	out, err := exec.Command("ip", "-json", "-4", "address", "show").Output()
	if err != nil {
		return ""
	}
	var links []struct {
		Ifname   string `json:"ifname"`
		AddrInfo []struct {
			Local string `json:"local"`
		} `json:"addr_info"`
	}
	if json.Unmarshal(out, &links) != nil {
		return ""
	}
	for _, l := range links {
		wired := strings.HasPrefix(l.Ifname, "en") || strings.HasPrefix(l.Ifname, "eth")
		if (n.Mode == Static && l.Ifname != n.Interface) || !wired {
			continue
		}
		for _, a := range l.AddrInfo {
			if ip, err := netip.ParseAddr(a.Local); err == nil && ip.Is4() && !ip.IsLinkLocalUnicast() {
				return a.Local
			}
		}
	}
	return ""
}

func (in *Installer) partition() error {
	disk := in.Answers.Disk
	// Anything still using the disk (an old swap area, say) must let go first.
	in.run(nil, "swapoff", "--all")
	if err := in.runAll(
		[]string{"wipefs", "--all", "--force", disk},
		[]string{"sgdisk", "--zap-all", disk},
		[]string{"sgdisk",
			"--new=1:0:+512M", "--typecode=1:ef00", "--change-name=1:EFI",
			"--new=2:0:+" + SystemSize, "--typecode=2:8304", "--change-name=2:ollinone-system",
			"--new=3:0:0", "--typecode=3:8309", "--change-name=3:ollinone-data",
			disk},
		[]string{"partprobe", disk},
		[]string{"udevadm", "settle"},
	); err != nil {
		return err
	}
	// The kernel lists each partition under the disk in sysfs; wait for
	// udev to create their device nodes.
	name := filepath.Base(disk)
	for wait := 0; ; wait++ {
		found := 0
		for n := 1; n <= 3; n++ {
			matches, _ := filepath.Glob(filepath.Join("/sys/block", name, name+"*", "partition"))
			for _, m := range matches {
				if b, err := os.ReadFile(m); err == nil && strings.TrimSpace(string(b)) == fmt.Sprint(n) {
					dev := "/dev/" + filepath.Base(filepath.Dir(m))
					if _, err := os.Stat(dev); err == nil {
						in.parts[n-1] = dev
						found++
					}
				}
			}
		}
		if found == 3 {
			fmt.Fprintf(in.Log, "partitions: %v\n", in.parts)
			return nil
		}
		if wait == 20 {
			out, _ := exec.Command("lsblk", disk).CombinedOutput()
			return fmt.Errorf("the new partitions did not appear on %s: %s", disk, strings.TrimSpace(string(out)))
		}
		in.run(nil, "udevadm", "settle")
		time.Sleep(500 * time.Millisecond)
	}
}

var recoveryKeyRe = regexp.MustCompile(`[cbdefghijklnrtuv]{8}(-[cbdefghijklnrtuv]{8}){7}`)

func (in *Installer) encrypt() error {
	luks := in.parts[2]
	key := make([]byte, 64)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	// A throwaway key opens the container while it is being set up, and is
	// removed once the lasting keys are enrolled.
	if err := os.WriteFile(in.keyFile, key, 0o600); err != nil {
		return err
	}
	if _, err := in.run(nil, "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", "--label", MapperName, "--key-file", in.keyFile, luks); err != nil {
		return err
	}
	unlock := "--unlock-key-file=" + in.keyFile
	out, err := in.run(nil, "systemd-cryptenroll", unlock, "--recovery-key", luks)
	if err != nil {
		return err
	}
	in.layout.RecoveryKey = recoveryKeyRe.FindString(out)
	if in.layout.RecoveryKey == "" {
		return fmt.Errorf("systemd-cryptenroll did not print a recovery key")
	}
	if in.Machine.TPM {
		// PCR 7 is the Secure Boot state: the disk unlocks only while this
		// machine boots with the same firmware security settings.
		if _, err := in.run(nil, "systemd-cryptenroll", unlock, "--tpm2-device=auto", "--tpm2-pcrs=7", luks); err != nil {
			return err
		}
		in.layout.TPM = true
	} else if _, err := in.run([]string{"NEWPASSWORD=" + in.Answers.Passphrase}, "systemd-cryptenroll", unlock, "--password", luks); err != nil {
		return err
	}
	if err := in.runAll(
		[]string{"cryptsetup", "open", "--key-file", in.keyFile, luks, MapperName},
		[]string{"cryptsetup", "luksRemoveKey", "--batch-mode", luks, in.keyFile},
	); err != nil {
		return err
	}
	in.layout.LUKS, err = in.output("cryptsetup", "luksUUID", luks)
	return err
}

func (in *Installer) format() error {
	if err := in.runAll(
		[]string{"mkfs.vfat", "-F", "32", "-n", "EFI", in.parts[0]},
		[]string{"mkfs.ext4", "-F", "-q", "-L", "ollinone-system", in.parts[1]},
		[]string{"mkfs.ext4", "-F", "-q", "-L", "ollinone-data", "/dev/mapper/" + MapperName},
	); err != nil {
		return err
	}
	for dst, dev := range map[*string]string{&in.layout.EFI: in.parts[0], &in.layout.Root: in.parts[1], &in.layout.Data: "/dev/mapper/" + MapperName} {
		uuid, err := in.output("blkid", "--match-tag", "UUID", "--output", "value", dev)
		if err != nil {
			return err
		}
		*dst = uuid
	}
	return nil
}

func (in *Installer) copySystem() error {
	t := in.target
	if err := in.runAll(
		[]string{"mkdir", "-p", t},
		[]string{"mount", in.parts[1], t},
		[]string{"mkdir", "-p", t + "/boot/efi"},
		[]string{"mount", in.parts[0], t + "/boot/efi"},
	); err != nil {
		return err
	}
	if _, err := in.run(nil, "tar", "--extract", "--zstd", "--file", CoreArchive, "--directory", t,
		"--numeric-owner", "--same-owner", "--preserve-permissions", "--xattrs", "--xattrs-include=*", "--acls"); err != nil {
		return err
	}
	// Mount the data partition where the Core will, so that the platform
	// containers are downloaded straight onto it.
	return in.runAll(
		[]string{"mkdir", "-p", t + DataDir},
		[]string{"mount", "/dev/mapper/" + MapperName, t + DataDir},
		[]string{"mkdir", "-p", t + DataDir + "/docker", t + DockerDir},
		[]string{"chmod", "0710", t + DataDir + "/docker"},
		[]string{"mount", "--bind", t + DataDir + "/docker", t + DockerDir},
	)
}

func (in *Installer) configure(address string) error {
	if err := WriteTargetConfig(in.target, in.Answers, in.layout, address); err != nil {
		return err
	}
	// Name resolution through systemd-resolved, which also answers for
	// <hostname>.local.
	resolv := filepath.Join(in.target, "etc/resolv.conf")
	os.Remove(resolv)
	if err := os.Symlink("../run/systemd/resolve/stub-resolv.conf", resolv); err != nil {
		return err
	}
	// Each Core gets its own machine ID on first boot.
	if err := os.WriteFile(filepath.Join(in.target, "etc/machine-id"), []byte("uninitialized\n"), 0o444); err != nil {
		return err
	}
	// Every Core gets its own SSH host keys; the image has none.
	if _, err := in.run(nil, "ssh-keygen", "-A", "-f", in.target); err != nil {
		return err
	}
	_, err := in.run(nil, "cp", "--recursive", "--no-preserve=ownership", PlatformSource+"/.", filepath.Join(in.target, PlatformDir))
	return err
}

func (in *Installer) bootloader() error {
	t := in.target
	// Private binds, so mounts the live system makes meanwhile (systemd's
	// credentials under /run, say) do not appear inside the target and
	// keep it from unmounting. GRUB does not need /run.
	for _, m := range []string{"/dev", "/dev/pts", "/proc", "/sys", "/sys/firmware/efi/efivars"} {
		if _, err := os.Stat(m); err != nil {
			continue
		}
		if err := in.runAll([]string{"mkdir", "-p", t + m}, []string{"mount", "--bind", "--make-private", m, t + m}); err != nil {
			return err
		}
	}
	// Registering with the firmware fails on some machines; the fallback
	// path below (EFI/BOOT/BOOTX64.EFI) boots them anyway.
	if _, err := in.run(nil, "chroot", t, "grub-install", "--target=x86_64-efi", "--efi-directory=/boot/efi",
		"--bootloader-id=debian", "--uefi-secure-boot"); err != nil {
		in.Say("  The firmware did not accept a boot entry; using the standard fallback instead.\n")
	}
	return in.runAll(
		[]string{"chroot", t, "grub-install", "--target=x86_64-efi", "--efi-directory=/boot/efi",
			"--uefi-secure-boot", "--removable", "--no-nvram"},
		[]string{"chroot", t, "update-grub"},
	)
}

// pullPlatform starts a temporary Docker engine whose storage is the
// installed system's, on the data partition, and pulls the platform
// containers into it.
func (in *Installer) pullPlatform() error {
	sock := "unix://" + dockerDir + ".sock"
	dockerd := exec.Command("dockerd",
		"--data-root", in.target+DockerDir,
		"--exec-root", dockerDir,
		"--pidfile", dockerDir+".pid",
		"--host", sock,
		"--bridge", "none", "--iptables=false", "--ip6tables=false")
	dockerd.Stdout, dockerd.Stderr = in.Log, in.Log
	if err := dockerd.Start(); err != nil {
		return err
	}
	defer func() {
		dockerd.Process.Signal(syscall.SIGTERM)
		dockerd.Wait()
	}()
	dir := filepath.Join(in.target, PlatformDir)
	// A Release's installer pins the platform to that Release's images.
	release, err := releaseEnv(filepath.Join(dir, ReleaseEnvFile))
	if err != nil {
		return err
	}
	env := append([]string{"DOCKER_HOST=" + sock}, release...)
	ready := false
	for i := 0; i < 60 && !ready; i++ {
		_, err := in.run(env, "docker", "version")
		ready = err == nil
		if !ready {
			time.Sleep(time.Second)
		}
	}
	if !ready {
		return fmt.Errorf("the Docker engine did not start")
	}
	for attempt := 1; attempt <= 3; attempt++ {
		if _, err = in.run(env, "docker-compose", "--project-directory", dir, "--project-name", "ollinone", "pull", "--quiet"); err == nil {
			return nil
		}
		in.Say("  Download failed, trying again (%d of 3)...\n", attempt)
		time.Sleep(10 * time.Second)
	}
	return err
}

func (in *Installer) finish() error {
	in.run(nil, "sync")
	if _, err := in.run(nil, "umount", "--recursive", in.target); err != nil {
		return err
	}
	if _, err := in.run(nil, "cryptsetup", "close", MapperName); err != nil {
		return err
	}
	return os.Remove(in.keyFile)
}

// cleanup undoes what a failed install left mounted or open, so the Admin
// can start again.
func (in *Installer) cleanup() {
	if b, err := os.ReadFile(dockerDir + ".pid"); err == nil {
		var pid int
		if _, err := fmt.Sscan(string(b), &pid); err == nil {
			syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	exec.Command("umount", "--recursive", "--lazy", in.target).Run()
	exec.Command("cryptsetup", "close", MapperName).Run()
	if b, err := os.ReadFile(in.keyFile); err == nil {
		os.WriteFile(in.keyFile, make([]byte, len(b)), 0o600)
		os.Remove(in.keyFile)
	}
}

func (in *Installer) output(name string, args ...string) (string, error) {
	fmt.Fprintf(in.Log, "$ %s %s\n", name, strings.Join(args, " "))
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", name, err)
	}
	s := strings.TrimSpace(string(out))
	fmt.Fprintln(in.Log, s)
	return s, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// releaseEnv returns the KEY=VALUE lines of a release env file, which the
// Release workflow puts next to compose.yaml in a Release's installer and
// ollinone-update rewrites at each update. A missing file means none: the
// images are compose.yaml's defaults.
func releaseEnv(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var env []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, _, ok := strings.Cut(line, "="); !ok || k == "" {
			return nil, fmt.Errorf("%s: not KEY=VALUE: %q", path, line)
		}
		env = append(env, line)
	}
	return env, nil
}
