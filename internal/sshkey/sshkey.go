// Package sshkey checks the SSH public key an Admin pastes for repairs and
// keeps it where the Core's sshd reads it.
//
// The Core's sshd lets root log in with this one key, from the home network
// only, and never with a password (see
// core/image/core-overlay/etc/ssh/sshd_config.d/ollinone.conf). Every check
// here exists so a pasted mistake is refused with an explanation instead of
// locking the Admin out, or letting in more than one plain key.
package sshkey

import (
	"crypto/rsa"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// MinRSABits is the smallest RSA key accepted.
const MinRSABits = 2048

// Key is one checked public key.
type Key struct {
	// Line is the key as written for sshd: type, key data and comment.
	Line string `json:"-"`
	// Type is the key's algorithm, such as ssh-ed25519.
	Type string `json:"type"`
	// Fingerprint is the SHA256 fingerprint as ssh-keygen -l shows it.
	Fingerprint string `json:"fingerprint"`
	// Comment is the text after the key, often user@machine; may be "".
	Comment string `json:"comment"`
}

// accepted are the key types sshd accepts for root by default. DSA is gone
// from OpenSSH and is refused.
var accepted = map[string]bool{
	ssh.KeyAlgoED25519:    true,
	ssh.KeyAlgoSKED25519:  true,
	ssh.KeyAlgoECDSA256:   true,
	ssh.KeyAlgoECDSA384:   true,
	ssh.KeyAlgoECDSA521:   true,
	ssh.KeyAlgoSKECDSA256: true,
	ssh.KeyAlgoRSA:        true,
}

// InvalidKeyError is why a pasted key was refused, worded for the Admin.
type InvalidKeyError struct{ Reason string }

func (e *InvalidKeyError) Error() string { return e.Reason }

func invalid(format string, a ...any) error {
	return &InvalidKeyError{Reason: fmt.Sprintf(format, a...)}
}

const notAKey = "that is not an SSH public key: paste one whole line from a .pub file, such as ~/.ssh/id_ed25519.pub, starting with ssh-ed25519, ecdsa-sha2 or ssh-rsa"

// Parse checks one pasted OpenSSH public key line, as in id_ed25519.pub.
// Surrounding whitespace is ignored; options such as command="..." and
// more than one key are refused. A refusal is an *InvalidKeyError.
func Parse(pasted string) (Key, error) {
	line := strings.TrimSpace(pasted)
	switch {
	case strings.Contains(line, "PRIVATE KEY"):
		return Key{}, invalid("that is a private key, which must never leave your computer: paste the public key from the matching .pub file instead")
	case strings.ContainsAny(line, "\r\n"):
		return Key{}, invalid("paste exactly one SSH public key, on one line")
	}
	pub, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return Key{}, invalid(notAKey)
	}
	if len(options) > 0 {
		return Key{}, invalid(`paste the key alone, without options such as command="..." before it`)
	}
	if len(rest) > 0 {
		return Key{}, invalid("paste exactly one SSH public key, on one line")
	}
	// ParseAuthorizedKey takes the type from the key data, so a line
	// labelled with another type would still parse.
	if strings.Fields(line)[0] != pub.Type() {
		return Key{}, invalid(notAKey)
	}
	if !accepted[pub.Type()] {
		return Key{}, invalid("%s keys are not accepted: use an ed25519, ECDSA or RSA key", pub.Type())
	}
	if ck, ok := pub.(ssh.CryptoPublicKey); ok {
		if r, ok := ck.CryptoPublicKey().(*rsa.PublicKey); ok && r.N.BitLen() < MinRSABits {
			return Key{}, invalid("this RSA key has only %d bits, which is too weak: use an ed25519 key, or RSA with at least %d bits", r.N.BitLen(), MinRSABits)
		}
	}
	return Key{
		Line:        strings.TrimSpace(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " " + comment),
		Type:        pub.Type(),
		Fingerprint: ssh.FingerprintSHA256(pub),
		Comment:     comment,
	}, nil
}
