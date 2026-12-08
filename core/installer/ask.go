package installer

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// ErrCancelled is returned when the Admin chooses not to install.
var ErrCancelled = errors.New("installation cancelled")

// Console is the terminal the Admin answers on.
type Console struct {
	in     *bufio.Reader
	out    io.Writer
	secret func() (string, error) // reads a line without echoing it
}

// NewConsole reads plain lines; secrets are echoed. Used by tests and
// whenever input is not a terminal.
func NewConsole(in io.Reader, out io.Writer) *Console {
	c := &Console{in: bufio.NewReader(in), out: out}
	c.secret = c.line
	return c
}

// TerminalConsole reads from a real terminal, hiding secrets as they are typed.
func TerminalConsole(f *os.File) *Console {
	c := NewConsole(f, f)
	if term.IsTerminal(int(f.Fd())) {
		c.secret = func() (string, error) {
			b, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(f)
			return string(b), err
		}
	}
	return c
}

func (c *Console) Printf(format string, args ...any) { fmt.Fprintf(c.out, format, args...) }

func (c *Console) line() (string, error) {
	s, err := c.in.ReadString('\n')
	if err != nil && (s == "" || err != io.EOF) {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func (c *Console) ask(prompt, def string) (string, error) {
	if def != "" {
		c.Printf("%s [%s]: ", prompt, def)
	} else {
		c.Printf("%s: ", prompt)
	}
	s, err := c.line()
	if s == "" {
		s = def
	}
	return s, err
}

// askValid asks until the answer passes check, explaining each refusal.
func (c *Console) askValid(prompt, def string, check func(string) error) (string, error) {
	for {
		s, err := c.ask(prompt, def)
		if err != nil {
			return "", err
		}
		if err := check(s); err != nil {
			c.Printf("%s.\n", capitalize(err.Error()))
			continue
		}
		return s, nil
	}
}

func (c *Console) choose(prompt string, n int) (int, error) {
	for {
		s, err := c.ask(prompt, "1")
		if err != nil {
			return 0, err
		}
		i, convErr := strconv.Atoi(s)
		if convErr == nil && i >= 1 && i <= n {
			return i - 1, nil
		}
		c.Printf("Please type a number from 1 to %d.\n", n)
	}
}

func (c *Console) yes(prompt string) (bool, error) {
	for {
		s, err := c.ask(prompt+" (yes/no)", "")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "yes", "y":
			return true, nil
		case "no", "n":
			return false, nil
		}
		c.Printf("Please type yes or no.\n")
	}
}

// Ask walks the Admin through the installer's questions: the disk to erase,
// the network, the hostname and, without a TPM, a boot passphrase.
func Ask(c *Console, m Machine) (Answers, error) {
	if len(m.Disks) == 0 {
		return Answers{}, fmt.Errorf("no disk of at least %s was found to install OllinOne on", humanSize(MinDiskSize))
	}
	c.Printf("\nWelcome to the OllinOne installer.\n\n")
	c.Printf("This machine will become an OllinOne Core: it will run only OllinOne, and the\n")
	c.Printf("disk you choose will be erased. Everything the Hub and its Apps store goes on\n")
	c.Printf("an encrypted part of that disk.\n")
	for {
		a := Answers{Finish: Reboot}
		var err error
		if a.Disk, err = askDisk(c, m); err != nil {
			return Answers{}, err
		}
		if a.Network, err = askNetwork(c, m); err != nil {
			return Answers{}, err
		}
		if a.Hostname, err = askHostname(c); err != nil {
			return Answers{}, err
		}
		if a.SSHKey, err = askSSHKey(c); err != nil {
			return Answers{}, err
		}
		if a.Passphrase, err = askUnlock(c, m); err != nil {
			return Answers{}, err
		}
		summarize(c, m, a)
		ok, err := c.yes("Erase the disk and install OllinOne now?")
		if err != nil {
			return Answers{}, err
		}
		if ok {
			return a, nil
		}
		c.Printf("\nNothing has been changed. Let's start again.\n")
	}
}

func askDisk(c *Console, m Machine) (string, error) {
	for {
		c.Printf("\nDisks:\n")
		for i, d := range m.Disks {
			c.Printf("  %d) %s\n", i+1, describeDisk(d))
		}
		i, err := c.choose("Install OllinOne on which disk?", len(m.Disks))
		if err != nil {
			return "", err
		}
		d := m.Disks[i]
		c.Printf("\nEverything on %s will be erased.\n", describeDisk(d))
		if len(d.Partitions) == 0 {
			c.Printf("It has no partitions.\n")
		} else {
			c.Printf("It holds:\n")
			for _, p := range d.Partitions {
				c.Printf("  %s\n", describePartition(p))
			}
		}
		s, err := c.ask("Type ERASE to erase it, or press Enter to choose another disk", "")
		if err != nil {
			return "", err
		}
		if s == "ERASE" {
			return d.Path, nil
		}
		if s != "" {
			c.Printf("That was not ERASE, so nothing will be erased.\n")
		}
	}
}

func askNetwork(c *Console, m Machine) (Network, error) {
	c.Printf("\nNetwork:\n  1) Wired, automatic address (DHCP)\n  2) Wired, static address\n")
	i, err := c.choose("How should OllinOne connect?", 2)
	if err != nil || i == 0 {
		return Network{Mode: DHCP}, err
	}
	if len(m.Wired) == 0 {
		c.Printf("No wired network port was found, so OllinOne will use an automatic address.\n")
		return Network{Mode: DHCP}, nil
	}
	n := Network{Mode: Static}
	c.Printf("\nWired ports:\n")
	for i, nic := range m.Wired {
		state := "no cable"
		if nic.Carrier {
			state = "connected"
		}
		c.Printf("  %d) %s (%s)\n", i+1, nic.Name, state)
	}
	if i, err = c.choose("Which port?", len(m.Wired)); err != nil {
		return n, err
	}
	n.Interface = m.Wired[i].Name
	var prefix netip.Prefix
	n.Address, err = c.askValid("Address with its network size, like 192.168.1.20/24", "", func(s string) (err error) {
		prefix, err = checkAddress(s)
		return err
	})
	if err != nil {
		return n, err
	}
	n.Gateway, err = c.askValid("Gateway (your router), like 192.168.1.1", "", func(s string) error {
		return checkGateway(prefix, s)
	})
	if err != nil {
		return n, err
	}
	dns, err := c.askValid("DNS servers, separated by commas", n.Gateway, func(s string) error {
		return checkDNS(splitList(s))
	})
	n.DNS = splitList(dns)
	return n, err
}

func askHostname(c *Console) (string, error) {
	c.Printf("\nThe hostname is this machine's name on your network: the Hub will be at\nhttps://<hostname>.local\n")
	return c.askValid("Hostname", DefaultHostname, CheckHostname)
}

func askSSHKey(c *Console) (string, error) {
	c.Printf("\nFor repairs, OllinOne can let one SSH key log in as root (passwords never can).\n")
	return c.askValid("Paste an SSH public key, or press Enter to skip", "", func(k string) error {
		if k == "" {
			return nil
		}
		return CheckSSHKey(k)
	})
}

// askUnlock tells the Admin how the disk will be unlocked at boot and, when
// there is no TPM, asks for the boot passphrase.
func askUnlock(c *Console, m Machine) (string, error) {
	if m.TPM {
		c.Printf("\nThis machine has a TPM, so the encrypted data will unlock by itself when the\nmachine starts. If the disk is taken out of this machine, the data cannot be read.\n")
		if !m.SecureBoot {
			c.Printf("\nSecure Boot is off. The data will still unlock by itself, but someone who can\n")
			c.Printf("start this machine could then boot other software and read it. We strongly\n")
			c.Printf("recommend you turn Secure Boot on in the firmware settings and start the\n")
			c.Printf("installer again.\n")
		}
		c.Printf("If the machine's firmware or Secure Boot settings change, the data will not\n")
		c.Printf("unlock by itself; type the disk recovery key from your Recovery Kit instead.\n")
		return "", nil
	}
	c.Printf("\nThis machine has no TPM (or it is turned off in the firmware settings).\n")
	c.Printf("Without one, the encrypted data cannot unlock by itself: someone will have to type a\n")
	c.Printf("boot passphrase at this machine every time it starts, including after a power\n")
	c.Printf("cut, and OllinOne will be unreachable until they do.\n")
	c.Printf("To unlock automatically instead, turn the TPM on in the firmware settings and\nstart the installer again.\n")
	ok, err := c.yes("Continue with a boot passphrase?")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrCancelled
	}
	for {
		c.Printf("Boot passphrase (at least %d characters): ", MinPassphrase)
		p, err := c.secret()
		if err != nil {
			return "", err
		}
		if err := CheckPassphrase(p); err != nil {
			c.Printf("%s.\n", capitalize(err.Error()))
			continue
		}
		c.Printf("Type it again: ")
		again, err := c.secret()
		if err != nil {
			return "", err
		}
		if again != p {
			c.Printf("The passphrases did not match.\n")
			continue
		}
		return p, nil
	}
}

func summarize(c *Console, m Machine, a Answers) {
	c.Printf("\nReady to install:\n")
	c.Printf("  Disk to erase:  %s\n", describeDisk(*m.Disk(a.Disk)))
	if a.Network.Mode == Static {
		c.Printf("  Network:        %s, static %s via %s, DNS %s\n", a.Network.Interface, a.Network.Address, a.Network.Gateway, strings.Join(a.Network.DNS, ", "))
	} else {
		c.Printf("  Network:        wired, automatic address\n")
	}
	c.Printf("  Hostname:       %s\n", a.Hostname)
	if a.SSHKey != "" {
		c.Printf("  SSH for repairs: key %s\n", strings.Fields(a.SSHKey)[0])
	} else {
		c.Printf("  SSH for repairs: no key\n")
	}
	if m.TPM {
		c.Printf("  Disk unlock:    automatic, by the TPM\n")
		if !m.SecureBoot {
			c.Printf("                  (Secure Boot is off: we recommend you turn it on)\n")
		}
	} else {
		c.Printf("  Disk unlock:    boot passphrase\n")
	}
}

func describeDisk(d Disk) string {
	model := d.Model
	if model == "" {
		model = "unknown model"
	}
	return fmt.Sprintf("%s  %s  %s", d.Path, model, humanSize(d.Size))
}

func describePartition(p Partition) string {
	s := fmt.Sprintf("%s  %s", p.Path, humanSize(p.Size))
	if p.FSType != "" {
		s += "  " + p.FSType
	}
	if p.Label != "" {
		s += "  \"" + p.Label + "\""
	}
	return s
}

// humanSize uses decimal units, as disk makers do.
func humanSize(b int64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB"}
	f, i := float64(b), 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if f >= 100 || i == 0 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
