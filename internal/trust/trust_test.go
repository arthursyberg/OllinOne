package trust_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/internal/trust"
)

// testRoot is a throwaway root certificate in PEM.
func testRoot(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func get(t *testing.T, h http.Handler, path, userAgent string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://hub.home.arpa"+path, nil)
	req.Header.Set("User-Agent", userAgent)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func body(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRootCertificateDownloadsAsTheHubsRoot(t *testing.T) {
	root := testRoot(t)
	h, err := trust.Handler(root)
	if err != nil {
		t.Fatal(err)
	}
	r := get(t, h, trust.CertificatePath, "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("download: %s", r.Status)
	}
	if got := body(t, r); got != string(root) {
		t.Fatalf("downloaded certificate differs from the Hub's root:\n%s", got)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/x-x509-ca-cert" {
		t.Errorf("Content-Type = %q, want application/x-x509-ca-cert so phones offer to install it", ct)
	}
	if cd := r.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="ollinone-hub-root.crt"`) {
		t.Errorf("Content-Disposition = %q, want the file named ollinone-hub-root.crt", cd)
	}
}

func TestGuideHasStepsForEveryDeviceType(t *testing.T) {
	h, err := trust.Handler(testRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	r := get(t, h, trust.GuidePath, "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("guide: %s", r.Status)
	}
	page := body(t, r)
	for _, device := range []string{"Windows", "macOS", "iPhone and iPad", "Android", "Linux"} {
		if !strings.Contains(page, "<summary>"+device+"</summary>") {
			t.Errorf("the guide has no section for %s", device)
		}
	}
	if !strings.Contains(page, `href="`+trust.CertificatePath+`"`) {
		t.Error("the guide does not link to the certificate download")
	}
}

func TestGuideShowsTheRootsFingerprints(t *testing.T) {
	// A fixed certificate, so the expected fingerprints come from an
	// independent source: `openssl x509 -fingerprint -sha256/-sha1`.
	h, err := trust.Handler([]byte(fixedRoot))
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, get(t, h, trust.GuidePath, ""))
	for _, fp := range []string{fixedRootSHA256, fixedRootSHA1} {
		if !strings.Contains(page, fp) {
			t.Errorf("the guide does not show fingerprint %s", fp)
		}
	}
}

func TestGuideOpensTheVisitorsDevice(t *testing.T) {
	h, err := trust.Handler(testRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for ua, device := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": "iPhone and iPad",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36":                   "Android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                         "Windows",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15":                   "macOS",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  "Linux",
	} {
		page := body(t, get(t, h, trust.GuidePath, ua))
		if n := strings.Count(page, "<details open>"); n != 1 {
			t.Errorf("%s: %d sections open, want 1", device, n)
			continue
		}
		if !regexp.MustCompile(`<details open>\s*<summary>` + regexp.QuoteMeta(device) + `</summary>`).MatchString(page) {
			t.Errorf("%s: its section is not the open one", device)
		}
	}
	if page := body(t, get(t, h, trust.GuidePath, "curl/8.5.0")); strings.Contains(page, "<details open>") {
		t.Error("an unknown device opened a section")
	}
}

func TestGuideEscapesTheHostItWasReachedAt(t *testing.T) {
	h, err := trust.Handler(testRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, trust.GuidePath, nil)
	req.Host = `evil"><script>alert(1)</script>`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "<script>") {
		t.Fatal("the request's host reached the page unescaped")
	}
}

func TestHandlerRefusesSomethingThatIsNotACertificate(t *testing.T) {
	if _, err := trust.Handler([]byte("not a certificate")); err == nil {
		t.Fatal("want an error for a root that is not PEM")
	}
}
