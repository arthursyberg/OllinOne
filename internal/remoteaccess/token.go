package remoteaccess

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// ErrBadToken means what the Admin pasted holds no Cloudflare Tunnel token.
var ErrBadToken = errors.New("this is not a Cloudflare Tunnel token: copy the long text that starts with eyJ from the tunnel's install command")

// Token is a Cloudflare Tunnel token: what cloudflared needs to run a
// tunnel that is managed from the Cloudflare dashboard.
type Token struct {
	// Value is the token itself, as cloudflared takes it.
	Value string
	// AccountTag is the Cloudflare account the tunnel belongs to.
	AccountTag string
	// TunnelID is the tunnel's id, as the Cloudflare dashboard shows it.
	TunnelID string
}

var tunnelID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ParseToken finds the tunnel token in what the Admin pasted: the token
// alone, or any of the install commands the Cloudflare dashboard shows,
// which end with it. A token is base64 of {"a": account, "t": tunnel id,
// "s": secret}; ParseToken checks that shape but not that the token works,
// which only Cloudflare can tell.
func ParseToken(pasted string) (Token, error) {
	var found []string
	for _, word := range strings.Fields(pasted) {
		// Every token is base64 of a JSON object, so it starts with eyJ.
		if strings.HasPrefix(word, "eyJ") {
			found = append(found, word)
		}
	}
	if len(found) != 1 {
		return Token{}, ErrBadToken
	}
	value := found[0]
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(value)
	}
	if err != nil {
		return Token{}, ErrBadToken
	}
	var fields struct {
		Account string `json:"a"`
		Tunnel  string `json:"t"`
		Secret  string `json:"s"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Token{}, ErrBadToken
	}
	if fields.Account == "" || fields.Secret == "" || !tunnelID.MatchString(strings.ToLower(fields.Tunnel)) {
		return Token{}, ErrBadToken
	}
	return Token{Value: value, AccountTag: fields.Account, TunnelID: strings.ToLower(fields.Tunnel)}, nil
}
