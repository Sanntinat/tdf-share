package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJSONLinesWritesOneObjectPerLine(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	l := NewJSONLines(&buf)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_ = l.Record(context.Background(), Event{Time: time.Unix(0, 0).UTC(), Action: ActionUpload, Actor: "ana", Outcome: "ok"})
		})
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 20 {
		t.Fatalf("got %d lines", len(lines))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got["type"] != "audit" || got["action"] != "upload" || got["actor"] != "ana" {
		t.Errorf("unexpected event %v", got)
	}
}

func TestMemoryReturnsCopy(t *testing.T) {
	t.Parallel()
	var m Memory
	_ = m.Record(context.Background(), Event{Action: ActionClassify})
	ev := m.Events()
	ev[0].Action = ActionDelete
	if m.Events()[0].Action != ActionClassify {
		t.Error("Events exposed internal slice")
	}
}
