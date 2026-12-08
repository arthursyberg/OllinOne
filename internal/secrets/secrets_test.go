package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeyIsCreatedOnceAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.key")
	first, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}
	sealed := first.Seal("app\x00name", "hunter2")

	again, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := again.Open("app\x00name", sealed)
	if err != nil || got != "hunter2" {
		t.Fatalf("a value sealed before a restart opens as %q, %v", got, err)
	}
}

func TestAShortKeyFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.key")
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(path); err == nil {
		t.Fatal("a 5-byte key was accepted")
	}
}

func TestSealedValuesHideTheValueAndOpenOnlyForTheirLabel(t *testing.T) {
	box, err := NewBox(bytes.Repeat([]byte{7}, keySize))
	if err != nil {
		t.Fatal(err)
	}
	const value = "correct-horse-battery-staple"
	a, b := box.Seal("org.example.notes\x00redis:cache", value), box.Seal("org.example.notes\x00redis:cache", value)
	if bytes.Contains(a, []byte(value)) {
		t.Fatal("the sealed value contains the plain value")
	}
	if bytes.Equal(a, b) {
		t.Fatal("sealing twice gave the same bytes: the nonce is not fresh")
	}
	if _, err := box.Open("org.example.other\x00redis:cache", a); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("opening for another label: %v, want ErrCorrupt", err)
	}
	other, _ := NewBox(bytes.Repeat([]byte{8}, keySize))
	if _, err := other.Open("org.example.notes\x00redis:cache", a); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("opening with another key: %v, want ErrCorrupt", err)
	}
	a[len(a)-1] ^= 1
	if _, err := box.Open("org.example.notes\x00redis:cache", a); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("opening a changed value: %v, want ErrCorrupt", err)
	}
	if _, err := box.Open("x", []byte{1, 2}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("opening a too-short value: %v, want ErrCorrupt", err)
	}
}

func TestGeneratedSecretsAreLongAndDistinct(t *testing.T) {
	a, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Generate()
	if len(a) != 64 || strings.Trim(a, "0123456789abcdef") != "" {
		t.Fatalf("secret %q is not 64 hexadecimal digits", a)
	}
	if a == b {
		t.Fatal("two generated secrets are equal")
	}
}
