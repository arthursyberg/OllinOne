package installer

import (
	"bytes"
	"strings"
	"testing"
)

func ask(t *testing.T, m Machine, input ...string) (Answers, string, error) {
	t.Helper()
	var out bytes.Buffer
	a, err := Ask(NewConsole(strings.NewReader(strings.Join(input, "\n")+"\n"), &out), m)
	return a, out.String(), err
}

func TestAskWithDefaultsOnAMachineWithATPM(t *testing.T) {
	a, out, err := ask(t, testMachine(true),
		"",      // disk: first
		"ERASE", // confirm
		"",      // network: wired, automatic
		"",      // hostname: default
		"",      // no SSH key
		"yes",   // install
	)
	if err != nil {
		t.Fatal(err)
	}
	want := Answers{Disk: "/dev/sda", Network: Network{Mode: DHCP}, Hostname: "ollinone", Finish: Reboot}
	if !a.Equal(want) {
		t.Fatalf("got %+v, want %+v", a, want)
	}
	for _, s := range []string{"Samsung SSD 860", "500 GB", "Windows", "ntfs", "unlock by itself"} {
		if !strings.Contains(out, s) {
			t.Errorf("output does not mention %q:\n%s", s, out)
		}
	}
}

func TestAskShowsWhatWillBeErasedAndLetsTheAdminChooseAgain(t *testing.T) {
	a, out, err := ask(t, testMachine(true),
		"1", "", // sda, then back out
		"2", "erase", // nvme, but not confirmed
		"2", "ERASE",
		"", "", "", "yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	if a.Disk != "/dev/nvme0n1" {
		t.Fatalf("disk = %s", a.Disk)
	}
	if !strings.Contains(out, "PM991 NVMe") || !strings.Contains(out, "no partitions") {
		t.Errorf("the empty disk should be described as such:\n%s", out)
	}
}

func TestAskWithoutATPMExplainsAndAsksForABootPassphrase(t *testing.T) {
	a, out, err := ask(t, testMachine(false),
		"", "ERASE", "", "den", "",
		"yes",            // continue with a passphrase
		"short", "short", // too short
		"correct horse", "corect horse", // mismatch
		"correct horse", "correct horse",
		"yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	if a.Passphrase != "correct horse" || a.Hostname != "den" {
		t.Fatalf("got %+v", a)
	}
	for _, s := range []string{"no TPM", "every time it starts", "at least 8", "did not match"} {
		if !strings.Contains(out, s) {
			t.Errorf("output does not say %q:\n%s", s, out)
		}
	}
}

func TestAskWithoutATPMCanStopTheInstall(t *testing.T) {
	_, _, err := ask(t, testMachine(false), "", "ERASE", "", "", "", "no")
	if err != ErrCancelled {
		t.Fatalf("err = %v, want ErrCancelled", err)
	}
}

func TestAskForAStaticAddress(t *testing.T) {
	a, out, err := ask(t, testMachine(true),
		"", "ERASE",
		"2",                // static
		"",                 // interface: the only one
		"192.168.1.300/24", // invalid
		"192.168.1.20/24",
		"10.0.0.1", // gateway off the network
		"192.168.1.1",
		"", // DNS: the gateway
		"", // hostname
		"", // no SSH key
		"yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	want := Network{Mode: Static, Interface: "eno1", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1"}}
	if !(Answers{Network: a.Network}).Equal(Answers{Network: want}) {
		t.Fatalf("network = %+v, want %+v", a.Network, want)
	}
	if !strings.Contains(out, "not on the network") {
		t.Errorf("the bad gateway should be explained:\n%s", out)
	}
}

func TestAskStartsOverWhenTheAdminDoesNotConfirm(t *testing.T) {
	a, _, err := ask(t, testMachine(true),
		"", "ERASE", "", "first", "", "no",
		"2", "ERASE", "", "second", "", "yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	if a.Disk != "/dev/nvme0n1" || a.Hostname != "second" {
		t.Fatalf("got %+v", a)
	}
}

func TestAskWithNoDisk(t *testing.T) {
	m := testMachine(true)
	m.Disks = nil
	if _, _, err := ask(t, m); err == nil {
		t.Fatal("expected an error when there is no disk to install on")
	}
}

func TestAskForAnSSHKeyForRepairs(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGb0kZ3n0yq1ZgS8xkq3c3QW1m0b2sXJp3f0uVt3lYxQ garrett@laptop"
	a, out, err := ask(t, testMachine(true),
		"", "ERASE", "", "",
		"hunter2", // not a key
		key,
		"yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	if a.SSHKey != key {
		t.Fatalf("SSH key = %q", a.SSHKey)
	}
	if !strings.Contains(out, "not an SSH public key") {
		t.Errorf("a wrong key should be explained:\n%s", out)
	}
}

func TestAskRecommendsSecureBootWhenItIsOff(t *testing.T) {
	m := testMachine(true)
	m.SecureBoot = false
	_, out, err := ask(t, m, "", "ERASE", "", "", "", "yes")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Secure Boot is off") || !strings.Contains(out, "turn Secure Boot on") {
		t.Errorf("output should recommend turning Secure Boot on:\n%s", out)
	}
	_, out, _ = ask(t, testMachine(true), "", "ERASE", "", "", "", "yes")
	if strings.Contains(out, "Secure Boot is off") {
		t.Errorf("Secure Boot is on, yet the output says it is off:\n%s", out)
	}
}
