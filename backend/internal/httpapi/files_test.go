package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/opentdf"
	"github.com/Sanntinat/tdf-share/backend/internal/policy"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

var testScheme = policy.Scheme{Namespace: "test.local", Departments: policy.DefaultDepartments}

// fakeVault stands in for OpenTDF. Its "TDF" is the attribute list on the
// first line followed by the plaintext, and it decides like the platform
// would with the hierarchy and any-of rules tdf-share sets up.
type fakeVault struct {
	// entitlements per token: a clearance level and departments.
	clearance   map[string]classify.Level
	departments map[string][]string
}

func newFakeVault() *fakeVault {
	return &fakeVault{
		clearance:   map[string]classify.Level{"good": classify.Confidential, "bob": classify.Internal},
		departments: map[string][]string{"good": {"legal"}, "bob": {"engineering"}},
	}
}

func (v *fakeVault) Encrypt(_ context.Context, _ string, dst io.Writer, src io.Reader, _ int64, attrs []string, _ string) error {
	if _, err := io.WriteString(dst, "FAKETDF "+strings.Join(attrs, " ")+"\n"); err != nil {
		return err
	}
	_, err := io.Copy(dst, src)
	return err
}

func (v *fakeVault) Open(_ context.Context, token string, src io.ReadSeeker) (io.WriterTo, error) {
	br := bufio.NewReader(src)
	header, err := br.ReadString('\n')
	if err != nil || !strings.HasPrefix(header, "FAKETDF ") {
		return nil, errors.New("not a fake tdf")
	}
	if !v.allowed(token, strings.Fields(strings.TrimPrefix(header, "FAKETDF "))) {
		return nil, opentdf.ErrForbidden
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(rest), nil
}

func (v *fakeVault) CanRead(_ context.Context, token string, resources map[string][]string) (map[string]bool, error) {
	out := map[string]bool{}
	for id, fqns := range resources {
		out[id] = v.allowed(token, fqns)
	}
	return out, nil
}

func (v *fakeVault) allowed(token string, fqns []string) bool {
	var depts []string
	for _, fqn := range fqns {
		value := fqn[strings.LastIndex(fqn, "/")+1:]
		switch {
		case strings.Contains(fqn, "/attr/classification/"):
			level, err := classify.ParseLevel(value)
			if err != nil || level > v.clearance[token] {
				return false
			}
		case strings.Contains(fqn, "/attr/department/"):
			depts = append(depts, value)
		}
	}
	if len(depts) == 0 {
		return true
	}
	return slices.ContainsFunc(depts, func(d string) bool { return slices.Contains(v.departments[token], d) })
}

type filesEnv struct {
	h     http.Handler
	audit *audit.Memory
	store *storage.FS
}

func newFilesEnv(t *testing.T) filesEnv {
	t.Helper()
	store, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(); _ = cat.Close() })
	mem := &audit.Memory{}
	h := NewHandler(Deps{
		Classifier:     classify.NewRules(),
		Audit:          mem,
		Verifier:       fakeVerifier{},
		Store:          store,
		Catalog:        cat,
		Vault:          newFakeVault(),
		Scheme:         testScheme,
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxUploadBytes: 1 << 16,
		AuditorGroup:   "auditors",
		Now:            func() time.Time { return time.Unix(1700000000, 0) },
	})
	return filesEnv{h: h, audit: mem, store: store}
}

func (e filesEnv) do(t *testing.T, token, method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e filesEnv) upload(t *testing.T, token, name, content string, fields map[string][]string) (fileView, *httptest.ResponseRecorder) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range fields {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = io.WriteString(fw, content)
	_ = mw.Close()
	rec := e.do(t, token, http.MethodPost, "/api/v1/files", &buf, mw.FormDataContentType())
	var resp struct {
		File fileView `json:"file"`
	}
	if rec.Code == http.StatusCreated {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
	}
	return resp.File, rec
}

func (e filesEnv) list(t *testing.T, token string) []fileView {
	t.Helper()
	rec := e.do(t, token, http.MethodGet, "/api/v1/files", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Files []fileView `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Files
}

func TestUploadEncryptsWithPolicy(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	const secret = "contract for ACME, CUIT 20-12345678-6, CONFIDENTIAL"
	f, rec := e.upload(t, "good", "../../contract.txt", secret, map[string][]string{"departments": {"Legal", "finance", "legal"}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	if f.Name != "contract.txt" || f.Level != classify.Confidential || !slices.Equal(f.Departments, []string{"finance", "legal"}) {
		t.Fatalf("file = %+v", f)
	}
	if !f.Mine || !f.CanOpen {
		t.Errorf("owner should see and open the file: %+v", f)
	}

	stored, err := e.store.Get(t.Context(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(stored)
	_ = stored.Close()
	wantHeader := "FAKETDF https://test.local/attr/classification/value/confidential https://test.local/attr/department/value/finance https://test.local/attr/department/value/legal\n"
	if !strings.HasPrefix(string(raw), wantHeader) {
		t.Errorf("stored object was not encrypted with the expected policy:\n%s", raw)
	}

	ev := e.audit.Events()
	if len(ev) != 1 || ev[0].Action != audit.ActionUpload || ev[0].Details["level"] != "confidential" {
		t.Errorf("audit = %+v", ev)
	}
	if strings.Contains(rec.Body.String(), "12345678") {
		t.Error("response leaks the CUIT")
	}
}

func TestUploadLevelCanOnlyGoUp(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	f, rec := e.upload(t, "good", "menu.txt", "lunch menu", map[string][]string{"level": {"confidential"}})
	if rec.Code != http.StatusCreated || f.Level != classify.Confidential || f.Classified != classify.Internal {
		t.Fatalf("raised level: %d %+v", rec.Code, f)
	}
	f, rec = e.upload(t, "good", "card.txt", "4111 1111 1111 1111", map[string][]string{"level": {"public"}})
	if rec.Code != http.StatusCreated || f.Level != classify.Restricted {
		t.Fatalf("lowered level should be ignored: %d %+v", rec.Code, f)
	}
}

func TestUploadRejectsBadFields(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	for name, fields := range map[string]map[string][]string{
		"unknown department": {"departments": {"marketing"}},
		"unknown level":      {"level": {"top-secret"}},
	} {
		if _, rec := e.upload(t, "good", "a.txt", "hi", fields); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
}

func TestSharingAndDenial(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	legal, _ := e.upload(t, "good", "legal.txt", "lunch menu", map[string][]string{"departments": {"legal"}})
	open, _ := e.upload(t, "good", "all.txt", "lunch menu", nil)

	// bob (engineering) only sees the file shared with everyone.
	files := e.list(t, "bob")
	if len(files) != 1 || files[0].ID != open.ID || files[0].Mine {
		t.Fatalf("bob sees %+v", files)
	}
	if rec := e.do(t, "bob", http.MethodGet, "/api/v1/files/"+open.ID+"/content", nil, ""); rec.Code != http.StatusOK || rec.Body.String() != "lunch menu" {
		t.Fatalf("bob download: %d %q", rec.Code, rec.Body)
	}

	// A direct link to the legal file still goes through the KAS and fails.
	rec := e.do(t, "bob", http.MethodGet, "/api/v1/files/"+legal.ID+"/content", nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bob opening legal file: %d", rec.Code)
	}
	if rec := e.do(t, "bob", http.MethodGet, "/api/v1/files/"+legal.ID, nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("bob reading legal metadata: %d", rec.Code)
	}
	denied := slices.ContainsFunc(e.audit.Events(), func(ev audit.Event) bool {
		return ev.Action == audit.ActionDenied && ev.Actor == "bob" && ev.FileID == legal.ID
	})
	if !denied {
		t.Error("denied download was not audited")
	}

	// alice shares it with engineering; bob can now open it.
	body := strings.NewReader(`{"level":"internal","departments":["legal","engineering"]}`)
	if rec := e.do(t, "good", http.MethodPut, "/api/v1/files/"+legal.ID+"/policy", body, "application/json"); rec.Code != http.StatusOK {
		t.Fatalf("change policy: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(t, "bob", http.MethodGet, "/api/v1/files/"+legal.ID+"/content", nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "lunch menu" {
		t.Fatalf("bob after sharing: %d %q", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename=legal.txt` {
		t.Errorf("Content-Disposition = %q", got)
	}
}

func TestChangePolicyRules(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	f, _ := e.upload(t, "good", "card.txt", "4111 1111 1111 1111", map[string][]string{"departments": {"legal"}})
	put := func(token, body string) int {
		return e.do(t, token, http.MethodPut, "/api/v1/files/"+f.ID+"/policy", strings.NewReader(body), "application/json").Code
	}
	if code := put("bob", `{"level":"restricted","departments":[]}`); code != http.StatusForbidden {
		t.Errorf("non-owner change: %d", code)
	}
	if code := put("good", `{"level":"internal","departments":[]}`); code != http.StatusBadRequest {
		t.Errorf("lowering below the classifier: %d", code)
	}
	// alice's clearance is confidential, so she can't open her own
	// restricted file and can't re-encrypt it either.
	if code := put("good", `{"level":"restricted","departments":[]}`); code != http.StatusConflict {
		t.Errorf("owner without access: %d", code)
	}
}

func TestDeleteFile(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	f, _ := e.upload(t, "good", "a.txt", "hi", nil)
	if rec := e.do(t, "bob", http.MethodDelete, "/api/v1/files/"+f.ID, nil, ""); rec.Code != http.StatusForbidden {
		t.Errorf("non-owner delete: %d", rec.Code)
	}
	if rec := e.do(t, "good", http.MethodDelete, "/api/v1/files/"+f.ID, nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("owner delete: %d", rec.Code)
	}
	if len(e.list(t, "good")) != 0 {
		t.Error("file still listed after delete")
	}
	if _, err := e.store.Get(t.Context(), f.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("object still stored: %v", err)
	}
}

func TestPolicyScheme(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	rec := e.do(t, "good", http.MethodGet, "/api/v1/policy", nil, "")
	want := `{"namespace":"test.local","levels":["public","internal","confidential","restricted"],"departments":["legal","hr","engineering","finance"]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
