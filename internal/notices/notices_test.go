package notices

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"
)

func TestBackoffDoublesUpToTheMaximum(t *testing.T) {
	n := &Notices{cfg: Config{RetryMin: 30 * time.Second, RetryMax: time.Hour}}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := n.backoff(i + 1); got != w {
			t.Errorf("after %d failed attempts: wait %s, want %s", i+1, got, w)
		}
	}
	if got := n.backoff(1000); got != time.Hour {
		t.Errorf("after many failed attempts: wait %s, want an hour", got)
	}
}

func TestVerifyAcceptsOnlyTheHubsSignatureOfTheBody(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n := &Notices{key: key}
	body := []byte(`{"type":"user.deleted","subject":"42"}`)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, body))
	if n.PublicKey() != base64.StdEncoding.EncodeToString(pub) {
		t.Fatal("PublicKey is not the signing key's public half")
	}
	if !Verify(n.PublicKey(), sig, body) {
		t.Fatal("the Hub's own signature does not verify")
	}
	if Verify(n.PublicKey(), sig, []byte(`{"type":"user.deleted","subject":"43"}`)) {
		t.Fatal("a signature verifies for a changed body")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if Verify(base64.StdEncoding.EncodeToString(other), sig, body) {
		t.Fatal("a signature verifies under another key")
	}
	if Verify(n.PublicKey(), "not base64!", body) || Verify("short", sig, body) {
		t.Fatal("garbage verifies")
	}
}
