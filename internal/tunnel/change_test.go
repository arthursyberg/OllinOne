package tunnel

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
)

func TestAnotherTunnelNeedsAnotherDomainExceptInARepair(t *testing.T) {
	const (
		mine  = "6ff42ae2-765d-4adf-8112-31c55c1551ef"
		other = "0b0c3d5e-1f2a-4b6c-8d9e-a1b2c3d4e5f6"
	)
	token := func(id, secret string) string {
		return base64.StdEncoding.EncodeToString(fmt.Appendf(nil, `{"a":"acc","t":%q,"s":%q}`, id, secret))
	}
	cur := saved{domain: "example.com", tunnelID: mine, token: token(mine, "old"), verified: true}
	for name, c := range map[string]struct {
		token, domain string
		repair        bool
		want          error
	}{
		"a new token for the same tunnel":        {token: token(mine, "new")},
		"another tunnel":                         {token: token(other, "new"), want: ErrOtherTunnel},
		"another tunnel and the same domain":     {token: token(other, "new"), domain: "https://Example.com/", want: ErrOtherTunnel},
		"another tunnel and another domain":      {token: token(other, "new"), domain: "example.org"},
		"the same tunnel and another domain":     {domain: "example.org"},
		"nothing new":                            {token: cur.token, want: ErrNoChange},
		"another tunnel, in a repair":            {token: token(other, "new"), repair: true},
		"the token the Hub has, in a repair too": {token: cur.token, repair: true},
	} {
		if _, err := changed(cur, c.token, c.domain, c.repair); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
