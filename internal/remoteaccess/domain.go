package remoteaccess

import (
	"errors"
	"regexp"
	"strings"
)

// ErrBadDomain means what the Admin typed is not a domain the Hub can be
// served under.
var ErrBadDomain = errors.New("this is not a domain: type the domain you added to Cloudflare, such as example.com")

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// privateTLDs are top-level domains no public DNS serves, so Cloudflare
// cannot serve them either.
var privateTLDs = map[string]bool{"arpa": true, "local": true, "localhost": true, "internal": true, "lan": true, "home": true}

// ParseDomain tidies the domain the Admin typed (case, a pasted https://,
// a trailing dot or slash) and checks it is a public domain name, such as
// example.com or family.example.org.
func ParseDomain(typed string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(typed))
	d = strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
	d = strings.TrimSuffix(strings.TrimSuffix(d, "/"), ".")
	labels := strings.Split(d, ".")
	if len(labels) < 2 || len(d) > 200 || privateTLDs[labels[len(labels)-1]] {
		return "", ErrBadDomain
	}
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", ErrBadDomain
		}
	}
	// A top-level domain is never all digits; this also refuses IPv4
	// addresses.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", ErrBadDomain
	}
	return d, nil
}

// HubHostLabel is the name the Hub is served at under the Admin's domain.
const HubHostLabel = "hub"

// HubHost is the Hub's remote address under domain: hub.<domain>.
func HubHost(domain string) string { return HubHostLabel + "." + domain }

// AppHost is an App's remote address under domain: <address>.<domain>, one
// level down, which Cloudflare's free certificate covers.
func AppHost(domain, address string) string { return address + "." + domain }

// HubURL is the Hub's remote address under domain: https://hub.<domain>.
func HubURL(domain string) string { return "https://" + HubHost(domain) }
