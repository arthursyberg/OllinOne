//go:build integration

package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

const (
	notesPhoneClient = "phone:" + notesID
	// notesReturn is where the Hub sends a User back to the Sister App.
	notesReturn = "org.ollinone.fixture.notes.phone:/signed-in"
	otherID     = "org.ollinone.fixture.other"
)

// withSisterApp declares a Sister App in the fixture App's package.
func withSisterApp(m string) string {
	return m + `
sisterApp:
  id: org.ollinone.fixture.notes.phone
  stores:
    playStore: https://play.google.com/store/apps/details?id=org.ollinone.fixture.notes.phone
`
}

// otherWithoutSisterApp is a second copy of the fixture App, at its own
// address, with no Sister App.
func otherWithoutSisterApp(m string) string {
	m = strings.Replace(m, "id: "+notesID, "id: "+otherID, 1)
	return strings.Replace(m, "address: notes", "address: other", 1)
}

// pairingHub starts a Hub with the fixture App installed with a Sister
// App, and returns it with its Admin, ana.
func pairingHub(t *testing.T, opts []harness.Option, more ...harness.FixtureApp) (*harness.Hub, *harness.Client) {
	t.Helper()
	apps := append([]harness.FixtureApp{{Name: "notes", Variant: harness.FixtureOK, Edit: withSisterApp}}, more...)
	hub := harness.Start(t, append(opts, harness.WithOfficialSource(harness.FixtureSource(t, apps...)))...)
	admin := signedInAdmin(t, hub)
	wantStatus(t, "install", install(admin, notesID), http.StatusCreated)
	return hub, admin
}

// qrCode is what an App's "Connect phone" page shows: the QR code's text,
// and the Hub's address for a User to type instead.
type qrCode struct {
	Hub string `json:"hub"`
	URI string `json:"uri"`
}

// qrCodes are the QR codes of the Apps on user's home screen, by App id;
// nil for an App without a Sister App.
func qrCodes(t *testing.T, user *harness.Client) map[string]*qrCode {
	t.Helper()
	r := user.Get("/api/v1/apps")
	wantStatus(t, "the home screen", r, http.StatusOK)
	var out struct {
		Apps []struct {
			ID      string
			Pairing *qrCode
		}
	}
	r.JSON(t, &out)
	codes := map[string]*qrCode{}
	for _, a := range out.Apps {
		codes[a.ID] = a.Pairing
	}
	return codes
}

// sisterApp is a scripted fake Sister App on a phone: it holds no Hub
// session and never sees a password, only what the QR code says and the
// Hub's OpenID Connect Provider gives it. The User signs in in a browser.
type sisterApp struct {
	t      *testing.T
	http   *harness.Client
	hub    string
	device string
	issuer string
	client string
	// authorize is the Provider's authorization endpoint.
	authorize string
	verify    *rp.IDTokenVerifier
	// The sign-in in progress.
	state, nonce, verifier string
	// What signing in gave it.
	refreshToken string
	access       string
	username     string
	appURL       string
}

// scan reads a QR code's text the way a Sister App does, and discovers the
// Provider of the Hub it names.
func scan(t *testing.T, hub *harness.Hub, qr, device string) *sisterApp {
	t.Helper()
	u, err := url.Parse(qr)
	if err != nil || u.Scheme != "ollinone" || u.Host != "pair" {
		t.Fatalf("the QR code holds %q, want ollinone://pair?...", qr)
	}
	q := u.Query()
	p := &sisterApp{t: t, http: hub.Client(t), hub: q.Get("hub"), device: device, client: "phone:" + q.Get("app"),
		state: random(), verifier: random()}
	p.issuer = p.hub + "/oidc"
	// An ordinary OpenID Connect library checks the ID tokens.
	party, err := rp.NewRelyingPartyOIDC(context.Background(), p.issuer, p.client, "", notesReturn,
		[]string{"openid", "profile", "offline_access"},
		rp.WithHTTPClient(&http.Client{Transport: hub.Transport()}),
		rp.WithVerifierOpts(rp.WithNonce(func(context.Context) string { return p.nonce })))
	if err != nil {
		t.Fatalf("discovering the Hub: %v", err)
	}
	p.authorize, p.verify = party.OAuthConfig().Endpoint.AuthURL, party.IDTokenVerifier()
	p.nonce = random()
	return p
}

func random() string { return rand.Text() + rand.Text() }

// request is what the Sister App asks the authorization endpoint.
func (p *sisterApp) request() url.Values {
	challenge := sha256.Sum256([]byte(p.verifier))
	return url.Values{"client_id": {p.client}, "redirect_uri": {notesReturn}, "response_type": {"code"},
		"scope": {"openid profile offline_access"}, "state": {p.state}, "nonce": {p.nonce}, "device_name": {p.device},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
}

// open opens the sign-in in the phone's browser and returns the sign-in
// request the Hub's sign-in page was opened for.
func (p *sisterApp) open(browser *harness.Client) string {
	p.t.Helper()
	r, at := follow(p.t, browser, p.authorize+"?"+p.request().Encode())
	if r.StatusCode != http.StatusOK || "https://"+at.Host != p.hub || at.Path != "/app-sign-in" {
		p.t.Fatalf("opening the sign-in ended at %s with %s %s, want the Hub's sign-in page", at, r.Status, r.Body)
	}
	return at.Query().Get("request")
}

// agree answers the Hub's question on its sign-in page, which names the
// User the browser is signed in as: they agree.
func agree(t *testing.T, browser *harness.Client, request string) *harness.Response {
	t.Helper()
	var now struct{ User struct{ Username string } }
	browser.Get("/api/v1/session").JSON(t, &now)
	return agreeAs(browser, request, now.User.Username)
}

// agreeAs answers a question that named the User username.
func agreeAs(browser *harness.Client, request, username string) *harness.Response {
	return browser.Post("/api/v1/app-sign-in", map[string]any{"request": request, "confirmed": true, "username": username})
}

// code is the code the Hub sends the User back to the app with.
func (p *sisterApp) code(agreed *harness.Response) string {
	p.t.Helper()
	wantStatus(p.t, "agreeing", agreed, http.StatusOK)
	var next struct{ Redirect string }
	agreed.JSON(p.t, &next)
	back, query, _ := strings.Cut(next.Redirect, "?")
	q, err := url.ParseQuery(query)
	if err != nil || back != notesReturn || q.Get("state") != p.state || q.Get("code") == "" {
		p.t.Fatalf("the Hub sends the User back to %q, want %s with a code", next.Redirect, notesReturn)
	}
	return q.Get("code")
}

// redeem trades a code for tokens with a PKCE verifier.
func (p *sisterApp) redeem(code, verifier string) *harness.Response {
	p.t.Helper()
	r := p.http.PostForm(p.issuer+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {notesReturn}, "client_id": {p.client}, "code_verifier": {verifier}})
	p.take(r)
	return r
}

// pair connects a phone to appID for user, who is signed in in its
// browser, and expects it to work.
func pair(t *testing.T, hub *harness.Hub, user *harness.Client, appID, device string) *sisterApp {
	t.Helper()
	phone := scan(t, hub, qrCodes(t, user)[appID].URI, device)
	r := phone.redeem(phone.code(agree(t, user, phone.open(user))), phone.verifier)
	wantStatus(t, "signing in on "+device, r, http.StatusOK)
	return phone
}

// refreshWith asks the Hub's token endpoint for new tokens with a refresh
// token, as client.
func (p *sisterApp) refreshWith(client, refresh string) *harness.Response {
	return p.http.PostForm(p.issuer+"/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}})
}

// refresh gets fresh tokens, as Sister Apps do whenever their access
// token runs out, and reports the token endpoint's answer.
func (p *sisterApp) refresh() *harness.Response {
	p.t.Helper()
	r := p.refreshWith(p.client, p.refreshToken)
	p.take(r)
	return r
}

// take keeps the tokens the token endpoint gave, if it did.
func (p *sisterApp) take(r *harness.Response) {
	p.t.Helper()
	if r.StatusCode != http.StatusOK {
		return
	}
	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	r.JSON(p.t, &tokens)
	if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.IDToken == "" {
		p.t.Fatalf("the token endpoint gave %s, want access, refresh and ID tokens", r.Body)
	}
	claims, err := rp.VerifyIDToken[*oidc.IDTokenClaims](context.Background(), tokens.IDToken, p.verify)
	if err != nil {
		p.t.Fatalf("the ID token: %v", err)
	}
	p.nonce = "" // only a sign-in's ID token carries it
	p.access, p.refreshToken, p.username = tokens.AccessToken, tokens.RefreshToken, claims.PreferredUsername
	p.appURL, _ = claims.Claims["app_url"].(string)
}

type phoneUser struct {
	Username string `json:"username"`
	ClientID string `json:"clientId"`
}

// callApp calls an App's server with the phone's access token; the App
// introspects it at the Hub.
func (p *sisterApp) callApp(appURL string) *harness.Response {
	return p.http.DoURLWithHeaders(http.MethodGet, appURL+"/phone/me", nil,
		http.Header{"Authorization": {"Bearer " + p.access}})
}

type device struct {
	ID      int64  `json:"id"`
	AppID   string `json:"appId"`
	AppName string `json:"appName"`
	Name    string `json:"name"`
}

func devices(t *testing.T, c *harness.Client, path string) []device {
	t.Helper()
	r := c.Get(path)
	wantStatus(t, "listing phones", r, http.StatusOK)
	var out struct{ Devices []device }
	r.JSON(t, &out)
	return out.Devices
}

func TestAUserConnectsAPhoneBySigningInAtTheHub(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)
	const password = "bo's long password"
	bo := invite(t, hub, admin, "bo", password)
	auth := turnOnSecondFactor(t, bo)

	// Bo scans the code and signs in in the phone's browser, which has
	// never seen the Hub, with a password and two-factor code.
	phone := scan(t, hub, qrCodes(t, bo)[notesID].URI, "Bo's phone")
	browser := hub.Client(t)
	request := phone.open(browser)
	wantError(t, "agreeing before signing in", agree(t, browser, request), http.StatusUnauthorized, "not_signed_in")
	wantError(t, "signing in without the two-factor code", signIn(browser, map[string]string{"username": "bo", "password": password}),
		http.StatusUnauthorized, "second_factor_required")
	wantStatus(t, "signing in", signIn(browser, map[string]string{"username": "bo", "password": password, "code": auth.code()}), http.StatusOK)
	code := phone.code(agree(t, browser, request))
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 0 {
		t.Fatalf("before the app has its tokens, bo's phones are %+v", list)
	}
	wantStatus(t, "trading the code for tokens", phone.redeem(code, phone.verifier), http.StatusOK)
	if phone.username != "bo" || phone.appURL != notesURL {
		t.Fatalf("the ID token names %q and the App at %q, want bo and %s", phone.username, phone.appURL, notesURL)
	}

	// The App accepts the phone, and knows whose it is.
	r := phone.callApp(phone.appURL)
	wantStatus(t, "the Sister App calling its App", r, http.StatusOK)
	var who phoneUser
	r.JSON(t, &who)
	if who.Username != "bo" || who.ClientID != notesPhoneClient {
		t.Fatalf("the App sees %+v, want bo's phone", who)
	}
	list := devices(t, bo, "/api/v1/me/devices")
	if len(list) != 1 || list[0].Name != "Bo's phone" || list[0].AppID != notesID || list[0].AppName != "Fixture Notes" {
		t.Fatalf("bo's phones are %+v", list)
	}
	if mine := devices(t, admin, "/api/v1/me/devices"); len(mine) != 0 {
		t.Fatalf("the Admin's own phones are %+v", mine)
	}

	// It stays signed in: refresh tokens rotate, each working once.
	first := phone.refreshToken
	phone.appURL = ""
	wantStatus(t, "refreshing", phone.refresh(), http.StatusOK)
	if phone.appURL != notesURL {
		t.Fatalf("after a refresh the App is at %q, want %s", phone.appURL, notesURL)
	}
	if r := phone.refreshWith(phone.client, first); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("reusing a rotated refresh token: %s %s", r.Status, r.Body)
	}
}

func TestTheQRCodeIsTheSameForEveryUser(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithoutSisterApp})
	wantStatus(t, "install other", install(admin, otherID), http.StatusCreated)
	bo := invite(t, hub, admin, "bo", "bo's long password")

	const want = "ollinone://pair?hub=https%3A%2F%2Fhub.ollinone-it.example.com&app=org.ollinone.fixture.notes"
	for who, user := range map[string]*harness.Client{"ana": admin, "bo": bo, "bo, again": bo} {
		codes := qrCodes(t, user)
		if c := codes[notesID]; c == nil || c.URI != want || c.Hub != "https://hub.ollinone-it.example.com" {
			t.Fatalf("%s's QR code is %+v, want %s", who, c, want)
		}
		if c, listed := codes[otherID]; !listed || c != nil {
			t.Fatalf("the App without a Sister App has the QR code %+v", c)
		}
	}
	// No code signs anyone in by itself any more.
	for _, path := range []string{"/api/v1/apps/" + notesID + "/pairing", "/api/v1/pairing"} {
		wantError(t, "POST "+path, bo.Post(path, map[string]string{}), http.StatusNotFound, "not_found")
	}
}

// question is what the Hub's sign-in page is told a sign-in request is for.
type question struct {
	AppID      string
	AppName    string
	Phone      bool
	DeviceName string
	Cancel     string
}

// readQuestion is what the Hub's sign-in page does before it asks.
func readQuestion(browser *harness.Client, request string) *harness.Response {
	return browser.Get("/api/v1/app-sign-in/" + url.PathEscape(request))
}

func TestTheHubAsksBeforeSigningAPhoneIn(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	invite(t, hub, admin, "cy", "cy's long password")
	phone := scan(t, hub, qrCodes(t, bo)[notesID].URI, "  The family's tablet ")

	// The page can say which App asks and on which phone, even before
	// anyone is signed in; the session says who they are.
	fresh := hub.Client(t)
	for who, browser := range map[string]*harness.Client{"a fresh browser": fresh, "a browser signed in to the Hub": bo} {
		r := readQuestion(browser, phone.open(browser))
		wantStatus(t, "reading the question in "+who, r, http.StatusOK)
		var q question
		r.JSON(t, &q)
		if q.AppID != notesID || q.AppName != "Fixture Notes" || !q.Phone || q.DeviceName != "The family's tablet" {
			t.Fatalf("the question in %s is %+v", who, q)
		}
		// Saying no leads back to the app, which learns it was refused.
		back, query, _ := strings.Cut(q.Cancel, "?")
		answer, err := url.ParseQuery(query)
		if err != nil || back != notesReturn || answer.Get("error") != "access_denied" || answer.Get("state") != phone.state || answer.Has("code") {
			t.Fatalf("cancelling goes to %q", q.Cancel)
		}
	}

	// A browser already signed in is asked all the same: nothing signs the
	// phone in without the User's agreement.
	request := phone.open(bo)
	for what, body := range map[string]any{
		"approving without saying they agreed": map[string]any{"request": request},
		"approving while saying they did not":  map[string]any{"request": request, "confirmed": false},
	} {
		wantError(t, what, bo.Post("/api/v1/app-sign-in", body), http.StatusUnprocessableEntity, "confirmation_required")
	}
	r := bo.Get("/oidc/authorize/callback?id=" + url.QueryEscape(request))
	if strings.Contains(r.Header.Get("Location"), "code=") {
		t.Fatalf("skipping the question gives a code: %s", r.Header.Get("Location"))
	}

	// Another browser, even one signed in, can neither read nor answer it.
	wantError(t, "another browser reading the question", readQuestion(admin, request), http.StatusNotFound, "sign_in_request_invalid")
	wantError(t, "another browser answering it", agree(t, admin, request), http.StatusNotFound, "sign_in_request_invalid")
	wantError(t, "reading an unknown question", readQuestion(bo, "nope"), http.StatusNotFound, "sign_in_request_invalid")

	// Someone else can use their own account instead, in the same browser.
	// A question that still named bo, because another tab changed who is
	// signed in, does not sign the phone in as them, and stays open.
	wantStatus(t, "signing bo out", bo.Do(http.MethodDelete, "/api/v1/session", nil), http.StatusNoContent)
	wantStatus(t, "signing in as cy", signIn(bo, map[string]string{"username": "cy", "password": "cy's long password"}), http.StatusOK)
	wantError(t, "agreeing as bo, signed in as cy", agreeAs(bo, request, "bo"), http.StatusConflict, "user_changed")
	wantError(t, "agreeing without saying as whom", agreeAs(bo, request, ""), http.StatusConflict, "user_changed")
	agreed := agreeAs(bo, request, "cy")
	wantStatus(t, "trading the code", phone.redeem(phone.code(agreed), phone.verifier), http.StatusOK)
	if phone.username != "cy" {
		t.Fatalf("the phone is signed in as %q, want cy", phone.username)
	}
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 1 || list[0].Name != "The family's tablet" {
		t.Fatalf("cy's phones are %+v", list)
	}
	wantError(t, "reading an answered question", readQuestion(bo, request), http.StatusNotFound, "sign_in_request_invalid")
	wantError(t, "answering twice", agree(t, bo, request), http.StatusNotFound, "sign_in_request_invalid")

	// An App's own sign-in is no phone's, and needs no agreement.
	request = openApp(t, bo)
	var q question
	readQuestion(bo, request).JSON(t, &q)
	if q != (question{AppID: notesID, AppName: "Fixture Notes"}) {
		t.Fatalf("the App's own sign-in is %+v", q)
	}
	if who := continueToApp(t, bo, request); who.Username != "cy" {
		t.Fatalf("the App sees %+v, want cy", who)
	}
}

func TestTheHubRefusesAPhoneSignInThatBreaksTheRules(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithoutSisterApp})
	wantStatus(t, "install other", install(admin, otherID), http.StatusCreated)
	phone := scan(t, hub, qrCodes(t, admin)[notesID].URI, "Ana's phone")
	ask := func(key, value string) *harness.Response {
		q := phone.request()
		q.Set(key, value)
		if value == "" {
			q.Del(key)
		}
		return admin.DoURL(http.MethodGet, phone.authorize+"?"+q.Encode(), nil)
	}

	// The longest name there is still passes.
	if r := ask("device_name", strings.Repeat("é", 100)); !strings.HasPrefix(r.Header.Get("Location"), hub.URL+"/app-sign-in?request=") {
		t.Fatalf("a name of 100 characters: %s to %q", r.Status, r.Header.Get("Location"))
	}

	// The app is told what is wrong with its request.
	for _, c := range []struct{ what, key, value, err string }{
		{"no PKCE", "code_challenge", "", "invalid_request"},
		{"plain PKCE", "code_challenge_method", "plain", "invalid_request"},
		{"a PKCE method left to the default, plain", "code_challenge_method", "", "invalid_request"},
		{"no offline_access", "scope", "openid profile", "invalid_scope"},
		{"another flow", "response_type", "id_token", "unauthorized_client"},
		{"no device name", "device_name", "", "invalid_request"},
		{"a blank device name", "device_name", "  ", "invalid_request"},
		{"a device name that is too long", "device_name", strings.Repeat("é", 101), "invalid_request"},
		{"a device name of two lines", "device_name", "Ana's\nphone", "invalid_request"},
	} {
		r := ask(c.key, c.value)
		back, answer, _ := strings.Cut(strings.Replace(r.Header.Get("Location"), "#", "?", 1), "?")
		q, _ := url.ParseQuery(answer)
		if r.StatusCode != http.StatusFound || back != notesReturn || q.Get("error") != c.err || q.Get("state") != phone.state || q.Has("code") {
			t.Errorf("%s: %s to %q, want %s with %s", c.what, r.Status, r.Header.Get("Location"), notesReturn, c.err)
		}
	}

	// A request from nowhere the Hub knows is sent nowhere.
	for _, c := range []struct{ what, key, value string }{
		{"a web address", "redirect_uri", "https://evil.example/signed-in"},
		{"the App's own address", "redirect_uri", notesURL + "/auth/callback"},
		{"this computer", "redirect_uri", "http://127.0.0.1:1234/signed-in"},
		{"another app's scheme", "redirect_uri", "org.example.evil:/signed-in"},
		{"another path", "redirect_uri", notesReturn + "/elsewhere"},
		{"another spelling", "redirect_uri", strings.Replace(notesReturn, "-", "%2D", 1)},
		{"a host", "redirect_uri", strings.Replace(notesReturn, ":/", "://", 1)},
		{"no address", "redirect_uri", ""},
		{"an App without a Sister App", "client_id", "phone:" + otherID},
		{"an App that is not installed", "client_id", "phone:org.example.none"},
	} {
		if r := ask(c.key, c.value); r.StatusCode != http.StatusBadRequest || r.Header.Get("Location") != "" {
			t.Errorf("%s: %s to %q, want 400", c.what, r.Status, r.Header.Get("Location"))
		}
	}
}

func TestAPhonesCodesAndTokensAreItsAlone(t *testing.T) {
	t.Parallel()
	otherWithSisterApp := func(m string) string { return withSisterApp(otherWithoutSisterApp(m)) }
	hub, admin := pairingHub(t, nil, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithSisterApp})
	wantStatus(t, "install other", install(admin, otherID), http.StatusCreated)
	phone := scan(t, hub, qrCodes(t, admin)[notesID].URI, "Ana's phone")
	newCode := func() string { return phone.code(agree(t, admin, phone.open(admin))) }

	// Whoever intercepts a code cannot use it without the PKCE verifier.
	for what, verifier := range map[string]string{"another verifier": random(), "no verifier": ""} {
		if r := phone.redeem(newCode(), verifier); r.StatusCode != http.StatusBadRequest {
			t.Fatalf("trading a code with %s: %s %s", what, r.Status, r.Body)
		}
	}
	otherPhone := *phone
	otherPhone.client = "phone:" + otherID
	if r := otherPhone.redeem(newCode(), phone.verifier); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("trading a code as another App's phone: %s %s", r.Status, r.Body)
	}
	if list := devices(t, admin, "/api/v1/me/devices"); len(list) != 0 {
		t.Fatalf("refused codes connected %+v", list)
	}
	code := newCode()
	wantStatus(t, "trading the code", phone.redeem(code, phone.verifier), http.StatusOK)
	if r := phone.redeem(code, phone.verifier); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("trading the code again: %s %s", r.Status, r.Body)
	}
	if list := devices(t, admin, "/api/v1/me/devices"); len(list) != 1 {
		t.Fatalf("one sign-in connected %+v", list)
	}

	// Its tokens work neither for another App nor as the App itself.
	wantStatus(t, "calling its App", phone.callApp(notesURL), http.StatusOK)
	if r := phone.callApp("https://other." + harness.Domain); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("another App accepts the phone's token: %s %s", r.Status, r.Body)
	}
	for _, client := range []string{notesID, otherID, "phone:" + otherID} {
		if r := phone.refreshWith(client, phone.refreshToken); r.StatusCode < 400 {
			t.Fatalf("refreshing the phone's token as %s: %s %s", client, r.Status, r.Body)
		}
	}
	wantStatus(t, "refreshing as itself", phone.refresh(), http.StatusOK)
}

func TestAUserRestrictedOutOfAnAppCannotUseItOnTheirPhone(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	phone := pair(t, hub, bo, notesID, "Bo's phone")
	agreedTo := scan(t, hub, qrCodes(t, bo)[notesID].URI, "Bo's second phone")
	code := agreedTo.code(agree(t, bo, agreedTo.open(bo)))
	opened := scan(t, hub, qrCodes(t, bo)[notesID].URI, "Bo's third phone")
	request := opened.open(bo)

	// Restricted out, Bo's phone stops working at once, and a sign-in
	// already under way ends there.
	restrict(t, admin, restriction{Restricted: true, Users: []string{"ana"}})
	if r := phone.callApp(notesURL); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App accepts a restricted User's phone: %s %s", r.Status, r.Body)
	}
	if r := phone.refresh(); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("a restricted User's phone refreshing: %s %s", r.Status, r.Body)
	}
	if r := agreedTo.redeem(code, agreedTo.verifier); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("trading a code from before the restriction: %s %s", r.Status, r.Body)
	}
	wantError(t, "agreeing while restricted", agree(t, bo, request), http.StatusForbidden, "app_not_allowed")
	wantError(t, "signing in while restricted", agree(t, bo, opened.open(bo)), http.StatusForbidden, "app_not_allowed")
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 1 || list[0].Name != "Bo's phone" {
		t.Fatalf("bo's phones are %+v, want only the one from before", list)
	}
}

// A phone connected with a one-time code, before phones signed in at the
// Hub (#75), keeps working after the update.
func TestAPhoneConnectedBeforeTheUpdateStillWorks(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)

	// Take the Hub's database back to what the Release before left: its
	// tables, a code nobody used, and a phone with its refresh token.
	hub.Compose(t, "stop", "hub")
	hub.Compose(t, "exec", "-T", "--env", "PGPASSWORD=hub", "postgres", "psql", "--username", "hub", "--dbname", "hub", "--set", "ON_ERROR_STOP=1", "--command", `
		DELETE FROM schema_migrations WHERE name = '0012_phones_sign_in_at_the_hub.sql';
		ALTER TABLE oidc_auth_requests DROP COLUMN device_name;
		CREATE TABLE pairing_codes (
			code_hash   bytea PRIMARY KEY,
			user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
			app_id      text NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
			created_at  timestamptz NOT NULL DEFAULT now(),
			expires_at  timestamptz NOT NULL,
			UNIQUE (user_id, app_id)
		);
		INSERT INTO pairing_codes (code_hash, user_id, app_id, expires_at)
			SELECT 'unused', id, '`+notesID+`', now() + interval '5 minutes' FROM users;
		WITH phone AS (
			INSERT INTO devices (user_id, app_id, name) SELECT id, '`+notesID+`', 'Ana''s old phone' FROM users
			RETURNING id, user_id
		)
		INSERT INTO oidc_refresh_tokens (id, token_hash, client_id, user_id, device_id, scopes, audience, amr, auth_time, expires_at)
			SELECT 'old-phone', sha256('the old phone''s refresh token'), '`+notesID+`', user_id, id,
				'{openid,profile,offline_access}', '{`+notesID+`}', '{}', now(), now() + interval '30 days' FROM phone;`)
	hub.Restart(t, "hub")
	admin = signedInAgain(t, hub, admin)

	phone := scan(t, hub, qrCodes(t, admin)[notesID].URI, "")
	phone.nonce, phone.refreshToken = "", "the old phone's refresh token"
	wantStatus(t, "the old phone refreshing", phone.refresh(), http.StatusOK)
	if phone.username != "ana" || phone.appURL != notesURL {
		t.Fatalf("the ID token names %q and the App at %q, want ana and %s", phone.username, phone.appURL, notesURL)
	}
	wantStatus(t, "the old phone calling its App", phone.callApp(notesURL), http.StatusOK)
	if list := devices(t, admin, "/api/v1/me/devices"); len(list) != 1 || list[0].Name != "Ana's old phone" {
		t.Fatalf("ana's phones are %+v", list)
	}
}

func TestAnAdminDisconnectsAUsersPhone(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	cy := invite(t, hub, admin, "cy", "cy's long password")
	lost := pair(t, hub, bo, notesID, "Bo's old phone")
	kept := pair(t, hub, bo, notesID, "Bo's new phone")
	for _, p := range []*sisterApp{lost, kept} {
		wantStatus(t, "refreshing", p.refresh(), http.StatusOK)
	}

	list := devices(t, admin, "/api/v1/users/bo/devices")
	if len(list) != 2 {
		t.Fatalf("the Admin sees bo's phones as %+v", list)
	}
	var lostID int64
	for _, d := range list {
		if d.Name == "Bo's old phone" {
			lostID = d.ID
		}
	}
	// Only an Admin or the phone's own User may disconnect it.
	wantError(t, "a User listing someone else's phones", cy.Get("/api/v1/users/bo/devices"), http.StatusForbidden, "admin_only")
	wantError(t, "a User disconnecting someone else's phone", cy.Do(http.MethodDelete, "/api/v1/me/devices/"+itoa(lostID), nil),
		http.StatusNotFound, "not_found")
	wantError(t, "a User disconnecting through the Admin's endpoint", bo.Do(http.MethodDelete, "/api/v1/users/bo/devices/"+itoa(lostID), nil),
		http.StatusForbidden, "admin_only")
	wantError(t, "listing the phones of nobody", admin.Get("/api/v1/users/nobody/devices"), http.StatusNotFound, "not_found")

	wantStatus(t, "the Admin disconnecting bo's old phone",
		admin.Do(http.MethodDelete, "/api/v1/users/bo/devices/"+itoa(lostID), nil), http.StatusNoContent)
	if r := lost.callApp("https://notes." + harness.Domain); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App still accepts the disconnected phone's token: %s %s", r.Status, r.Body)
	}
	if r := lost.refresh(); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("the disconnected phone refreshing: %s %s", r.Status, r.Body)
	}
	wantStatus(t, "the other phone refreshing", kept.refresh(), http.StatusOK)

	// A Sister App that signs out revokes its refresh token, which
	// disconnects its phone.
	var discovery struct {
		RevocationEndpoint string `json:"revocation_endpoint"`
	}
	admin.Get("/oidc/.well-known/openid-configuration").JSON(t, &discovery)
	r := kept.http.PostForm(discovery.RevocationEndpoint, url.Values{
		"token": {kept.refreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {kept.client}})
	wantStatus(t, "the Sister App signing out", r, http.StatusOK)
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 0 {
		t.Fatalf("bo's phones after the last one signed out are %+v", list)
	}
}
