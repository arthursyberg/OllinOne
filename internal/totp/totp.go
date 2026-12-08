// Package totp implements time-based one-time passwords (RFC 6238) as
// authenticator apps use them: HMAC-SHA1, 6 digits, 30-second steps.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	digits = 6
	period = 30
	// skew is how many steps before or after now a code is still
	// accepted, for clocks that drift and codes typed slowly.
	skew = 1
)

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit secret in base32, the form
// authenticator apps take.
func NewSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return encoding.EncodeToString(b)
}

// Decode turns a base32 secret back into bytes.
func Decode(secret string) ([]byte, error) {
	return encoding.DecodeString(strings.ToUpper(strings.TrimRight(secret, "=")))
}

// URI is the otpauth:// URI an authenticator app reads from a QR code.
func URI(issuer, account, secret string) string {
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(digits))
	q.Set("period", fmt.Sprint(period))
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// Code is the code for the time step holding t.
func Code(secret []byte, t time.Time) string {
	return codeAt(secret, uint64(t.Unix())/period)
}

func codeAt(secret []byte, step uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], step)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, n%1_000_000)
}

// Verify checks code against the steps around now. It refuses any step at
// or before lastStep, so each code works only once; on success it returns
// the step to remember as the new lastStep.
func Verify(secret []byte, code string, now time.Time, lastStep uint64) (uint64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != digits {
		return 0, false
	}
	current := uint64(now.Unix()) / period
	for d := -skew; d <= skew; d++ {
		step := current + uint64(int64(d))
		if step <= lastStep {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(codeAt(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}
