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
	keys         *keys
	loginURL     func() string
}

var _ op.Storage = (*storage)(nil)

// authRequest is a stored sign-in request, as op.AuthRequest.
type authRequest struct {
	id, clientID, redirectURI, state, nonce, responseMode, codeChallenge string
	scopes                                                               []string
	userID                                                               *int64
	authTime                                                             *time.Time
}

func (a *authRequest) GetID() string                      { return a.id }
func (a *authRequest) GetACR() string                     { return "" }
func (a *authRequest) GetAMR() []string                   { return nil }
func (a *authRequest) GetAudience() []string              { return []string{a.clientID} }
func (a *authRequest) GetClientID() string                { return a.clientID }
func (a *authRequest) GetNonce() string                   { return a.nonce }
func (a *authRequest) GetRedirectURI() string             { return a.redirectURI }
func (a *authRequest) GetScopes() []string                { return a.scopes }
func (a *authRequest) GetState() string                   { return a.state }
func (a *authRequest) Done() bool                         { return a.userID != nil }
func (a *authRequest) GetResponseType() oidc.ResponseType { return oidc.ResponseTypeCode }
func (a *authRequest) GetResponseMode() oidc.ResponseMode { return oidc.ResponseMode(a.responseMode) }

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
	// Forget sign-ins that were never finished.
	if _, err := s.db.Exec(ctx, `DELETE FROM oidc_auth_requests WHERE expires_at < now()`); err != nil {
		return nil, err
	}
	a := &authRequest{id: newID(), clientID: r.ClientID, redirectURI: r.RedirectURI, state: r.State,
		nonce: r.Nonce, responseMode: string(r.ResponseMode), codeChallenge: r.CodeChallenge, scopes: r.Scopes}
	_, err := s.db.Exec(ctx, `INSERT INTO oidc_auth_requests
			(id, client_id, redirect_uri, scopes, state, nonce, response_mode, code_challenge, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now() + make_interval(secs => $9))`,
		a.id, a.clientID, a.redirectURI, a.scopes, a.state, a.nonce, a.responseMode, a.codeChallenge,
		authRequestLifetime.Seconds())
	if err != nil {
		return nil, err
	}
	return a, nil
}

const authRequestColumns = `id, client_id, redirect_uri, scopes, state, nonce, response_mode,
	code_challenge, user_id, auth_time`

func scanAuthRequest(row pgx.Row) (*authRequest, error) {
	a := &authRequest{}
	err := row.Scan(&a.id, &a.clientID, &a.redirectURI, &a.scopes, &a.state, &a.nonce, &a.responseMode,
		&a.codeChallenge, &a.userID, &a.authTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oidc.ErrInvalidRequest().WithDescription("the sign-in request has expired")
	}
	return a, err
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
	return s.insertAccessToken(ctx, s.db, clientOf(r), userID, nil, r.GetScopes(), r.GetAudience())
}

func (s *storage) insertAccessToken(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, clientID string, userID int64, refreshID *string, scopes, audience []string) (string, time.Time, error) {
	if err := s.checkAllowed(ctx, clientID, userID); err != nil {
		if errors.Is(err, ErrNotAllowed) {
			return "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("%s", err.Error())
		}
		return "", time.Time{}, err
	}
	id := newID()
	var exp time.Time
	err := db.QueryRow(ctx, `INSERT INTO oidc_access_tokens
			(id, client_id, user_id, refresh_token_id, scopes, audience, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, now() + make_interval(secs => $7)) RETURNING expires_at`,
		id, clientID, userID, refreshID, scopes, nonNil(audience), accessTokenLifetime.Seconds()).Scan(&exp)
	if err != nil {
		return "", time.Time{}, err
	}
	return id, exp, nil
}

// CreateAccessAndRefreshTokens issues an access token and a refresh token.
// On a refresh it rotates: the presented refresh token, and the access
// tokens issued with it, stop working.
func (s *storage) CreateAccessAndRefreshTokens(ctx context.Context, r op.TokenRequest, current string) (string, string, time.Time, error) {
	userID, err := parseSubject(r.GetSubject())
	if err != nil {
		return "", "", time.Time{}, err
	}
	clientID := clientOf(r)
	var amr []string
	authTime := time.Now()
	switch req := r.(type) {
	case op.AuthRequest:
		amr, authTime = req.GetAMR(), req.GetAuthTime()
	case op.RefreshTokenRequest:
		amr, authTime = req.GetAMR(), req.GetAuthTime()
	}
	var accessID, refresh string
	var exp time.Time
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if current != "" {
			tag, err := tx.Exec(ctx, `DELETE FROM oidc_refresh_tokens
				WHERE token_hash = $1 AND client_id = $2 AND expires_at > now()`, hash(current), clientID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return op.ErrInvalidRefreshToken
			}
		}
		refresh = newSecret()
		refreshID := newID()
		if _, err := tx.Exec(ctx, `INSERT INTO oidc_refresh_tokens
				(id, token_hash, client_id, user_id, scopes, audience, amr, auth_time, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now() + make_interval(secs => $9))`,
			refreshID, hash(refresh), clientID, userID, r.GetScopes(), nonNil(r.GetAudience()), nonNil(amr),
			authTime, refreshTokenLifetime.Seconds()); err != nil {
			return err
		}
		var err error
		accessID, exp, err = s.insertAccessToken(ctx, tx, clientID, userID, &refreshID, r.GetScopes(), r.GetAudience())
		return err
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return accessID, refresh, exp, nil
}

// refreshRequest is a stored refresh token, as op.RefreshTokenRequest.
type refreshRequest struct {
	clientID string
	userID   int64
	scopes   []string
	audience []string
	amr      []string
	authTime time.Time
}

func (r *refreshRequest) GetAMR() []string            { return r.amr }
func (r *refreshRequest) GetAudience() []string       { return r.audience }
func (r *refreshRequest) GetAuthTime() time.Time      { return r.authTime }
func (r *refreshRequest) GetClientID() string         { return r.clientID }
func (r *refreshRequest) GetScopes() []string         { return r.scopes }
func (r *refreshRequest) GetSubject() string          { return subject(r.userID) }
func (r *refreshRequest) SetCurrentScopes(s []string) { r.scopes = s }

func (s *storage) TokenRequestByRefreshToken(ctx context.Context, token string) (op.RefreshTokenRequest, error) {
	r := &refreshRequest{}
	err := s.db.QueryRow(ctx, `SELECT client_id, user_id, scopes, audience, amr, auth_time
		FROM oidc_refresh_tokens WHERE token_hash = $1 AND expires_at > now()`, hash(token)).
		Scan(&r.clientID, &r.userID, &r.scopes, &r.audience, &r.amr, &r.authTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, op.ErrInvalidRefreshToken
	}
	return r, err
}

// TerminateSession signs the User out of one App: every token the App
// holds for them stops working.
func (s *storage) TerminateSession(ctx context.Context, userID, clientID string) error {
	id, err := parseSubject(userID)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_access_tokens WHERE user_id = $1 AND client_id = $2`, id, clientID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM oidc_refresh_tokens WHERE user_id = $1 AND client_id = $2`, id, clientID)
		return err
	})
}

func (s *storage) GetRefreshTokenInfo(ctx context.Context, clientID, token string) (string, string, error) {
	var userID int64
	var id string
	err := s.db.QueryRow(ctx, `SELECT user_id, id FROM oidc_refresh_tokens
		WHERE token_hash = $1 AND client_id = $2`, hash(token), clientID).Scan(&userID, &id)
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
// alongside it. Revoking an unknown token succeeds, as RFC 7009 asks.
func (s *storage) RevokeToken(ctx context.Context, idOrToken, _ string, clientID string) *oidc.Error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_access_tokens WHERE id = $1 AND client_id = $2`, idOrToken, clientID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM oidc_refresh_tokens WHERE (id = $1 OR token_hash = $2) AND client_id = $3`,
			idOrToken, hash(idOrToken), clientID)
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
	c := &client{loginURL: s.loginURL()}
	err := s.db.QueryRow(ctx, `SELECT id, redirect_uris FROM oidc_clients WHERE id = $1`, clientID).
		Scan(&c.id, &c.redirectURIs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("oidcprovider: no client %q", clientID)
	}
	return c, err
}

func (s *storage) AuthorizeClientIDSecret(ctx context.Context, clientID, secret string) error {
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
	err = s.db.QueryRow(ctx, `SELECT client_id, scopes, audience, expires_at FROM oidc_access_tokens
		WHERE id = $1 AND user_id = $2 AND expires_at > now()`, tokenID, userID).
		Scan(&t.clientID, &t.scopes, &t.audience, &t.expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errors.New("oidcprovider: the access token is invalid or expired")
	}
	if err != nil {
		return t, err
	}
	return t, s.checkAllowed(ctx, t.clientID, userID)
}

// checkAllowed returns ErrNotAllowed when the User userID is restricted
// out of the App clientID. Every token the Provider issues or accepts passes
// here, so restricting a User out takes effect at once.
func (s *storage) checkAllowed(ctx context.Context, clientID string, userID int64) error {
	ok, err := s.restrictions.Allowed(ctx, clientID, userID)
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
	in.ClientID = t.clientID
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
