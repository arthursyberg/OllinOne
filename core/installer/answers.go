package installer

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// NetworkMode is how the Core gets its address on the home network.
type NetworkMode string

const (
	DHCP   NetworkMode = "dhcp"
	Static NetworkMode = "static"
)

// Network is the Admin's network choice. With DHCP every wired port asks
// for an address; with Static, Interface gets Address and Gateway.
type Network struct {
	Mode      NetworkMode
	Interface string
	Address   string // CIDR, e.g. 192.168.1.20/24
	Gateway   string
	DNS       []string
}

// Finish is what the installer does once the Core is installed.
type Finish string

const (
	Reboot   Finish = "reboot"
	PowerOff Finish = "poweroff"
)

// Answers is everything the installer needs from the Admin, whether they
// came from the terminal or from an answer file.
type Answers struct {
	Disk       string
	Network    Network
	Hostname   string
	Passphrase string // boot passphrase, used only when there is no TPM
	SSHKey     string // public key allowed to log in over SSH for repairs; may be empty
	Finish     Finish
	SerialLog  bool // also write progress to the first serial port
}

const DefaultHostname = "ollinone"

// MinPassphrase is the shortest boot passphrase the installer accepts.
const MinPassphrase = 8

func (a Answers) Equal(b Answers) bool {
	return a.Disk == b.Disk && a.Hostname == b.Hostname && a.Passphrase == b.Passphrase && a.SSHKey == b.SSHKey &&
		a.Finish == b.Finish && a.SerialLog == b.SerialLog &&
		a.Network.Mode == b.Network.Mode && a.Network.Interface == b.Network.Interface &&
		a.Network.Address == b.Network.Address && a.Network.Gateway == b.Network.Gateway &&
		slices.Equal(a.Network.DNS, b.Network.DNS)
}

// ParseAnswerFile reads an unattended install's answers ("key = value"
// lines, # comments) and checks them against the machine. Erasing a disk
// needs "erase" to repeat the disk's path.
func ParseAnswerFile(r io.Reader, m Machine) (Answers, error) {
	a := Answers{Network: Network{Mode: DHCP}, Hostname: DefaultHostname, Finish: Reboot}
	var erase string
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Answers{}, fmt.Errorf("answer file line %d: expected key = value", n)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "disk":
			a.Disk = value
		case "erase":
			erase = value
		case "network":
			a.Network.Mode = NetworkMode(value)
		case "interface":
			a.Network.Interface = value
		case "address":
			a.Network.Address = value
		case "gateway":
			a.Network.Gateway = value
		case "dns":
			a.Network.DNS = splitList(value)
		case "hostname":
			a.Hostname = value
		case "passphrase":
			a.Passphrase = value
		case "ssh_key":
			a.SSHKey = value
		case "finish":
			a.Finish = Finish(value)
		case "serial_log":
			a.SerialLog = value == "yes" || value == "true"
		default:
			return Answers{}, fmt.Errorf("answer file line %d: unknown key %q", n, key)
		}
	}
	if err := sc.Err(); err != nil {
		return Answers{}, err
	}
	if a.Disk == "" {
		return Answers{}, fmt.Errorf("answer file: disk is required")
	}
	if erase != a.Disk {
		return Answers{}, fmt.Errorf("answer file: erase must repeat the disk (%s) to confirm it will be erased", a.Disk)
	}
	if a.Finish != Reboot && a.Finish != PowerOff {
		return Answers{}, fmt.Errorf("answer file: finish must be reboot or poweroff")
	}
	if err := a.Check(m); err != nil {
		return Answers{}, fmt.Errorf("answer file: %w", err)
	}
	return a, nil
}

// Check refuses answers that cannot be installed on this machine.
func (a Answers) Check(m Machine) error {
	if m.Disk(a.Disk) == nil {
		return fmt.Errorf("%s is not a disk OllinOne can be installed on", a.Disk)
	}
	if err := CheckHostname(a.Hostname); err != nil {
		return err
	}
	if err := a.Network.Check(m); err != nil {
		return err
	}
	if a.SSHKey != "" {
		if err := CheckSSHKey(a.SSHKey); err != nil {
			return err
		}
	}
	if !m.TPM {
		if err := CheckPassphrase(a.Passphrase); err != nil {
			return fmt.Errorf("this machine has no TPM, so a boot passphrase is needed: %w", err)
		}
	}
	return nil
}

func (n Network) Check(m Machine) error {
	switch n.Mode {
	case DHCP:
		return nil
	case Static:
	default:
		return fmt.Errorf("network must be dhcp or static")
	}
	if !slices.ContainsFunc(m.Wired, func(nic NIC) bool { return nic.Name == n.Interface }) {
		return fmt.Errorf("%q is not a wired network port on this machine", n.Interface)
	}
	prefix, err := checkAddress(n.Address)
	if err != nil {
		return err
	}
	if err := checkGateway(prefix, n.Gateway); err != nil {
		return err
	}
	return checkDNS(n.DNS)
}

func checkAddress(s string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(s)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return prefix, fmt.Errorf("the address must be an IPv4 address with its network size, like 192.168.1.20/24")
	}
	return prefix, nil
}

func checkGateway(prefix netip.Prefix, s string) error {
	gw, err := netip.ParseAddr(s)
	if err != nil || !gw.Is4() {
		return fmt.Errorf("the gateway must be an IPv4 address, like 192.168.1.1")
	}
	if !prefix.Masked().Contains(gw) || gw == prefix.Addr() {
		return fmt.Errorf("the gateway %s is not on the network %s", s, prefix.Masked())
	}
	return nil
}

func checkDNS(servers []string) error {
	for _, d := range servers {
		if _, err := netip.ParseAddr(d); err != nil {
			return fmt.Errorf("the DNS server %q is not an IP address", d)
		}
	}
	return nil
}

var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// CheckHostname accepts a single lowercase DNS label, since the Hub is
// reached as <hostname>.local.
func CheckHostname(h string) error {
	if !hostnameRe.MatchString(h) {
		return fmt.Errorf("the hostname %q must be 1 to 63 lowercase letters, digits or hyphens, not starting or ending with a hyphen", h)
	}
	return nil
}

func CheckPassphrase(p string) error {
	if len([]rune(p)) < MinPassphrase {
		return fmt.Errorf("the passphrase must be at least %d characters", MinPassphrase)
	}
	return nil
}

var sshKeyRe = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/]{40,}={0,3}( [^\n]*)?$`)

// CheckSSHKey accepts one OpenSSH public key line, as in id_ed25519.pub.
func CheckSSHKey(k string) error {
	if !sshKeyRe.MatchString(k) {
		return fmt.Errorf("that is not an SSH public key: paste one whole line from a .pub file, starting with ssh-ed25519, ssh-rsa or ecdsa-sha2")
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, f)
	}
	return out
}
