package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Release is one published set of platform images.
type Release struct {
	// Version is MAJOR.MINOR.PATCH; empty for a Core that has not
	// updated yet and runs the images it was installed with.
	Version string `json:"release"`
	// Notes say what changed, for the Admin.
	Notes string `json:"notes"`
	// Images maps a platform service (see Services) to its image,
	// pinned by digest. A service left out keeps the compose file's image.
	Images map[string]string `json:"images"`
}

// Services maps each platform service a Release may set to the Compose
// variable that names its image in deploy/compose.yaml.
var Services = map[string]string{
	"hub":      "OLLINONE_HUB_IMAGE",
	"postgres": "OLLINONE_POSTGRES_IMAGE",
	"caddy":    "OLLINONE_CADDY_IMAGE",
}

const releaseVersionVar = "OLLINONE_RELEASE"

var (
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	pinnedPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]*(:[A-Za-z0-9._-]+)?@sha256:[0-9a-f]{64}$`)
)

// maxRelease bounds what the Core downloads from the release address.
const maxRelease = 1 << 20

// fetchRelease downloads the Release and its signature with bare GETs and
// checks both.
func fetchRelease(ctx context.Context, url string, key ed25519.PublicKey) (Release, error) {
	body, err := get(ctx, url)
	if err != nil {
		return Release{}, err
	}
	sigText, err := get(ctx, url+".sig")
	if err != nil {
		return Release{}, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
	if err != nil || !ed25519.Verify(key, body, sig) {
		return Release{}, errors.New("the release's signature does not match OllinOne's key; ignoring it")
	}
	var r Release
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Release{}, fmt.Errorf("reading the release: %w", err)
	}
	return r, r.validate()
}

func (r Release) validate() error {
	if !versionPattern.MatchString(r.Version) {
		return fmt.Errorf("release version %q is not MAJOR.MINOR.PATCH", r.Version)
	}
	if len(r.Images) == 0 {
		return fmt.Errorf("release %s names no images", r.Version)
	}
	for service, image := range r.Images {
		if _, ok := Services[service]; !ok {
			return fmt.Errorf("release %s names %q, which is not a platform service", r.Version, service)
		}
		if !pinnedPattern.MatchString(image) {
			return fmt.Errorf("release %s: the %s image %q is not pinned by digest", r.Version, service, image)
		}
	}
	return nil
}

var client = &http.Client{Timeout: 2 * time.Minute}

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// A fixed User-Agent: the request says nothing about this Core.
	req.Header.Set("User-Agent", "OllinOne")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("checking for updates: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checking for updates: %s answered %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxRelease+1))
	if err != nil {
		return nil, fmt.Errorf("checking for updates: %w", err)
	}
	if len(b) > maxRelease {
		return nil, fmt.Errorf("checking for updates: %s is too large", url)
	}
	return b, nil
}

// newer reports whether version a is newer than b (both valid).
func newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parts(v string) [3]int {
	var out [3]int
	m := versionPattern.FindStringSubmatch(v)
	for i := range out {
		if m != nil {
			out[i], _ = strconv.Atoi(m[i+1])
		}
	}
	return out
}

// readReleaseEnv reads the running Release; a missing file is the Release
// the Core was installed with.
func readReleaseEnv(path string) (Release, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Release{}, nil
	}
	if err != nil {
		return Release{}, err
	}
	defer f.Close()
	r := Release{Images: map[string]string{}}
	byVar := map[string]string{}
	for service, v := range Services {
		byVar[v] = service
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if k == releaseVersionVar {
			r.Version = v
		} else if service, ok := byVar[k]; ok {
			r.Images[service] = v
		}
	}
	return r, sc.Err()
}

func writeReleaseEnv(path string, r Release) error {
	var b strings.Builder
	b.WriteString("# The running OllinOne Release, written by ollinone-update. Do not edit.\n")
	if r.Version != "" {
		fmt.Fprintf(&b, "%s=%s\n", releaseVersionVar, r.Version)
	}
	services := make([]string, 0, len(r.Images))
	for s := range r.Images {
		services = append(services, s)
	}
	sort.Strings(services)
	for _, s := range services {
		fmt.Fprintf(&b, "%s=%s\n", Services[s], r.Images[s])
	}
	return writeAtomic(path, []byte(b.String()), 0o644, 0)
}
