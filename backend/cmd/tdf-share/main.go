// Command tdf-share runs the tdf-share API server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/config"
	"github.com/Sanntinat/tdf-share/backend/internal/httpapi"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("tdf-share stopped", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return nil
	}

	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	verifier, err := connectOIDC(ctx, log, auth.Config{
		Issuer:       cfg.OIDCIssuer,
		DiscoveryURL: cfg.OIDCDiscoveryURL,
		ClientID:     cfg.OIDCClientID,
		Audience:     cfg.OIDCAudience,
	})
	if err != nil {
		return err
	}

	var classifier classify.Classifier = classify.NewRules()
	if cfg.LLMProvider != "" {
		model, err := classify.NewCompleter(classify.ProviderConfig{
			Provider: cfg.LLMProvider,
			BaseURL:  cfg.LLMBaseURL,
			Model:    cfg.LLMModel,
			APIKey:   cfg.LLMAPIKey,
			Timeout:  cfg.LLMTimeout,
		})
		if err != nil {
			return fmt.Errorf("llm: %w", err)
		}
		classifier = classify.NewLLM(classifier, model, log)
		log.Info("classifier uses rules and a language model", slog.String("provider", model.Name()))
	} else {
		log.Info("classifier uses rules only; set LLM_PROVIDER to add a language model")
	}

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: httpapi.NewHandler(httpapi.Deps{
			Classifier:     classifier,
			Audit:          audit.NewJSONLines(os.Stdout),
			Verifier:       verifier,
			Log:            log,
			MaxUploadBytes: cfg.MaxUploadBytes,
			AllowedOrigins: cfg.AllowedOrigins,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // large uploads on slow links
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", slog.String("addr", cfg.ListenAddr), slog.String("version", version))
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// connectOIDC retries discovery for a while: under docker compose the
// identity provider can take a minute to boot.
func connectOIDC(ctx context.Context, log *slog.Logger, cfg auth.Config) (*auth.Verifier, error) {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		v, err := auth.NewVerifier(ctx, cfg)
		if err == nil {
			return v, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("connect to identity provider: %w", err)
		}
		log.Warn("identity provider not ready, retrying", slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
