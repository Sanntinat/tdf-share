// Package httpapi exposes the service over HTTP. It uses only net/http so
// there's no framework to learn before contributing.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/policy"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

// Deps are the collaborators the API needs.
type Deps struct {
	Classifier     classify.Classifier
	Audit          audit.Store
	Verifier       auth.TokenVerifier
	Store          storage.Store
	Catalog        catalog.Catalog
	Vault          Vault
	Scheme         policy.Scheme
	Log            *slog.Logger
	MaxUploadBytes int64
	AllowedOrigins []string
	// AuditorGroup is the group whose members can read the whole audit
	// log. Empty means nobody can.
	AuditorGroup string
	// Now is time.Now in production; tests can freeze it.
	Now func() time.Time
}

// NewHandler builds the HTTP handler with all routes and middleware.
func NewHandler(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	s := &server{d}

	authed := auth.Middleware(d.Verifier, s.authError)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.Handle("GET /api/v1/me", authed(http.HandlerFunc(s.me)))
	mux.Handle("POST /api/v1/classify", authed(http.HandlerFunc(s.classify)))
	mux.Handle("GET /api/v1/policy", authed(http.HandlerFunc(s.policyScheme)))
	mux.Handle("GET /api/v1/files", authed(http.HandlerFunc(s.listFiles)))
	mux.Handle("POST /api/v1/files", authed(http.HandlerFunc(s.uploadFile)))
	mux.Handle("GET /api/v1/files/{id}", authed(http.HandlerFunc(s.getFile)))
	mux.Handle("GET /api/v1/files/{id}/content", authed(http.HandlerFunc(s.downloadFile)))
	mux.Handle("GET /api/v1/files/{id}/tdf", authed(http.HandlerFunc(s.downloadTDF)))
	mux.Handle("PUT /api/v1/files/{id}/policy", authed(http.HandlerFunc(s.changePolicy)))
	mux.Handle("DELETE /api/v1/files/{id}", authed(http.HandlerFunc(s.deleteFile)))
	mux.Handle("GET /api/v1/audit", authed(http.HandlerFunc(s.listAudit)))
	mux.Handle("GET /api/v1/audit/export", authed(http.HandlerFunc(s.exportAudit)))
	mux.Handle("GET /api/v1/audit/verify", authed(http.HandlerFunc(s.verifyAudit)))

	return s.recoverer(s.cors(securityHeaders(mux)))
}

type server struct{ Deps }

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	id, _ := auth.FromContext(r.Context())
	writeJSON(w, http.StatusOK, id)
}

// classify runs the classifier on an uploaded file without storing it. The
// web UI calls it to show the suggested policy before the user confirms the
// upload.
func (s *server) classify(w http.ResponseWriter, r *http.Request) {
	id, _ := auth.FromContext(r.Context())
	data, header, ok := s.readUpload(w, r)
	if !ok {
		return
	}
	res, err := s.runClassifier(r.Context(), header.Filename, data)
	if err != nil {
		s.Log.ErrorContext(r.Context(), "classification failed", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "classification failed")
		return
	}
	s.record(r, audit.Event{
		Action:   audit.ActionClassify,
		Actor:    id.Name(),
		FileName: header.Filename,
		Outcome:  "ok",
		Details:  map[string]string{"level": res.Level.String(), "source": res.Source},
	})
	writeJSON(w, http.StatusOK, res)
}

// readUpload reads the "file" field of a multipart form into memory. It
// writes the error response itself and returns ok=false when it fails.
func (s *server) readUpload(w http.ResponseWriter, r *http.Request) ([]byte, *multipart.FileHeader, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxUploadBytes+1<<20) // room for multipart headers
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "file is too large")
			return nil, nil, false
		}
		writeError(w, http.StatusBadRequest, `expected a multipart form with a "file" field`)
		return nil, nil, false
	}
	defer func() { _ = file.Close() }()
	if header.Size > s.MaxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file is too large")
		return nil, nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, s.MaxUploadBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the file")
		return nil, nil, false
	}
	return data, header, true
}

func (s *server) runClassifier(ctx context.Context, name string, data []byte) (classify.Result, error) {
	doc := classify.Document{Name: name}
	textual := isText(data)
	if textual {
		doc.Text = string(data)
	}
	res, err := s.Classifier.Classify(ctx, doc)
	if err != nil {
		return classify.Result{}, err
	}
	if !textual {
		res.Reason = "binary file: text extraction for this format is not supported yet, so the content was not inspected"
	}
	return res, nil
}

func (s *server) record(r *http.Request, e audit.Event) {
	e.Time = s.Now().UTC()
	e.RemoteIP = clientIP(r)
	if id, ok := auth.FromContext(r.Context()); ok && e.ActorID == "" {
		e.ActorID = id.Subject
	}
	// Auditing must not depend on the client staying connected.
	ctx := context.WithoutCancel(r.Context())
	if err := s.Audit.Record(ctx, e); err != nil {
		s.Log.ErrorContext(ctx, "audit write failed", slog.Any("error", err), slog.String("action", string(e.Action)))
	}
}

func (s *server) authError(w http.ResponseWriter, _ *http.Request, _ error) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="tdf-share"`)
	writeError(w, http.StatusUnauthorized, "missing or invalid access token")
}

// isText reports whether data looks like text the classifier can read.
func isText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	ct := http.DetectContentType(data)
	if len(ct) >= 5 && ct[:5] == "text/" {
		return true
	}
	return ct == "application/octet-stream" && utf8.Valid(data)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (s *server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && slices.Contains(s.AllowedOrigins, origin) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Access-Control-Max-Age", "600")
			// Lets the UI name an audit export the way the server does.
			h.Set("Access-Control-Expose-Headers", "Content-Disposition")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared as the stdlib does
					panic(v)
				}
				s.Log.ErrorContext(r.Context(), "panic", slog.Any("panic", v), slog.String("path", r.URL.Path))
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
