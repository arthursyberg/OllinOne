package totp

import (
	"testing"
	"time"
)

// RFC 6238 Appendix B test vectors for SHA-1. The RFC's secret is the ASCII
// string "12345678901234567890"; its codes are 8 digits, so the 6-digit
// codes an authenticator app shows are their last six digits.
func TestCodesMatchRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, tc := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		if got := Code(secret, time.Unix(tc.unix, 0)); got != tc.want {
			t.Errorf("Code at %d = %s, want %s", tc.unix, got, tc.want)
		}
	}
}

func TestVerifyAcceptsNeighbouringStepsOnce(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	previous := Code(secret, now.Add(-30*time.Second))

	step, ok := Verify(secret, previous, now, 0)
	if !ok {
		t.Fatalf("code from the previous step was refused")
	}
	if _, ok := Verify(secret, previous, now, step); ok {
		t.Fatalf("a code was accepted twice")
	}
	if _, ok := Verify(secret, Code(secret, now.Add(-90*time.Second)), now, 0); ok {
		t.Fatalf("a code three steps old was accepted")
	}
	if _, ok := Verify(secret, "12345", now, 0); ok {
		t.Fatalf("a malformed code was accepted")
	}
}

func TestSecretsRoundTripThroughBase32(t *testing.T) {
	s := NewSecret()
	b, err := Decode(s)
	if err != nil || len(b) != 20 {
		t.Fatalf("Decode(NewSecret()) = %d bytes, %v", len(b), err)
	}
}
