package backup

import (
	"errors"
	"strings"
	"testing"
)

func TestCanonicalKeyWritesATypedKeyAsTheHubSavedIt(t *testing.T) {
	key, err := newKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, typed := range []string{
		key,
		strings.ToLower(key),
		strings.ReplaceAll(key, "-", " "),
		"  " + strings.ReplaceAll(key, "-", "") + "\n",
		strings.NewReplacer("0", "O", "1", "l").Replace(key),
	} {
		got, err := canonicalKey(typed)
		if err != nil || got != key {
			t.Errorf("canonicalKey(%q) = %q, %v; want %q", typed, got, err, key)
		}
	}
	for _, typed := range []string{"", key[:len(key)-1], key + "A", strings.Replace(key, key[:1], "U", 1)} {
		if _, err := canonicalKey(typed); !errors.Is(err, ErrWrongKey) {
			t.Errorf("canonicalKey(%q) = %v, want ErrWrongKey", typed, err)
		}
	}
}

func TestDestinationNameFollowsItsKind(t *testing.T) {
	for kind, want := range map[string]string{KindS3: Bucket, KindFolder: External, KindDrive: External, KindSMB: External, KindNFS: External} {
		if got := destinationName(kind); got != want {
			t.Errorf("destinationName(%q) = %q, want %q", kind, got, want)
		}
	}
}
