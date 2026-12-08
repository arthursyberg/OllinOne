# zitadel/oidc v3 `pkg/op` – the Hub's OIDC Provider (tickets #9, #13, #20, #24)

Sources: module source of `github.com/zitadel/oidc/v3@v3.45.3` (pkg/op/*.go, example/server/*), proxy.golang.org.
Snippet below compile-checked with Go 1.24.7 (`go build` OK).

## Version: PIN v3.45.3 (decision)

| version | go directive |
|---|---|
| v3.45.0 – v3.45.3 | `go 1.24.0` |
| v3.45.4 – v3.45.5 | `go 1.24.10` (installed toolchain is 1.24.7 → fails with GOTOOLCHAIN=local) |
| v3.45.6 – v3.51.8 | `go 1.25.0` |
| v3.51.9 – v3.53.2 (latest, 2026-12-01) | `go 1.26.0` |

Default `GOTOOLCHAIN=auto` will silently download a newer toolchain and bump `go.mod` if you `go get` latest. Either pin
`github.com/zitadel/oidc/v3 v3.45.3` or the orchestrator bumps the repo to Go ≥1.26 (/usr/local/go1.25.1 also exists).
The APIs used below exist unchanged in v3.45.3; later versions are additive.

Imports: `github.com/zitadel/oidc/v3/pkg/op`, `github.com/zitadel/oidc/v3/pkg/oidc`, RP for tests/fixture App: `github.com/zitadel/oidc/v3/pkg/client/rp`, `httphelper "github.com/zitadel/oidc/v3/pkg/http"`. Keys: `jose "github.com/go-jose/go-jose/v4"`.

## Shape of the library

- `op.NewProvider(config *op.Config, storage op.Storage, issuer func(bool) (op.IssuerFromRequest, error), opts ...op.Option) (*op.Provider, error)` → `*Provider` is an `http.Handler` (chi router). `NewOpenIDProvider`/`NewDynamicOpenIDProvider` are deprecated wrappers.
- Issuer funcs: `op.StaticIssuer("https://hub.x/oidc")`, `op.IssuerFromHost(path)`, `op.IssuerFromForwardedOrHost(path)`. Issuer must be https unless `op.WithAllowInsecure()` (then http allowed).
- Routes (relative to issuer): `/.well-known/openid-configuration`, `/authorize`, `/authorize/callback` (login UI returns here with `?id=<authReqID>`), `/oauth/token`, `/oauth/introspect`, `/userinfo`, `/revoke`, `/end_session`, `/keys`, `/device_authorization`, `/healthz`, `/ready`.
- There is **no RFC 7591 dynamic registration endpoint** in the library (discovery only has a `registration_endpoint` field). "Registering a client" = the Hub writes a row into its own client table at install; `GetClientByClientID` reads it. Uninstall deletes the row (and its tokens).

## Storage = `op.Storage` (implement against Hub PostgreSQL)

```go
type Storage interface { AuthStorage; OPStorage; Health(context.Context) error }
// AuthStorage
CreateAuthRequest(ctx, *oidc.AuthRequest, userID string) (op.AuthRequest, error)
AuthRequestByID(ctx, id string) (op.AuthRequest, error)
AuthRequestByCode(ctx, code string) (op.AuthRequest, error)
SaveAuthCode(ctx, id, code string) error
DeleteAuthRequest(ctx, id string) error                       // called after code exchange
CreateAccessToken(ctx, op.TokenRequest) (accessTokenID string, exp time.Time, err error)
CreateAccessAndRefreshTokens(ctx, op.TokenRequest, currentRefreshToken string) (accessTokenID, newRefreshToken string, exp time.Time, err error)
TokenRequestByRefreshToken(ctx, refreshToken string) (op.RefreshTokenRequest, error)
TerminateSession(ctx, userID, clientID string) error
RevokeToken(ctx, tokenOrTokenID, userID, clientID string) *oidc.Error
GetRefreshTokenInfo(ctx, clientID, token string) (userID, tokenID string, err error)
SigningKey(ctx) (op.SigningKey, error)                        // SignatureAlgorithm(), Key() any, ID()
SignatureAlgorithms(ctx) ([]jose.SignatureAlgorithm, error)
KeySet(ctx) ([]op.Key, error)                                 // ID(), Algorithm(), Use() "sig", Key() public key
// OPStorage
GetClientByClientID(ctx, clientID string) (op.Client, error)
AuthorizeClientIDSecret(ctx, clientID, secret string) error   // constant-time compare against stored hash
SetUserinfoFromScopes(ctx, *oidc.UserInfo, userID, clientID string, scopes []string) error
SetUserinfoFromToken(ctx, *oidc.UserInfo, tokenID, subject, origin string) error
SetIntrospectionFromToken(ctx, *oidc.IntrospectionResponse, tokenID, subject, clientID string) error
GetPrivateClaimsFromScopes(ctx, userID, clientID string, scopes []string) (map[string]any, error)
GetKeyByIDAndClientID(ctx, keyID, clientID string) (*jose.JSONWebKey, error) // JWT profile only; return error
ValidateJWTProfileScopes(ctx, userID string, scopes []string) ([]string, error) // JWT profile only
```
`op.AuthRequest` interface: `GetID, GetACR, GetAMR, GetAudience, GetAuthTime, GetClientID, GetCodeChallenge() *oidc.CodeChallenge, GetNonce, GetRedirectURI, GetResponseType, GetResponseMode, GetScopes, GetState, GetSubject, Done() bool`.
`op.RefreshTokenRequest`: `GetAMR, GetAudience, GetAuthTime, GetClientID, GetScopes, GetSubject, SetCurrentScopes`.
Copy `example/server/storage/{oidc.go,token.go,storage.go}` from the module as the starting template (in-memory maps → SQL).

`op.Client` (16 methods): `GetID, RedirectURIs, PostLogoutRedirectURIs, ApplicationType (ApplicationTypeWeb|UserAgent|Native), AuthMethod (oidc.AuthMethodBasic|Post|None|PrivateKeyJWT), ResponseTypes, GrantTypes, LoginURL(authReqID) string, AccessTokenType (Bearer|JWT), IDTokenLifetime, DevMode, RestrictAdditionalIdTokenScopes, RestrictAdditionalAccessTokenScopes, IsScopeAllowed, IDTokenUserinfoClaimsAssertion, ClockSkew`.

## Minimal provider (compiles on 1.24.7 with v3.45.3)

```go
cfg := &op.Config{
    CryptoKey:             key32,   // [32]byte, persist it (encrypts opaque tokens/codes); from Secrets
    CodeMethodS256:        true,    // advertises S256 only in discovery
    GrantTypeRefreshToken: true,
    AuthMethodPost:        false,   // Basic only
    SupportedUILocales:    []language.Tag{language.English},
}
p, err := op.NewProvider(cfg, store, op.StaticIssuer("https://hub.<domain>/oidc"))
mux.Handle("/oidc/", http.StripPrefix("/oidc", p)) // issuer path prefix must match mount
login := newLoginUI(store, op.AuthCallbackURL(p))   // func(ctx, authReqID) string
mux.Handle("/login", op.NewIssuerInterceptor(p.IssuerFromRequest).Handler(login))
```
`AuthCallbackURL` needs the issuer in ctx — wrap the login handler with `op.NewIssuerInterceptor(p.IssuerFromRequest).Handler(...)`/`.HandlerFunc(...)` as the example does.

## Plugging in our own login UI

1. `/authorize` validates client/redirect/scopes/response_type, calls `CreateAuthRequest`, then 302 → `client.LoginURL(authReqID)`. Make `LoginURL` return e.g. `https://hub.<domain>/login?authRequest=<id>` (our web UI / API).
2. Our UI: if the Hub session cookie is valid, skip the form. Run Identity (password + TOTP). On success, in storage: set `subject=userID`, `authTime`, `amr` (`["pwd","otp"]`), `done=true` for that auth request. **Enforce per-App restriction here (#13)**: if user not allowed for `authReq.ClientID`, don't mark done; show "not allowed" (or redirect to `redirect_uri?error=access_denied&state=…`).
3. Redirect to `op.AuthCallbackURL(p)(ctx, id)` → `/oidc/authorize/callback?id=<id>`. Library checks `Done()`, generates code, calls `SaveAuthCode`, redirects to the App with `code&state`.
Belt-and-braces: also check restriction in `CreateAccessAndRefreshTokens`/`TokenRequestByRefreshToken` so restricting a User later kills refresh.

## PKCE-only: what the library does and does NOT enforce (gotcha)

- Token endpoint (`token_code.go`): PKCE is required **only for `AuthMethodNone` (public) clients**. For confidential clients (App backends with secret) a request without `code_challenge` passes. If the auth request had a challenge, the verifier is checked.
- `plain` method is accepted if the client sent `code_challenge_method=plain` (`oidc.VerifyCodeChallenge`).
- No implicit/hybrid if `ResponseTypes()` returns only `oidc.ResponseTypeCode`; restrict `GrantTypes()` to `GrantTypeCode` + `GrantTypeRefreshToken`.
→ Enforce in **our** `CreateAuthRequest` (or by implementing `op.AuthorizeValidator` on a wrapper of the provider):
```go
if r.CodeChallenge == "" || r.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
    return nil, oidc.ErrInvalidRequest().WithDescription("PKCE with S256 required")
}
```
`Authorize` wraps the error with `oidc.DefaultToServerError`, which keeps an `*oidc.Error` as-is (only other errors become server_error); the error is redirected to the client's redirect_uri.

## Refresh tokens

- Issued only when the auth request scopes contain `offline_access` **and** response_type=code **and** client GrantTypes contains `refresh_token` (`needsRefreshToken`). `offline_access`, `openid`, `profile`, `email`, `phone`, `address` are always allowed; other scopes must pass `client.IsScopeAllowed`.
- Refresh grant: `TokenRequestByRefreshToken` → we return the stored request; then `CreateAccessAndRefreshTokens(ctx, req, currentRefreshToken)` – rotate: invalidate the old token, issue a new one (example `renewRefreshToken`). Refresh-token reuse detection is ours to implement.
- Public clients (AuthMethodNone) refresh without secret – fine for Sister Apps if bound to device (below).
- Library bug in v3.45.3 `RefreshTokenExchange`: missing `return` after a parse error – harmless double write, ignore.
- Revocation endpoint calls `RevokeToken`/`GetRefreshTokenInfo`; User Deletion / sign-out-everywhere = delete all refresh tokens & sessions rows for the user in our DB (tokens are opaque IDs → immediate).
- Prefer `AccessTokenTypeBearer` (opaque, encrypted with CryptoKey, checked against storage on userinfo/introspect) so revocation is immediate; JWT access tokens can't be revoked before expiry. Keep access token TTL short (5–15 min).

## Device-bound tokens for Pairing (#20)

The library has **no DPoP / device binding**. Do it in storage:
- Pairing endpoint (our own, not library): Sister App POSTs `{code, device_name, device_public_key?}`. Hub checks code (one-time, 5 min, bound to (user, app)), creates `devices` row, and inserts a refresh-token row `{token_hash, user_id, client_id=<app's sister client>, device_id, scopes: [openid, offline_access]}` and returns `{issuer, client_id, refresh_token}`. The Sister App then uses the standard `/oauth/token grant_type=refresh_token` flow.
- `TokenRequestByRefreshToken` and `CreateAccessAndRefreshTokens` reject if the device is revoked/deleted → "disconnect phone" kills it at once. Rotation keeps `device_id` on the new token.
- Register a second, public client per App for its Sister App (`AuthMethodNone`, `ApplicationTypeNative`, GrantTypes `[refresh_token]` only), so its tokens are distinguishable and the confidential secret never ships to phones.
- Stronger binding (optional): device keypair + `private_key_jwt`-style assertion on refresh; the library supports `AuthMethodPrivateKeyJWT` per client (`GetKeyByIDAndClientID`) but that is per client, not per device → not worth it for MVP.
- Alternative: implement RFC 8693 token exchange (`op.TokenExchangeStorage`) with the pairing code as `subject_token`. More plumbing, no real gain.

## Two issuers when remote access is on (#24) – decision

Issuer is per request. A static issuer = Apps always use the local `https://hub.<local-domain>/oidc`, but remote browsers can't reach the local domain. Options:
- `op.IssuerFromHost("/oidc")` → issuer = `https://<r.Host>/oidc`. Caddy's `reverse_proxy` passes the original Host upstream by default, so this works behind Caddy. Gotchas: with `WithAllowInsecure()` the dynamic issuer becomes **http://** (scheme is not detected) – don't use AllowInsecure in prod; `IssuerFromForwardedOrHost` parses RFC 7239 `Forwarded: host=` only (not `X-Forwarded-Host`, which Caddy sets). With a dynamic issuer, App backends verifying `iss` must use the issuer for the host the user is on.
- Decision for orchestrator: (a) dynamic per-host issuer + App gets both issuers / discovers per request (many App OIDC libs can't), or (b) one static issuer that changes when remote access is toggled (local name off, remote name on; at home the remote name resolves via Cloudflare – traffic hairpins through the tunnel). #24 already says the remote address is added to redirect URIs and the App's address setting without reinstall, which fits (b) with an App restart. Simplest MVP: (b).

## Signing keys

RS256 with a 2048-bit RSA key stored (encrypted) in Hub DB; `SigningKey` returns `{alg: jose.RS256, key: *rsa.PrivateKey, id: kid}`; `KeySet` returns public key(s), include previous key during rotation.

## Testing the flow (fixture App / tests)

```go
rp.NewRelyingPartyOIDC(ctx, issuer, clientID, secret, redirectURI, []string{"openid","profile","offline_access"},
    rp.WithPKCE(httphelper.NewCookieHandler(hashKey, encKey)), rp.WithHTTPClient(clientTrustingHubCA))
rp.AuthURLHandler(stateFn, relyingParty); rp.CodeExchangeHandler(cb, relyingParty)
rp.RefreshTokens[*oidc.IDTokenClaims](ctx, relyingParty, refreshToken, "", "")
```
Discovery fetch needs the Hub CA in the HTTP client (`rp.WithHTTPClient`).
