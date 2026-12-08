// Package trust serves the guide that makes a device trust the Hub's own
// certificate authority, and the root certificate itself.
//
// Caddy serves both over plain HTTP as well as HTTPS, because a device
// that does not trust the Hub yet cannot load any Hub page over HTTPS
// without a warning. The root certificate is public, so nothing here needs
// signing in.
package trust

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
)

// Paths the guide is served at. Caddy routes GuidePath and everything
// under it to the Hub over plain HTTP too.
const (
	GuidePath       = "/trust"
	CertificatePath = GuidePath + "/" + certificateFile
	stylePath       = GuidePath + "/trust.css"
	certificateFile = "ollinone-hub-root.crt"
)

//go:embed guide.html
var guideHTML string

//go:embed trust.css
var styleCSS []byte

var guide = template.Must(template.New("guide").Parse(guideHTML))

// Handler serves the guide at GuidePath and rootPEM, the Hub's root
// certificate, at CertificatePath.
func Handler(rootPEM []byte) (http.Handler, error) {
	block, _ := pem.Decode(rootPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("trust: the root is not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("trust: parsing the root: %w", err)
	}
	sum256 := sha256.Sum256(cert.Raw)
	sum1 := sha1.Sum(cert.Raw)
	page := pageData{
		Name:            cert.Subject.CommonName,
		SHA256:          fingerprint(sum256[:]),
		SHA1:            fingerprint(sum1[:]),
		CertificatePath: CertificatePath,
		CertificateFile: certificateFile,
		StylePath:       stylePath,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+GuidePath, func(w http.ResponseWriter, r *http.Request) {
		p := page
		p.Host = r.Host
		p.Device = deviceOf(r.UserAgent())
		var buf bytes.Buffer
		if err := guide.Execute(&buf, p); err != nil {
			http.Error(w, "the guide could not be shown", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(buf.Bytes())
	})
	mux.HandleFunc("GET "+CertificatePath, func(w http.ResponseWriter, _ *http.Request) {
		// iOS and Android offer to install a CA certificate served with
		// this type; desktops save the file.
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="`+certificateFile+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(rootPEM)
	})
	mux.HandleFunc("GET "+stylePath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(styleCSS)
	})
	return mux, nil
}

type pageData struct {
	Name, SHA256, SHA1                          string
	CertificatePath, CertificateFile, StylePath string
	// Host is the address the page was reached at, for the "continue to
	// the Hub" link and the Linux download command.
	Host string
	// Device is the section opened first: one of the device constants,
	// or "" when the browser does not say.
	Device device
}

// device names a section of the guide; guide.html compares against these.
type device string

// Devices the guide has a section for.
const (
	windows device = "windows"
	macOS   device = "macos"
	iOS     device = "ios"
	android device = "android"
	linux   device = "linux"
)

// deviceOf guesses the visitor's device from its User-Agent. Order
// matters: iPhones claim "like Mac OS X" and Android claims "Linux".
// iPads asking for desktop sites claim to be Macs; both sections are on
// the page, so a wrong guess costs one tap.
func deviceOf(ua string) device {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"), strings.Contains(ua, "iPod"):
		return iOS
	case strings.Contains(ua, "Android"):
		return android
	case strings.Contains(ua, "Windows"):
		return windows
	case strings.Contains(ua, "Macintosh"):
		return macOS
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		return linux
	}
	return ""
}

func fingerprint(sum []byte) string {
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}
