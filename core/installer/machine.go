package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Machine is what the installer knows about the hardware it is running on.
type Machine struct {
	Disks []Disk // disks OllinOne may be installed on (never the thumbstick)
	Wired []NIC
	TPM   bool // a TPM 2.0 the disk can be bound to
	// SecureBoot is on. The TPM unlocks the data partition only while the
	// Secure Boot state is unchanged, which protects it only when it is on.
	SecureBoot bool
}

type Disk struct {
	Path       string
	Model      string
	Size       int64 // bytes
	Partitions []Partition
}

type Partition struct {
	Path   string
	Size   int64
	FSType string
	Label  string
}

type NIC struct {
	Name    string
	Carrier bool // a cable is plugged in and linked
}

func (m Machine) Disk(path string) *Disk {
	for i := range m.Disks {
		if m.Disks[i].Path == path {
			return &m.Disks[i]
		}
	}
	return nil
}

// MinDiskSize is the smallest disk the installer offers.
const MinDiskSize = 32 << 30

// Probe inspects the running system. bootMedium is the block device the
// installer itself was booted from, which is never offered as a target.
func Probe() (Machine, error) {
	var m Machine
	disks, err := probeDisks(bootDevice())
	if err != nil {
		return m, err
	}
	m.Disks = disks
	m.Wired = probeWired()
	m.TPM = probeTPM()
	m.SecureBoot = probeSecureBoot()
	return m, nil
}

type lsblkDevice struct {
	Path     string        `json:"path"`
	Type     string        `json:"type"`
	Size     int64         `json:"size"`
	Model    string        `json:"model"`
	FSType   string        `json:"fstype"`
	Label    string        `json:"label"`
	PartLab  string        `json:"partlabel"`
	RO       bool          `json:"ro"`
	Children []lsblkDevice `json:"children"`
}

func probeDisks(exclude string) ([]Disk, error) {
	out, err := exec.Command("lsblk", "--json", "--bytes", "--output", "PATH,TYPE,SIZE,MODEL,FSTYPE,LABEL,PARTLABEL,RO").Output()
	if err != nil {
		return nil, fmt.Errorf("listing disks: %w", err)
	}
	var parsed struct {
		Blockdevices []lsblkDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("listing disks: %w", err)
	}
	var disks []Disk
	for _, d := range parsed.Blockdevices {
		if d.Type != "disk" || d.RO || d.Size < MinDiskSize || d.Path == exclude ||
			strings.HasPrefix(d.Path, "/dev/zram") {
			continue
		}
		disk := Disk{Path: d.Path, Model: strings.TrimSpace(d.Model), Size: d.Size}
		for _, p := range d.Children {
			label := p.Label
			if label == "" {
				label = p.PartLab
			}
			disk.Partitions = append(disk.Partitions, Partition{Path: p.Path, Size: p.Size, FSType: p.FSType, Label: label})
		}
		disks = append(disks, disk)
	}
	return disks, nil
}

// bootDevice is the whole disk holding the live medium, or "" if unknown.
func bootDevice() string {
	src, err := exec.Command("findmnt", "--noheadings", "--output", "SOURCE", LiveMedium).Output()
	if err != nil {
		return ""
	}
	dev := strings.TrimSpace(string(src))
	parent, err := exec.Command("lsblk", "--noheadings", "--nodeps", "--output", "PKNAME", dev).Output()
	if err == nil && strings.TrimSpace(string(parent)) != "" {
		return "/dev/" + strings.TrimSpace(string(parent))
	}
	return dev
}

func probeWired() []NIC {
	var nics []NIC
	entries, _ := os.ReadDir("/sys/class/net")
	for _, e := range entries {
		dir := filepath.Join("/sys/class/net", e.Name())
		if !isWired(e.Name(), dir) {
			continue
		}
		carrier, _ := os.ReadFile(filepath.Join(dir, "carrier"))
		nics = append(nics, NIC{Name: e.Name(), Carrier: strings.TrimSpace(string(carrier)) == "1"})
	}
	return nics
}

// isWired is true for physical Ethernet ports: type 1 (ARPHRD_ETHER), backed
// by a device, and not wireless.
func isWired(name, dir string) bool {
	typ, _ := os.ReadFile(filepath.Join(dir, "type"))
	if strings.TrimSpace(string(typ)) != "1" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
		return false
	}
	return true
}

func probeTPM() bool {
	v, err := os.ReadFile("/sys/class/tpm/tpm0/tpm_version_major")
	return err == nil && strings.TrimSpace(string(v)) == "2"
}

// probeSecureBoot reads the SecureBoot EFI variable: 4 attribute bytes, then
// 1 when Secure Boot is on.
func probeSecureBoot() bool {
	v, err := os.ReadFile("/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c")
	return err == nil && len(v) == 5 && v[4] == 1
}
