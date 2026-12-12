// Package audit records who did what to which file. Events are append only
// and never include file contents or the sensitive values the classifier
// found, only metadata.
//
// Stored events form a hash chain: each one carries the SHA-256 of the
// previous hash and its own content, so editing or deleting a row in the
// database breaks every hash after it and Verify reports where.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// Action is what happened.
type Action string

// Actions recorded by the service.
const (
	ActionClassify Action = "classify"
	ActionUpload   Action = "upload"
	ActionDownload Action = "download"
	ActionDenied   Action = "access_denied"
	ActionDelete   Action = "delete"
	ActionPolicy   Action = "policy_change"
	ActionExport   Action = "audit_export"
)

// Event is one audit record. The JSON shape is stable so it can be shipped
// to a SIEM as is.
type Event struct {
	Time   time.Time `json:"time"`
	Action Action    `json:"action"`
	Actor  string    `json:"actor"`
	// ActorID is the subject (sub claim) of the actor. Names can change,
	// the subject can't, so filters and permissions use this one.
	ActorID string `json:"actor_id,omitempty"`
	FileID  string `json:"file_id,omitempty"`
	// FileOwner is the subject of the file's owner when the event happened.
	// It lets owners see what others did with their files, even after a
	// file is deleted.
	FileOwner string            `json:"file_owner,omitempty"`
	FileName  string            `json:"file_name,omitempty"`
	Outcome   string            `json:"outcome"`
	RemoteIP  string            `json:"remote_ip,omitempty"`
	Details   map[string]string `json:"details,omitempty"`
}

// Logger stores audit events.
type Logger interface {
	Record(ctx context.Context, e Event) error
}

// JSONLines writes one JSON object per line, for example to stdout so the
// container runtime collects it.
type JSONLines struct {
	mu sync.Mutex
	w  io.Writer
}

// NewJSONLines returns a logger that writes to w.
func NewJSONLines(w io.Writer) *JSONLines { return &JSONLines{w: w} }

// Record implements Logger.
func (j *JSONLines) Record(_ context.Context, e Event) error {
	line, err := json.Marshal(struct {
		Type string `json:"type"`
		Event
	}{"audit", e})
	if err != nil {
		return fmt.Errorf("encode audit event: %w", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	_, err = j.w.Write(append(line, '\n'))
	return err
}

// Memory keeps events in memory, chained like the Postgres store. Useful
// for tests, for running without a database, and as a reference
// implementation for new backends.
type Memory struct {
	mu      sync.Mutex
	records []Record
}

// Record implements Logger.
func (m *Memory) Record(_ context.Context, e Event) error {
	e = Normalize(e)
	m.mu.Lock()
	defer m.mu.Unlock()
	var prev string
	if n := len(m.records); n > 0 {
		prev = m.records[n-1].Hash
	}
	m.records = append(m.records, Record{
		ID:       int64(len(m.records) + 1),
		Event:    e,
		PrevHash: prev,
		Hash:     Chain(prev, e),
	})
	return nil
}

// Events returns a copy of the recorded events, oldest first.
func (m *Memory) Events() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Event, len(m.records))
	for i, r := range m.records {
		out[i] = r.Event
	}
	return out
}

// Query implements Store.
func (m *Memory) Query(_ context.Context, f Filter) ([]Record, error) {
	f = f.withDefaults()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Record
	for _, r := range slices.Backward(m.records) {
		if len(out) == f.Limit {
			break
		}
		if f.Matches(r) {
			out = append(out, r)
		}
	}
	return out, nil
}

// Verify implements Store.
func (m *Memory) Verify(_ context.Context) (Verification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return VerifyChain(slices.Values(m.records)), nil
}

// Record is a stored event with its position in the chain.
type Record struct {
	ID int64 `json:"id"`
	Event
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
}

// Store is a Logger that can also be read back.
type Store interface {
	Logger
	// Query returns matching records, newest first.
	Query(ctx context.Context, f Filter) ([]Record, error)
	// Verify walks the whole chain and reports the first broken link.
	Verify(ctx context.Context) (Verification, error)
}

// Limits for Filter.Limit.
const (
	DefaultLimit = 100
	MaxLimit     = 10000
)

// Filter selects records. Zero values match everything.
type Filter struct {
	Actions []Action
	// Actor matches the actor name exactly.
	Actor   string
	FileID  string
	Outcome string
	// Since is inclusive, Until is exclusive.
	Since, Until time.Time
	// Before returns only records with a smaller ID: pass the last ID of a
	// page to get the next one.
	Before int64
	Limit  int
	// VisibleTo, when set, keeps only events the subject did or that
	// happened to files they own. Empty means no restriction (auditors).
	VisibleTo string
}

func (f Filter) withDefaults() Filter {
	if f.Limit <= 0 {
		f.Limit = DefaultLimit
	}
	f.Limit = min(f.Limit, MaxLimit)
	return f
}

// Matches reports whether r passes the filter. Stores that can't push the
// filter down to their storage use it as is.
func (f Filter) Matches(r Record) bool {
	switch {
	case len(f.Actions) > 0 && !slices.Contains(f.Actions, r.Action),
		f.Actor != "" && r.Actor != f.Actor,
		f.FileID != "" && r.FileID != f.FileID,
		f.Outcome != "" && r.Outcome != f.Outcome,
		!f.Since.IsZero() && r.Time.Before(f.Since),
		!f.Until.IsZero() && !r.Time.Before(f.Until),
		f.Before > 0 && r.ID >= f.Before,
		f.VisibleTo != "" && r.ActorID != f.VisibleTo && r.FileOwner != f.VisibleTo:
		return false
	}
	return true
}

// Valid reports whether a is one of the known actions.
func (a Action) Valid() bool {
	return slices.Contains(Actions, a)
}

// Actions lists every action, for validation and for the UI.
var Actions = []Action{ActionClassify, ActionUpload, ActionDownload, ActionDenied, ActionDelete, ActionPolicy, ActionExport}

// Normalize puts an event in the form it is hashed and stored in: UTC with
// microsecond precision (what Postgres keeps) and no empty details map.
func Normalize(e Event) Event {
	e.Time = e.Time.UTC().Truncate(time.Microsecond)
	if len(e.Details) == 0 {
		e.Details = nil
	}
	return e
}

// Chain returns the hash that links e to the record before it. The input
// is the previous hash followed by the event's canonical JSON: fields in
// struct order, map keys sorted, times in RFC 3339 with nanoseconds.
func Chain(prev string, e Event) string {
	body, err := json.Marshal(Normalize(e))
	if err != nil {
		// Event only holds strings, a time and a string map.
		panic(fmt.Sprintf("audit: encode event: %v", err))
	}
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte{'\n'})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// Verification is the result of checking the chain.
type Verification struct {
	OK      bool  `json:"ok"`
	Checked int64 `json:"checked"`
	// BrokenAt is the ID of the first record whose hash doesn't match.
	BrokenAt int64  `json:"broken_at,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

// ErrChainBroken is returned by tools that treat a broken chain as an error.
var ErrChainBroken = errors.New("audit chain is broken")

// VerifyChain checks records given oldest first.
func VerifyChain(records func(yield func(Record) bool)) Verification {
	var v Verification
	var prev string
	var lastID int64
	for r := range records {
		v.Checked++
		switch {
		case lastID != 0 && r.ID != lastID+1:
			v.BrokenAt, v.Problem = r.ID, fmt.Sprintf("record %d is missing", lastID+1)
		case r.PrevHash != prev:
			v.BrokenAt, v.Problem = r.ID, "previous hash doesn't match the record before it"
		case r.Hash != Chain(prev, r.Event):
			v.BrokenAt, v.Problem = r.ID, "content doesn't match its hash"
		}
		if v.BrokenAt != 0 {
			return v
		}
		prev, lastID = r.Hash, r.ID
	}
	v.OK = true
	return v
}

// Tee sends every event to a Store and to extra loggers (for example JSON
// lines on stdout for the container runtime). The store's error wins.
type Tee struct {
	Store
	Also []Logger
}

// Record implements Logger.
func (t Tee) Record(ctx context.Context, e Event) error {
	err := t.Store.Record(ctx, e)
	for _, l := range t.Also {
		err = errors.Join(err, l.Record(ctx, e))
	}
	return err
}
