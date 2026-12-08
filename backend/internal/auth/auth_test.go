package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// testIDP is a minimal OIDC provider: discovery document plus JWKS.
type testIDP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	issuer string
}

func newTestIDP(t *testing.T) *testIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &testIDP{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                idp.issuer,
			"jwks_uri":                              idp.srv.URL + "/jwks",
			"authorization_endpoint":                idp.srv.URL + "/auth",
			"token_endpoint":                        idp.srv.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	idp.srv = httptest.NewServer(mux)
	idp.issuer = idp.srv.URL
	t.Cleanup(idp.srv.Close)
	return idp
}

func (idp *testIDP) token(t *testing.T, issuer string, extra map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: idp.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	std := jwt.Claims{
		Issuer:   issuer,
		Subject:  "user-1",
		Expiry:   jwt.NewNumericDate(time.Now().Add(time.Hour)),
		IssuedAt: jwt.NewNumericDate(time.Now()),
	}
	raw, err := jwt.Signed(signer).Claims(std).Claims(extra).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestVerify(t *testing.T) {
	t.Parallel()
	idp := newTestIDP(t)
	ctx := context.Background()
	v, err := NewVerifier(ctx, Config{Issuer: idp.issuer, ClientID: "tdf-share-web"})
	if err != nil {
		t.Fatal(err)
	}

	good := idp.token(t, idp.issuer, map[string]any{
		"azp":                "tdf-share-web",
		"preferred_username": "alice",
		"groups":             []string{"legal"},
		"realm_access":       map[string]any{"roles": []string{"opentdf-standard", "legal"}},
	})
	id, err := v.Verify(ctx, good)
	if err != nil {
		t.Fatal(err)
	}
	if id.Name() != "alice" || id.Subject != "user-1" {
		t.Errorf("identity = %+v", id)
	}
	if len(id.Groups) != 2 || id.Groups[0] != "legal" || id.Groups[1] != "opentdf-standard" {
		t.Errorf("groups not merged and deduplicated: %v", id.Groups)
	}

	tests := map[string]string{
		"other client":  idp.token(t, idp.issuer, map[string]any{"azp": "someone-else"}),
		"wrong issuer":  idp.token(t, "https://evil.example", map[string]any{"azp": "tdf-share-web"}),
		"garbage token": "not.a.jwt",
	}
	for name, raw := range tests {
		if _, err := v.Verify(ctx, raw); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: err = %v, want ErrUnauthenticated", name, err)
		}
	}
}

func TestVerifyWithSeparateDiscoveryURL(t *testing.T) {
	t.Parallel()
	idp := newTestIDP(t)
	// The browser sees the provider under a public name, the backend
	// reaches it through an internal one.
	idp.issuer = "http://localhost:8888/auth/realms/opentdf"
	v, err := NewVerifier(context.Background(), Config{Issuer: idp.issuer, DiscoveryURL: idp.srv.URL, ClientID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), idp.token(t, idp.issuer, map[string]any{"azp": "web"})); err != nil {
		t.Fatal(err)
	}
}

type fakeVerifier struct{}

func (fakeVerifier) Verify(_ context.Context, raw string) (Identity, error) {
	if raw == "ok" {
		return Identity{Subject: "s", Username: "bob"}, nil
	}
	return Identity{}, ErrUnauthenticated
}

func TestMiddleware(t *testing.T) {
	t.Parallel()
	h := Middleware(fakeVerifier{}, func(w http.ResponseWriter, _ *http.Request, _ error) {
		w.WriteHeader(http.StatusUnauthorized)
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := FromContext(r.Context())
		_, _ = w.Write([]byte(id.Name()))
	}))

	for header, want := range map[string]int{
		"":           http.StatusUnauthorized,
		"Bearer":     http.StatusUnauthorized,
		"Basic ok":   http.StatusUnauthorized,
		"Bearer bad": http.StatusUnauthorized,
		"Bearer ok":  http.StatusOK,
		"bearer ok":  http.StatusOK,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%q: status %d, want %d", header, rec.Code, want)
		}
	}
}
