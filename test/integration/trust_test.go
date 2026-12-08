//go:build integration

package integration

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// downloadRoot fetches the root certificate the way a device that does not
// trust the Hub yet would: over plain HTTP.
func downloadRoot(t *testing.T, hub *harness.Hub) *x509.Certificate {
	t.Helper()
	resp := hub.Client(t).DoURL(http.MethodGet, "http://"+hub.Host+"/trust/ollinone-hub-root.crt", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("root certificate over plain HTTP: %s", resp.Status)
	}
	block, _ := pem.Decode(resp.Body)
	if block == nil {
		t.Fatalf("the download is not a PEM certificate: %q", resp.Body)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestTrustGuideIsReachableBeforeTrustIsSetUp(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	c := hub.Client(t)

	guide := c.DoURL(http.MethodGet, "http://"+hub.Host+"/trust", nil)
	if guide.StatusCode != http.StatusOK {
		t.Fatalf("guide over plain HTTP: %s", guide.Status)
	}
	for _, device := range []string{"Windows", "macOS", "iPhone and iPad", "Android", "Linux"} {
		if !bytes.Contains(guide.Body, []byte(device)) {
			t.Errorf("the guide has no steps for %s", device)
		}
	}

	if !downloadRoot(t, hub).Equal(hub.RootCA()) {
		t.Fatal("the downloaded certificate is not the root the Hub serves HTTPS from")
	}

	// Everything else still goes to HTTPS.
	resp := c.DoURL(http.MethodGet, "http://"+hub.Host+"/", nil)
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "https://"+hub.Host+"/") {
		t.Fatalf("plain HTTP outside the guide: %s, Location %q; want a redirect to HTTPS", resp.Status, loc)
	}
}

func TestTrustGuideIsServedOverHTTPSToo(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	if resp := hub.Client(t).Get("/trust"); resp.StatusCode != http.StatusOK {
		t.Fatalf("guide over HTTPS: %s", resp.Status)
	}
}

func TestRootCertificateSurvivesAHubUpdate(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	before := downloadRoot(t, hub)

	// An update replaces the Hub's and Caddy's containers; Hub state stays.
	hub.Compose(t, "up", "-d", "--force-recreate", "--no-deps", "hub", "caddy")
	hub.Restart(t, "hub")

	if !downloadRoot(t, hub).Equal(before) {
		t.Fatal("the root certificate devices trust changed across a Hub update")
	}
	if resp := hub.Client(t).Get("/api/v1/health"); resp.StatusCode != http.StatusOK {
		t.Fatalf("health after the update: %s", resp.Status)
	}
}
