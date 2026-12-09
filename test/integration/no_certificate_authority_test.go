//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// The Hub has no certificate authority (ADR 0012): no device is ever asked
// to trust one, so neither the guide to trusting it nor its root
// certificate is served, at the Core's own address or through the Tunnel.
// What is left at those paths is the front end, as at any unknown page.
func TestTheHubServesNoCertificateToTrust(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	for door, c := range map[string]*harness.Client{"the Core's address": hub.Home(t), "the Tunnel": hub.Client(t)} {
		home := c.Get("/")
		for _, path := range []string{"/trust", "/trust/ollinone-hub-root.crt"} {
			r := c.Get(path)
			if bytes.Contains(r.Body, []byte("BEGIN CERTIFICATE")) || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
				t.Fatalf("%s through %s serves %s %q", path, door, r.Header.Get("Content-Type"), r.Body)
			}
			if r.StatusCode == http.StatusOK && !bytes.Equal(r.Body, home.Body) {
				t.Fatalf("%s through %s serves a page of its own: %q", path, door, r.Body)
			}
		}
	}
}
