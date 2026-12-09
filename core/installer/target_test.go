package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testLayout = Layout{
	EFI:         "ABCD-1234",
	Root:        "22222222-2222-2222-2222-222222222222",
	LUKS:        "11111111-1111-1111-1111-111111111111",
	Data:        "33333333-3333-3333-3333-333333333333",
	RecoveryKey: "fhhrkbnc-ttrdjnul-jktcuvth-ekrdtfli-lhtcgkkv-bbhjcbgn-ikvlnbnu-bdrnndkh",
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func contains(t *testing.T, root, path string, want ...string) {
	t.Helper()
	got := read(t, root, path)
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s does not contain %q:\n%s", path, w, got)
		}
	}
}

func TestTargetWithDHCPAndTPM(t *testing.T) {
	root := t.TempDir()
	a := Answers{Disk: "/dev/sda", Network: Network{Mode: DHCP}, Hostname: "den"}
	l := testLayout
	l.TPM = true
	os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	os.WriteFile(filepath.Join(root, "etc/group"), []byte("root:x:0:\ndocker:x:104:\n"), 0o644)
	if err := WriteTargetConfig(root, a, l, "192.168.1.57"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "etc/hostname"); got != "den\n" {
		t.Errorf("hostname = %q", got)
	}
	contains(t, root, "etc/hosts", "127.0.1.1\tden")
	contains(t, root, "etc/systemd/network/50-wired.network", "Name=en* eth*", "DHCP=yes")
	contains(t, root, "etc/fstab",
		"UUID=22222222-2222-2222-2222-222222222222\t/\text4",
		"UUID=ABCD-1234\t/boot/efi\tvfat",
		"UUID=33333333-3333-3333-3333-333333333333\t/var/lib/ollinone\text4",
		"/var/lib/ollinone/docker\t/var/lib/docker\tnone\tbind,x-systemd.requires-mounts-for=/var/lib/ollinone")
	contains(t, root, "etc/crypttab", "ollinone-data\tUUID=11111111-1111-1111-1111-111111111111\tnone\tluks,discard,tpm2-device=auto")
	contains(t, root, "opt/ollinone/.env",
		"OLLINONE_HUB_HOSTS=den.local,192.168.1.57\n",
		"OLLINONE_CORE_DIR=/var/lib/ollinone/core\n",
		"OLLINONE_DOCKER_GID=104\n")

	key := filepath.Join(root, "var/lib/ollinone/core/disk-recovery-key")
	if got := read(t, root, "var/lib/ollinone/core/disk-recovery-key"); got != testLayout.RecoveryKey+"\n" {
		t.Errorf("recovery key file = %q", got)
	}
	if fi, err := os.Stat(key); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("recovery key mode = %v, %v; want 0640", fi.Mode().Perm(), err)
	}
}

func TestEachCoreGetsItsOwnDatabasePassword(t *testing.T) {
	password := func() string {
		root := t.TempDir()
		if err := WriteTargetConfig(root, Answers{Network: Network{Mode: DHCP}, Hostname: "den"}, testLayout, "192.168.1.57"); err != nil {
			t.Fatal(err)
		}
		fi, _ := os.Stat(filepath.Join(root, "opt/ollinone/.env"))
		if fi.Mode().Perm() != 0o600 {
			t.Errorf(".env mode = %v; it holds a password, so want 0600", fi.Mode().Perm())
		}
		for _, line := range strings.Split(read(t, root, "opt/ollinone/.env"), "\n") {
			if p, ok := strings.CutPrefix(line, "OLLINONE_DB_PASSWORD="); ok {
				return p
			}
		}
		t.Fatal("no OLLINONE_DB_PASSWORD in .env")
		return ""
	}
	a, b := password(), password()
	if len(a) < 32 || a == b || a == "hub" {
		t.Fatalf("passwords %q and %q should be long and different", a, b)
	}
}

func TestTargetWithStaticAddressAndPassphrase(t *testing.T) {
	root := t.TempDir()
	a := Answers{
		Disk:       "/dev/sda",
		Network:    Network{Mode: Static, Interface: "eno1", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1", "9.9.9.9"}},
		Hostname:   "ollinone",
		Passphrase: "correct horse",
	}
	if err := WriteTargetConfig(root, a, testLayout, "192.168.1.20"); err != nil {
		t.Fatal(err)
	}
	contains(t, root, "etc/systemd/network/10-eno1.network",
		"Name=eno1", "Address=192.168.1.20/24", "Gateway=192.168.1.1", "DNS=1.1.1.1\n", "DNS=9.9.9.9\n")
	if _, err := os.Stat(filepath.Join(root, "etc/systemd/network/50-wired.network")); err == nil {
		t.Error("a static address should not also ask for DHCP")
	}
	// Without a TPM the boot must not wait for one.
	contains(t, root, "etc/crypttab", "\tnone\tluks,discard\n")
	for _, f := range []string{"etc/crypttab", "etc/fstab", "opt/ollinone/.env"} {
		if strings.Contains(read(t, root, f), "correct horse") {
			t.Errorf("%s holds the boot passphrase", f)
		}
	}
}

func TestTargetAllowsOnlyTheAdminsSSHKey(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGb0kZ3n0yq1ZgS8xkq3c3QW1m0b2sXJp3f0uVt3lYxQ garrett@laptop"
	root := t.TempDir()
	a := Answers{Network: Network{Mode: DHCP}, Hostname: "den", SSHKey: key}
	if err := WriteTargetConfig(root, a, testLayout, "192.168.1.57"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "root/.ssh/authorized_keys"); got != key+"\n" {
		t.Errorf("authorized_keys = %q", got)
	}
	for path, want := range map[string]os.FileMode{"root/.ssh": 0o700, "root/.ssh/authorized_keys": 0o600} {
		if fi, err := os.Stat(filepath.Join(root, path)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, %v; want %v", path, fi.Mode().Perm(), err, want)
		}
	}

	root = t.TempDir()
	a.SSHKey = ""
	if err := WriteTargetConfig(root, a, testLayout, "192.168.1.57"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "root/.ssh/authorized_keys")); err == nil {
		t.Error("without a key nobody may log in over SSH")
	}
}
