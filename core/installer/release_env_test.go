package installer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReleaseEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ReleaseEnvFile)

	env, err := releaseEnv(path)
	if err != nil || env != nil {
		t.Fatalf("missing file: got %q, %v; want nothing", env, err)
	}

	os.WriteFile(path, []byte("# The running OllinOne Release\nOLLINONE_RELEASE=0.1.0\n\nOLLINONE_HUB_IMAGE=ghcr.io/x/hub@sha256:abc\n"), 0o644)
	env, err = releaseEnv(path)
	want := []string{"OLLINONE_RELEASE=0.1.0", "OLLINONE_HUB_IMAGE=ghcr.io/x/hub@sha256:abc"}
	if err != nil || !slices.Equal(env, want) {
		t.Fatalf("got %q, %v; want %q", env, err, want)
	}

	os.WriteFile(path, []byte("not a variable\n"), 0o644)
	if _, err := releaseEnv(path); err == nil {
		t.Fatal("a line without = was accepted")
	}
}
