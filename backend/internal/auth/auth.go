// Package auth checks OpenID Connect access tokens. Any OIDC provider works:
// the docker compose setup uses the Keycloak that ships with OpenTDF, but
// Auth0, Cognito, Google or Entra ID are a config change away.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Identity is the authenticated user.
type Identity struct {
	Subject  string   `json:"sub"`
	Username string   `json:"username"`
	Email    string   `json:"email,omitempty"`
	Groups   []string `json:"groups"`
}

// Name returns the best human readable identifier for audit logs.
func (i Identity) Name() string {
	switch {
	case i.Username != "":
		return i.Username
	case i.Email != "":
		return i.Email
	default:
		return i.Subject
	}
}

// Config describes the identity provider.
type Config struct {
	// Issuer is the "iss" value in tokens, as the browser sees it.
	Issuer string
	// DiscoveryURL is where the backend fetches the OIDC metadata and
	// keys. Inside docker compose it differs from Issuer (keycloak:8888
	// versus localhost:8888). Defaults to Issuer.
	DiscoveryURL string
	// ClientID is the client the front end uses. Tokens must be issued to
	// it (checked through the "azp" claim) unless Audience is set.
	ClientID string
	// Audience, when set, must appear in the token "aud" claim.
	Audience string
}

// Verifier validates bearer tokens.
type Verifier struct {
	verifier *oidc.IDTokenVerifier
	cfg      Config
}

// NewVerifier fetches the provider metadata. It fails if the provider is
// unreachable, so the service doesn't start half configured.
func NewVerifier(ctx context.Context, cfg Config) (*Verifier, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" {
		return nil, errors.New("OIDC issuer and client id are required")
	}
	discovery := cfg.DiscoveryURL
	if discovery == "" {
		discovery = cfg.Issuer
	}
	if discovery != cfg.Issuer {
		ctx = oidc.InsecureIssuerURLContext(ctx, cfg.Issuer)
	}
	provider, err := oidc.NewProvider(ctx, discovery)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	v := provider.Verifier(&oidc.Config{
		ClientID: cfg.Audience,
		// Keycloak access tokens carry the client in "azp" and use "aud"
		// for resource servers, so the audience check is optional and
		// azp is checked below instead.
		SkipClientIDCheck: cfg.Audience == "",
	})
	return &Verifier{verifier: v, cfg: cfg}, nil
}

type claims struct {
	AZP               string   `json:"azp"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Groups            []string `json:"groups"`
	RealmAccess       struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

// ErrUnauthenticated means the request has no valid token.
var ErrUnauthenticated = errors.New("unauthenticated")

// Verify checks a raw access token and returns the identity in it.
func (v *Verifier) Verify(ctx context.Context, raw string) (Identity, error) {
	tok, err := v.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	var c claims
	if err := tok.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %w", ErrUnauthenticated, err)
	}
	if v.cfg.Audience == "" && c.AZP != v.cfg.ClientID {
		return Identity{}, fmt.Errorf("%w: token issued to %q", ErrUnauthenticated, c.AZP)
	}
	groups := slices.Concat(c.Groups, c.RealmAccess.Roles)
	slices.Sort(groups)
	return Identity{
		Subject:  tok.Subject,
		Username: c.PreferredUsername,
		Email:    c.Email,
		Groups:   slices.Compact(groups),
	}, nil
}

// TokenVerifier is what the middleware needs. It lets tests swap in a
// fake without running an identity provider.
type TokenVerifier interface {
	Verify(ctx context.Context, raw string) (Identity, error)
}

type (
	ctxKey   struct{}
	tokenKey struct{}
)

// FromContext returns the identity stored by Middleware.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// WithIdentity stores an identity in the context.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// WithToken stores the verified raw access token in the context.
func WithToken(ctx context.Context, raw string) context.Context {
	return context.WithValue(ctx, tokenKey{}, raw)
}

// TokenFromContext returns the access token stored by Middleware. Handlers
// pass it on to OpenTDF so the platform sees the person, not the backend.
func TokenFromContext(ctx context.Context) string {
	raw, _ := ctx.Value(tokenKey{}).(string)
	return raw
}

// Middleware rejects requests without a valid "Authorization: Bearer"
// header and stores the identity in the request context.
func Middleware(v TokenVerifier, onError func(w http.ResponseWriter, r *http.Request, err error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearer(r.Header.Get("Authorization"))
			if !ok {
				onError(w, r, ErrUnauthenticated)
				return
			}
			id, err := v.Verify(r.Context(), raw)
			if err != nil {
				onError(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithToken(WithIdentity(r.Context(), id), raw)))
		})
	}
}

func bearer(h string) (string, bool) {
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}
