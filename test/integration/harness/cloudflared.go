package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

var (
	cloudflaredOnce sync.Once
	cloudflaredTag  string
	cloudflaredErr  error
)

// CloudflaredStub returns a local image of the stand-in for cloudflared in
// test/fixtures/cloudflared, built once per test binary. Pass it to a Hub
// with WithEnv("OLLINONE_CLOUDFLARED_IMAGE", ...). A tunnel token whose
// secret is "refused" never connects; any other connects after a second.
func CloudflaredStub(t testing.TB) string {
	t.Helper()
	cloudflaredOnce.Do(func() {
		root := RepoRoot()
		dir := filepath.Join(root, "test", "fixtures", "cloudflared")
		bin := filepath.Join(dir, "cloudflared")
		env := append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
		if cloudflaredErr = run(root, env, "go", "build", "-trimpath", "-o", bin, "./test/fixtures/cloudflared"); cloudflaredErr != nil {
			return
		}
		defer os.Remove(bin)
		tag := "ollinone-it-cloudflared:" + randomHex(6)
		if cloudflaredErr = run(dir, nil, "docker", "build", "--quiet", "--tag", tag, "."); cloudflaredErr == nil {
			cloudflaredTag = tag
		}
	})
	if cloudflaredErr != nil {
		t.Fatalf("building the cloudflared stand-in: %v", cloudflaredErr)
	}
	return cloudflaredTag
}

func cleanupCloudflared() {
	if cloudflaredTag != "" {
		_ = exec.Command("docker", "image", "rm", "--force", cloudflaredTag).Run()
	}
}
