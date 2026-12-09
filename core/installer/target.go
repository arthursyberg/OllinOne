package installer

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Paths on the installed Core that the Hub relies on.
const (
	PlatformDir     = "/opt/ollinone"     // holds compose.yaml and .env
	ReleaseEnvFile  = "release.env"       // in PlatformDir: the running Release's images
	DataDir         = "/var/lib/ollinone" // the Hub's state and App Data
	RecoveryKeyFile = DataDir + "/core/disk-recovery-key"
	// SSHDir is the one Core directory the Hub may write: it holds the
	// SSH key for repairs, which sshd reads (see sshd_config.d/ollinone.conf).
	SSHDir     = DataDir + "/ssh"
	MapperName = "ollinone-data"
	// DockerDir is kept on the encrypted data partition too, since
	// containers' writable layers and logs can hold App Data.
	DockerDir = "/var/lib/docker"
	// HubGID is the group the Hub container runs as; it may read the
	// recovery key to put it in the Recovery Kit.
	HubGID = 10001
	// HubUID is the user the Hub container runs as; it owns SSHDir.
	HubUID = 10001
)

// Layout is what partitioning and encryption produced on the target disk:
// an EFI system partition, an unencrypted system partition, and the
// encrypted data partition mounted at DataDir.
type Layout struct {
	EFI         string // UUID of the EFI system partition
	Root        string // UUID of the system's root filesystem
	LUKS        string // UUID of the data partition's LUKS container
	Data        string // UUID of the filesystem inside it
	TPM         bool   // the disk unlocks through the TPM
	RecoveryKey string
}

// WriteTargetConfig writes the machine-specific configuration into the
// installed system mounted at root. address is the Core's IPv4 address on
// the home network, which the Hub's certificate covers.
func WriteTargetConfig(root string, a Answers, l Layout, address string) error {
	dbPassword, err := randomSecret()
	if err != nil {
		return err
	}
	// The Hub reaches the Docker socket through the docker group, whose
	// id Debian picks when it installs docker.io.
	dockerGID := ""
	if gid, ok := groupID(filepath.Join(root, "etc/group"), "docker"); ok {
		dockerGID = "OLLINONE_DOCKER_GID=" + gid + "\n"
	}
	unlock := "discard"
	if l.TPM {
		unlock += ",tpm2-device=auto"
	}
	files := []struct {
		path, content string
		mode          os.FileMode
	}{
		{"etc/hostname", a.Hostname + "\n", 0o644},
		{"etc/hosts", fmt.Sprintf("127.0.0.1\tlocalhost\n127.0.1.1\t%s\n::1\tlocalhost ip6-localhost ip6-loopback\n", a.Hostname), 0o644},
		{"etc/fstab", fmt.Sprintf("# <file system>\t<mount point>\t<type>\t<options>\t<dump>\t<pass>\n"+
			"UUID=%s\t/\text4\terrors=remount-ro\t0\t1\n"+
			"UUID=%s\t/boot/efi\tvfat\tumask=0077\t0\t1\n"+
			"UUID=%s\t%s\text4\tdefaults\t0\t2\n"+
			"%s/docker\t%s\tnone\tbind,x-systemd.requires-mounts-for=%s\t0\t0\n",
			l.Root, l.EFI, l.Data, DataDir, DataDir, DockerDir, DataDir), 0o644},
		// systemd-cryptsetup opens the data partition at boot, through the
		// TPM or by asking for the passphrase on the console.
		{"etc/crypttab", fmt.Sprintf("# <target name>\t<source device>\t<key file>\t<options>\n%s\tUUID=%s\tnone\tluks,%s\n", MapperName, l.LUKS, unlock), 0o644},
		// Read by docker-compose for deploy/compose.yaml (the Hub's).
		{strings.TrimPrefix(PlatformDir, "/") + "/.env", fmt.Sprintf(
			"OLLINONE_HUB_HOSTS=%s.local,%s\nOLLINONE_CORE_DIR=%s\nOLLINONE_SSH_DIR=%s\nOLLINONE_DB_PASSWORD=%s\n%s",
			a.Hostname, address, filepath.Dir(RecoveryKeyFile), SSHDir, dbPassword, dockerGID), 0o600},
		{strings.TrimPrefix(RecoveryKeyFile, "/"), l.RecoveryKey + "\n", 0o640},
	}
	network, content := networkFile(a.Network)
	files = append(files, struct {
		path, content string
		mode          os.FileMode
	}{"etc/systemd/network/" + network, content, 0o644})

	for _, f := range files {
		p := filepath.Join(root, f.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(f.content), f.mode); err != nil {
			return err
		}
		if err := os.Chmod(p, f.mode); err != nil {
			return err
		}
	}
	// No SSH key yet: an Admin sets one through the Hub, which writes it
	// here. sshd reads it as nobody, so the directory is world-readable.
	sshDir := filepath.Join(root, SSHDir)
	if err := os.MkdirAll(sshDir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(sshDir, 0o755); err != nil {
		return err
	}
	// Only the installer, running as root, can hand the key to the Hub's
	// group and the SSH directory to the Hub.
	if os.Geteuid() == 0 {
		if err := os.Chown(sshDir, HubUID, HubGID); err != nil {
			return err
		}
		key := filepath.Join(root, RecoveryKeyFile)
		if err := os.Chmod(filepath.Dir(key), 0o750); err != nil {
			return err
		}
		for _, p := range []string{filepath.Dir(key), key} {
			if err := os.Chown(p, 0, HubGID); err != nil {
				return err
			}
		}
	}
	return nil
}

func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// networkFile is the systemd-networkd configuration for the Admin's choice.
func networkFile(n Network) (name, content string) {
	if n.Mode != Static {
		return "50-wired.network", "[Match]\nName=en* eth*\n\n[Network]\nDHCP=yes\nMulticastDNS=yes\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Match]\nName=%s\n\n[Network]\nAddress=%s\nGateway=%s\n", n.Interface, n.Address, n.Gateway)
	for _, d := range n.DNS {
		fmt.Fprintf(&b, "DNS=%s\n", d)
	}
	b.WriteString("MulticastDNS=yes\n")
	return "10-" + n.Interface + ".network", b.String()
}

// groupID returns the id of the named group in an /etc/group file.
func groupID(path, name string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[0] == name && f[2] != "" {
			return f[2], true
		}
	}
	return "", false
}
