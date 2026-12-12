package audit

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func sampleEvents() []Event {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC)
	return []Event{
		{Time: t0, Action: ActionUpload, Actor: "alice", ActorID: "u1", FileID: "f1", FileOwner: "u1", FileName: "a.txt", Outcome: "ok", Details: map[string]string{"level": "confidential", "departments": "legal"}},
		{Time: t0.Add(time.Minute), Action: ActionDenied, Actor: "bob", ActorID: "u2", FileID: "f1", FileOwner: "u1", FileName: "a.txt", Outcome: "denied", RemoteIP: "10.0.0.2"},
		{Time: t0.Add(2 * time.Minute), Action: ActionDownload, Actor: "alice", ActorID: "u1", FileID: "f1", FileOwner: "u1", FileName: "a.txt", Outcome: "ok"},
	}
}

func filled(t *testing.T) *Memory {
	t.Helper()
	m := &Memory{}
	for _, e := range sampleEvents() {
		if err := m.Record(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func TestChainDetectsTampering(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		tamper  func([]Record) []Record
		wantBad int64
	}{
		{"intact", func(r []Record) []Record { return r }, 0},
		{"edited outcome", func(r []Record) []Record { r[1].Outcome = "ok"; return r }, 2},
		{"edited details", func(r []Record) []Record { r[0].Details["level"] = "public"; return r }, 1},
		{"deleted middle row", func(r []Record) []Record { return slices.Delete(r, 1, 2) }, 3},
		{"rehashed edit", func(r []Record) []Record {
			// Recomputing the edited row's hash still breaks the next link.
			r[1].Actor = "mallory"
			r[1].Hash = Chain(r[1].PrevHash, r[1].Event)
			return r
		}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := filled(t)
			recs := tt.tamper(m.records)
			v := VerifyChain(slices.Values(recs))
			if v.OK != (tt.wantBad == 0) || v.BrokenAt != tt.wantBad {
				t.Errorf("got %+v, want broken at %d", v, tt.wantBad)
			}
		})
	}
}

func TestChainIsStableAcrossPrecision(t *testing.T) {
	t.Parallel()
	e := sampleEvents()[0]
	// Postgres keeps microseconds and may return another time zone.
	stored := e
	stored.Time = e.Time.Truncate(time.Microsecond).In(time.FixedZone("ART", -3*3600))
	if Chain("", e) != Chain("", stored) {
		t.Error("hash changed after a round trip through the database")
	}
	empty := e
	empty.Details = map[string]string{}
	none := e
	none.Details = nil
	if Chain("", empty) != Chain("", none) {
		t.Error("empty and nil details hash differently")
	}
}

func TestMemoryQuery(t *testing.T) {
	t.Parallel()
	m := filled(t)
	ctx := context.Background()
	got, _ := m.Query(ctx, Filter{VisibleTo: "u2"})
	if len(got) != 1 || got[0].Actor != "bob" {
		t.Errorf("visible to bob: %+v", got)
	}
	got, _ = m.Query(ctx, Filter{Since: sampleEvents()[1].Time, Limit: 1})
	if len(got) != 1 || got[0].ID != 3 {
		t.Errorf("since + limit: %+v", got)
	}
	got, _ = m.Query(ctx, Filter{Actions: []Action{ActionUpload, ActionDownload}, Before: 3})
	if len(got) != 1 || got[0].ID != 1 {
		t.Errorf("actions + before: %+v", got)
	}
}

func TestEncoders(t *testing.T) {
	t.Parallel()
	m := filled(t)
	recs, _ := m.Query(context.Background(), Filter{})
	evil := recs[0]
	evil.FileName = "=HYPERLINK(\"http://x\")|a=b\nnext"

	var buf bytes.Buffer
	enc, _ := NewEncoder(FormatCSV, &buf)
	_ = enc.Encode(evil)
	_ = enc.Close()
	if !strings.Contains(buf.String(), `'=HYPERLINK`) {
		t.Errorf("csv did not neutralize a formula: %s", buf.String())
	}

	buf.Reset()
	enc, _ = NewEncoder(FormatCEF, &buf)
	_ = enc.Encode(evil)
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, `fname=\=HYPERLINK("http://x")|a\=b\nnext`) {
		t.Errorf("cef escaping: %q", line)
	}
	if !strings.Contains(line, "|download|File decrypted|3|") {
		t.Errorf("cef header: %q", line)
	}
}
