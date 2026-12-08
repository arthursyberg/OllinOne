//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

const (
	notesPhoneClient = "phone:" + notesID
	otherID          = "org.ollinone.fixture.other"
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

type pairingCode struct {
	AppID     string    `json:"appId"`
	Code      string    `json:"code"`
	Hub       string    `json:"hub"`
	URI       string    `json:"uri"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// connectPhone is what the Hub does when a User presses "Connect phone".
func connectPhone(t *testing.T, user *harness.Client, appID string) pairingCode {
	t.Helper()
	r := user.Post("/api/v1/apps/"+appID+"/pairing", nil)
	wantStatus(t, "connect phone", r, http.StatusCreated)
	var c pairingCode
	r.JSON(t, &c)
	return c
}

// sisterApp is a scripted fake Sister App on a phone: it holds no Hub
// session, only what Pairing gave it.
type sisterApp struct {
	t            *testing.T
	http         *harness.Client
	hub          string
	issuer       string
	client       string
	refreshToken string
	access       string
}

type pairedJSON struct {
	DeviceID     int64  `json:"deviceId"`
	AppID        string `json:"appId"`
	Username     string `json:"username"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	RefreshToken string `json:"refreshToken"`
}

// scan reads a QR code's text the way a Sister App does, and trades its
// code at the Hub it names.
func scan(t *testing.T, hub *harness.Hub, qr, device string) (*sisterApp, *harness.Response) {
	t.Helper()
	u, err := url.Parse(qr)
	if err != nil || u.Scheme != "ollinone" || u.Host != "pair" {
		t.Fatalf("the QR code holds %q, want ollinone://pair?...", qr)
	}
	q := u.Query()
	phone := &sisterApp{t: t, http: hub.Client(t), hub: q.Get("hub")}
	r := phone.http.DoURL(http.MethodPost, phone.hub+"/api/v1/pairing",
		map[string]string{"code": q.Get("code"), "device": device})
	if r.StatusCode == http.StatusOK {
		var p pairedJSON
		r.JSON(t, &p)
		phone.issuer, phone.client, phone.refreshToken = p.Issuer, p.ClientID, p.RefreshToken
	}
	return phone, r
}

// pair scans a fresh code for appID and expects it to work.
func pair(t *testing.T, hub *harness.Hub, user *harness.Client, appID, device string) *sisterApp {
	t.Helper()
	phone, r := scan(t, hub, connectPhone(t, user, appID).URI, device)
	wantStatus(t, "pairing "+device, r, http.StatusOK)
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
	r := p.refreshWith(p.client, p.refreshToken)
	if r.StatusCode == http.StatusOK {
		var tokens struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			IDToken      string `json:"id_token"`
		}
		r.JSON(p.t, &tokens)
		if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.IDToken == "" {
			p.t.Fatalf("refreshing gave %s, want access, refresh and ID tokens", r.Body)
		}
		p.access, p.refreshToken = tokens.AccessToken, tokens.RefreshToken
	}
	return r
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

func TestAUserConnectsAPhoneByScanningAQRCode(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithoutSisterApp})
	wantStatus(t, "install other", install(admin, otherID), http.StatusCreated)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	notesURL, otherURL := "https://notes."+harness.DefaultHost, "https://other."+harness.DefaultHost

	// Only the App with a Sister App offers "Connect phone".
	var apps struct {
		Apps []struct {
			ID        string
			SisterApp *struct {
				ID     string
				Stores struct{ PlayStore string }
			}
		}
	}
	bo.Get("/api/v1/apps").JSON(t, &apps)
	for _, a := range apps.Apps {
		switch {
		case a.ID == notesID && (a.SisterApp == nil || a.SisterApp.ID != "org.ollinone.fixture.notes.phone" ||
			!strings.HasPrefix(a.SisterApp.Stores.PlayStore, "https://play.google.com/")):
			t.Fatalf("the App with a Sister App lists %+v", a.SisterApp)
		case a.ID == otherID && a.SisterApp != nil:
			t.Fatalf("the App without a Sister App lists %+v", a.SisterApp)
		}
	}
	wantError(t, "connecting a phone to an App without a Sister App", bo.Post("/api/v1/apps/"+otherID+"/pairing", nil),
		http.StatusNotFound, "no_sister_app")
	wantError(t, "connecting a phone to an App that is not installed", bo.Post("/api/v1/apps/org.example.none/pairing", nil),
		http.StatusNotFound, "no_sister_app")
	wantError(t, "connecting a phone without signing in", hub.Client(t).Post("/api/v1/apps/"+notesID+"/pairing", nil),
		http.StatusUnauthorized, "not_signed_in")

	// The QR code holds the Hub's address and a one-time code valid five
	// minutes.
	asked := time.Now()
	code := connectPhone(t, bo, notesID)
	if code.Hub != hub.URL || code.AppID != notesID || len(code.Code) < 32 {
		t.Fatalf("the pairing code is %+v", code)
	}
	if valid := code.ExpiresAt.Sub(asked); valid < 4*time.Minute || valid > 6*time.Minute {
		t.Fatalf("the pairing code is valid for %s, want five minutes", valid)
	}

	// The phone must say what it is called; a failed try leaves the code
	// usable.
	if _, r := scan(t, hub, code.URI, " "); r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "bad_device_name" {
		t.Fatalf("pairing without a device name: %s %s", r.Status, r.Body)
	}
	phone, r := scan(t, hub, code.URI, "Bo's phone")
	wantStatus(t, "pairing", r, http.StatusOK)
	var paired pairedJSON
	r.JSON(t, &paired)
	if paired.Username != "bo" || paired.AppID != notesID || paired.Issuer != hub.URL+"/oidc" ||
		paired.ClientID != notesPhoneClient || paired.RefreshToken == "" {
		t.Fatalf("pairing answered %+v", paired)
	}
	// A code works once.
	if _, r := scan(t, hub, code.URI, "Someone else's phone"); r.StatusCode != http.StatusGone || errorCode(t, r) != "pairing_code_invalid" {
		t.Fatalf("reusing a pairing code: %s %s", r.Status, r.Body)
	}

	// The Sister App gets access tokens with its refresh token, which
	// rotates.
	first := phone.refreshToken
	wantStatus(t, "refreshing", phone.refresh(), http.StatusOK)
	if r := phone.refreshWith(phone.client, first); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("reusing a rotated refresh token: %s %s", r.Status, r.Body)
	}
	// Its refresh token is the Sister App's alone: not the App's, nor
	// another App's.
	if r := phone.refreshWith(notesID, phone.refreshToken); r.StatusCode < 400 {
		t.Fatalf("refreshing a phone's token as the App: %s %s", r.Status, r.Body)
	}
	if r := phone.refreshWith("phone:"+otherID, phone.refreshToken); r.StatusCode < 400 {
		t.Fatalf("refreshing a phone's token as another App's phone: %s %s", r.Status, r.Body)
	}

	// The App accepts its Sister App's access token, and knows whose it
	// is; another App does not.
	r = phone.callApp(notesURL)
	wantStatus(t, "the Sister App calling its App", r, http.StatusOK)
	var who phoneUser
	r.JSON(t, &who)
	if who.Username != "bo" || who.ClientID != notesPhoneClient {
		t.Fatalf("the App sees %+v, want bo's phone", who)
	}
	if r := phone.callApp(otherURL); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("another App accepted the phone's token: %s %s", r.Status, r.Body)
	}

	// Bo sees the phone; the Admin's own list does not hold it.
	list := devices(t, bo, "/api/v1/me/devices")
	if len(list) != 1 || list[0].Name != "Bo's phone" || list[0].AppID != notesID || list[0].AppName != "Fixture Notes" ||
		list[0].ID != paired.DeviceID {
		t.Fatalf("bo's phones are %+v", list)
	}
	if mine := devices(t, admin, "/api/v1/me/devices"); len(mine) != 0 {
		t.Fatalf("the Admin's own phones are %+v", mine)
	}

	// Disconnecting it revokes its access at once.
	wantStatus(t, "disconnecting", bo.Do(http.MethodDelete, "/api/v1/me/devices/"+itoa(list[0].ID), nil), http.StatusNoContent)
	if r := phone.callApp(notesURL); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App still accepts a disconnected phone's token: %s %s", r.Status, r.Body)
	}
	if r := phone.refresh(); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("a disconnected phone refreshing: %s %s", r.Status, r.Body)
	}
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 0 {
		t.Fatalf("bo's phones after disconnecting are %+v", list)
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
	if r := lost.callApp("https://notes." + harness.DefaultHost); r.StatusCode != http.StatusUnauthorized {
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

func TestAPairingCodeWorksOnlyWhileFresh(t *testing.T) {
	t.Parallel()
	// Codes on this Hub work for five seconds rather than five minutes.
	const lifetime = 5 * time.Second
	hub, admin := pairingHub(t, []harness.Option{harness.WithEnv("OLLINONE_PAIRING_CODE_LIFETIME", lifetime.String())})
	bo := invite(t, hub, admin, "bo", "bo's long password")

	// Asking again replaces the code shown before.
	old := connectPhone(t, bo, notesID)
	fresh := connectPhone(t, bo, notesID)
	if _, r := scan(t, hub, old.URI, "Bo's phone"); r.StatusCode != http.StatusGone || errorCode(t, r) != "pairing_code_invalid" {
		t.Fatalf("scanning a replaced code: %s %s", r.Status, r.Body)
	}

	time.Sleep(time.Until(fresh.ExpiresAt) + time.Second)
	if _, r := scan(t, hub, fresh.URI, "Bo's phone"); r.StatusCode != http.StatusGone || errorCode(t, r) != "pairing_code_invalid" {
		t.Fatalf("scanning an expired code: %s %s", r.Status, r.Body)
	}
	if list := devices(t, bo, "/api/v1/me/devices"); len(list) != 0 {
		t.Fatalf("expired codes connected %+v", list)
	}
	// A new code works.
	wantStatus(t, "refreshing", pair(t, hub, bo, notesID, "Bo's phone").refresh(), http.StatusOK)
}

func TestAUserRestrictedOutOfAnAppCannotUseItOnTheirPhone(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t, nil)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	phone := pair(t, hub, bo, notesID, "Bo's phone")
	wantStatus(t, "refreshing", phone.refresh(), http.StatusOK)
	shown := connectPhone(t, bo, notesID)

	// Restricted out, Bo's phone stops working at once, the code already
	// shown no longer pairs, and no new one is given.
	restrict(t, admin, restriction{Restricted: true, Users: []string{"ana"}})
	if r := phone.callApp("https://notes." + harness.DefaultHost); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App accepts a restricted User's phone: %s %s", r.Status, r.Body)
	}
	if r := phone.refresh(); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("a restricted User's phone refreshing: %s %s", r.Status, r.Body)
	}
	if _, r := scan(t, hub, shown.URI, "Bo's other phone"); r.StatusCode != http.StatusForbidden || errorCode(t, r) != "app_not_allowed" {
		t.Fatalf("pairing with a code shown before the restriction: %s %s", r.Status, r.Body)
	}
	wantError(t, "connecting a phone while restricted", bo.Post("/api/v1/apps/"+notesID+"/pairing", nil),
		http.StatusForbidden, "app_not_allowed")
}
