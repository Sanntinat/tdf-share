// Package httpapi exposes the service over HTTP. It uses only net/http so
// there's no framework to learn before contributing.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
)

// Deps are the collaborators the API needs.
type Deps struct {
	Classifier     classify.Classifier
	Audit          audit.Logger
	Verifier       auth.TokenVerifier
	Log            *slog.Logger
	MaxUploadBytes int64
	AllowedOrigins []string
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
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxUploadBytes+1<<20) // room for multipart headers

	file, header, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "file is too large")
			return
		}
		writeError(w, http.StatusBadRequest, `expected a multipart form with a "file" field`)
		return
	}
	defer func() { _ = file.Close() }()
	if header.Size > s.MaxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file is too large")
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, s.MaxUploadBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the file")
		return
	}

	doc := classify.Document{Name: header.Filename}
	textual := isText(data)
	if textual {
		doc.Text = string(data)
	}
	res, err := s.Classifier.Classify(r.Context(), doc)
	if err != nil {
		s.Log.ErrorContext(r.Context(), "classification failed", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "classification failed")
		return
	}
	if !textual {
		res.Reason = "binary file: text extraction for this format is not supported yet, so the content was not inspected"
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

func (s *server) record(r *http.Request, e audit.Event) {
	e.Time = s.Now().UTC()
	e.RemoteIP = clientIP(r)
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
			h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			h.Set("Access-Control-Max-Age", "600")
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
