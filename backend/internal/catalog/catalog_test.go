package catalog

import (
	"errors"
	"testing"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

func TestDir(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	older := File{ID: storage.NewID(), Name: "a.txt", Level: classify.Internal, CreatedAt: time.Unix(100, 0).UTC()}
	newer := File{ID: storage.NewID(), Name: "b.txt", Level: classify.Restricted, Departments: []string{"legal"}, CreatedAt: time.Unix(200, 0).UTC()}
	for _, f := range []File{older, newer} {
		if err := d.Put(ctx, f); err != nil {
			t.Fatal(err)
		}
	}

	got, err := d.Get(ctx, newer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "b.txt" || got.Level != classify.Restricted || got.Departments[0] != "legal" {
		t.Fatalf("Get = %+v", got)
	}

	list, err := d.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != newer.ID {
		t.Fatalf("List should return newest first, got %+v", list)
	}

	if err := d.Delete(ctx, older.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(ctx, older.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := d.Delete(ctx, older.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete = %v, want ErrNotFound", err)
	}
}

func TestDirRejectsBadIDs(t *testing.T) {
	t.Parallel()
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, id := range []string{"", "../etc/passwd", "ABC", "0123"} {
		if err := d.Put(t.Context(), File{ID: id}); !errors.Is(err, storage.ErrInvalidID) {
			t.Errorf("Put(%q) = %v, want ErrInvalidID", id, err)
		}
		if _, err := d.Get(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
	}
}
