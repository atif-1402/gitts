package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/atif-1402/gitts/internal/model"
)

func TestMigrationV1ToV2PreservesDataAndDefaultsAttention(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gitts.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}

	// v1 schema fixture (before attention column existed).
	v1 := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO meta(key,value) VALUES('schema_version','1');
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
);`
	if _, err := db.Exec(v1); err != nil {
		t.Fatalf("create v1 fixture: %v", err)
	}

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	_, err = db.Exec(`INSERT INTO items (key,source,thread_id,kind,repo,number,title,reason,state,actor,web_url,api_url,updated_at,unread,done,first_seen_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"inbox:thread1@2026-01-02T03:04:05Z", "inbox", "thread1", "issue", "o/r", 7, "Bug", "mention", "open", "alice", "https://github.com/o/r/issues/7", "https://api.github.com/repos/o/r/issues/7", now, 1, 0, now)
	if err != nil {
		t.Fatalf("insert item: %v", err)
	}
	_, err = db.Exec(`INSERT INTO baselines(source,initialised_at,etag,last_modified,poll_interval) VALUES (?,?,?,?,?)`,
		"inbox", now, `"etag1"`, "Mon, 02 Jan 2026 03:04:05 GMT", 60)
	if err != nil {
		t.Fatalf("insert baseline: %v", err)
	}
	_, err = db.Exec(`INSERT INTO state_snapshots(key,state,updated_at) VALUES (?,?,?)`,
		"my_pr:o/r#12", `{"state":"open","ci":"pending"}`, now)
	if err != nil {
		t.Fatalf("insert snapshot: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	// Open with current code (should migrate v1 -> v2).
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer func() { _ = s.Close() }()

	ctx := context.Background()
	items, err := s.ListItems(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	it := items[0]
	if it.Key != "inbox:thread1@2026-01-02T03:04:05Z" || it.Repo != "o/r" || it.Number != 7 || it.Title != "Bug" || it.Reason != "mention" || it.Actor != "alice" {
		t.Fatalf("item lost/changed: %+v", it)
	}
	if !it.Unread {
		t.Fatalf("unread should be preserved: %+v", it)
	}
	if it.Attention {
		t.Fatalf("attention should default false for migrated v1 rows: %+v", it)
	}

	b, err := s.GetBaseline(ctx, model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if b.ETag != `"etag1"` || b.LastModified == "" || b.PollInterval != 60*time.Second {
		t.Fatalf("baseline lost/changed: %+v", b)
	}

	snap, ok, err := s.GetSnapshot(ctx, "my_pr:o/r#12")
	if err != nil || !ok || snap == "" {
		t.Fatalf("snapshot lost: ok=%v err=%v snap=%q", ok, err, snap)
	}
}
