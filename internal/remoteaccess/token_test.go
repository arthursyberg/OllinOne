package remoteaccess

import (
	"encoding/base64"
	"errors"
	"testing"
)

func token(json string) string { return base64.StdEncoding.EncodeToString([]byte(json)) }

const goodJSON = `{"a":"0123456789abcdef0123456789abcdef","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef","s":"c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"}`

func TestParseTokenAcceptsTheTokenCloudflareShows(t *testing.T) {
	good := token(goodJSON)
	for name, pasted := range map[string]string{
		"the token":              good,
		"with spaces around":     "  " + good + "\n",
		"the install command":    "sudo cloudflared service install " + good,
		"the run command":        "cloudflared tunnel run --token " + good,
		"the docker command":     "docker run cloudflare/cloudflared:latest tunnel --no-autoupdate run --token " + good,
		"without base64 padding": base64.RawStdEncoding.EncodeToString([]byte(goodJSON)),
	} {
		tok, err := ParseToken(pasted)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tok.TunnelID != "6ff42ae2-765d-4adf-8112-31c55c1551ef" || tok.AccountTag != "0123456789abcdef0123456789abcdef" {
			t.Fatalf("%s: got %+v", name, tok)
		}
		if tok.Value != good && tok.Value != base64.RawStdEncoding.EncodeToString([]byte(goodJSON)) {
			t.Fatalf("%s: Value = %q, want the token alone", name, tok.Value)
		}
	}
}

func TestParseTokenRefusesWhatIsNotATunnelToken(t *testing.T) {
	for name, pasted := range map[string]string{
		"nothing":       "",
		"not base64":    "this is not a token",
		"not JSON":      token("hello"),
		"no tunnel id":  token(`{"a":"abc","s":"c2VjcmV0"}`),
		"no account":    token(`{"t":"6ff42ae2-765d-4adf-8112-31c55c1551ef","s":"c2VjcmV0"}`),
		"no secret":     token(`{"a":"abc","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef"}`),
		"bad tunnel id": token(`{"a":"abc","t":"tunnel","s":"c2VjcmV0"}`),
		"an API token":  "pZr9JY8gq4Hk3nVQ2bLx7mTt0aWc5dEf1uRi6sOy",
		"two tokens":    token(goodJSON) + " " + token(goodJSON),
	} {
		if _, err := ParseToken(pasted); !errors.Is(err, ErrBadToken) {
			t.Fatalf("%s: err = %v, want ErrBadToken", name, err)
		}
	}
}
