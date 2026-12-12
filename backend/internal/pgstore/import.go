package pgstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
)

// ImportDir copies the JSON catalog older versions kept in dir into
// Postgres, then renames dir to dir.imported so it runs once. Entries that
// already exist are left alone. A missing dir is not an error.
func ImportDir(ctx context.Context, c *Catalog, dir string) (int, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	old, err := catalog.NewDir(dir)
	if err != nil {
		return 0, err
	}
	entries, err := old.List(ctx)
	_ = old.Close()
	if err != nil {
		return 0, err
	}
	imported := 0
	for _, f := range entries {
		ok, err := c.Import(ctx, f)
		if err != nil {
			return imported, err
		}
		if ok {
			imported++
		}
	}
	if err := os.Rename(dir, dir+".imported"); err != nil {
		return imported, fmt.Errorf("mark %s as imported: %w", dir, err)
	}
	return imported, nil
}
