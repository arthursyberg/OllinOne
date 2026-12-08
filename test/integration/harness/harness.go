// Package harness starts a real Hub (with real Docker, PostgreSQL and Caddy)
// for Seam 1 integration tests and gives tests an HTTPS client for it.
//
// Every Hub runs as its own Docker Compose project built from
// deploy/compose.yaml, with a random project name and random host ports, so
// many test runs can share one Docker host. See test/integration/README.md.
package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// DefaultHost is the Hub address tests use unless WithHost overrides it.
const DefaultHost = "hub.home.arpa"

// Hub is one running Hub stack.
type Hub struct {
	// Host is the Hub's address (its TLS server name and HTTP Host).
	Host string
	// URL is https://<Host>; clients from Client() resolve it to the stack.
	URL string

	project   string
	env       []string
	files     []string
	httpsAddr string
	httpAddr  string
	root      *x509.Certificate
}

// Option configures a Hub before it starts.
type Option func(*config)

type config struct {
	host      string
	env       map[string]string
	official  string
	community string
}

// WithOfficialSource serves the Source Git repository in dir (see
// FixtureSource) to the Hub as its Official Source.
func WithOfficialSource(dir string) Option {
	return func(c *config) { c.official = dir }
}

// WithCommunitySource serves the Source Git repository in dir (see
// FixtureSource) to the Hub as its Community Source.
func WithCommunitySource(dir string) Option {
	return func(c *config) { c.community = dir }
}

// WithEnv sets an environment variable for the Hub container (any
// OLLINONE_* variable that deploy/compose.yaml passes through).
func WithEnv(key, value string) Option {
	return func(c *config) { c.env[key] = value }
}

// WithHost sets the Hub's address (OLLINONE_HUB_HOSTS).
func WithHost(host string) Option {
	return func(c *config) { c.host = host }
}

// Start builds the Hub image (once per test binary), starts a fresh Hub
// stack and waits until the Hub answers over HTTPS. The stack and its
// volumes are removed when the test ends; on failure its logs are printed.
func Start(t testing.TB, opts ...Option) *Hub {
	t.Helper()
	cfg := &config{host: DefaultHost, env: map[string]string{}}
	for _, o := range opts {
		o(cfg)
	}
	image := hubImage(t)

	h := &Hub{
		Host:    cfg.host,
		URL:     "https://" + cfg.host,
		project: "ollinone-it-" + randomHex(6),
	}
	h.files = []string{filepath.Join(RepoRoot(), "deploy", "compose.yaml")}
	if cfg.official != "" || cfg.community != "" {
		h.files = append(h.files, sourceOverride(t, cfg.official, cfg.community))
	}
	h.env = append(os.Environ(),
		"OLLINONE_HUB_IMAGE="+image,
		"OLLINONE_DOCKER_GID="+dockerGID(t),
		"OLLINONE_HUB_HOSTS="+cfg.host,
		"OLLINONE_HTTPS_PUBLISH=127.0.0.1::443",
		"OLLINONE_HTTP_PUBLISH=127.0.0.1::80",
		// A test Hub never reaches OllinOne's real Sources; a test
		// names its own with WithOfficialSource and WithCommunitySource.
		"OLLINONE_OFFICIAL_SOURCE=off",
		"OLLINONE_COMMUNITY_SOURCE=off",
	)
	for k, v := range cfg.env {
		h.env = append(h.env, k+"="+v)
	}

	t.Cleanup(func() {
		if t.Failed() {
			out, _ := h.compose("logs", "--no-color", "--tail", "200")
			t.Logf("logs of %s:\n%s", h.project, out)
		}
		// cloudflared, which the Hub runs for remote access, sits on the
		// stack's network, which compose cannot remove while it does.
		removeLabelled(t, h.project, "container")
		if out, err := h.compose("down", "--volumes", "--remove-orphans", "--timeout", "5"); err != nil {
			t.Logf("compose down %s: %v\n%s", h.project, err, out)
		}
		// The Hub's own App containers, networks and storage volumes
		// are not part of the Compose project.
		removeLabelled(t, h.project, "container", "network", "volume")
	})

	if out, err := h.compose("up", "--detach", "--no-build", "--quiet-pull"); err != nil {
		t.Fatalf("starting Hub stack: %v\n%s", err, out)
	}
	h.waitReady(t)
	return h
}

// Project is the stack's Docker Compose project name, which the Hub also
// labels the Docker objects it creates for Apps with.
func (h *Hub) Project() string { return h.project }

// RootCA is the Hub's root certificate, read from the Hub out of band the
// way a person installs it on a device. Clients trust only this root.
func (h *Hub) RootCA() *x509.Certificate { return h.root }

// Transport returns an HTTP transport that sends https://<Host> and
// http://<Host> to this stack and trusts only the Hub's root CA.
func (h *Hub) Transport() *http.Transport {
	pool := x509.NewCertPool()
	if h.root != nil {
		pool.AddCert(h.root)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			target := h.httpsAddr
			if port == "80" {
				target = h.httpAddr
			}
			return dialer.DialContext(ctx, network, target)
		},
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}
}

// Restart restarts the named services of the stack (all when none given)
// and waits until the Hub answers again.
func (h *Hub) Restart(t testing.TB, services ...string) {
	t.Helper()
	if out, err := h.compose(append([]string{"restart"}, services...)...); err != nil {
		t.Fatalf("restart %v: %v\n%s", services, err, out)
	}
	h.waitReady(t)
}

// WaitReady waits until the Hub answers over HTTPS again, for example
// after the Core swapped its containers.
func (h *Hub) WaitReady(t testing.TB) {
	t.Helper()
	h.waitReady(t)
}

// TryReady checks once whether the Hub answers over HTTPS, re-reading its
// root CA and Caddy's ports first, and says why not. For a test that waits
// through a Hub restart its own way (a whole-Hub restore restarts the Hub
// and changes its root CA).
func (h *Hub) TryReady() error {
	root, err := h.readRoot()
	if err != nil {
		return err
	}
	h.root = root
	if err := h.discoverPorts(); err != nil {
		return err
	}
	client := &http.Client{Transport: h.Transport(), Timeout: 5 * time.Second}
	resp, err := client.Get(h.URL + "/api/v1/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}

// ComposeEnv is the environment the stack's Compose commands run with:
// with Project, what a Core's own tools need to drive this stack as if it
// were the Core's platform.
func (h *Hub) ComposeEnv() []string { return append([]string{}, h.env...) }

// Image is the Hub image the stack was started with.
func (h *Hub) Image(t testing.TB) string { return hubImage(t) }

// Compose runs a docker compose command against this stack.
func (h *Hub) Compose(t testing.TB, args ...string) string {
	t.Helper()
	out, err := h.compose(args...)
	if err != nil {
		t.Fatalf("docker compose %v: %v\n%s", args, err, out)
	}
	return out
}

// ComposeErr runs a docker compose command against this stack and
// returns its output and error, for commands expected to fail sometimes.
func (h *Hub) ComposeErr(args ...string) (string, error) { return h.compose(args...) }

func (h *Hub) compose(args ...string) (string, error) {
	full := []string{"compose", "--project-name", h.project}
	for _, f := range h.files {
		full = append(full, "--file", f)
	}
	full = append(full, args...)
	cmd := exec.Command("docker", full...)
	cmd.Env = h.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// discoverPorts finds Caddy's random host ports. They change whenever the
// Caddy container restarts, so it runs on every readiness check.
func (h *Hub) discoverPorts() error {
	for _, p := range []struct {
		container string
		addr      *string
	}{{"443", &h.httpsAddr}, {"80", &h.httpAddr}} {
		out, err := h.compose("port", "caddy", p.container)
		addr := strings.TrimSpace(out)
		if err != nil || addr == "" || strings.HasSuffix(addr, ":0") {
			return fmt.Errorf("caddy port %s is not published: %v %s", p.container, err, out)
		}
		*p.addr = addr
	}
	return nil
}

// waitReady waits until the Hub has written its root CA and Caddy serves
// the Hub over HTTPS with a certificate chaining to it.
func (h *Hub) waitReady(t testing.TB) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		root, err := h.readRoot()
		if err != nil {
			lastErr = err
			time.Sleep(500 * time.Millisecond)
			continue
		}
		h.root = root
		if err := h.discoverPorts(); err != nil {
			lastErr = err
			time.Sleep(500 * time.Millisecond)
			continue
		}
		client := &http.Client{Transport: h.Transport(), Timeout: 5 * time.Second}
		resp, err := client.Get(h.URL + "/api/v1/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			err = fmt.Errorf("health: %s", resp.Status)
		}
		lastErr = err
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("Hub did not become ready over HTTPS: %v", lastErr)
}

func (h *Hub) readRoot() (*x509.Certificate, error) {
	out, err := h.compose("exec", "-T", "hub", "cat", "/pki/root.crt")
	if err != nil {
		return nil, fmt.Errorf("reading root CA: %v: %s", err, out)
	}
	block, _ := pem.Decode([]byte(out))
	if block == nil {
		return nil, fmt.Errorf("root CA is not PEM yet")
	}
	return x509.ParseCertificate(block.Bytes)
}

var (
	imageOnce sync.Once
	imageName string
	imageErr  error
	builtHere bool
)

// hubImage returns the Hub image to test. If OLLINONE_HUB_IMAGE is set it is
// used as is; otherwise the front end and binary are built on the host and
// packaged with the Dockerfile's hub-prebuilt target.
func hubImage(t testing.TB) string {
	t.Helper()
	imageOnce.Do(func() {
		if img := os.Getenv("OLLINONE_HUB_IMAGE"); img != "" {
			imageName = img
			return
		}
		imageName = "ollinone-hub-it:" + randomHex(6)
		imageErr = buildImage(imageName)
		builtHere = imageErr == nil
	})
	if imageErr != nil {
		t.Fatalf("building Hub image: %v", imageErr)
	}
	return imageName
}

func buildImage(tag string) error {
	root := RepoRoot()
	if _, err := os.Stat(filepath.Join(root, "web", "dist", "index.html")); err != nil {
		if err := run(filepath.Join(root, "web"), nil, "npm", "ci"); err != nil {
			return err
		}
		if err := run(filepath.Join(root, "web"), nil, "npm", "run", "build"); err != nil {
			return err
		}
	}
	env := append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if err := run(root, env, "go", "build", "-trimpath", "-o", ".build/hub", "./cmd/hub"); err != nil {
		return err
	}
	return run(root, nil, "docker", "build", "--quiet", "--target", "hub-prebuilt",
		"--file", "deploy/hub/Dockerfile", "--tag", tag, ".")
}

// Cleanup removes the images and the fixture registry this test binary
// made. Call it from TestMain after m.Run.
func Cleanup() {
	cleanupFixtures()
	cleanupCloudflared()
	if builtHere {
		_ = exec.Command("docker", "image", "rm", "--force", imageName).Run()
	}
}

func run(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v: %v\n%s", name, args, err, out.String())
	}
	return nil
}

// sourceOverride writes a Compose override that mounts the Source
// repositories in official and community (either may be empty) into the
// Hub and names them its Sources.
func sourceOverride(t testing.TB, official, community string) string {
	t.Helper()
	var env, vols strings.Builder
	for _, src := range []struct{ name, variable, dir string }{
		{"official", "OLLINONE_OFFICIAL_SOURCE", official},
		{"community", "OLLINONE_COMMUNITY_SOURCE", community},
	} {
		if src.dir == "" {
			continue
		}
		mounted := "/run/ollinone/test-sources/" + src.name
		fmt.Fprintf(&env, "      %s: %s\n", src.variable, mounted)
		fmt.Fprintf(&vols, "      - %q\n", src.dir+":"+mounted+":ro")
	}
	f := filepath.Join(t.TempDir(), "sources.yaml")
	yaml := "services:\n  hub:\n    environment:\n" + env.String() + "    volumes:\n" + vols.String()
	if err := os.WriteFile(f, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// dockerGID is the group owning the Docker socket, which the Hub joins to
// start Apps.
func dockerGID(t testing.TB) string {
	t.Helper()
	path := "/var/run/docker.sock"
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		path = strings.TrimPrefix(h, "unix://")
	}
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatalf("finding the Docker socket's group: %v", err)
	}
	return fmt.Sprint(st.Gid)
}

// RepoRoot is the repository root (the directory holding go.mod).
func RepoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// removeLabelled removes the Docker objects of the given kinds a Hub
// labelled with its project name: App containers and cloudflared, App
// networks and file-storage volumes.
func removeLabelled(t testing.TB, project string, kinds ...string) {
	filter := "label=ollinone.instance=" + project
	for _, kind := range kinds {
		out, err := exec.Command("docker", kind, "ls", "--quiet", "--filter", filter).Output()
		ids := strings.Fields(string(out))
		if err != nil || len(ids) == 0 {
			continue
		}
		args := append([]string{kind, "rm"}, ids...)
		if kind == "container" {
			args = append([]string{kind, "rm", "--force"}, ids...)
		}
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Logf("removing %ss of %s: %v\n%s", kind, project, err, out)
		}
	}
}
