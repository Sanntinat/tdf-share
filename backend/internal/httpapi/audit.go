package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/auth"
)

// auditPage is the answer of GET /api/v1/audit.
type auditPage struct {
	Events []audit.Record `json:"events"`
	// Next is the "before" value for the following page, or 0 when this
	// is the last one.
	Next int64 `json:"next,omitempty"`
	// Auditor tells the UI whether the caller sees everyone's activity or
	// only their own and their files'.
	Auditor bool `json:"auditor"`
}

// isAuditor reports whether the caller may read the whole log.
func (s *server) isAuditor(id auth.Identity) bool {
	return s.AuditorGroup != "" && slices.Contains(id.Groups, s.AuditorGroup)
}

// listAudit returns one page of the audit log, newest first. Auditors see
// every event; everyone else sees what they did and what others did with
// the files they own.
func (s *server) listAudit(w http.ResponseWriter, r *http.Request) {
	id, _ := auth.FromContext(r.Context())
	f, err := s.auditFilter(r.URL.Query(), id, audit.DefaultLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// One extra row tells whether there is a next page.
	want := f.Limit
	f.Limit++
	recs, err := s.Audit.Query(r.Context(), f)
	if err != nil {
		s.Log.ErrorContext(r.Context(), "query audit log", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not read the audit log")
		return
	}
	page := auditPage{Events: recs, Auditor: f.VisibleTo == ""}
	if len(recs) > want {
		page.Events = recs[:want]
		page.Next = page.Events[want-1].ID
	}
	page.Events = s.redact(id, page.Events, page.Auditor)
	writeJSON(w, http.StatusOK, page)
}

// exportAudit streams the matching events as NDJSON, CSV or CEF so they
// can go into a spreadsheet or a SIEM. The export itself is audited.
func (s *server) exportAudit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := auth.FromContext(ctx)
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = audit.FormatNDJSON
	}
	mimeType, ext, ok := audit.ContentType(format)
	if !ok {
		writeError(w, http.StatusBadRequest, "format must be ndjson, csv or cef")
		return
	}
	f, err := s.auditFilter(q, id, audit.MaxLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	recs, err := s.Audit.Query(ctx, f)
	if err != nil {
		s.Log.ErrorContext(ctx, "query audit log", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not read the audit log")
		return
	}
	recs = s.redact(id, recs, f.VisibleTo == "")

	name := fmt.Sprintf("tdf-share-audit-%s.%s", s.Now().UTC().Format("20060102-150405"), ext)
	h := w.Header()
	h.Set("Content-Type", mimeType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	enc, err := audit.NewEncoder(format, w)
	if err == nil {
		// Oldest first reads better in a file and is what SIEMs expect.
		for _, rec := range slices.Backward(recs) {
			if err = enc.Encode(rec); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = enc.Close()
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "write audit export", slog.Any("error", err))
		return
	}
	s.record(r, audit.Event{
		Action: audit.ActionExport, Actor: id.Name(), Outcome: "ok",
		Details: map[string]string{"format": format, "events": strconv.Itoa(len(recs)), "scope": scope(f)},
	})
}

// verifyAudit recomputes the hash chain. Only auditors may run it: it
// reads every record.
func (s *server) verifyAudit(w http.ResponseWriter, r *http.Request) {
	id, _ := auth.FromContext(r.Context())
	if !s.isAuditor(id) {
		writeError(w, http.StatusForbidden, "only auditors can verify the audit log")
		return
	}
	v, err := s.Audit.Verify(r.Context())
	if err != nil {
		s.Log.ErrorContext(r.Context(), "verify audit log", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "could not verify the audit log")
		return
	}
	if !v.OK {
		s.Log.ErrorContext(r.Context(), "audit chain is broken", slog.Int64("record", v.BrokenAt), slog.String("problem", v.Problem))
	}
	writeJSON(w, http.StatusOK, v)
}

// auditFilter reads the query string. Parameters: action (repeatable or
// comma separated), actor, file, outcome, since and until (RFC 3339 or
// YYYY-MM-DD), before (record ID), limit.
func (s *server) auditFilter(q url.Values, id auth.Identity, defaultLimit int) (audit.Filter, error) {
	f := audit.Filter{
		Actor:   q.Get("actor"),
		FileID:  q.Get("file"),
		Outcome: q.Get("outcome"),
		Limit:   defaultLimit,
	}
	if !s.isAuditor(id) {
		f.VisibleTo = id.Subject
		if f.VisibleTo == "" {
			return f, errors.New("your token has no subject")
		}
	}
	for _, v := range q["action"] {
		for a := range strings.SplitSeq(v, ",") {
			if a = strings.TrimSpace(a); a == "" {
				continue
			}
			if !audit.Action(a).Valid() {
				return f, fmt.Errorf("unknown action %q", a)
			}
			f.Actions = append(f.Actions, audit.Action(a))
		}
	}
	var err error
	if f.Since, err = parseTime(q.Get("since"), false); err != nil {
		return f, fmt.Errorf("since: %w", err)
	}
	if f.Until, err = parseTime(q.Get("until"), true); err != nil {
		return f, fmt.Errorf("until: %w", err)
	}
	if v := q.Get("before"); v != "" {
		if f.Before, err = strconv.ParseInt(v, 10, 64); err != nil || f.Before <= 0 {
			return f, errors.New("before must be a positive record id")
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > audit.MaxLimit {
			return f, fmt.Errorf("limit must be between 1 and %d", audit.MaxLimit)
		}
		f.Limit = n
	}
	return f, nil
}

// parseTime accepts RFC 3339 or a bare date. A bare date in "until" means
// the end of that day, so since=until=2026-12-01 covers the whole day.
func parseTime(v string, endOfDay bool) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, errors.New("use RFC 3339 (2026-12-01T10:00:00Z) or a date (2026-12-01)")
	}
	if endOfDay {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

// redact hides other people's IP addresses from non-auditors: an owner
// learns that a colleague opened their file, not where from.
func (s *server) redact(id auth.Identity, recs []audit.Record, auditor bool) []audit.Record {
	if auditor {
		return recs
	}
	out := make([]audit.Record, len(recs))
	for i, r := range recs {
		if r.ActorID != id.Subject {
			r.RemoteIP = ""
		}
		out[i] = r
	}
	return out
}

func scope(f audit.Filter) string {
	if f.VisibleTo == "" {
		return "all"
	}
	return "own"
}
