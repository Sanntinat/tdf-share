// Package opentdf talks to the OpenTDF platform. Every call that touches a
// file runs with the signed-in person's own access token, so the platform
// decides with that person's entitlements and the key access server logs
// who really opened what. The backend holds no key that can open a file on
// its own.
package opentdf

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	authorization "github.com/opentdf/platform/protocol/go/authorization/v2"
	"github.com/opentdf/platform/protocol/go/policy"
	"github.com/opentdf/platform/protocol/go/wellknownconfiguration"
	"github.com/opentdf/platform/protocol/go/wellknownconfiguration/wellknownconfigurationconnect"
	"github.com/opentdf/platform/sdk"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// ErrForbidden means the policy does not let this person open the file.
var ErrForbidden = errors.New("access denied by policy")

// ErrUnavailable means the platform could not be reached.
var ErrUnavailable = errors.New("opentdf platform unavailable")

// Config points the client at a platform.
type Config struct {
	// PlatformURL is where the backend reaches the platform, e.g.
	// http://localhost:8080. Plain http is allowed for local installs.
	PlatformURL string
	// KASURL is the key access server written into every new file. Browsers
	// and other tools use it to open the file later, so it must be the
	// public URL. It defaults to PlatformURL, since the platform serves the
	// KAS itself.
	KASURL string
}

// Client encrypts, decrypts and asks for access decisions.
type Client struct {
	cfg        Config
	log        *slog.Logger
	sessionKey *rsa.PrivateKey
	httpClient connect.HTTPClient

	mu       sync.Mutex
	wellKnow sdk.PlatformConfiguration
}

// New returns a client. It does not contact the platform: the platform may
// still be starting, and the first request will find out.
func New(cfg Config, log *slog.Logger) (*Client, error) {
	if cfg.PlatformURL == "" {
		return nil, errors.New("platform URL is empty")
	}
	cfg.PlatformURL = strings.TrimRight(cfg.PlatformURL, "/")
	if cfg.KASURL == "" {
		cfg.KASURL = cfg.PlatformURL
	}
	// The key the KAS encrypts its answers to. Making one per request costs
	// tens of milliseconds, and it never leaves this process.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("session key: %w", err)
	}
	return &Client{
		cfg:        cfg,
		log:        log,
		sessionKey: key,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// Encrypt reads plaintext from src and writes a TDF bound to attrs to dst.
func (c *Client) Encrypt(ctx context.Context, token string, dst io.Writer, src io.Reader, size int64, attrs []string, mimeType string) error {
	s, err := c.sdkFor(ctx, token)
	if err != nil {
		return err
	}
	opts := []sdk.TDFOption{
		sdk.WithDataAttributes(attrs...),
		sdk.WithKasInformation(sdk.KASInfo{URL: c.cfg.KASURL, Default: true}),
	}
	if size >= 0 {
		opts = append(opts, sdk.WithInputSize(size))
	}
	if mimeType != "" {
		opts = append(opts, sdk.WithMimeType(mimeType))
	}
	if _, err := s.CreateTDFContext(ctx, dst, src, opts...); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	return nil
}

// Open asks the key access server for the file key. It fails with
// ErrForbidden before any plaintext exists if the policy says no. On
// success the returned value writes the plaintext.
func (c *Client) Open(ctx context.Context, token string, src io.ReadSeeker) (io.WriterTo, error) {
	s, err := c.sdkFor(ctx, token)
	if err != nil {
		return nil, err
	}
	r, err := s.LoadTDF(src, sdk.WithKasAllowlist([]string{c.cfg.KASURL}))
	if err != nil {
		return nil, fmt.Errorf("read tdf: %w", err)
	}
	if err := r.Init(ctx); err != nil {
		if errors.Is(err, sdk.ErrRewrapForbidden) {
			return nil, ErrForbidden
		}
		return nil, fmt.Errorf("unwrap key: %w", err)
	}
	return r, nil
}

// CanRead asks the platform which resources the token's owner may read.
// Each resource is a set of attribute value FQNs, keyed by an ID chosen by
// the caller. It answers from policy alone, without touching any key.
func (c *Client) CanRead(ctx context.Context, token string, resources map[string][]string) (map[string]bool, error) {
	out := make(map[string]bool, len(resources))
	if len(resources) == 0 {
		return out, nil
	}
	s, err := c.sdkFor(ctx, token)
	if err != nil {
		return nil, err
	}

	const batch = 100 // the platform caps resources per request
	ids := make([]string, 0, len(resources))
	for id := range resources {
		ids = append(ids, id)
	}
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		req := &authorization.GetDecisionMultiResourceRequest{
			EntityIdentifier: &authorization.EntityIdentifier{
				Identifier: &authorization.EntityIdentifier_WithRequestToken{WithRequestToken: wrapperspb.Bool(true)},
			},
			Action: &policy.Action{Name: "read"},
		}
		for _, id := range ids[start:end] {
			req.Resources = append(req.Resources, &authorization.Resource{
				EphemeralId: id,
				Resource: &authorization.Resource_AttributeValues_{
					AttributeValues: &authorization.Resource_AttributeValues{Fqns: resources[id]},
				},
			})
		}
		resp, err := s.AuthorizationV2.GetDecisionMultiResource(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("access decision: %w", err)
		}
		for _, d := range resp.GetResourceDecisions() {
			out[d.GetEphemeralResourceId()] = d.GetDecision() == authorization.Decision_DECISION_PERMIT
		}
	}
	return out, nil
}

// sdkFor builds an SDK that authenticates as the token's owner. Building one
// is cheap: the platform configuration and session key are shared.
func (c *Client) sdkFor(ctx context.Context, token string) (*sdk.SDK, error) {
	pcfg, err := c.platformConfiguration(ctx)
	if err != nil {
		return nil, err
	}
	opts := []sdk.Option{
		sdk.WithOAuthAccessTokenSource(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token, TokenType: "Bearer"})),
		sdk.WithPlatformConfiguration(pcfg),
		sdk.WithSessionEncryptionRSA(c.sessionKey),
		sdk.WithLogger(c.log),
	}
	if strings.HasPrefix(c.cfg.PlatformURL, "http://") {
		opts = append(opts, sdk.WithInsecurePlaintextConn())
	}
	s, err := sdk.New(c.cfg.PlatformURL, opts...)
	if err != nil {
		return nil, fmt.Errorf("opentdf sdk: %w", err)
	}
	return s, nil
}

// platformConfiguration fetches the platform's well-known configuration
// once and keeps it. A failure is not cached, so the backend recovers on
// its own when the platform comes up after it.
func (c *Client) platformConfiguration(ctx context.Context) (sdk.PlatformConfiguration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wellKnow != nil {
		return c.copyConfig(), nil
	}
	wk := wellknownconfigurationconnect.NewWellKnownServiceClient(c.httpClient, c.cfg.PlatformURL)
	resp, err := wk.GetWellKnownConfiguration(ctx, connect.NewRequest(&wellknownconfiguration.GetWellKnownConfigurationRequest{}))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	c.wellKnow = sdk.PlatformConfiguration(resp.Msg.GetConfiguration().AsMap())
	return c.copyConfig(), nil
}

// copyConfig returns a shallow copy: sdk.New writes into the map it gets.
func (c *Client) copyConfig() sdk.PlatformConfiguration {
	out := make(sdk.PlatformConfiguration, len(c.wellKnow)+1)
	for k, v := range c.wellKnow {
		out[k] = v
	}
	return out
}
