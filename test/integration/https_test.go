//go:build integration

package integration

import (
	"net/http"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

func TestHubIsServedOverHTTPSFromItsOwnCA(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	c := hub.HTTPSClient(t)

	// The harness client trusts only the Hub's root, so a successful
	// request proves the chain and host name verify against it.
	resp := c.Get("/api/v1/health")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health over HTTPS: %s", resp.Status)
	}
	leaf := resp.TLS.PeerCertificates[0]
	if err := leaf.VerifyHostname(hub.HomeHost); err != nil {
		t.Fatalf("leaf certificate: %v", err)
	}
	if !hub.RootCA().IsCA {
		t.Fatal("Hub root is not a CA certificate")
	}
}

func TestCAIsKeptInHubStateAcrossRestarts(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	before := hub.RootCA()

	// Lose the files Caddy reads, then restart everything: the Hub must
	// restore the same CA from its own state.
	hub.Compose(t, "exec", "-T", "hub", "rm", "-f", "/pki/root.crt", "/pki/root.key")
	hub.Restart(t)

	if !hub.RootCA().Equal(before) {
		t.Fatal("the Hub's root CA changed across a restart")
	}
	if resp := hub.HTTPSClient(t).Get("/api/v1/health"); resp.StatusCode != http.StatusOK {
		t.Fatalf("health after restart: %s", resp.Status)
	}
}
