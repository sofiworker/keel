package agent

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Authenticator applies outbound authentication credentials to an HTTP request.
// Implementations are safe for concurrent use by model Clients and Tools.
type Authenticator interface {
	Authenticate(ctx context.Context, req *http.Request) error
}

// AuthenticatorFunc adapts a function to the Authenticator interface.
type AuthenticatorFunc func(context.Context, *http.Request) error

func (f AuthenticatorFunc) Authenticate(ctx context.Context, req *http.Request) error {
	return f(ctx, req)
}

// NoAuth is an explicit no-op Authenticator for unauthenticated endpoints.
type NoAuth struct{}

func (NoAuth) Authenticate(ctx context.Context, req *http.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req == nil {
		return ErrInput
	}
	return nil
}

// SecretFunc resolves a secret value (such as an API key or password) on demand.
type SecretFunc func(context.Context) (string, error)

// StaticSecret returns a SecretFunc that always yields the given value.
func StaticSecret(value string) SecretFunc {
	return func(ctx context.Context) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return value, nil
	}
}

// APIKeyAuth injects a static or dynamically resolved key into a request header.
// When Header is empty, "Authorization" is used. Prefix is prepended when non-empty.
type APIKeyAuth struct {
	Header string
	Prefix string
	Secret SecretFunc
}

// NewBearerAuth returns an APIKeyAuth that sets "Authorization: Bearer <token>".
func NewBearerAuth(secret SecretFunc) APIKeyAuth {
	return APIKeyAuth{Header: "Authorization", Prefix: "Bearer ", Secret: secret}
}

// NewAPIKeyAuth returns an APIKeyAuth that sets "<header>: <key>".
func NewAPIKeyAuth(header string, secret SecretFunc) APIKeyAuth {
	return APIKeyAuth{Header: header, Secret: secret}
}

func (a APIKeyAuth) Authenticate(ctx context.Context, req *http.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req == nil {
		return ErrInput
	}
	if a.Secret == nil {
		return ErrConfig
	}
	secret, err := a.Secret(ctx)
	if err != nil {
		return fmt.Errorf("resolve api key: %w", err)
	}
	if secret == "" {
		return ErrConfig
	}
	header := a.Header
	if header == "" {
		header = "Authorization"
	}
	req.Header.Set(header, a.Prefix+secret)
	return nil
}

// BasicAuth applies HTTP Basic authentication using a username and password secret.
type BasicAuth struct {
	Username string
	Password SecretFunc
}

// NewBasicAuth returns a BasicAuth with static username and password credentials.
func NewBasicAuth(username, password string) BasicAuth {
	return BasicAuth{Username: username, Password: StaticSecret(password)}
}

func (a BasicAuth) Authenticate(ctx context.Context, req *http.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req == nil {
		return ErrInput
	}
	if a.Username == "" || a.Password == nil {
		return ErrConfig
	}
	password, err := a.Password(ctx)
	if err != nil {
		return fmt.Errorf("resolve basic auth password: %w", err)
	}
	req.SetBasicAuth(a.Username, password)
	return nil
}

// AuthToken represents an access token with an optional expiration timestamp.
type AuthToken struct {
	Value     string
	ExpiresAt time.Time
}

// TokenSource issues or refreshes an AuthToken on demand.
type TokenSource interface {
	Token(context.Context) (AuthToken, error)
}

// TokenSourceFunc adapts a function to the TokenSource interface.
type TokenSourceFunc func(context.Context) (AuthToken, error)

func (f TokenSourceFunc) Token(ctx context.Context) (AuthToken, error) {
	return f(ctx)
}

const defaultTokenRefreshSkew = 30 * time.Second

// CachedTokenAuth caches tokens from a TokenSource and refreshes them before expiry.
type CachedTokenAuth struct {
	Source      TokenSource
	Header      string
	Prefix      string
	RefreshSkew time.Duration
	Now         func() time.Time

	mu    sync.Mutex
	token AuthToken
}

// NewTokenAuth returns a CachedTokenAuth using "Authorization: Bearer <token>".
func NewTokenAuth(source TokenSource) *CachedTokenAuth {
	return &CachedTokenAuth{
		Source:      source,
		Header:      "Authorization",
		Prefix:      "Bearer ",
		RefreshSkew: defaultTokenRefreshSkew,
		Now:         time.Now,
	}
}

// Invalidate clears the cached token so the next Authenticate call fetches a fresh one.
func (a *CachedTokenAuth) Invalidate() {
	a.mu.Lock()
	a.token = AuthToken{}
	a.mu.Unlock()
}

func (a *CachedTokenAuth) Authenticate(ctx context.Context, req *http.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req == nil {
		return ErrInput
	}
	if a.Source == nil {
		return ErrConfig
	}
	token, err := a.resolve(ctx)
	if err != nil {
		return err
	}
	header := a.Header
	if header == "" {
		header = "Authorization"
	}
	req.Header.Set(header, a.Prefix+token.Value)
	return nil
}

func (a *CachedTokenAuth) resolve(ctx context.Context) (AuthToken, error) {
	nowFn := a.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	skew := a.RefreshSkew
	if skew <= 0 {
		skew = defaultTokenRefreshSkew
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token.Value != "" && (a.token.ExpiresAt.IsZero() || nowFn().Add(skew).Before(a.token.ExpiresAt)) {
		return a.token, nil
	}
	token, err := a.Source.Token(ctx)
	if err != nil {
		return AuthToken{}, fmt.Errorf("resolve token: %w", err)
	}
	if token.Value == "" {
		return AuthToken{}, ErrConfig
	}
	a.token = token
	return a.token, nil
}

// AuthRoundTripper wraps base to apply auth on a cloned request before sending.
func AuthRoundTripper(base http.RoundTripper, auth Authenticator) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if auth == nil {
		auth = NoAuth{}
	}
	return &authRoundTripper{base: base, auth: auth}
}

// NewAuthHTTPClient returns an *http.Client whose Transport applies auth.
// If base is nil, a default client is created; otherwise its settings are shallow-copied.
func NewAuthHTTPClient(base *http.Client, auth Authenticator) *http.Client {
	if base == nil {
		return &http.Client{Transport: AuthRoundTripper(nil, auth)}
	}
	copied := *base
	copied.Transport = AuthRoundTripper(base.Transport, auth)
	return &copied
}

type authRoundTripper struct {
	base http.RoundTripper
	auth Authenticator
}

func (t *authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, ErrInput
	}
	cloned := req.Clone(req.Context())
	if err := t.auth.Authenticate(cloned.Context(), cloned); err != nil {
		// RoundTripper must close the request body, including on errors.
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	return t.base.RoundTrip(cloned)
}
