package oidcprovider

import (
	"context"
	"errors"
	"fmt"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/arthursyberg/OllinOne/internal/identity"
)

// storage is op.Storage over the Hub's database.
type storage struct {
	db           *pgxpool.Pool
	users        Users
	restrictions Restrictions
	appURL       AppURL
	keys         *keys
	loginURL     func() string
}

var _ op.Storage = (*storage)(nil)

// authRequest is a stored sign-in request, as op.AuthRequest. deviceName is
// set when the App's Sister App asks, on the phone of that name.
type authRequest struct {
	id, appID, redirectURI, state, nonce, responseMode, codeChallenge string
	scopes                                                            []string
	userID                                                            *int64
	authTime                                                          *time.Time
	deviceName                                                        *string
}

func (a *authRequest) phone() bool { return a.deviceName != nil }

func (a *authRequest) GetID() string                      { return a.id }
func (a *authRequest) GetACR() string                     { return "" }
func (a *authRequest) GetAMR() []string                   { return nil }
func (a *authRequest) GetAudience() []string              { return []string{a.appID} }
func (a *authRequest) GetNonce() string                   { return a.nonce }
func (a *authRequest) GetRedirectURI() string             { return a.redirectURI }
func (a *authRequest) GetScopes() []string                { return a.scopes }
func (a *authRequest) GetState() string                   { return a.state }
func (a *authRequest) Done() bool                         { return a.userID != nil }
func (a *authRequest) GetResponseType() oidc.ResponseType { return oidc.ResponseTypeCode }
func (a *authRequest) GetResponseMode() oidc.ResponseMode { return oidc.ResponseMode(a.responseMode) }

func (a *authRequest) GetClientID() string {
	if a.phone() {
		return PhoneClientID(a.appID)
	}
	return a.appID
}

func (a *authRequest) GetCodeChallenge() *oidc.CodeChallenge {
	return &oidc.CodeChallenge{Challenge: a.codeChallenge, Method: oidc.CodeChallengeMethodS256}
}

func (a *authRequest) GetAuthTime() time.Time {
	if a.authTime == nil {
		return time.Time{}
	}
	return *a.authTime
}

func (a *authRequest) GetSubject() string {
	if a.userID == nil {
		return ""
	}
	return subject(*a.userID)
}

// CreateAuthRequest stores a validated authorization request. It is where
// PKCE becomes mandatory: the library itself requires it only of public
// clients, and would accept the plain method.
func (s *storage) CreateAuthRequest(ctx context.Context, r *oidc.AuthRequest, _ string) (op.AuthRequest, error) {
	if r.CodeChallenge == "" || r.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
		return nil, oidc.ErrInvalidRequest().WithDescription("PKCE with code_challenge_method=S256 is required")
	}
	if r.ResponseType != oidc.ResponseTypeCode {
		return nil, oidc.ErrUnauthorizedClient().WithDescription("only response_type=code is supported")
	}
	// form_post answers with a page that submits itself from an inline
	// script, which the Hub's Content-Security-Policy forbids.
	if r.ResponseMode != "" && r.ResponseMode != oidc.ResponseModeQuery {
		return nil, oidc.ErrInvalidRequest().WithDescription("only response_mode=query is supported")
	}
	appID, phone := appOfClient(r.ClientID)
	var deviceName *string
	if phone {
		name, err := s.checkPhoneRequest(ctx, r)
		if err != nil {
			return nil, err
		}
		deviceName = &name
	}
	// Forget sign-ins that were never finished.
	if _, err := s.db.Exec(ctx, `DELETE FROM oidc_auth_requests WHERE expires_at < now()`); err != nil {
		return nil, err
	}
	a := &authRequest{id: newID(), appID: appID, deviceName: deviceName, redirectURI: r.RedirectURI, state: r.State,
		nonce: r.Nonce, responseMode: string(r.ResponseMode), codeChallenge: r.CodeChallenge, scopes: r.Scopes}
	_, err := s.db.Exec(ctx, `INSERT INTO oidc_auth_requests
			(id, client_id, redirect_uri, scopes, state, nonce, response_mode, code_challenge, device_name, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now() + make_interval(secs => $10))`,
		a.id, a.appID, a.redirectURI, a.scopes, a.state, a.nonce, a.responseMode, a.codeChallenge, a.deviceName,
		authRequestLifetime.Seconds())
	if err != nil {
		return nil, err
	}
	return a, nil
}

const authRequestColumns = `id, client_id, redirect_uri, scopes, state, nonce, response_mode,
	code_challenge, user_id, auth_time, device_name`

func scanAuthRequest(row pgx.Row) (*authRequest, error) {
	a := &authRequest{}
	err := row.Scan(&a.id, &a.appID, &a.redirectURI, &a.scopes, &a.state, &a.nonce, &a.responseMode,
		&a.codeChallenge, &a.userID, &a.authTime, &a.deviceName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oidc.ErrInvalidRequest().WithDescription("the sign-in request has expired")
	}
	return a, err
}

// waitingRequest is a sign-in request no User has approved yet, with the
// name of the App it is for.
type waitingRequest struct {
	*authRequest
	appName string
}

// findWaiting returns the sign-in request id if it still waits for its
// User and binding is the secret of the browser that started it; else
// ErrRequestInvalid.
func (s *storage) findWaiting(ctx context.Context, id, binding string) (waitingRequest, error) {
	if binding == "" {
		return waitingRequest{}, ErrRequestInvalid
	}
	w := waitingRequest{authRequest: &authRequest{}}
	err := s.db.QueryRow(ctx, `SELECT r.client_id, a.name, r.redirect_uri, r.state, r.response_mode, r.device_name
		FROM oidc_auth_requests r JOIN apps a ON a.id = r.client_id
		WHERE r.id = $1 AND r.browser_hash = $2 AND r.expires_at > now() AND r.user_id IS NULL`, id, hash(binding)).
		Scan(&w.appID, &w.appName, &w.redirectURI, &w.state, &w.responseMode, &w.deviceName)
	if errors.Is(err, pgx.ErrNoRows) {
		return waitingRequest{}, ErrRequestInvalid
	}
	return w, err
}

func (s *storage) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	return scanAuthRequest(s.db.QueryRow(ctx, `SELECT `+authRequestColumns+` FROM oidc_auth_requests
		WHERE id = $1 AND expires_at > now()`, id))
}

// AuthRequestByCode looks a code up and uses it up at once, so two
// exchanges of one code cannot both succeed.
func (s *storage) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	a, err := scanAuthRequest(s.db.QueryRow(ctx, `DELETE FROM oidc_auth_requests
		WHERE code_hash = $1 AND expires_at > now() AND user_id IS NOT NULL
		RETURNING `+authRequestColumns, hash(code)))
	if err != nil {
		return nil, oidc.ErrInvalidGrant().WithDescription("the code is invalid, expired or was already used")
	}
	return a, nil
}

// SaveAuthCode records the code issued for a finished sign-in request.
// Each request gets one code only.
func (s *storage) SaveAuthCode(ctx context.Context, id, code string) error {
	tag, err := s.db.Exec(ctx, `UPDATE oidc_auth_requests SET code_hash = $2
		WHERE id = $1 AND code_hash IS NULL AND user_id IS NOT NULL`, id, hash(code))
	if err == nil && tag.RowsAffected() == 0 {
		return oidc.ErrInvalidRequest().WithDescription("this sign-in request was already used")
	}
	return err
}

// DeleteAuthRequest is called once a code is exchanged; AuthRequestByCode
// has already used the request up.
func (s *storage) DeleteAuthRequest(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM oidc_auth_requests WHERE id = $1`, id)
	return err
}

func (s *storage) CreateAccessToken(ctx context.Context, r op.TokenRequest) (string, time.Time, error) {
	userID, err := parseSubject(r.GetSubject())
	if err != nil {
		return "", time.Time{}, err
	}
	appID, phone := appOfClient(clientOf(r))
	if phone {
		return "", time.Time{}, oidc.ErrUnauthorizedClient().WithDescription(needsOfflineAccess)
	}
	return s.insertAccessToken(ctx, s.db, appID, userID, nil, nil, r.GetScopes(), r.GetAudience())
}

// queryRower is the pool or a transaction.
type queryRower = interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// insertAccessToken stores a new access token of appID's, issued along
// with refresh token refreshID and to device deviceID, if any.
func (s *storage) insertAccessToken(ctx context.Context, db queryRower, appID string, userID int64,
	refreshID *string, deviceID *int64, scopes, audience []string) (string, time.Time, error) {
	if err := s.checkAllowed(ctx, db, appID, userID); err != nil {
		if errors.Is(err, ErrNotAllowed) {
			return "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("%s", err.Error())
		}
		return "", time.Time{}, err
	}
	id := newID()
	var exp time.Time
	err := db.QueryRow(ctx, `INSERT INTO oidc_access_tokens
			(id, client_id, user_id, refresh_token_id, device_id, scopes, audience, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now() + make_interval(secs => $8)) RETURNING expires_at`,
		id, appID, userID, refreshID, deviceID, scopes, nonNil(audience), accessTokenLifetime.Seconds()).Scan(&exp)
	if err != nil {
		return "", time.Time{}, err
	}
	return id, exp, nil
}

// insertRefreshToken stores a new refresh token of appID's, bound to
// device deviceID if it is a Sister App's, and returns its id and the
// token itself.
func insertRefreshToken(ctx context.Context, tx pgx.Tx, appID string, userID int64, deviceID *int64,
	scopes, audience, amr []string, authTime time.Time) (string, string, error) {
	id, token := newID(), newSecret()
	_, err := tx.Exec(ctx, `INSERT INTO oidc_refresh_tokens
			(id, token_hash, client_id, user_id, device_id, scopes, audience, amr, auth_time, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now() + make_interval(secs => $10))`,
		id, hash(token), appID, userID, deviceID, scopes, nonNil(audience), nonNil(amr),
		authTime, refreshTokenLifetime.Seconds())
	if err != nil {
		return "", "", err
	}
	return id, token, nil
}

// CreateAccessAndRefreshTokens issues an access token and a refresh token.
// Trading a Sister App's code also registers its phone as a device, which
// the tokens are bound to.
// On a refresh it rotates: the presented refresh token, and the access
// tokens issued with it, stop working. A Sister App's refresh keeps its
// tokens bound to its device, and an App and its Sister App can never use
// each other's refresh tokens.
func (s *storage) CreateAccessAndRefreshTokens(ctx context.Context, r op.TokenRequest, current string) (string, string, time.Time, error) {
	userID, err := parseSubject(r.GetSubject())
	if err != nil {
		return "", "", time.Time{}, err
	}
	appID, phone := appOfClient(clientOf(r))
	var amr []string
	var deviceName *string
	authTime := time.Now()
	switch req := r.(type) {
	case *authRequest:
		amr, authTime, deviceName = req.GetAMR(), req.GetAuthTime(), req.deviceName
	case op.RefreshTokenRequest:
		amr, authTime = req.GetAMR(), req.GetAuthTime()
	}
	var accessID, refresh string
	var exp time.Time
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var deviceID *int64
		if current != "" {
			err := tx.QueryRow(ctx, `DELETE FROM oidc_refresh_tokens
				WHERE token_hash = $1 AND client_id = $2 AND (device_id IS NOT NULL) = $3 AND expires_at > now()
				RETURNING device_id`, hash(current), appID, phone).Scan(&deviceID)
			if errors.Is(err, pgx.ErrNoRows) {
				return op.ErrInvalidRefreshToken
			}
			if err != nil {
				return err
			}
			if deviceID != nil {
				if _, err := tx.Exec(ctx, `UPDATE devices SET last_seen_at = now() WHERE id = $1`, *deviceID); err != nil {
					return err
				}
			}
		} else if phone {
			if deviceName == nil {
				return op.ErrInvalidRefreshToken
			}
			id, err := registerDevice(ctx, tx, appID, userID, *deviceName)
			if err != nil {
				return err
			}
			deviceID = &id
		}
		refreshID, token, err := insertRefreshToken(ctx, tx, appID, userID, deviceID, r.GetScopes(), r.GetAudience(), amr, authTime)
		if err != nil {
			return err
		}
		refresh = token
		accessID, exp, err = s.insertAccessToken(ctx, tx, appID, userID, &refreshID, deviceID, r.GetScopes(), r.GetAudience())
		return err
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return accessID, refresh, exp, nil
}

// refreshRequest is a stored refresh token, as op.RefreshTokenRequest.
// A Sister App's (deviceID set) belongs to the Sister App's client.
type refreshRequest struct {
	appID    string
	deviceID *int64
	userID   int64
	scopes   []string
	audience []string
	amr      []string
	authTime time.Time
}

func (r *refreshRequest) GetAMR() []string       { return r.amr }
func (r *refreshRequest) GetAudience() []string  { return r.audience }
func (r *refreshRequest) GetAuthTime() time.Time { return r.authTime }
func (r *refreshRequest) GetClientID() string {
	if r.deviceID != nil {
		return PhoneClientID(r.appID)
	}
	return r.appID
}
func (r *refreshRequest) GetScopes() []string         { return r.scopes }
func (r *refreshRequest) GetSubject() string          { return subject(r.userID) }
func (r *refreshRequest) SetCurrentScopes(s []string) { r.scopes = s }

func (s *storage) TokenRequestByRefreshToken(ctx context.Context, token string) (op.RefreshTokenRequest, error) {
	r := &refreshRequest{}
	err := s.db.QueryRow(ctx, `SELECT client_id, device_id, user_id, scopes, audience, amr, auth_time
		FROM oidc_refresh_tokens WHERE token_hash = $1 AND expires_at > now()`, hash(token)).
		Scan(&r.appID, &r.deviceID, &r.userID, &r.scopes, &r.audience, &r.amr, &r.authTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, op.ErrInvalidRefreshToken
	}
	return r, err
}

// TerminateSession signs the User out of one App in the browser: every
// token the App holds for them stops working. Their connected phones stay
// connected; a phone is disconnected only from the Hub's device list or by
// revoking its own refresh token.
func (s *storage) TerminateSession(ctx context.Context, userID, clientID string) error {
	id, err := parseSubject(userID)
	if err != nil {
		return err
	}
	appID, phone := appOfClient(clientID)
	if phone {
		return nil
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_access_tokens
			WHERE user_id = $1 AND client_id = $2 AND device_id IS NULL`, id, appID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM oidc_refresh_tokens
			WHERE user_id = $1 AND client_id = $2 AND device_id IS NULL`, id, appID)
		return err
	})
}

func (s *storage) GetRefreshTokenInfo(ctx context.Context, clientID, token string) (string, string, error) {
	var userID int64
	var id string
	appID, phone := appOfClient(clientID)
	err := s.db.QueryRow(ctx, `SELECT user_id, id FROM oidc_refresh_tokens
		WHERE token_hash = $1 AND client_id = $2 AND (device_id IS NOT NULL) = $3`, hash(token), appID, phone).
		Scan(&userID, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", op.ErrInvalidRefreshToken
	}
	if err != nil {
		return "", "", err
	}
	return subject(userID), id, nil
}

// RevokeToken revokes an access token (by its id) or a refresh token (by
// its id, as GetRefreshTokenInfo gave it), with the access tokens issued
// alongside it. A Sister App revoking its refresh token disconnects its
// device: it is how the phone app signs out. Revoking an unknown token
// succeeds, as RFC 7009 asks.
func (s *storage) RevokeToken(ctx context.Context, idOrToken, _ string, clientID string) *oidc.Error {
	appID, phone := appOfClient(clientID)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_access_tokens
			WHERE id = $1 AND client_id = $2 AND (device_id IS NOT NULL) = $3`, idOrToken, appID, phone); err != nil {
			return err
		}
		if phone {
			_, err := tx.Exec(ctx, `DELETE FROM devices WHERE id IN (SELECT device_id FROM oidc_refresh_tokens
				WHERE (id = $1 OR token_hash = $2) AND client_id = $3 AND device_id IS NOT NULL)`,
				idOrToken, hash(idOrToken), appID)
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM oidc_refresh_tokens
			WHERE (id = $1 OR token_hash = $2) AND client_id = $3 AND device_id IS NULL`,
			idOrToken, hash(idOrToken), appID)
		return err
	})
	if err != nil {
		return oidc.ErrServerError().WithParent(err)
	}
	return nil
}

func (s *storage) SigningKey(context.Context) (op.SigningKey, error) {
	return signingKey{s.keys}, nil
}

func (s *storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.RS256}, nil
}

func (s *storage) KeySet(context.Context) ([]op.Key, error) {
	return []op.Key{publicKey{s.keys}}, nil
}

func (s *storage) GetClientByClientID(ctx context.Context, clientID string) (op.Client, error) {
	if appID, phone := appOfClient(clientID); phone {
		// Only an installed App that declares a Sister App has one.
		c := &phoneClient{appID: appID, loginURL: s.loginURL()}
		err := s.db.QueryRow(ctx, `SELECT sister_app->>'id' FROM apps JOIN oidc_clients USING (id)
			WHERE id = $1 AND state = 'installed' AND sister_app IS NOT NULL`, appID).Scan(&c.sisterID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("oidcprovider: no client %q", clientID)
		}
		return c, err
	}
	c := &client{loginURL: s.loginURL()}
	err := s.db.QueryRow(ctx, `SELECT id, redirect_uris FROM oidc_clients WHERE id = $1`, clientID).
		Scan(&c.id, &c.redirectURIs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("oidcprovider: no client %q", clientID)
	}
	return c, err
}

func (s *storage) AuthorizeClientIDSecret(ctx context.Context, clientID, secret string) error {
	if _, phone := appOfClient(clientID); phone {
		return oidc.ErrInvalidClient().WithDescription("a Sister App has no secret")
	}
	var want []byte
	err := s.db.QueryRow(ctx, `SELECT secret_hash FROM oidc_clients WHERE id = $1`, clientID).Scan(&want)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (secret == "" || !equal(hash(secret), want))) {
		return oidc.ErrInvalidClient().WithDescription("wrong client id or secret")
	}
	return err
}

func (s *storage) SetUserinfoFromScopes(ctx context.Context, info *oidc.UserInfo, userID, _ string, scopes []string) error {
	return s.setUserinfo(ctx, info, userID, scopes)
}

// accessToken is a live access token, as stored.
type accessToken struct {
	clientID string
	deviceID *int64
	scopes   []string
	audience []string
	expires  time.Time
}

// accessToken returns the access token tokenID of User sub, if it still
// exists and has not expired.
func (s *storage) accessToken(ctx context.Context, tokenID, sub string) (accessToken, error) {
	var t accessToken
	userID, err := parseSubject(sub)
	if err != nil {
		return t, err
	}
	err = s.db.QueryRow(ctx, `SELECT client_id, device_id, scopes, audience, expires_at FROM oidc_access_tokens
		WHERE id = $1 AND user_id = $2 AND expires_at > now()`, tokenID, userID).
		Scan(&t.clientID, &t.deviceID, &t.scopes, &t.audience, &t.expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errors.New("oidcprovider: the access token is invalid or expired")
	}
	if err != nil {
		return t, err
	}
	return t, s.checkAllowed(ctx, s.db, t.clientID, userID)
}

// checkAllowed returns ErrNotAllowed when the User userID is restricted
// out of the App clientID. Every token the Provider issues or accepts passes
// here, so restricting a User out takes effect at once. db is the
// transaction the caller holds, if any.
func (s *storage) checkAllowed(ctx context.Context, db queryRower, clientID string, userID int64) error {
	ok, err := s.restrictions.Allowed(ctx, db, clientID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotAllowed
	}
	return nil
}

// SetUserinfoFromToken fills in the userinfo endpoint's answer, for an
// access token that still exists.
func (s *storage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, tokenID, sub, _ string) error {
	t, err := s.accessToken(ctx, tokenID, sub)
	if err != nil {
		return err
	}
	return s.setUserinfo(ctx, info, sub, t.scopes)
}

func (s *storage) SetIntrospectionFromToken(ctx context.Context, in *oidc.IntrospectionResponse, tokenID, sub, clientID string) error {
	t, err := s.accessToken(ctx, tokenID, sub)
	if err != nil {
		return err
	}
	if t.clientID != clientID {
		return errors.New("oidcprovider: the token was not issued to this client")
	}
	var info oidc.UserInfo
	if err := s.setUserinfo(ctx, &info, sub, t.scopes); err != nil {
		return err
	}
	in.SetUserInfo(&info)
	in.Active = true
	in.Scope = t.scopes
	// Tokens a Sister App presents to its App say so.
	in.ClientID = t.clientID
	if t.deviceID != nil {
		in.ClientID = PhoneClientID(t.clientID)
	}
	in.Audience = t.audience
	in.Expiration = oidc.FromTime(t.expires)
	return nil
}

// setUserinfo fills in the claims a User's scopes allow. The Hub knows
// Users only by id and username.
func (s *storage) setUserinfo(ctx context.Context, info *oidc.UserInfo, sub string, scopes []string) error {
	id, err := parseSubject(sub)
	if err != nil {
		return err
	}
	u, err := s.users.UserByID(ctx, id)
	if errors.Is(err, identity.ErrNotFound) {
		return errors.New("oidcprovider: the User no longer exists")
	}
	if err != nil {
		return err
	}
	for _, scope := range scopes {
		switch scope {
		case oidc.ScopeOpenID:
			info.Subject = subject(u.ID)
		case oidc.ScopeProfile:
			info.PreferredUsername = u.Username
			info.Name = u.Username
		}
	}
	return nil
}

func (s *storage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}

// GetKeyByIDAndClientID is for the JWT profile grant, which the Hub does
// not offer.
func (s *storage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, errors.New("oidcprovider: JWT profile is not supported")
}

func (s *storage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, errors.New("oidcprovider: JWT profile is not supported")
}

func (s *storage) Health(ctx context.Context) error { return s.db.Ping(ctx) }

// clientOf is the client a token request is for.
func clientOf(r op.TokenRequest) string {
	if c, ok := r.(interface{ GetClientID() string }); ok {
		return c.GetClientID()
	}
	return ""
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
