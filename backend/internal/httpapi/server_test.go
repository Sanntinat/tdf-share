package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
)

type fakeVerifier struct{}

func (fakeVerifier) Verify(_ context.Context, raw string) (auth.Identity, error) {
	switch raw {
	case "good":
		return auth.Identity{Subject: "u1", Username: "alice", Groups: []string{"legal", "clearance-confidential"}}, nil
	case "bob":
		return auth.Identity{Subject: "u2", Username: "bob", Groups: []string{"engineering"}}, nil
	case "auditor":
		return auth.Identity{Subject: "u3", Username: "dana", Groups: []string{"auditors"}}, nil
	}
	return auth.Identity{}, auth.ErrUnauthenticated
}

func newTestHandler(t *testing.T) (http.Handler, *audit.Memory) {
	t.Helper()
	mem := &audit.Memory{}
	h := NewHandler(Deps{
		Classifier:     classify.NewRules(),
		Audit:          mem,
		Verifier:       fakeVerifier{},
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxUploadBytes: 1 << 10,
		AllowedOrigins: []string{"http://localhost:3000"},
		Now:            func() time.Time { return time.Unix(1700000000, 0) },
	})
	return h, mem
}

func multipartBody(t *testing.T, name string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(content)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestHealth(t *testing.T) {
	t.Parallel()
	h, _ := newTestHandler(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing security headers")
	}
}

func TestClassifyRequiresAuth(t *testing.T) {
	t.Parallel()
	h, mem := newTestHandler(t)
	body, ct := multipartBody(t, "a.txt", []byte("hi"))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/classify", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer bad")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	if len(mem.Events()) != 0 {
		t.Error("unauthenticated request was audited as a classification")
	}
}

func TestClassify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		content   []byte
		status    int
		wantLevel string
	}{
		{name: "card number", content: []byte("pay with 4111 1111 1111 1111"), status: http.StatusOK, wantLevel: "restricted"},
		{name: "plain text", content: []byte("lunch menu"), status: http.StatusOK, wantLevel: "internal"},
		{name: "binary", content: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0}, status: http.StatusOK, wantLevel: "internal"},
		{name: "too large", content: bytes.Repeat([]byte("a"), 4<<10), status: http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, mem := newTestHandler(t)
			body, ct := multipartBody(t, "doc.txt", tt.content)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/classify", body)
			req.Header.Set("Content-Type", ct)
			req.Header.Set("Authorization", "Bearer good")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if tt.status != http.StatusOK {
				return
			}
			var res struct {
				Level string `json:"level"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
			if res.Level != tt.wantLevel {
				t.Errorf("level %s, want %s", res.Level, tt.wantLevel)
			}
			if strings.Contains(rec.Body.String(), "4111") {
				t.Error("response leaks the card number")
			}
			ev := mem.Events()
			if len(ev) != 1 || ev[0].Actor != "alice" || ev[0].Action != audit.ActionClassify || ev[0].Details["level"] != tt.wantLevel {
				t.Errorf("audit events = %+v", ev)
			}
		})
	}
}

func TestClassifyRejectsMissingFile(t *testing.T) {
	t.Parallel()
	h, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/classify", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer good")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestCORS(t *testing.T) {
	t.Parallel()
	h, _ := newTestHandler(t)
	for origin, allowed := range map[string]bool{"http://localhost:3000": true, "https://evil.example": false} {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/classify", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := rec.Header().Get("Access-Control-Allow-Origin") == origin
		if got != allowed {
			t.Errorf("%s: allowed=%v, want %v", origin, got, allowed)
		}
	}
}

func TestMe(t *testing.T) {
	t.Parallel()
	h, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer good")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"alice"`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
}
