package sshkey

import (
	"errors"
	"strings"
	"testing"
)

// Real public keys, generated with ssh-keygen for these tests only. The
// fingerprints are what `ssh-keygen -lf` printed for them.
const (
	ed25519Key         = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAII29E3djQOXWlyXzftgzbGVim8v7V30qVvR+SEFZ2wPy ana@laptop"
	ed25519Fingerprint = "SHA256:S0f1QnStVD2qsLcxlgLYmFGMWuO2fENangRDSG3FRKw"
	ecdsaKey           = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBD9EaBLQj4sCrHaF02qw5N4T/GwJXnvw4zTh0XdyCBN4I/8IDHog5rmYl44Nl2oztWp14b7gYnbg/fdosuA3z+8= ec"
	ecdsaFingerprint   = "SHA256:BEb9b0kOk0iQjhUGEUObZt0REi5QcxXpwrTZ4w1RxWY"
	rsa1024Key         = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQCghvm1OvH+TDzB9G/YE5BGn+0tD6XDyGd8sLttscieFrzjyp6YeP2i8nlNmW39W4AuTcykjTKhht671VvsnSTYcWGf+T1yY7J3HiV7I7lhv9vdE9GH1Nh+KD94CWiJDeY2ZuKMeJ21u8nlc/8d78HKwodgYpaDisJpXg7lghXM3Q== small"
)

func TestAcceptsAKeyLineAndTellsItsTypeAndFingerprint(t *testing.T) {
	for _, c := range []struct{ line, typ, fingerprint, comment string }{
		{ed25519Key, "ssh-ed25519", ed25519Fingerprint, "ana@laptop"},
		{ecdsaKey, "ecdsa-sha2-nistp256", ecdsaFingerprint, "ec"},
	} {
		k, err := Parse(c.line)
		if err != nil {
			t.Fatalf("%s: %v", c.typ, err)
		}
		if k.Type != c.typ || k.Fingerprint != c.fingerprint || k.Comment != c.comment {
			t.Fatalf("key = %+v", k)
		}
	}
}

func TestAcceptsAPastedLineWithSurroundingWhitespace(t *testing.T) {
	k, err := Parse("\n  " + ed25519Key + "\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if k.Line != ed25519Key {
		t.Fatalf("line = %q, want the key line alone", k.Line)
	}
}

func TestRefusesWhatIsNotOnePlainPublicKey(t *testing.T) {
	for name, in := range map[string]string{
		"empty":                        "",
		"a password":                   "hunter2",
		"a private key":                "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----",
		"broken key data":              "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAII29E3djQOXWlyXz ana@laptop",
		"two keys":                     ed25519Key + "\n" + ecdsaKey,
		"options before the key":       `command="/bin/sh" ` + ed25519Key,
		"type does not match the data": strings.Replace(ed25519Key, "ssh-ed25519", "ssh-rsa", 1),
		"a weak RSA key":               rsa1024Key,
	} {
		t.Run(name, func(t *testing.T) {
			k, err := Parse(in)
			if err == nil {
				t.Fatalf("accepted %q as %+v", in, k)
			}
			var invalid *InvalidKeyError
			if !errors.As(err, &invalid) || invalid.Reason == "" {
				t.Fatalf("refused without an explanation: %v", err)
			}
		})
	}
}
