// Package harness starts a real Hub (with real Docker, PostgreSQL and Caddy)
// for Seam 1 integration tests and gives tests clients for it: an edge
// client that plays Cloudflare's edge in front of the Tunnel, the way every
// browser reaches the Hub, and a home client for the Core's own address.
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
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/url"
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

// DefaultHost is the Hub's own name on the home network (its certificate's
// name until the Hub's certificate authority goes) unless WithHost
// overrides it.
const DefaultHost = "hub.home.arpa"

// Domain is the Admin's own domain the Tunnel serves the Hub under: the
// Hub is at https://hub.<Domain> and every App at https://<address>.<Domain>.
// Edge clients send every name to the stack, as Cloudflare would.
const Domain = "ollinone-it.example.com"

// EdgeClientIP is the address Cloudflare's edge says a browser has, in
// Cf-Connecting-Ip: a documentation address, never the home network.
const EdgeClientIP = "203.0.113.7"

// TunnelToken makes a tunnel token of the shape Cloudflare gives out. The
// cloudflared stand-in never connects with the secret "refused".
func TunnelToken(secret string) string {
	s := base64.StdEncoding.EncodeToString([]byte(secret))
	return base64.StdEncoding.EncodeToString([]byte(
		`{"a":"0123456789abcdef0123456789abcdef","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef","s":"` + s + `"}`))
}

// Hub is one running Hub stack.
type Hub struct {
	// Host is the Hub's address under the Admin's domain, hub.<Domain>.
	Host string
	// URL is https://<Host>; edge clients from Client() send it to the
	// stack's Tunnel listener.
	URL string
	// HomeHost is the Hub's own name on the home network (OLLINONE_HUB_HOSTS).
	HomeHost string

	project    string
	env        []string
	files      []string
	httpsAddr  string
	httpAddr   string
	tunnelAddr string
	root       *x509.Certificate
	// tunnelSetUp says Start completed the Tunnel steps of setup; claim
	// is the cookie the edge client that verified the Tunnel got.
	tunnelSetUp bool
	claim       []*http.Cookie
}

// Option configures a Hub before it starts.
type Option func(*config)

type config struct {
	host      string
	env       map[string]string
	official  string
	community string
	noTunnel  bool
}

// WithoutTunnel leaves a fresh Hub at the first step of first-run setup,
// where its Tunnel is not set up yet, for tests of that setup.
func WithoutTunnel() Option {
	return func(c *config) { c.noTunnel = true }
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

// WithHost sets the Hub's own name on the home network (OLLINONE_HUB_HOSTS).
func WithHost(host string) Option {
	return func(c *config) { c.host = host }
}

// Start builds the Hub image (once per test binary), starts a fresh Hub
// stack, waits until the Hub answers, and completes the Tunnel steps of
// first-run setup with the cloudflared stand-in, as an Admin at home
// would: the Hub is then at URL through the Tunnel, waiting for its first
// Admin (see SetupClient). WithoutTunnel stops before those steps. The
// stack and its volumes are removed when the test ends; on failure its
// logs are printed.
func Start(t testing.TB, opts ...Option) *Hub {
	t.Helper()
	cfg := &config{host: DefaultHost, env: map[string]string{
		"OLLINONE_CLOUDFLARED_IMAGE":    CloudflaredStub(t),
		"OLLINONE_TUNNEL_CHECK_TIMEOUT": "5s",
	}}
	for _, o := range opts {
		o(cfg)
	}
	image := hubImage(t)

	h := &Hub{
		Host:     "hub." + Domain,
		URL:      "https://hub." + Domain,
		HomeHost: cfg.host,
		project:  "ollinone-it-" + randomHex(6),
	}
	h.files = []string{filepath.Join(RepoRoot(), "deploy", "compose.yaml"), tunnelPortOverride(t)}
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
		// cloudflared, which the Hub runs for the Tunnel, sits on the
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
	if !cfg.noTunnel {
		h.setUpTunnel(t)
	}
	return h
}

// setUpTunnel takes a fresh Hub through the Tunnel steps of first-run
// setup: the token and domain at the Core's address from home, then the
// browser carried over to the Hub's address through the Tunnel.
func (h *Hub) setUpTunnel(t testing.TB) {
	t.Helper()
	home := h.Home(t).WithTimeout(time.Minute)
	for _, step := range []struct {
		path string
		body map[string]string
	}{
		{"/api/v1/setup/tunnel", map[string]string{"token": TunnelToken("s3cret")}},
		{"/api/v1/setup/domain", map[string]string{"domain": Domain}},
	} {
		if r := home.Post(step.path, step.body); r.StatusCode != http.StatusOK {
			t.Fatalf("setting up the Tunnel, %s: %s %s", step.path, r.Status, r.Body)
		}
	}
	r := home.Post("/api/v1/setup/verify", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("asking for the setup link: %s %s", r.Status, r.Body)
	}
	var link struct{ URL string }
	r.JSON(t, &link)
	u, err := url.Parse(link.URL)
	if err != nil || u.Host != h.Host {
		t.Fatalf("the setup link %q does not lead to %s", link.URL, h.Host)
	}
	edge := h.Client(t)
	if r := edge.Post("/api/v1/setup/claim", map[string]string{"token": u.Query().Get("token")}); r.StatusCode != http.StatusOK {
		t.Fatalf("arriving through the Tunnel: %s %s", r.Status, r.Body)
	}
	h.claim = edge.Cookies()
	h.tunnelSetUp = true
}

// SetupClient returns an edge client holding the cookie of the browser
// that verified the Tunnel during setup: the only one that may create the
// first Admin or start a Hub Restore.
func (h *Hub) SetupClient(t testing.TB) *Client {
	t.Helper()
	if !h.tunnelSetUp {
		t.Fatal("this Hub's Tunnel was not set up by Start")
	}
	c := h.Client(t)
	c.SetCookies(h.claim)
	return c
}

// PublishTunnelPort publishes Caddy's Tunnel listener again, as Start
// does, after something else recreated Caddy from compose.yaml alone (the
// Core's updater does). It sets up a condition; it changes nothing the
// Hub sees.
func (h *Hub) PublishTunnelPort(t testing.TB) {
	t.Helper()
	if out, err := h.compose("up", "--detach", "--no-deps", "--no-build", "caddy"); err != nil {
		t.Fatalf("publishing the Tunnel listener again: %v\n%s", err, out)
	}
}

// tunnelPortOverride writes a Compose override that publishes Caddy's
// Tunnel listener on a random local port, where edge clients play
// Cloudflare's edge. A Core never publishes it: only cloudflared reaches it.
func tunnelPortOverride(t testing.TB) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "tunnel-port.yaml")
	yaml := "services:\n  caddy:\n    ports:\n      - \"127.0.0.1::8081\"\n"
	if err := os.WriteFile(f, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// Project is the stack's Docker Compose project name, which the Hub also
// labels the Docker objects it creates for Apps with.
func (h *Hub) Project() string { return h.project }

// RootCA is the Hub's root certificate, read from the Hub out of band the
// way a person installs it on a device. HTTPS clients trust only this root.
func (h *Hub) RootCA() *x509.Certificate { return h.root }

func (h *Hub) dial(target *string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, *target)
	}
}

// Transport returns the transport of edge clients: it plays Cloudflare's
// edge, sending every request, for any name, over plain HTTP to Caddy's
// Tunnel listener as cloudflared does, with Cf-Connecting-Ip set to
// EdgeClientIP unless the request has one. Requests keep their https://
// addresses, so cookies and redirects look as a browser sees them.
func (h *Hub) Transport() http.RoundTripper {
	return edgeTransport{&http.Transport{Proxy: nil, DialContext: h.dial(&h.tunnelAddr)}}
}

type edgeTransport struct{ next *http.Transport }

func (e edgeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.URL.Scheme = "http"
	if out.Header.Get("Cf-Connecting-Ip") == "" {
		out.Header.Set("Cf-Connecting-Ip", EdgeClientIP)
	}
	resp, err := e.next.RoundTrip(out)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

// homeTransport sends every request over plain HTTP to Caddy's port 80:
// the Core's own address on the home network.
func (h *Hub) homeTransport() http.RoundTripper {
	return &http.Transport{Proxy: nil, DialContext: h.dial(&h.httpAddr)}
}

// HTTPSTransport sends https://<name> to Caddy's HTTPS port and
// http://<name> to its port 80, trusting only the Hub's root CA: a device
// at home that trusts the Hub's certificate authority, until it goes.
func (h *Hub) HTTPSTransport() *http.Transport {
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

// WaitReady waits until the Hub answers again, for example after the Core
// swapped its containers.
func (h *Hub) WaitReady(t testing.TB) {
	t.Helper()
	h.waitReady(t)
}

// TryReady checks once whether the Hub answers, re-reading its root CA and
// Caddy's ports first, and says why not: through the Tunnel once Start set
// it up, else at the Core's address. For a test that waits through a Hub
// restart its own way (a whole-Hub restore restarts the Hub).
func (h *Hub) TryReady() error {
	root, err := h.readRoot()
	if err != nil {
		return err
	}
	h.root = root
	if err := h.discoverPorts(); err != nil {
		return err
	}
	tr, base := h.homeTransport(), "http://"+h.HomeHost
	if h.tunnelSetUp {
		tr, base = h.Transport(), h.URL
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get(base + "/api/v1/health")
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
	}{{"443", &h.httpsAddr}, {"80", &h.httpAddr}, {"8081", &h.tunnelAddr}} {
		out, err := h.compose("port", "caddy", p.container)
		addr := strings.TrimSpace(out)
		if err != nil || addr == "" || strings.HasSuffix(addr, ":0") {
			return fmt.Errorf("caddy port %s is not published: %v %s", p.container, err, out)
		}
		*p.addr = addr
	}
	return nil
}

// waitReady waits until the Hub has written its root CA and answers (see
// TryReady).
func (h *Hub) waitReady(t testing.TB) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if lastErr = h.TryReady(); lastErr == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("Hub did not become ready: %v", lastErr)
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
// start Apps. OLLINONE_DOCKER_GID overrides it where the socket the Hub
// mounts belongs to another group than the host's (Docker Desktop's is
// root's, 0, inside its virtual machine).
func dockerGID(t testing.TB) string {
	t.Helper()
	if gid := os.Getenv("OLLINONE_DOCKER_GID"); gid != "" {
		return gid
	}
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
