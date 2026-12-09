//go:build integration

package integration

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// authenticator plays a person's authenticator app, with its own RFC 6238
// code (HMAC-SHA1, 6 digits, 30-second steps) rather than the Hub's. Each code it gives is
// for a later time step than the last, because the Hub accepts each step
// only once; when it runs ahead of the clock it waits.
type authenticator struct {
	t      *testing.T
	secret []byte
	last   int64
}

func newAuthenticator(t *testing.T, secret string) *authenticator {
	t.Helper()
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("decoding authenticator secret %q: %v", secret, err)
	}
	return &authenticator{t: t, secret: b}
}

func (a *authenticator) code() string {
	t := time.Now().Unix()
	now := t / totpPeriod
	// The Hub accepts the previous step too, so start there to have codes
	// to spare; but not in a step's last seconds, when the previous step
	// may have expired by the time the Hub checks the code.
	oldest := now - 1
	if t%totpPeriod >= totpPeriod-5 {
		oldest = now
	}
	step := max(a.last+1, oldest)
	for step > now+1 {
		time.Sleep(time.Second)
		now = time.Now().Unix() / totpPeriod
	}
	a.last = step
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, a.secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[off:])&0x7fffffff)%1_000_000)
}

const totpPeriod = 30

type linkResponse struct {
	ID        int64  `json:"id"`
	Token     string `json:"token"`
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

type userListing struct {
	Users []struct {
		Username     string  `json:"username"`
		Role         string  `json:"role"`
		SecondFactor bool    `json:"secondFactor"`
		LastSignInAt *string `json:"lastSignInAt"`
	} `json:"users"`
}

type signInResponse struct {
	sessionInfo
	RecoveryKit *struct {
		RecoveryCode string `json:"recoveryCode"`
	} `json:"recoveryKit"`
}

// firstAdmin is a Hub's first Admin, signed in on client with two-factor
// sign-in turned on, as every Admin must have.
type firstAdmin struct {
	client       *harness.Client
	password     string
	recoveryCode string
	backupKey    string
	auth         *authenticator
}

// setUpAdminWithSecondFactor runs first-run setup for username and turns
// on their second factor.
func setUpAdminWithSecondFactor(t *testing.T, hub *harness.Hub, username string) *firstAdmin {
	t.Helper()
	const password = "a long admin password"
	c := hub.SetupClient(t)
	r := c.Post("/api/v1/setup", map[string]string{"username": username, "password": password})
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("start setup: %s %s", r.Status, r.Body)
	}
	var started setupStarted
	r.JSON(t, &started)
	r = c.Post("/api/v1/setup/complete", map[string]string{
		"setupToken": started.SetupToken, "recoveryCode": started.RecoveryKit.RecoveryCode})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("finish setup: %s %s", r.Status, r.Body)
	}
	return &firstAdmin{client: c, password: password, recoveryCode: started.RecoveryKit.RecoveryCode,
		backupKey: started.RecoveryKit.BackupKey, auth: turnOnSecondFactor(t, c)}
}

// turnOnSecondFactor turns on two-factor sign-in for the User signed in
// on c and returns their authenticator.
func turnOnSecondFactor(t *testing.T, c *harness.Client) *authenticator {
	t.Helper()
	r := c.Post("/api/v1/me/second-factor", nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("start second factor: %s %s", r.Status, r.Body)
	}
	var e struct {
		Secret string `json:"secret"`
		URI    string `json:"uri"`
	}
	r.JSON(t, &e)
	u, err := url.Parse(e.URI)
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.Query().Get("secret") != e.Secret {
		t.Fatalf("enrollment URI %q does not carry the secret %q for an authenticator app", e.URI, e.Secret)
	}
	auth := newAuthenticator(t, e.Secret)
	r = c.Post("/api/v1/me/second-factor/confirm", map[string]string{"code": auth.code()})
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("confirm second factor: %s %s", r.Status, r.Body)
	}
	return auth
}

// invite has admin create an invite link and someone join through it,
// returning their signed-in client.
func invite(t *testing.T, hub *harness.Hub, admin *harness.Client, username, password string) *harness.Client {
	t.Helper()
	r := admin.Post("/api/v1/invites", nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("create invite: %s %s", r.Status, r.Body)
	}
	var l linkResponse
	r.JSON(t, &l)
	c := hub.Client(t)
	r = c.Post("/api/v1/join", map[string]string{"token": l.Token, "username": username, "password": password})
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("join as %s: %s %s", username, r.Status, r.Body)
	}
	return c
}

func signIn(c *harness.Client, body map[string]string) *harness.Response {
	return c.Post("/api/v1/session", body)
}

func wantError(t *testing.T, what string, r *harness.Response, status int, code string) {
	t.Helper()
	if r.StatusCode != status || errorCode(t, r) != code {
		t.Fatalf("%s: got %s %s, want %d %s", what, r.Status, r.Body, status, code)
	}
}

func wantStatus(t *testing.T, what string, r *harness.Response, status int) {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("%s: got %s %s, want %d", what, r.Status, r.Body, status)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// signedInClient signs username in on a new client, without a second factor.
func signedInClient(t *testing.T, hub *harness.Hub, username, password string) *harness.Client {
	t.Helper()
	c := hub.Client(t)
	wantStatus(t, "sign in as "+username, signIn(c, map[string]string{"username": username, "password": password}), http.StatusOK)
	return c
}
