// Package config reads the service settings from environment variables, so
// the same image runs under docker compose, on a VM or in a cluster.
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config is the full service configuration. See .env.example at the repo
// root for every variable with its default.
type Config struct {
	ListenAddr     string
	StorageDir     string
	MaxUploadBytes int64
	AllowedOrigins []string

	// DatabaseURL points at Postgres for the file catalog and the audit
	// log. Empty keeps the catalog in StorageDir and the audit log in
	// memory, which is fine for development and nothing else.
	DatabaseURL string
	// AuditorGroup is the identity provider group that can read the whole
	// audit log. Everyone else sees only their own activity.
	AuditorGroup string

	OIDCIssuer       string
	OIDCDiscoveryURL string
	OIDCClientID     string
	OIDCAudience     string

	// PlatformURL is where the backend reaches OpenTDF. KASURL is written
	// into every file and must be the URL clients use; it defaults to
	// PlatformURL.
	PlatformURL        string
	KASURL             string
	AttributeNamespace string
	Departments        []string

	// LLMProvider is empty when classification uses only the rules.
	LLMProvider string
	LLMBaseURL  string
	LLMModel    string
	LLMAPIKey   string
	LLMTimeout  time.Duration
}

// FromEnv loads the configuration. getenv is os.Getenv in production and a
// map lookup in tests.
func FromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}

	var errs []error
	maxUpload, err := strconv.ParseInt(get("MAX_UPLOAD_MB", "50"), 10, 64)
	if err != nil || maxUpload <= 0 {
		errs = append(errs, fmt.Errorf("MAX_UPLOAD_MB must be a positive integer"))
	}
	timeout, err := time.ParseDuration(get("LLM_TIMEOUT", "60s"))
	if err != nil {
		errs = append(errs, fmt.Errorf("LLM_TIMEOUT: %w", err))
	}

	cfg := Config{
		ListenAddr:         get("LISTEN_ADDR", ":8081"),
		StorageDir:         get("STORAGE_DIR", "./data/files"),
		MaxUploadBytes:     maxUpload << 20,
		AllowedOrigins:     splitList(get("ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:5173")),
		DatabaseURL:        get("DATABASE_URL", ""),
		AuditorGroup:       get("AUDITOR_GROUP", "auditors"),
		OIDCIssuer:         get("OIDC_ISSUER", ""),
		OIDCDiscoveryURL:   get("OIDC_DISCOVERY_URL", ""),
		OIDCClientID:       get("OIDC_CLIENT_ID", "tdf-share-web"),
		OIDCAudience:       get("OIDC_AUDIENCE", ""),
		PlatformURL:        get("PLATFORM_URL", "http://localhost:8080"),
		KASURL:             get("KAS_URL", ""),
		AttributeNamespace: strings.ToLower(get("ATTRIBUTE_NAMESPACE", "tdf-share.local")),
		Departments:        splitList(strings.ToLower(get("DEPARTMENTS", "legal,hr,engineering,finance"))),
		LLMProvider:        strings.ToLower(get("LLM_PROVIDER", "")),
		LLMBaseURL:         get("LLM_BASE_URL", ""),
		LLMModel:           get("LLM_MODEL", ""),
		LLMAPIKey:          get("LLM_API_KEY", ""),
		LLMTimeout:         timeout,
	}
	if cfg.OIDCIssuer == "" {
		errs = append(errs, errors.New("OIDC_ISSUER is required"))
	}
	for _, d := range cfg.Departments {
		if !valueName.MatchString(d) {
			errs = append(errs, fmt.Errorf("DEPARTMENTS: %q must be letters, digits, - or _ and not start or end with - or _", d))
		}
	}
	if len(cfg.Departments) == 0 {
		errs = append(errs, errors.New("DEPARTMENTS needs at least one department"))
	}
	switch cfg.LLMProvider {
	case "", "none", "ollama", "openai", "anthropic":
	default:
		errs = append(errs, fmt.Errorf("LLM_PROVIDER %q is not supported (use none, ollama, openai or anthropic)", cfg.LLMProvider))
	}
	if cfg.LLMProvider == "none" {
		cfg.LLMProvider = ""
	}
	return cfg, errors.Join(errs...)
}

// valueName is what OpenTDF accepts as an attribute value.
var valueName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]*[a-z0-9])?$`)

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
