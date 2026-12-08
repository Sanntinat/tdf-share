package storage

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFSRoundTrip(t *testing.T) {
	t.Parallel()
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()

	id := NewID()
	n, err := s.Put(ctx, id, strings.NewReader("ciphertext"))
	if err != nil || n != int64(len("ciphertext")) {
		t.Fatalf("put: n=%d err=%v", n, err)
	}
	rc, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "ciphertext" {
		t.Errorf("got %q", got)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestFSRejectsBadIDs(t *testing.T) {
	t.Parallel()
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, id := range []string{"../etc/passwd", "", "ABCDEF", strings.Repeat("a", 31), strings.Repeat("a", 32) + "/x"} {
		if _, err := s.Get(context.Background(), id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Get(%q) = %v, want ErrInvalidID", id, err)
		}
		if _, err := s.Put(context.Background(), id, strings.NewReader("x")); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Put(%q) = %v, want ErrInvalidID", id, err)
		}
	}
}

func TestFSPutHonorsCancellation(t *testing.T) {
	t.Parallel()
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	id := NewID()
	if _, err := s.Put(ctx, id, strings.NewReader("x")); err == nil {
		t.Fatal("expected error")
	}
	if _, err := s.Get(context.Background(), id); !errors.Is(err, ErrNotFound) {
		t.Errorf("partial object left behind: %v", err)
	}
}

func TestNewIDIsValidAndUnique(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 100 {
		id := NewID()
		if !ValidID(id) || seen[id] {
			t.Fatalf("bad id %q", id)
		}
		seen[id] = true
	}
}
