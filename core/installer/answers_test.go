package installer

import (
	"strings"
	"testing"
)

// A machine with one wired NIC and two disks, one of them the thumbstick.
func testMachine(tpm bool) Machine {
	return Machine{
		Disks: []Disk{
			{Path: "/dev/sda", Model: "Samsung SSD 860", Size: 500107862016, Partitions: []Partition{
				{Path: "/dev/sda1", Size: 536870912, FSType: "vfat", Label: "EFI"},
				{Path: "/dev/sda2", Size: 499570991104, FSType: "ntfs", Label: "Windows"},
			}},
			{Path: "/dev/nvme0n1", Model: "PM991 NVMe", Size: 256060514304},
		},
		Wired:      []NIC{{Name: "eno1", Carrier: true}},
		TPM:        tpm,
		SecureBoot: true,
	}
}

func TestAnswerFileWithDHCPAndTPM(t *testing.T) {
	a, err := ParseAnswerFile(strings.NewReader(`
# unattended install for the e2e test
disk = /dev/sda
erase = /dev/sda
network = dhcp
hostname = den-server
finish = poweroff
`), testMachine(true))
	if err != nil {
		t.Fatal(err)
	}
	want := Answers{Disk: "/dev/sda", Network: Network{Mode: DHCP}, Hostname: "den-server", Finish: PowerOff}
	if !a.Equal(want) {
		t.Fatalf("got %+v, want %+v", a, want)
	}
}

func TestAnswerFileWithStaticAddress(t *testing.T) {
	a, err := ParseAnswerFile(strings.NewReader(`
disk = /dev/nvme0n1
erase = /dev/nvme0n1
network = static
interface = eno1
address = 192.168.1.20/24
gateway = 192.168.1.1
dns = 1.1.1.1, 9.9.9.9
`), testMachine(true))
	if err != nil {
		t.Fatal(err)
	}
	want := Answers{
		Disk:     "/dev/nvme0n1",
		Network:  Network{Mode: Static, Interface: "eno1", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1", "9.9.9.9"}},
		Hostname: "ollinone",
		Finish:   Reboot,
	}
	if !a.Equal(want) {
		t.Fatalf("got %+v, want %+v", a, want)
	}
}

func TestAnswerFileRefusals(t *testing.T) {
	cases := map[string]string{
		"erase must repeat the disk":  "disk = /dev/sda\nerase = /dev/nvme0n1\n",
		"erase is required":           "disk = /dev/sda\n",
		"unknown disk":                "disk = /dev/sdz\nerase = /dev/sdz\n",
		"bad hostname":                "disk = /dev/sda\nerase = /dev/sda\nhostname = Den_Server\n",
		"static needs an address":     "disk = /dev/sda\nerase = /dev/sda\nnetwork = static\ninterface = eno1\ngateway = 192.168.1.1\n",
		"static needs a known NIC":    "disk = /dev/sda\nerase = /dev/sda\nnetwork = static\ninterface = eth9\naddress = 192.168.1.20/24\ngateway = 192.168.1.1\n",
		"gateway outside the network": "disk = /dev/sda\nerase = /dev/sda\nnetwork = static\ninterface = eno1\naddress = 192.168.1.20/24\ngateway = 10.0.0.1\n",
		"bad SSH key":                 "disk = /dev/sda\nerase = /dev/sda\nssh_key = hunter2\n",
		"unknown key":                 "disk = /dev/sda\nerase = /dev/sda\ncolour = blue\n",
		"no TPM needs a passphrase":   "disk = /dev/sda\nerase = /dev/sda\n",
		"passphrase too short":        "disk = /dev/sda\nerase = /dev/sda\npassphrase = short\n",
	}
	for name, file := range cases {
		t.Run(name, func(t *testing.T) {
			tpm := !strings.HasPrefix(name, "no TPM") && !strings.HasPrefix(name, "passphrase")
			if _, err := ParseAnswerFile(strings.NewReader(file), testMachine(tpm)); err == nil {
				t.Fatal("expected the answer file to be refused")
			}
		})
	}
}

func TestAnswerFileWithoutTPMUsesThePassphrase(t *testing.T) {
	a, err := ParseAnswerFile(strings.NewReader("disk = /dev/sda\nerase = /dev/sda\npassphrase = correct horse battery\n"), testMachine(false))
	if err != nil {
		t.Fatal(err)
	}
	if a.Passphrase != "correct horse battery" {
		t.Fatalf("passphrase = %q", a.Passphrase)
	}
}

func TestAnswerFileWithAnSSHKey(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGb0kZ3n0yq1ZgS8xkq3c3QW1m0b2sXJp3f0uVt3lYxQ ci"
	a, err := ParseAnswerFile(strings.NewReader("disk = /dev/sda\nerase = /dev/sda\nssh_key = "+key+"\n"), testMachine(true))
	if err != nil {
		t.Fatal(err)
	}
	if a.SSHKey != key {
		t.Fatalf("SSH key = %q", a.SSHKey)
	}
}
