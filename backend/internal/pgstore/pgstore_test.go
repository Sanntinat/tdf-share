package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

// openTestDB creates a fresh database for one test on the server in
// TEST_DATABASE_URL (a superuser connection), and drops it afterwards.
// Without the variable the tests are skipped; CI always sets it.
func openTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("tdfshare_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	url := replaceDB(base, name)
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	return db, url
}

// replaceDB swaps the database name in a postgres:// URL.
func replaceDB(url, name string) string {
	rest, query, _ := strings.Cut(url, "?")
	i := strings.LastIndex(rest, "/")
	if i < len("postgres://") {
		rest += "/"
		i = len(rest) - 1
	}
	out := rest[:i+1] + name
	if query != "" {
		out += "?" + query
	}
	return out
}

func sampleFile(id string, created time.Time) catalog.File {
	return catalog.File{
		ID: id, Name: "contract.pdf", ContentType: "application/pdf", Size: 1234,
		Owner: catalog.Owner{Subject: "u1", Username: "alice"},
		Level: classify.Confidential, Classified: classify.Internal,
		Departments: []string{"legal"}, Categories: []string{"contract"},
		CreatedAt: created, UpdatedAt: created,
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	db, url := openTestDB(t)
	again, err := Open(context.Background(), url)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	again.Close()
	var n int
	_ = db.pool.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&n)
	if n != 1 {
		t.Errorf("schema_migrations has %d rows", n)
	}
}

func TestCatalog(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	c := db.Catalog()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a, b := sampleFile(storage.NewID(), t0), sampleFile(storage.NewID(), t0.Add(time.Hour))
	b.Departments, b.Categories = nil, nil
	for _, f := range []catalog.File{a, b} {
		if err := c.Put(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	got, err := c.Get(ctx, a.ID)
	if err != nil || got.Level != classify.Confidential || got.Owner.Username != "alice" || !got.CreatedAt.Equal(t0) {
		t.Fatalf("get: %+v %v", got, err)
	}
	a.Level = classify.Restricted
	if err := c.Put(ctx, a); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].Level != classify.Restricted {
		t.Fatalf("list: %+v %v", list, err)
	}
	if list[0].Departments == nil {
		t.Error("empty departments came back nil")
	}
	if err := c.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, a.ID); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("get after delete: %v", err)
	}
	if err := c.Delete(ctx, a.ID); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if _, err := c.Get(ctx, "../etc"); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("invalid id: %v", err)
	}
}

func TestImportDir(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "catalog")
	old, err := catalog.NewDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := sampleFile(storage.NewID(), time.Now().UTC().Truncate(time.Microsecond))
	_ = old.Put(ctx, f)
	_ = old.Close()

	n, err := ImportDir(ctx, db.Catalog(), dir)
	if err != nil || n != 1 {
		t.Fatalf("import: %d %v", n, err)
	}
	if _, err := os.Stat(dir + ".imported"); err != nil {
		t.Error("catalog dir was not renamed")
	}
	if n, err := ImportDir(ctx, db.Catalog(), dir); err != nil || n != 0 {
		t.Errorf("second import: %d %v", n, err)
	}
	if got, err := db.Catalog().Get(ctx, f.ID); err != nil || got.Name != f.Name {
		t.Errorf("imported entry: %+v %v", got, err)
	}
}

func event(i int, actor, sub, fileOwner string) audit.Event {
	return audit.Event{
		Time:   time.Date(2026, 12, 1, 10, 0, i, 987654321, time.UTC),
		Action: audit.ActionDownload, Actor: actor, ActorID: sub,
		FileID: "f1", FileName: "a.txt", FileOwner: fileOwner, Outcome: "ok",
		RemoteIP: "10.0.0.9", Details: map[string]string{"level": "internal"},
	}
}

func TestAuditRecordQueryVerify(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	a := db.Audit()
	_ = a.Record(ctx, event(0, "alice", "u1", "u1"))
	denied := event(1, "bob", "u2", "u1")
	denied.Action, denied.Outcome, denied.Details = audit.ActionDenied, "denied", nil
	_ = a.Record(ctx, denied)
	_ = a.Record(ctx, event(2, "carol", "u3", "u3"))

	all, err := a.Query(ctx, audit.Filter{})
	if err != nil || len(all) != 3 || all[0].ID != 3 || all[2].PrevHash != "" || all[1].PrevHash != all[2].Hash {
		t.Fatalf("query all: %+v %v", all, err)
	}
	if all[1].Details != nil || all[2].Details["level"] != "internal" {
		t.Errorf("details round trip: %v / %v", all[1].Details, all[2].Details)
	}
	tests := []struct {
		name string
		f    audit.Filter
		want []int64
	}{
		{"visible to owner", audit.Filter{VisibleTo: "u1"}, []int64{2, 1}},
		{"visible to bob", audit.Filter{VisibleTo: "u2"}, []int64{2}},
		{"action", audit.Filter{Actions: []audit.Action{audit.ActionDenied}}, []int64{2}},
		{"actor", audit.Filter{Actor: "carol"}, []int64{3}},
		{"since/until", audit.Filter{Since: event(1, "", "", "").Time, Until: event(2, "", "", "").Time}, []int64{2}},
		{"before + limit", audit.Filter{Before: 3, Limit: 1}, []int64{2}},
		{"outcome", audit.Filter{Outcome: "denied", VisibleTo: "u3"}, nil},
	}
	for _, tt := range tests {
		got, err := a.Query(ctx, tt.f)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		var ids []int64
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if fmt.Sprint(ids) != fmt.Sprint(tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, ids, tt.want)
		}
	}
	if v, err := a.Verify(ctx); err != nil || !v.OK || v.Checked != 3 {
		t.Errorf("verify: %+v %v", v, err)
	}
}

func TestAuditIsAppendOnly(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	a := db.Audit()
	for i := range 3 {
		_ = a.Record(ctx, event(i, "alice", "u1", "u1"))
	}
	for _, stmt := range []string{
		"UPDATE audit_events SET outcome = 'denied' WHERE id = 2",
		"DELETE FROM audit_events WHERE id = 2",
		"TRUNCATE audit_events",
	} {
		_, err := db.pool.Exec(ctx, stmt)
		if err == nil || !strings.Contains(err.Error(), "append only") {
			t.Errorf("%s: %v", stmt, err)
		}
	}

	// Someone with enough rights drops the guard and edits a row: the
	// chain catches it.
	_, err := db.pool.Exec(ctx, `ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update_delete;
		UPDATE audit_events SET details = '{"level":"public"}' WHERE id = 2;`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.Verify(ctx)
	if err != nil || v.OK || v.BrokenAt != 2 {
		t.Errorf("verify after edit: %+v %v", v, err)
	}
	_, _ = db.pool.Exec(ctx, `UPDATE audit_events SET details = '{"level":"internal"}' WHERE id = 2;
		DELETE FROM audit_events WHERE id = 2`)
	if v, _ := a.Verify(ctx); v.OK || v.BrokenAt != 3 || !strings.Contains(v.Problem, "missing") {
		t.Errorf("verify after delete: %+v", v)
	}
}

func TestAuditConcurrentWritesKeepTheChain(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	a := db.Audit()
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if err := a.Record(ctx, event(i%60, "alice", "u1", "u1")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	v, err := a.Verify(ctx)
	if err != nil || !v.OK || v.Checked != 40 {
		t.Errorf("verify: %+v %v", v, err)
	}
}

func TestAuditRecordJSONShape(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	_ = db.Audit().Record(ctx, event(0, "alice", "u1", "u1"))
	recs, _ := db.Audit().Query(ctx, audit.Filter{})
	b, _ := json.Marshal(recs[0])
	for _, k := range []string{`"id":1`, `"action":"download"`, `"prev_hash":""`, `"hash":"`, `"time":"2026-12-01T10:00:00.987654Z"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("record JSON %s lacks %s", b, k)
		}
	}
}
