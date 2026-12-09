// Package audit records who did what to which file. Events are append only
// and never include file contents or the sensitive values the classifier
// found, only metadata.
package audit

import (
	"context"
	"encoding/json"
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
)

// Event is one audit record. The JSON shape is stable so it can be shipped
// to a SIEM as is.
type Event struct {
	Time     time.Time         `json:"time"`
	Action   Action            `json:"action"`
	Actor    string            `json:"actor"`
	FileID   string            `json:"file_id,omitempty"`
	FileName string            `json:"file_name,omitempty"`
	Outcome  string            `json:"outcome"`
	RemoteIP string            `json:"remote_ip,omitempty"`
	Details  map[string]string `json:"details,omitempty"`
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

// Memory keeps events in memory. Useful for tests and as a reference
// implementation for new backends.
type Memory struct {
	mu     sync.Mutex
	events []Event
}

// Record implements Logger.
func (m *Memory) Record(_ context.Context, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, e)
	return nil
}

// Events returns a copy of the recorded events.
func (m *Memory) Events() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events)
}
