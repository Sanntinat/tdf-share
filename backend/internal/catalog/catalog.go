// Package catalog keeps what tdf-share knows about each file besides its
// encrypted bytes: name, owner, classification and who it is shared with.
//
// The policy itself lives inside each TDF and is enforced by OpenTDF; the
// catalog only exists to list files and to show their policy without
// opening them. Losing it loses the listing, not access control.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

// ErrNotFound is returned for an unknown file ID.
var ErrNotFound = errors.New("file not found")

// Owner is the person who uploaded a file.
type Owner struct {
	Subject  string `json:"sub"`
	Username string `json:"username"`
}

// File is one catalog entry.
type File struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	// Size is the plaintext size in bytes.
	Size  int64 `json:"size"`
	Owner Owner `json:"owner"`
	// Level is the classification in the file's policy. It can be higher
	// than Classified, never lower.
	Level classify.Level `json:"level"`
	// Classified is what the classifier found when the file was uploaded.
	Classified classify.Level `json:"classified"`
	// Departments the file is shared with. Empty means everyone with enough
	// clearance.
	Departments []string  `json:"departments"`
	Categories  []string  `json:"categories"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Catalog stores file entries.
type Catalog interface {
	Put(ctx context.Context, f File) error
	Get(ctx context.Context, id string) (File, error)
	// List returns every entry, newest first.
	List(ctx context.Context) ([]File, error)
	Delete(ctx context.Context, id string) error
}

// Dir keeps one JSON document per file in a directory. It is enough for a
// team; the audit stage moves the catalog to Postgres.
type Dir struct {
	root *os.Root
}

// NewDir opens (and creates if needed) dir.
func NewDir(dir string) (*Dir, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create catalog dir: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open catalog dir: %w", err)
	}
	return &Dir{root: root}, nil
}

// Close releases the directory handle.
func (d *Dir) Close() error { return d.root.Close() }

// Put implements Catalog. Writes are atomic.
func (d *Dir) Put(_ context.Context, f File) error {
	if !storage.ValidID(f.ID) {
		return storage.ErrInvalidID
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("encode entry: %w", err)
	}
	tmp := f.ID + ".json.part"
	if err := d.root.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write entry: %w", err)
	}
	if err := d.root.Rename(tmp, f.ID+".json"); err != nil {
		_ = d.root.Remove(tmp)
		return fmt.Errorf("commit entry: %w", err)
	}
	return nil
}

// Get implements Catalog.
func (d *Dir) Get(_ context.Context, id string) (File, error) {
	if !storage.ValidID(id) {
		return File{}, ErrNotFound
	}
	data, err := d.root.ReadFile(id + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("read entry: %w", err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("decode entry %s: %w", id, err)
	}
	return f, nil
}

// List implements Catalog.
func (d *Dir) List(ctx context.Context) ([]File, error) {
	entries, err := fs.ReadDir(d.root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("list catalog: %w", err)
	}
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !storage.ValidID(id) {
			continue
		}
		f, err := d.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b File) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

// Delete implements Catalog.
func (d *Dir) Delete(_ context.Context, id string) error {
	if !storage.ValidID(id) {
		return ErrNotFound
	}
	err := d.root.Remove(id + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}
