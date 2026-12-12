package httpapi

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
)

func (e filesEnv) auditPage(t *testing.T, token, query string) auditPage {
	t.Helper()
	rec := e.do(t, token, http.MethodGet, "/api/v1/audit"+query, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit%s: %d %s", query, rec.Code, rec.Body)
	}
	var p auditPage
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// seedActivity: alice uploads a legal-only file, bob is denied, bob uploads
// his own file and opens it.
func seedActivity(t *testing.T, e filesEnv) (legal, mine fileView) {
	t.Helper()
	legal, _ = e.upload(t, "good", "legal.txt", "contract", map[string][]string{"departments": {"legal"}})
	if rec := e.do(t, "bob", http.MethodGet, "/api/v1/files/"+legal.ID+"/content", nil, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("bob opening legal file: %d", rec.Code)
	}
	mine, _ = e.upload(t, "bob", "notes.txt", "notes", nil)
	if rec := e.do(t, "bob", http.MethodGet, "/api/v1/files/"+mine.ID+"/content", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("bob opening his file: %d", rec.Code)
	}
	return legal, mine
}

func TestAuditVisibility(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	legal, _ := seedActivity(t, e)

	// The auditor sees all four events, newest first.
	all := e.auditPage(t, "auditor", "")
	if !all.Auditor || len(all.Events) != 4 {
		t.Fatalf("auditor page: auditor=%v %d events", all.Auditor, len(all.Events))
	}
	if all.Events[0].Action != audit.ActionDownload || all.Events[3].Action != audit.ActionUpload {
		t.Errorf("order: %s ... %s", all.Events[0].Action, all.Events[3].Action)
	}

	// alice owns the legal file, so she sees bob's denied attempt on it,
	// without his IP address, but not bob's own upload.
	alice := e.auditPage(t, "good", "")
	if alice.Auditor || len(alice.Events) != 2 {
		t.Fatalf("alice sees %d events: %+v", len(alice.Events), alice.Events)
	}
	denied := alice.Events[0]
	if denied.Action != audit.ActionDenied || denied.Actor != "bob" || denied.FileID != legal.ID || denied.RemoteIP != "" {
		t.Errorf("denied event as alice sees it: %+v", denied)
	}
	if alice.Events[1].RemoteIP == "" {
		t.Error("alice's own event lost its IP")
	}

	// bob sees what he did: the denial, his upload and his download.
	bob := e.auditPage(t, "bob", "")
	if len(bob.Events) != 3 {
		t.Fatalf("bob sees %d events", len(bob.Events))
	}
	if got := e.auditPage(t, "bob", "?action=access_denied"); len(got.Events) != 1 {
		t.Errorf("bob filtered by action: %d events", len(got.Events))
	}
}

func TestAuditPaging(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	seedActivity(t, e)
	first := e.auditPage(t, "auditor", "?limit=3")
	if len(first.Events) != 3 || first.Next == 0 {
		t.Fatalf("first page: %d events, next %d", len(first.Events), first.Next)
	}
	second := e.auditPage(t, "auditor", "?limit=3&before="+itoa(first.Next))
	if len(second.Events) != 1 || second.Next != 0 || second.Events[0].ID != 1 {
		t.Fatalf("second page: %+v next %d", second.Events, second.Next)
	}
}

func TestAuditRejectsBadFilters(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	for _, q := range []string{"?action=steal", "?since=yesterday", "?limit=0", "?limit=99999", "?before=-1"} {
		if rec := e.do(t, "good", http.MethodGet, "/api/v1/audit"+q, nil, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
	if rec := e.do(t, "good", http.MethodGet, "/api/v1/audit/export?format=xml", nil, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("format=xml: %d", rec.Code)
	}
	if rec := e.do(t, "nope", http.MethodGet, "/api/v1/audit", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
}

func TestAuditExport(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	seedActivity(t, e)

	rec := e.do(t, "auditor", http.MethodGet, "/api/v1/audit/export?format=csv", nil, "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("csv: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	rows, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || rows[0][0] != "id" || rows[1][0] != "1" {
		t.Errorf("csv rows: %v", rows)
	}

	rec = e.do(t, "auditor", http.MethodGet, "/api/v1/audit/export?format=cef&action=access_denied", nil, "")
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "CEF:0|tdf-share|tdf-share|1|access_denied|Access denied by policy|7|") {
		t.Errorf("cef: %q", rec.Body)
	}

	rec = e.do(t, "bob", http.MethodGet, "/api/v1/audit/export", nil, "")
	n := 0
	for sc := bufio.NewScanner(rec.Body); sc.Scan(); n++ {
		var r audit.Record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil || r.Hash == "" {
			t.Fatalf("ndjson line %d: %v %+v", n, err, r)
		}
	}
	if n != 3 {
		t.Errorf("bob exported %d events", n)
	}

	// Each export is audited, with its scope.
	evs := e.audit.Events()
	last := evs[len(evs)-1]
	if last.Action != audit.ActionExport || last.Actor != "bob" || last.Details["scope"] != "own" || last.Details["events"] != "3" {
		t.Errorf("export event: %+v", last)
	}
}

func TestAuditVerify(t *testing.T) {
	t.Parallel()
	e := newFilesEnv(t)
	seedActivity(t, e)
	if rec := e.do(t, "good", http.MethodGet, "/api/v1/audit/verify", nil, ""); rec.Code != http.StatusForbidden {
		t.Errorf("verify as alice: %d", rec.Code)
	}
	rec := e.do(t, "auditor", http.MethodGet, "/api/v1/audit/verify", nil, "")
	var v audit.Verification
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || !v.OK || v.Checked != 4 {
		t.Errorf("verify: %d %s", rec.Code, rec.Body)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
