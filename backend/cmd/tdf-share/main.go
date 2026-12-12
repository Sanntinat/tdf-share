// Command tdf-share runs the tdf-share API server.
//
//	tdf-share               serve the API
//	tdf-share setup         create the OpenTDF attributes and subject mappings, then exit
//	tdf-share verify-audit  check the audit log's hash chain in Postgres, exit 1 if broken
//	tdf-share version       print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/opentdf/platform/sdk"
	"github.com/opentdf/platform/sdk/sdkconnect"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/config"
	"github.com/Sanntinat/tdf-share/backend/internal/httpapi"
	"github.com/Sanntinat/tdf-share/backend/internal/opentdf"
	"github.com/Sanntinat/tdf-share/backend/internal/pgstore"
	"github.com/Sanntinat/tdf-share/backend/internal/policy"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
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
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "version" {
		fmt.Println(version)
		return nil
	}

	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	scheme := policy.Scheme{Namespace: cfg.AttributeNamespace, Departments: cfg.Departments}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "serve":
		return serve(ctx, log, cfg, scheme)
	case "setup":
		return setup(ctx, log, cfg, scheme)
	case "verify-audit":
		return verifyAudit(ctx, log, cfg)
	default:
		return fmt.Errorf("unknown command %q (use serve, setup, verify-audit or version)", cmd)
	}
}

func serve(ctx context.Context, log *slog.Logger, cfg config.Config, scheme policy.Scheme) error {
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

	store, err := storage.NewFS(cfg.StorageDir)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	files, auditLog, closeDB, err := openRecords(ctx, log, cfg)
	if err != nil {
		return err
	}
	defer closeDB()
	vault, err := opentdf.New(opentdf.Config{PlatformURL: cfg.PlatformURL, KASURL: cfg.KASURL}, log)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: httpapi.NewHandler(httpapi.Deps{
			Classifier: classifier,
			// Every event also goes to stdout, where docker or a log
			// shipper can forward it to a SIEM.
			Audit:          audit.Tee{Store: auditLog, Also: []audit.Logger{audit.NewJSONLines(os.Stdout)}},
			Verifier:       verifier,
			Store:          store,
			Catalog:        files,
			Vault:          vault,
			Scheme:         scheme,
			Log:            log,
			MaxUploadBytes: cfg.MaxUploadBytes,
			AllowedOrigins: cfg.AllowedOrigins,
			AuditorGroup:   cfg.AuditorGroup,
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

// openRecords opens the catalog and the audit log: Postgres when
// DATABASE_URL is set, otherwise a directory and memory.
func openRecords(ctx context.Context, log *slog.Logger, cfg config.Config) (catalog.Catalog, audit.Store, func(), error) {
	legacyDir := filepath.Join(cfg.StorageDir, "catalog")
	if cfg.DatabaseURL == "" {
		log.Warn("DATABASE_URL is not set: the audit log lives in memory and is lost on restart")
		files, err := catalog.NewDir(legacyDir)
		if err != nil {
			return nil, nil, nil, err
		}
		return files, &audit.Memory{}, func() { _ = files.Close() }, nil
	}

	var db *pgstore.DB
	err := retry(ctx, log, "postgres", func() error {
		var err error
		db, err = pgstore.Open(ctx, cfg.DatabaseURL)
		return err
	})
	if err != nil {
		return nil, nil, nil, err
	}
	n, err := pgstore.ImportDir(ctx, db.Catalog(), legacyDir)
	if err != nil {
		db.Close()
		return nil, nil, nil, fmt.Errorf("import the old catalog: %w", err)
	}
	if n > 0 {
		log.Info("moved the file catalog to postgres", slog.Int("entries", n))
	}
	return db.Catalog(), db.Audit(), db.Close, nil
}

// verifyAudit recomputes the audit log's hash chain.
func verifyAudit(ctx context.Context, log *slog.Logger, cfg config.Config) error {
	if cfg.DatabaseURL == "" {
		return errors.New("verify-audit needs DATABASE_URL")
	}
	db, err := pgstore.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	v, err := db.Audit().Verify(ctx)
	if err != nil {
		return err
	}
	if !v.OK {
		return fmt.Errorf("%w at record %d: %s (%d records checked)", audit.ErrChainBroken, v.BrokenAt, v.Problem, v.Checked)
	}
	log.Info("audit log is intact", slog.Int64("records", v.Checked))
	return nil
}

// setup creates the attributes and subject mappings tdf-share needs. It
// authenticates with a client that has the opentdf-admin role; the API
// server itself never needs that role.
func setup(ctx context.Context, log *slog.Logger, cfg config.Config, scheme policy.Scheme) error {
	clientID, secret := os.Getenv("OPENTDF_CLIENT_ID"), os.Getenv("OPENTDF_CLIENT_SECRET")
	if clientID == "" || secret == "" {
		return errors.New("setup needs OPENTDF_CLIENT_ID and OPENTDF_CLIENT_SECRET for a client with the opentdf-admin role")
	}
	opts := []sdk.Option{sdk.WithClientCredentials(clientID, secret, nil), sdk.WithLogger(log)}
	if strings.HasPrefix(cfg.PlatformURL, "http://") {
		opts = append(opts, sdk.WithInsecurePlaintextConn())
	}

	return retry(ctx, log, "opentdf platform", func() error {
		s, err := sdk.New(cfg.PlatformURL, opts...)
		if err != nil {
			return err
		}
		api := struct {
			sdkconnect.NamespaceServiceClient
			sdkconnect.AttributesServiceClient
			sdkconnect.SubjectMappingServiceClient
		}{s.Namespaces, s.Attributes, s.SubjectMapping}
		if err := policy.Bootstrap(ctx, api, scheme, log); err != nil {
			return err
		}
		log.Info("OpenTDF policy is ready", slog.String("namespace", scheme.Namespace), slog.Any("departments", scheme.Departments))
		return nil
	})
}

// retry runs fn until it succeeds or three minutes pass: under docker
// compose the identity provider and the platform take a while to boot.
func retry(ctx context.Context, log *slog.Logger, what string, fn func() error) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		err := fn()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: %w", what, err)
		}
		log.Warn(what+" not ready, retrying", slog.Any("error", err))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

// connectOIDC retries discovery for a while: under docker compose the
// identity provider can take a minute to boot.
func connectOIDC(ctx context.Context, log *slog.Logger, cfg auth.Config) (*auth.Verifier, error) {
	var v *auth.Verifier
	err := retry(ctx, log, "identity provider", func() error {
		var err error
		v, err = auth.NewVerifier(ctx, cfg)
		return err
	})
	return v, err
}
