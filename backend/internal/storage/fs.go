package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// FS stores objects as files in a local directory. It is the default for
// self-hosting: mount a volume and you're done.
type FS struct {
	root *os.Root
}

// NewFS opens (and creates if needed) dir as the storage root. Access goes
// through os.Root, so even a bug elsewhere can't read outside the folder.
func NewFS(dir string) (*FS, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open storage dir: %w", err)
	}
	return &FS{root: root}, nil
}

// Close releases the directory handle.
func (s *FS) Close() error { return s.root.Close() }

func (s *FS) name(id string) (string, error) {
	if !ValidID(id) {
		return "", ErrInvalidID
	}
	return id + ".tdf", nil
}

// Put implements Store. The object is written to a temporary file first
// and renamed, so readers never see a half-written file.
func (s *FS) Put(ctx context.Context, id string, r io.Reader) (int64, error) {
	name, err := s.name(id)
	if err != nil {
		return 0, err
	}
	tmp := name + ".part"
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create object: %w", err)
	}
	n, err := io.Copy(f, ctxReader{ctx, r})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = s.root.Remove(tmp)
		return 0, fmt.Errorf("write object: %w", err)
	}
	if err := s.root.Rename(tmp, name); err != nil {
		_ = s.root.Remove(tmp)
		return 0, fmt.Errorf("commit object: %w", err)
	}
	return n, nil
}

// Get implements Store.
func (s *FS) Get(_ context.Context, id string) (io.ReadSeekCloser, error) {
	name, err := s.name(id)
	if err != nil {
		return nil, err
	}
	f, err := s.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open object: %w", err)
	}
	return f, nil
}

// Delete implements Store.
func (s *FS) Delete(_ context.Context, id string) error {
	name, err := s.name(id)
	if err != nil {
		return err
	}
	err = s.root.Remove(name)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

// ctxReader stops a long copy when the request is cancelled.
type ctxReader struct {
	ctx context.Context //nolint:containedctx // scoped to one io.Copy call
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
