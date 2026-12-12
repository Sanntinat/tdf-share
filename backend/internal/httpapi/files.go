package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/opentdf"
	"github.com/Sanntinat/tdf-share/backend/internal/policy"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

// Vault encrypts and decrypts files through OpenTDF. Every method takes the
// caller's access token: the platform decides, not the backend.
type Vault interface {
	Encrypt(ctx context.Context, token string, dst io.Writer, src io.Reader, size int64, attrs []string, mimeType string) error
	// Open returns opentdf.ErrForbidden when the policy says no.
	Open(ctx context.Context, token string, src io.ReadSeeker) (io.WriterTo, error)
	CanRead(ctx context.Context, token string, resources map[string][]string) (map[string]bool, error)
}

// fileView is a catalog entry as the signed-in person sees it.
type fileView struct {
	catalog.File
	Mine    bool `json:"mine"`
	CanOpen bool `json:"canOpen"`
}

type policyView struct {
	Namespace   string   `json:"namespace"`
	Levels      []string `json:"levels"` // lowest first
	Departments []string `json:"departments"`
}

func (s *server) policyScheme(w http.ResponseWriter, _ *http.Request) {
	levels := policy.Levels()
	names := make([]string, 0, len(levels))
	for i := len(levels) - 1; i >= 0; i-- {
		names = append(names, levels[i].String())
	}
	writeJSON(w, http.StatusOK, policyView{
		Namespace:   s.Scheme.Namespace,
		Levels:      names,
		Departments: s.Scheme.Departments,
	})
}

// listFiles returns the files the caller uploaded or is allowed to open.
// Files nobody shared with them stay invisible, names included.
func (s *server) listFiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	files, err := s.Catalog.List(ctx)
	if err != nil {
		s.Log.ErrorContext(ctx, "list catalog", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not list files")
		return
	}
	allowed, err := s.decide(ctx, files)
	if err != nil {
		s.policyUnavailable(w, r, err)
		return
	}
	out := make([]fileView, 0, len(files))
	for _, f := range files {
		v := fileView{File: f, Mine: isOwner(id, f), CanOpen: allowed[f.ID]}
		if v.Mine || v.CanOpen {
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

func (s *server) getFile(w http.ResponseWriter, r *http.Request) {
	v, ok := s.lookup(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// uploadFile classifies the file, encrypts it with a policy built from the
// classification and the departments the uploader picked, and stores it.
//
// Form fields: file (required), level (optional: raises the classification,
// never lowers it), departments (repeatable; none means everyone with
// enough clearance).
func (s *server) uploadFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	data, header, ok := s.readUpload(w, r)
	if !ok {
		return
	}
	departments, err := s.Scheme.NormalizeDepartments(r.MultipartForm.Value["departments"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	requested := classify.Public
	if v := r.FormValue("level"); v != "" {
		if requested, err = classify.ParseLevel(v); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	res, err := s.runClassifier(ctx, header.Filename, data)
	if err != nil {
		s.Log.ErrorContext(ctx, "classification failed", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "classification failed")
		return
	}

	now := s.Now().UTC()
	f := catalog.File{
		ID:          storage.NewID(),
		Name:        cleanName(header.Filename),
		ContentType: http.DetectContentType(data),
		Size:        int64(len(data)),
		Owner:       catalog.Owner{Subject: id.Subject, Username: id.Name()},
		Level:       max(res.Level, requested),
		Classified:  res.Level,
		Departments: departments,
		Categories:  res.Categories,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	attrs := s.Scheme.FQNs(f.Level, f.Departments)
	if err := s.encryptInto(ctx, f.ID, bytes.NewReader(data), f.Size, attrs, f.ContentType); err != nil {
		s.vaultError(w, r, "encrypt", err)
		return
	}
	if err := s.Catalog.Put(ctx, f); err != nil {
		_ = s.Store.Delete(context.WithoutCancel(ctx), f.ID)
		s.Log.ErrorContext(ctx, "save catalog entry", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not save the file")
		return
	}

	s.record(r, audit.Event{
		Action:    audit.ActionUpload,
		Actor:     id.Name(),
		FileID:    f.ID,
		FileOwner: f.Owner.Subject,
		FileName:  f.Name,
		Outcome:   "ok",
		Details:   policyDetails(f),
	})
	canOpen, err := s.decide(ctx, []catalog.File{f})
	if err != nil {
		// The file is stored; only the hint is missing.
		s.Log.WarnContext(ctx, "access decision after upload", slog.Any("error", err))
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"file":           fileView{File: f, Mine: true, CanOpen: canOpen[f.ID]},
		"classification": res,
	})
}

// downloadFile decrypts a file for the caller. The key access server checks
// the caller's entitlements against the policy inside the TDF; a refusal is
// audited and answered with 403.
func (s *server) downloadFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	f, ok := s.entry(w, r)
	if !ok {
		return
	}
	src, err := s.Store.Get(ctx, f.ID)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	defer func() { _ = src.Close() }()

	plain, err := s.Vault.Open(ctx, auth.TokenFromContext(ctx), src)
	if errors.Is(err, opentdf.ErrForbidden) {
		s.record(r, audit.Event{
			Action: audit.ActionDenied, Actor: id.Name(), FileID: f.ID, FileOwner: f.Owner.Subject, FileName: f.Name,
			Outcome: "denied", Details: policyDetails(f),
		})
		writeError(w, http.StatusForbidden, "your entitlements do not satisfy this file's policy")
		return
	}
	if err != nil {
		s.vaultError(w, r, "decrypt", err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	h.Set("Content-Length", fmt.Sprint(f.Size))
	if _, err := plain.WriteTo(w); err != nil {
		// Headers are gone already; the client sees a short body.
		s.Log.ErrorContext(ctx, "stream plaintext", slog.Any("error", err), slog.String("file_id", f.ID))
		return
	}
	s.record(r, audit.Event{
		Action: audit.ActionDownload, Actor: id.Name(), FileID: f.ID, FileOwner: f.Owner.Subject, FileName: f.Name,
		Outcome: "ok", Details: policyDetails(f),
	})
}

// downloadTDF hands out the encrypted file itself. It stays protected
// wherever it goes: any OpenTDF client can open it, under the same policy.
func (s *server) downloadTDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, ok := s.lookup(w, r)
	if !ok {
		return
	}
	src, err := s.Store.Get(ctx, v.ID)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	defer func() { _ = src.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.Name + ".tdf"}))
	if _, err := io.Copy(w, src); err != nil {
		s.Log.ErrorContext(ctx, "stream tdf", slog.Any("error", err), slog.String("file_id", v.ID))
	}
}

type policyChange struct {
	Level       classify.Level `json:"level"`
	Departments []string       `json:"departments"`
}

// changePolicy re-encrypts a file under a new policy. Only the owner can
// do it, and only if they can still open the file: a TDF's policy is bound
// to its key, so changing it means decrypting and encrypting again.
func (s *server) changePolicy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	f, ok := s.entry(w, r)
	if !ok {
		return
	}
	if !isOwner(id, f) {
		writeError(w, http.StatusForbidden, "only the owner can change who has access")
		return
	}
	var req policyChange
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "expected {\"level\": ..., \"departments\": [...]}")
		return
	}
	if req.Level < f.Classified {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the classifier rated this file %s; the level can go up, not down", f.Classified))
		return
	}
	departments, err := s.Scheme.NormalizeDepartments(req.Departments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	src, err := s.Store.Get(ctx, f.ID)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	defer func() { _ = src.Close() }()
	token := auth.TokenFromContext(ctx)
	plain, err := s.Vault.Open(ctx, token, src)
	if errors.Is(err, opentdf.ErrForbidden) {
		writeError(w, http.StatusConflict, "you can no longer open this file, so it can't be re-encrypted; ask someone who can")
		return
	}
	if err != nil {
		s.vaultError(w, r, "decrypt", err)
		return
	}

	pr, pw := io.Pipe()
	go func() {
		_, err := plain.WriteTo(pw)
		pw.CloseWithError(err)
	}()
	before := policyDetails(f)
	f.Level, f.Departments, f.UpdatedAt = req.Level, departments, s.Now().UTC()
	err = s.encryptInto(ctx, f.ID, pr, f.Size, s.Scheme.FQNs(f.Level, f.Departments), f.ContentType)
	_ = pr.Close()
	if err != nil {
		s.vaultError(w, r, "re-encrypt", err)
		return
	}
	if err := s.Catalog.Put(ctx, f); err != nil {
		s.Log.ErrorContext(ctx, "save catalog entry", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "the file was re-encrypted but its entry could not be saved")
		return
	}

	details := policyDetails(f)
	details["previous_level"] = before["level"]
	details["previous_departments"] = before["departments"]
	s.record(r, audit.Event{
		Action: audit.ActionPolicy, Actor: id.Name(), FileID: f.ID, FileOwner: f.Owner.Subject, FileName: f.Name,
		Outcome: "ok", Details: details,
	})
	allowed, err := s.decide(ctx, []catalog.File{f})
	if err != nil {
		s.Log.WarnContext(ctx, "access decision after policy change", slog.Any("error", err))
	}
	writeJSON(w, http.StatusOK, fileView{File: f, Mine: true, CanOpen: allowed[f.ID]})
}

func (s *server) deleteFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	f, ok := s.entry(w, r)
	if !ok {
		return
	}
	if !isOwner(id, f) {
		writeError(w, http.StatusForbidden, "only the owner can delete a file")
		return
	}
	if err := s.Store.Delete(ctx, f.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
		s.Log.ErrorContext(ctx, "delete object", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not delete the file")
		return
	}
	if err := s.Catalog.Delete(ctx, f.ID); err != nil && !errors.Is(err, catalog.ErrNotFound) {
		s.Log.ErrorContext(ctx, "delete catalog entry", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not delete the file")
		return
	}
	s.record(r, audit.Event{Action: audit.ActionDelete, Actor: id.Name(), FileID: f.ID, FileOwner: f.Owner.Subject, FileName: f.Name, Outcome: "ok"})
	w.WriteHeader(http.StatusNoContent)
}

// entry loads the catalog entry named in the path.
func (s *server) entry(w http.ResponseWriter, r *http.Request) (catalog.File, bool) {
	f, err := s.Catalog.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "file not found")
		return f, false
	}
	if err != nil {
		s.Log.ErrorContext(r.Context(), "read catalog entry", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not read the file entry")
		return f, false
	}
	return f, true
}

// lookup loads an entry the caller may see: their own, or one the policy
// lets them open. Anything else is reported as not found.
func (s *server) lookup(w http.ResponseWriter, r *http.Request) (fileView, bool) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	f, ok := s.entry(w, r)
	if !ok {
		return fileView{}, false
	}
	allowed, err := s.decide(ctx, []catalog.File{f})
	if err != nil {
		s.policyUnavailable(w, r, err)
		return fileView{}, false
	}
	v := fileView{File: f, Mine: isOwner(id, f), CanOpen: allowed[f.ID]}
	if !v.Mine && !v.CanOpen {
		writeError(w, http.StatusNotFound, "file not found")
		return fileView{}, false
	}
	return v, true
}

// decide asks the platform which files the caller may open.
func (s *server) decide(ctx context.Context, files []catalog.File) (map[string]bool, error) {
	resources := make(map[string][]string, len(files))
	for _, f := range files {
		resources[f.ID] = s.Scheme.FQNs(f.Level, f.Departments)
	}
	return s.Vault.CanRead(ctx, auth.TokenFromContext(ctx), resources)
}

// encryptInto encrypts src under attrs and stores it as id. The stored
// object is replaced only if encryption finishes, so a failure halfway
// leaves the previous version in place.
func (s *server) encryptInto(ctx context.Context, id string, src io.Reader, size int64, attrs []string, mimeType string) error {
	pr, pw := io.Pipe()
	errc := make(chan error, 1)
	token := auth.TokenFromContext(ctx)
	go func() {
		err := s.Vault.Encrypt(ctx, token, pw, src, size, attrs, mimeType)
		pw.CloseWithError(err)
		errc <- err
	}()
	_, putErr := s.Store.Put(ctx, id, pr)
	_ = pr.CloseWithError(errStoreStopped) // unblock the encrypter if Put gave up
	encErr := <-errc
	switch {
	case encErr != nil && !errors.Is(encErr, errStoreStopped):
		return encErr
	case putErr != nil:
		return putErr
	default:
		return encErr
	}
}

var errStoreStopped = errors.New("storage stopped reading")

func (s *server) vaultError(w http.ResponseWriter, r *http.Request, op string, err error) {
	if errors.Is(err, opentdf.ErrUnavailable) {
		s.policyUnavailable(w, r, err)
		return
	}
	s.Log.ErrorContext(r.Context(), op+" failed", slog.Any("error", err))
	writeError(w, http.StatusBadGateway, op+" failed; check the OpenTDF platform logs")
}

func (s *server) policyUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.ErrorContext(r.Context(), "opentdf platform", slog.Any("error", err))
	writeError(w, http.StatusBadGateway, "the OpenTDF platform did not answer; try again in a moment")
}

func (s *server) storeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	s.Log.ErrorContext(r.Context(), "open object", slog.Any("error", err))
	writeError(w, http.StatusInternalServerError, "could not read the file")
}

func isOwner(id auth.Identity, f catalog.File) bool {
	return id.Subject != "" && id.Subject == f.Owner.Subject
}

func policyDetails(f catalog.File) map[string]string {
	return map[string]string{
		"level":       f.Level.String(),
		"departments": strings.Join(f.Departments, ","),
	}
}

// cleanName keeps the base name of an uploaded file and drops characters
// that would break a Content-Disposition header.
func cleanName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return name
}
