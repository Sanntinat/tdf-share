package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	cfg, err := FromEnv(env(map[string]string{"OIDC_ISSUER": "http://idp"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8081" || cfg.MaxUploadBytes != 50<<20 || cfg.LLMProvider != "" || cfg.LLMTimeout != time.Minute {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if len(cfg.AllowedOrigins) != 2 {
		t.Errorf("origins = %v", cfg.AllowedOrigins)
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()
	for name, m := range map[string]map[string]string{
		"missing issuer":   {},
		"bad provider":     {"OIDC_ISSUER": "x", "LLM_PROVIDER": "skynet"},
		"bad upload size":  {"OIDC_ISSUER": "x", "MAX_UPLOAD_MB": "-1"},
		"bad llm duration": {"OIDC_ISSUER": "x", "LLM_TIMEOUT": "soon"},
	} {
		if _, err := FromEnv(env(m)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestNoneMeansRulesOnly(t *testing.T) {
	t.Parallel()
	cfg, err := FromEnv(env(map[string]string{"OIDC_ISSUER": "x", "LLM_PROVIDER": "None"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMProvider != "" {
		t.Errorf("provider = %q", cfg.LLMProvider)
	}
}
