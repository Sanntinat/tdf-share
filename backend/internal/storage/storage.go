// Package storage keeps encrypted files. It only ever sees ciphertext: files
// are wrapped in a TDF before they get here, so a leaked bucket or disk
// exposes nothing without the matching OpenTDF key access.
package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
)

// ErrNotFound is returned when an object does not exist.
var ErrNotFound = errors.New("object not found")

// ErrInvalidID is returned for IDs that were not produced by NewID.
var ErrInvalidID = errors.New("invalid object id")

// Store saves and loads encrypted objects by ID.
type Store interface {
	Put(ctx context.Context, id string, r io.Reader) (int64, error)
	// Get returns a reader that must be closed by the caller.
	Get(ctx context.Context, id string) (io.ReadSeekCloser, error)
	Delete(ctx context.Context, id string) error
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewID returns a random 128 bit ID in hex. IDs are never derived from
// user input, which rules out path traversal in every backend.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error since Go 1.24
	return hex.EncodeToString(b[:])
}

// ValidID reports whether id has the shape produced by NewID.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}
