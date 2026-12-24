package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// schemaVersion is the version this build expects. Bump it and append a
// migration to change the schema; Open applies anything missing.
const schemaVersion = 2

// migration is one versioned, forward-only schema change.
type migration struct {
	name string
	sql  string
}

// migrations must stay append-only: the Nth entry is applied to reach
// schemaVersion N.
var migrations = []migration{
	{
		name: "initial",
		sql: `
CREATE TABLE items (
	key          TEXT PRIMARY KEY,
	source       TEXT NOT NULL,
	thread_id    TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL,
	repo         TEXT NOT NULL DEFAULT '',
	number       INTEGER NOT NULL DEFAULT 0,
	title        TEXT NOT NULL DEFAULT '',
	reason       TEXT NOT NULL DEFAULT '',
	state        TEXT NOT NULL DEFAULT '',
	actor        TEXT NOT NULL DEFAULT '',
	web_url      TEXT NOT NULL DEFAULT '',
	api_url      TEXT NOT NULL DEFAULT '',
	updated_at   TIMESTAMP NOT NULL,
	unread       INTEGER NOT NULL DEFAULT 1,
	done         INTEGER NOT NULL DEFAULT 0,
	snoozed_until TIMESTAMP,
	first_seen_at TIMESTAMP NOT NULL,
	last_notified_at TIMESTAMP
);
CREATE INDEX idx_items_thread ON items(thread_id);
CREATE INDEX idx_items_updated ON items(updated_at DESC);
CREATE INDEX idx_items_source ON items(source);
CREATE INDEX idx_items_unread ON items(unread);

CREATE TABLE baselines (
	source         TEXT PRIMARY KEY,
	initialised_at TIMESTAMP,
	etag           TEXT NOT NULL DEFAULT '',
	last_modified  TEXT NOT NULL DEFAULT '',
	poll_interval  INTEGER NOT NULL DEFAULT 60
);

CREATE TABLE state_snapshots (
	key        TEXT PRIMARY KEY,
	state      TEXT NOT NULL,
	updated_at TIMESTAMP NOT NULL
);

CREATE TABLE comments_cache (
	url        TEXT PRIMARY KEY,
	body       TEXT NOT NULL,
	fetched_at TIMESTAMP NOT NULL
);
`,
	},
	{
		name: "attention_flag",
		sql: `
ALTER TABLE items ADD COLUMN attention INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_items_attention ON items(attention);
`,
	},
}

// metaTable exists before any migration so the schema version can be read.
const metaTable = `CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
)`

// migrate applies every migration newer than the recorded schema version.
// Each migration runs in its own transaction together with the version bump,
// so a failure leaves the previous version intact.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, metaTable); err != nil {
		return fmt.Errorf("create meta table: %w", err)
	}

	version, err := s.schemaVersion(ctx)
	if err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("store schema is v%d but this build only knows v%d: upgrade gitts",
			version, schemaVersion)
	}

	for i := version; i < len(migrations); i++ {
		m := migrations[i]
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d (%s): %w", i+1, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d (%s): %w", i+1, m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO meta(key, value) VALUES('schema_version', ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			strconv.Itoa(i+1)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d (%s): record version: %w", i+1, m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d (%s): commit: %w", i+1, m.name, err)
		}
	}
	return nil
}

// schemaVersion reads the recorded version, 0 for a fresh database.
func (s *Store) schemaVersion(ctx context.Context) (int, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("schema version %q is not a number: %w", raw, err)
	}
	return v, nil
}

// SchemaVersion reports the recorded schema version (for `gitts doctor`).
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	return s.schemaVersion(ctx)
}
