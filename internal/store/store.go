// Package store is the SQLite layer shared by the daemon, the CLI and the
// TUI. It owns the schema, its migrations and the queries; everything above
// it speaks in model.Item.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, registers "sqlite" (CGO-free)
)

// Store is an open gitts database.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating if needed) the database at path, puts it in WAL mode
// so the daemon and the TUI can share it, and applies pending migrations.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create store dir %s: %w", filepath.Dir(path), err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	// WAL plus a busy timeout: two processes may touch the file at once and
	// must wait rather than fail (section 12).
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("store %s: %w", p, err)
		}
	}

	s := &Store{db: db, path: path}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// Close flushes and closes the database.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close store %s: %w", s.path, err)
	}
	return nil
}

// DB exposes the underlying handle for tests only.
func (s *Store) DB() *sql.DB { return s.db }

// Size returns the on-disk size of the database (including WAL), for
// `gitts doctor`. It returns 0 when the file cannot be measured.
func (s *Store) Size() int64 {
	var total int64
	for _, p := range []string{s.path, s.path + "-wal", s.path + "-shm"} {
		if st, err := os.Stat(p); err == nil {
			total += st.Size()
		}
	}
	return total
}

// errNotFound wraps sql.ErrNoRows so callers do not have to import
// database/sql just to recognise "no row".
var errNotFound = errors.New("not found")
