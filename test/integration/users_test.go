//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

const userPassword = "a long user password"

func TestAdminInvitesAUserWhoSetsTheirOwnPassword(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")

	r := admin.client.Post("/api/v1/invites", nil)
	wantStatus(t, "create invite", r, http.StatusCreated)
	var link linkResponse
	r.JSON(t, &link)
	if link.Token == "" || !strings.HasPrefix(link.URL, hub.URL+"/") || !strings.Contains(link.URL, link.Token) {
		t.Fatalf("invite link %+v does not point at the Hub with its token", link)
	}

	// The invite link opens the front end.
	if r := hub.Client(t).Get("/join"); r.StatusCode != http.StatusOK {
		t.Fatalf("GET /join: %s", r.Status)
	}

	bo := hub.Client(t)
	r = bo.Post("/api/v1/join", map[string]string{"token": link.Token, "username": "bo", "password": "short"})
	wantError(t, "join with a weak password", r, http.StatusUnprocessableEntity, "weak_password")
	r = bo.Post("/api/v1/join", map[string]string{"token": link.Token, "username": "ana", "password": userPassword})
	wantError(t, "join with a taken username", r, http.StatusConflict, "username_taken")
	r = bo.Post("/api/v1/join", map[string]string{"token": link.Token, "username": "bo", "password": userPassword})
	wantStatus(t, "join", r, http.StatusCreated)
	var me sessionInfo
	bo.Get("/api/v1/session").JSON(t, &me)
	if me.User.Username != "bo" || me.User.Role != "user" {
		t.Fatalf("joined as %+v, want User bo", me.User)
	}

	// Each invite link works once.
	r = hub.Client(t).Post("/api/v1/join", map[string]string{"token": link.Token, "username": "cy", "password": userPassword})
	wantError(t, "reuse an invite", r, http.StatusGone, "invite_invalid")

	// The password bo chose is theirs to sign in with.
	wantStatus(t, "sign in as bo", signIn(hub.Client(t), map[string]string{"username": "bo", "password": userPassword}), http.StatusOK)

	// Admins see Users with their role and last sign-in.
	var users userListing
	admin.client.Get("/api/v1/users").JSON(t, &users)
	got := map[string]string{}
	for _, u := range users.Users {
		got[u.Username] = u.Role
		if u.LastSignInAt == nil {
			t.Errorf("%s has no last sign-in", u.Username)
		}
	}
	if len(got) != 2 || got["ana"] != "admin" || got["bo"] != "user" {
		t.Fatalf("users = %s, want Admin ana and User bo", r.Body)
	}

	// An Admin can revoke an invite before it is used.
	r = admin.client.Post("/api/v1/invites", nil)
	r.JSON(t, &link)
	var pending struct {
		Invites []struct {
			ID        int64  `json:"id"`
			CreatedBy string `json:"createdBy"`
		} `json:"invites"`
	}
	admin.client.Get("/api/v1/invites").JSON(t, &pending)
	if len(pending.Invites) != 1 || pending.Invites[0].ID != link.ID || pending.Invites[0].CreatedBy != "ana" {
		t.Fatalf("pending invites = %+v, want only the new one by ana", pending)
	}
	wantStatus(t, "revoke invite", admin.client.Do(http.MethodDelete, "/api/v1/invites/"+itoa(link.ID), nil), http.StatusNoContent)
	r = hub.Client(t).Post("/api/v1/join", map[string]string{"token": link.Token, "username": "cy", "password": userPassword})
	wantError(t, "join with a revoked invite", r, http.StatusGone, "invite_invalid")
}

func TestAdminsMustUseASecondFactor(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	password := setUpFirstAdmin(t, hub, "ana")
	c := hub.Client(t)
	wantStatus(t, "sign in", signIn(c, map[string]string{"username": "ana", "password": password}), http.StatusOK)

	// Until the Admin turns on a second factor, Admin screens stay shut.
	wantError(t, "list users without a second factor", c.Get("/api/v1/users"), http.StatusForbidden, "second_factor_required")

	r := c.Post("/api/v1/me/second-factor", nil)
	wantStatus(t, "start second factor", r, http.StatusCreated)
	var e struct {
		Secret string `json:"secret"`
	}
	r.JSON(t, &e)
	auth := newAuthenticator(t, e.Secret)
	r = c.Post("/api/v1/me/second-factor/confirm", map[string]string{"code": "000000"})
	wantError(t, "confirm with a wrong code", r, http.StatusUnauthorized, "bad_second_factor")
	wantStatus(t, "confirm", c.Post("/api/v1/me/second-factor/confirm", map[string]string{"code": auth.code()}), http.StatusNoContent)

	var me sessionInfo
	c.Get("/api/v1/session").JSON(t, &me)
	if !me.User.SecondFactor {
		t.Fatalf("session after confirming = %+v, want second factor on", me.User)
	}
	wantStatus(t, "list users with a second factor", c.Get("/api/v1/users"), http.StatusOK)

	// Signing in now takes a code.
	d := hub.Client(t)
	wantError(t, "sign in without a code", signIn(d, map[string]string{"username": "ana", "password": password}),
		http.StatusUnauthorized, "second_factor_required")
	wantError(t, "sign in with a wrong code", signIn(d, map[string]string{"username": "ana", "password": password, "code": "123456"}),
		http.StatusUnauthorized, "bad_second_factor")
	code := auth.code()
	wantStatus(t, "sign in with a code", signIn(d, map[string]string{"username": "ana", "password": password, "code": code}), http.StatusOK)
	wantError(t, "sign in with a used code", signIn(hub.Client(t), map[string]string{"username": "ana", "password": password, "code": code}),
		http.StatusUnauthorized, "bad_second_factor")
	wantError(t, "wrong password with a good code", signIn(hub.Client(t), map[string]string{"username": "ana", "password": "not the password", "code": auth.code()}),
		http.StatusUnauthorized, "bad_credentials")

	// An Admin cannot turn their second factor off.
	r = c.Do(http.MethodDelete, "/api/v1/me/second-factor", map[string]string{"code": auth.code()})
	wantError(t, "Admin turns off second factor", r, http.StatusConflict, "second_factor_required_for_admins")
}

func TestUsersMayTurnSecondFactorOnAndOff(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	bo := invite(t, hub, admin.client, "bo", userPassword)

	auth := turnOnSecondFactor(t, bo)
	wantError(t, "sign in without a code", signIn(hub.Client(t), map[string]string{"username": "bo", "password": userPassword}),
		http.StatusUnauthorized, "second_factor_required")

	r := bo.Do(http.MethodDelete, "/api/v1/me/second-factor", map[string]string{"code": "000000"})
	wantError(t, "turn off with a wrong code", r, http.StatusUnauthorized, "bad_second_factor")
	wantStatus(t, "turn off", bo.Do(http.MethodDelete, "/api/v1/me/second-factor", map[string]string{"code": auth.code()}), http.StatusNoContent)
	wantStatus(t, "sign in without a code", signIn(hub.Client(t), map[string]string{"username": "bo", "password": userPassword}), http.StatusOK)
}

func TestWrongCodesPauseSecondFactorSignIn(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	c := hub.Client(t)
	for i := 0; i < 4; i++ {
		wantError(t, "wrong code", signIn(c, map[string]string{"username": "ana", "password": admin.password, "code": "000000"}),
			http.StatusUnauthorized, "bad_second_factor")
	}
	wantError(t, "fifth wrong code", signIn(c, map[string]string{"username": "ana", "password": admin.password, "code": "000000"}),
		http.StatusTooManyRequests, "too_many_attempts")
	wantError(t, "right code while paused", signIn(c, map[string]string{"username": "ana", "password": admin.password, "code": admin.auth.code()}),
		http.StatusTooManyRequests, "too_many_attempts")
}

func TestAdminOnlyEndpointsRefuseEveryoneElse(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	bo := invite(t, hub, admin.client, "bo", userPassword)
	turnOnSecondFactor(t, bo) // a second factor does not make a User an Admin

	endpoints := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/users", nil},
		{http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "admin"}},
		{http.MethodPut, "/api/v1/users/ana/role", map[string]string{"role": "user"}},
		{http.MethodPost, "/api/v1/users/ana/password-reset", nil},
		{http.MethodDelete, "/api/v1/users/ana/second-factor", nil},
		{http.MethodGet, "/api/v1/invites", nil},
		{http.MethodPost, "/api/v1/invites", nil},
		{http.MethodDelete, "/api/v1/invites/1", nil},
		{http.MethodGet, "/api/v1/apps/org.example.app", nil},
		{http.MethodPost, "/api/v1/apps/org.example.app/stop", nil},
		{http.MethodPost, "/api/v1/apps/org.example.app/start", nil},
		{http.MethodPost, "/api/v1/apps/org.example.app/restart", nil},
		{http.MethodGet, "/api/v1/apps/org.example.app/logs", nil},
		{http.MethodGet, "/api/v1/alerts", nil},
	}
	anonymous := hub.Client(t)
	for _, e := range endpoints {
		wantError(t, "User: "+e.method+" "+e.path, bo.Do(e.method, e.path, e.body), http.StatusForbidden, "admin_only")
		wantError(t, "signed out: "+e.method+" "+e.path, anonymous.Do(e.method, e.path, e.body), http.StatusUnauthorized, "not_signed_in")
	}
	// Nothing changed.
	var me sessionInfo
	bo.Get("/api/v1/session").JSON(t, &me)
	if me.User.Role != "user" {
		t.Fatalf("bo is %s after refused requests", me.User.Role)
	}
}

func TestAdminsPromoteAndDemoteButKeepOneAdmin(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	bo := invite(t, hub, admin.client, "bo", userPassword)

	r := admin.client.Do(http.MethodPut, "/api/v1/users/ana/role", map[string]string{"role": "user"})
	wantError(t, "demote the only Admin", r, http.StatusConflict, "last_admin")
	r = admin.client.Do(http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "owner"})
	wantError(t, "unknown role", r, http.StatusUnprocessableEntity, "invalid_role")
	r = admin.client.Do(http.MethodPut, "/api/v1/users/nobody/role", map[string]string{"role": "admin"})
	wantError(t, "unknown User", r, http.StatusNotFound, "not_found")

	r = admin.client.Do(http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "admin"})
	wantStatus(t, "promote bo", r, http.StatusOK)
	// bo's session is an Admin's now, but Admin screens wait for a second
	// factor.
	var me sessionInfo
	bo.Get("/api/v1/session").JSON(t, &me)
	if me.User.Role != "admin" {
		t.Fatalf("bo after promotion is %s", me.User.Role)
	}
	wantError(t, "new Admin without second factor", bo.Get("/api/v1/users"), http.StatusForbidden, "second_factor_required")
	turnOnSecondFactor(t, bo)
	wantStatus(t, "new Admin with second factor", bo.Get("/api/v1/users"), http.StatusOK)

	// With two Admins, either may be demoted, even by themselves.
	wantStatus(t, "ana demotes herself", admin.client.Do(http.MethodPut, "/api/v1/users/ana/role", map[string]string{"role": "user"}), http.StatusOK)
	wantError(t, "demoted Admin", admin.client.Get("/api/v1/users"), http.StatusForbidden, "admin_only")
	wantError(t, "demote the last Admin", bo.Do(http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "user"}),
		http.StatusConflict, "last_admin")
}

func TestRecoveryKitCodeGetsAnAdminPastALostSecondFactor(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	bo := invite(t, hub, admin.client, "bo", userPassword)
	turnOnSecondFactor(t, bo)

	// A User cannot use the Admin recovery code.
	r := signIn(hub.Client(t), map[string]string{"username": "bo", "password": userPassword, "recoveryCode": admin.recoveryCode})
	wantError(t, "User signs in with the recovery code", r, http.StatusUnauthorized, "bad_second_factor")
	r = signIn(hub.Client(t), map[string]string{"username": "ana", "password": admin.password, "recoveryCode": "WRONG-CODE"})
	wantError(t, "wrong recovery code", r, http.StatusUnauthorized, "bad_second_factor")

	// ana lost her phone. The Recovery Kit gets her in, typed by hand.
	c := hub.Client(t)
	r = signIn(c, map[string]string{"username": "ana", "password": admin.password,
		"recoveryCode": strings.ToLower(admin.recoveryCode)})
	wantStatus(t, "sign in with the recovery code", r, http.StatusOK)
	var signed signInResponse
	r.JSON(t, &signed)
	if signed.RecoveryKit == nil || len(signed.RecoveryKit.RecoveryCode) < 20 || signed.RecoveryKit.RecoveryCode == admin.recoveryCode {
		t.Fatalf("sign in with the recovery code gave no replacement code: %s", r.Body)
	}
	// The lost second factor is gone, so she sets up a new one before
	// using Admin screens again.
	if signed.User.SecondFactor {
		t.Fatalf("the lost second factor is still on: %s", r.Body)
	}
	wantError(t, "Admin screens before a new second factor", c.Get("/api/v1/users"), http.StatusForbidden, "second_factor_required")
	turnOnSecondFactor(t, c)
	wantStatus(t, "Admin screens with a new second factor", c.Get("/api/v1/users"), http.StatusOK)

	// The old code is used up; the replacement works.
	r = signIn(hub.Client(t), map[string]string{"username": "ana", "password": admin.password, "recoveryCode": admin.recoveryCode})
	wantError(t, "reuse the old recovery code", r, http.StatusUnauthorized, "bad_second_factor")
	r = signIn(hub.Client(t), map[string]string{"username": "ana", "password": admin.password, "recoveryCode": signed.RecoveryKit.RecoveryCode})
	wantStatus(t, "sign in with the replacement recovery code", r, http.StatusOK)
}

func TestAdminResetsAUsersPassword(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	bo := invite(t, hub, admin.client, "bo", userPassword)
	boAuth := turnOnSecondFactor(t, bo)

	wantError(t, "reset an unknown User", admin.client.Post("/api/v1/users/nobody/password-reset", nil), http.StatusNotFound, "not_found")
	r := admin.client.Post("/api/v1/users/bo/password-reset", nil)
	wantStatus(t, "create reset link", r, http.StatusCreated)
	var link linkResponse
	r.JSON(t, &link)
	if !strings.HasPrefix(link.URL, hub.URL+"/") || !strings.Contains(link.URL, link.Token) {
		t.Fatalf("reset link %+v does not point at the Hub with its token", link)
	}

	const newPassword = "a brand new password"
	c := hub.Client(t)
	wantError(t, "reset to a weak password", c.Post("/api/v1/password-reset", map[string]string{"token": link.Token, "password": "short"}),
		http.StatusUnprocessableEntity, "weak_password")
	wantStatus(t, "reset", c.Post("/api/v1/password-reset", map[string]string{"token": link.Token, "password": newPassword}), http.StatusNoContent)
	wantError(t, "reuse the reset link", c.Post("/api/v1/password-reset", map[string]string{"token": link.Token, "password": newPassword}),
		http.StatusGone, "reset_invalid")

	// bo is signed out everywhere, the old password is dead, and the new one
	// still needs bo's second factor.
	wantError(t, "old session after reset", bo.Get("/api/v1/session"), http.StatusUnauthorized, "not_signed_in")
	wantError(t, "old password", signIn(c, map[string]string{"username": "bo", "password": userPassword, "code": boAuth.code()}),
		http.StatusUnauthorized, "bad_credentials")
	wantError(t, "new password without code", signIn(c, map[string]string{"username": "bo", "password": newPassword}),
		http.StatusUnauthorized, "second_factor_required")
	wantStatus(t, "new password", signIn(c, map[string]string{"username": "bo", "password": newPassword, "code": boAuth.code()}), http.StatusOK)

	// bo lost his phone too: an Admin clears his second factor.
	wantError(t, "reset an unknown User's second factor", admin.client.Do(http.MethodDelete, "/api/v1/users/nobody/second-factor", nil),
		http.StatusNotFound, "not_found")
	wantStatus(t, "reset bo's second factor", admin.client.Do(http.MethodDelete, "/api/v1/users/bo/second-factor", nil), http.StatusNoContent)
	wantStatus(t, "sign in without a code", signIn(hub.Client(t), map[string]string{"username": "bo", "password": newPassword}), http.StatusOK)

	// No one strips an Admin's second factor, not even another Admin: Admins
	// use the Recovery Kit.
	wantError(t, "Admin resets own second factor", admin.client.Do(http.MethodDelete, "/api/v1/users/ana/second-factor", nil),
		http.StatusUnprocessableEntity, "use_recovery_kit")
	wantStatus(t, "promote bo", admin.client.Do(http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "admin"}), http.StatusOK)
	turnOnSecondFactor(t, signedInClient(t, hub, "bo", newPassword))
	wantError(t, "Admin resets another Admin's second factor", admin.client.Do(http.MethodDelete, "/api/v1/users/bo/second-factor", nil),
		http.StatusUnprocessableEntity, "use_recovery_kit")
}

func TestUsersSeeAndSignOutTheirSessions(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	laptop := invite(t, hub, admin.client, "bo", userPassword)
	phone := hub.Client(t)
	wantStatus(t, "sign in on phone", phone.DoWithHeaders(http.MethodPost, "/api/v1/session",
		map[string]string{"username": "bo", "password": userPassword}, http.Header{"User-Agent": {"Bo's phone"}}), http.StatusOK)
	tablet := hub.Client(t)
	wantStatus(t, "sign in on tablet", signIn(tablet, map[string]string{"username": "bo", "password": userPassword}), http.StatusOK)

	type sessionList struct {
		Sessions []struct {
			ID      int64  `json:"id"`
			Current bool   `json:"current"`
			Device  string `json:"device"`
		} `json:"sessions"`
	}
	var list sessionList
	laptop.Get("/api/v1/me/sessions").JSON(t, &list)
	if len(list.Sessions) != 3 {
		t.Fatalf("sessions = %+v, want laptop, phone and tablet", list)
	}
	var phoneID int64
	current := 0
	for _, s := range list.Sessions {
		if s.Current {
			current++
		}
		if s.Device == "Bo's phone" {
			phoneID = s.ID
		}
	}
	if current != 1 || phoneID == 0 {
		t.Fatalf("sessions = %+v, want one current and the phone named", list)
	}
	// Another User's sessions are not theirs to see or end.
	var anaList sessionList
	admin.client.Get("/api/v1/me/sessions").JSON(t, &anaList)
	for _, s := range anaList.Sessions {
		if s.ID == phoneID {
			t.Fatalf("ana sees bo's phone session")
		}
	}
	wantError(t, "ana signs out bo's phone", admin.client.Do(http.MethodDelete, "/api/v1/me/sessions/"+itoa(phoneID), nil),
		http.StatusNotFound, "not_found")
	wantStatus(t, "phone still signed in", phone.Get("/api/v1/session"), http.StatusOK)

	wantStatus(t, "sign out the phone", laptop.Do(http.MethodDelete, "/api/v1/me/sessions/"+itoa(phoneID), nil), http.StatusNoContent)
	wantError(t, "phone after sign out", phone.Get("/api/v1/session"), http.StatusUnauthorized, "not_signed_in")
	wantStatus(t, "laptop still signed in", laptop.Get("/api/v1/session"), http.StatusOK)

	// Changing the password signs out every other session.
	r := laptop.Do(http.MethodPut, "/api/v1/me/password", map[string]string{"currentPassword": "wrong", "newPassword": "another long password"})
	wantError(t, "change password with a wrong current one", r, http.StatusUnauthorized, "bad_credentials")
	r = laptop.Do(http.MethodPut, "/api/v1/me/password", map[string]string{"currentPassword": userPassword, "newPassword": "another long password"})
	wantStatus(t, "change password", r, http.StatusNoContent)
	wantError(t, "tablet after password change", tablet.Get("/api/v1/session"), http.StatusUnauthorized, "not_signed_in")
	wantStatus(t, "laptop after password change", laptop.Get("/api/v1/session"), http.StatusOK)
}
