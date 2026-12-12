package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Sanntinat/tdf-share/backend/internal/catalog"
	"github.com/Sanntinat/tdf-share/backend/internal/classify"
	"github.com/Sanntinat/tdf-share/backend/internal/storage"
)

// Catalog implements catalog.Catalog on the files table.
type Catalog struct{ db *DB }

// Catalog returns the file catalog.
func (db *DB) Catalog() *Catalog { return &Catalog{db} }

const fileColumns = `id, name, content_type, size, owner_sub, owner_username, level, classified, departments, categories, created_at, updated_at`

// Put implements catalog.Catalog: it inserts or replaces the entry.
func (c *Catalog) Put(ctx context.Context, f catalog.File) error {
	if !storage.ValidID(f.ID) {
		return storage.ErrInvalidID
	}
	_, err := c.db.pool.Exec(ctx, `INSERT INTO files (`+fileColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name, content_type = EXCLUDED.content_type, size = EXCLUDED.size,
			owner_sub = EXCLUDED.owner_sub, owner_username = EXCLUDED.owner_username,
			level = EXCLUDED.level, classified = EXCLUDED.classified,
			departments = EXCLUDED.departments, categories = EXCLUDED.categories,
			created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at`,
		fileArgs(f)...)
	if err != nil {
		return fmt.Errorf("save catalog entry: %w", err)
	}
	return nil
}

// Import inserts f unless an entry with its ID exists. It reports whether
// the entry was new.
func (c *Catalog) Import(ctx context.Context, f catalog.File) (bool, error) {
	if !storage.ValidID(f.ID) {
		return false, storage.ErrInvalidID
	}
	tag, err := c.db.pool.Exec(ctx, `INSERT INTO files (`+fileColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO NOTHING`, fileArgs(f)...)
	if err != nil {
		return false, fmt.Errorf("import catalog entry %s: %w", f.ID, err)
	}
	return tag.RowsAffected() == 1, nil
}

func fileArgs(f catalog.File) []any {
	return []any{
		f.ID, f.Name, f.ContentType, f.Size, f.Owner.Subject, f.Owner.Username,
		f.Level.String(), f.Classified.String(), nonNil(f.Departments), nonNil(f.Categories),
		f.CreatedAt.UTC(), f.UpdatedAt.UTC(),
	}
}

// Get implements catalog.Catalog.
func (c *Catalog) Get(ctx context.Context, id string) (catalog.File, error) {
	if !storage.ValidID(id) {
		return catalog.File{}, catalog.ErrNotFound
	}
	rows, err := c.db.pool.Query(ctx, `SELECT `+fileColumns+` FROM files WHERE id = $1`, id)
	if err != nil {
		return catalog.File{}, fmt.Errorf("read catalog entry: %w", err)
	}
	f, err := pgx.CollectExactlyOneRow(rows, scanFile)
	if isNoRows(err) {
		return catalog.File{}, catalog.ErrNotFound
	}
	return f, err
}

// List implements catalog.Catalog.
func (c *Catalog) List(ctx context.Context) ([]catalog.File, error) {
	rows, err := c.db.pool.Query(ctx, `SELECT `+fileColumns+` FROM files ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list catalog: %w", err)
	}
	return pgx.CollectRows(rows, scanFile)
}

// Delete implements catalog.Catalog.
func (c *Catalog) Delete(ctx context.Context, id string) error {
	tag, err := c.db.pool.Exec(ctx, `DELETE FROM files WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete catalog entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return catalog.ErrNotFound
	}
	return nil
}

func scanFile(row pgx.CollectableRow) (catalog.File, error) {
	var (
		f                 catalog.File
		level, classified string
		created, updated  time.Time
	)
	err := row.Scan(&f.ID, &f.Name, &f.ContentType, &f.Size, &f.Owner.Subject, &f.Owner.Username,
		&level, &classified, &f.Departments, &f.Categories, &created, &updated)
	if err != nil {
		return f, fmt.Errorf("scan catalog entry: %w", err)
	}
	if f.Level, err = classify.ParseLevel(level); err != nil {
		return f, fmt.Errorf("catalog entry %s: %w", f.ID, err)
	}
	if f.Classified, err = classify.ParseLevel(classified); err != nil {
		return f, fmt.Errorf("catalog entry %s: %w", f.ID, err)
	}
	f.CreatedAt, f.UpdatedAt = created.UTC(), updated.UTC()
	return f, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
