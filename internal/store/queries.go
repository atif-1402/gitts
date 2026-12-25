package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/atif-1402/gitts/internal/model"
)

// upsertItem inserts an item, or refreshes the mutable fields of an existing
// one. Local state (done, snoozed, first_seen_at) is deliberately not in the
// UPDATE list: a re-fetched thread must never undo what the user did locally.
const upsertItem = `
INSERT INTO items (
	key, source, thread_id, kind, repo, number, title, reason, state, actor,
	web_url, api_url, updated_at, unread, attention, done, snoozed_until, first_seen_at
) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(key) DO UPDATE SET
	title       = excluded.title,
	state       = excluded.state,
	reason      = excluded.reason,
	web_url     = excluded.web_url,
	updated_at  = excluded.updated_at,
	unread      = excluded.unread
`

// previousThreadRow finds the row a thread had before this key arrived, so
// its local state can be carried over.
const previousThreadRow = `
SELECT done, snoozed_until FROM items
WHERE thread_id = ? AND source = ? AND key <> ?
ORDER BY updated_at DESC LIMIT 1`

// deleteSuperseded keeps one row per thread: the key changes with every new
// activity, and we only ever want the latest state in `list`.
const deleteSuperseded = `DELETE FROM items WHERE thread_id = ? AND source = ? AND key <> ?`

// UpsertItems stores a fully fetched page. It is all-or-nothing: the poller
// only calls it after a completely successful fetch (section 5).
func (s *Store) UpsertItems(ctx context.Context, items []model.Item) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op once committed

	stmt, err := tx.PrepareContext(ctx, upsertItem)
	if err != nil {
		return fmt.Errorf("prepare upsert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	seen := time.Now()
	for _, it := range items {
		var done int
		var snoozed sql.NullTime
		if it.ThreadID != "" {
			err := tx.QueryRowContext(ctx, previousThreadRow, it.ThreadID, string(it.Source), it.Key).
				Scan(&done, &snoozed)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read previous row for thread %s: %w", it.ThreadID, err)
			}
		}
		if _, err := stmt.ExecContext(ctx,
			it.Key, string(it.Source), it.ThreadID, string(it.Kind), it.Repo, it.Number,
			it.Title, it.Reason, it.State, it.Actor, it.WebURL, it.APIURL, it.UpdatedAt,
			boolToInt(it.Unread), boolToInt(it.Attention), done, nullTime(snoozed), seen,
		); err != nil {
			return fmt.Errorf("upsert item %s: %w", it.Key, err)
		}
		if it.ThreadID != "" {
			if _, err := tx.ExecContext(ctx, deleteSuperseded, it.ThreadID, string(it.Source), it.Key); err != nil {
				return fmt.Errorf("drop superseded row for thread %s: %w", it.ThreadID, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upsert: %w", err)
	}
	return nil
}

// KeySet returns every stored key for a source, which is how the poller
// decides what is genuinely new.
func (s *Store) KeySet(ctx context.Context, source model.Source) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM items WHERE source = ?`, string(source))
	if err != nil {
		return nil, fmt.Errorf("read keys for %s: %w", source, err)
	}
	defer func() { _ = rows.Close() }()

	keys := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan key: %w", err)
		}
		keys[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate keys: %w", err)
	}
	return keys, nil
}

// Filter narrows a query; the zero value means "everything".
type Filter struct {
	UnreadOnly bool
	DoneOnly   bool
	Source     model.Source
	Kinds      []model.Kind
	Repo       string
	Reasons    []string
	Limit      int
}

// where renders the filter as SQL plus its arguments.
func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	// Hide snoozed items until snoozed_until passes.
	conds = append(conds, "(snoozed_until IS NULL OR snoozed_until <= ?)")
	args = append(args, time.Now().UTC())
	if f.UnreadOnly {
		conds = append(conds, "unread = 1")
	}
	if f.Source != "" {
		conds = append(conds, "source = ?")
		args = append(args, string(f.Source))
	}
	if len(f.Kinds) > 0 {
		conds = append(conds, "kind IN ("+placeholders(len(f.Kinds))+")")
		for _, k := range f.Kinds {
			args = append(args, string(k))
		}
	}
	if f.Repo != "" {
		conds = append(conds, "repo = ?")
		args = append(args, f.Repo)
	}
	if len(f.Reasons) > 0 {
		conds = append(conds, "reason IN ("+placeholders(len(f.Reasons))+")")
		for _, r := range f.Reasons {
			args = append(args, r)
		}
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// placeholders renders n comma-separated "?" marks.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// ListItems returns matching items, newest first.
func (s *Store) ListItems(ctx context.Context, f Filter) ([]model.Item, error) {
	where, args := f.where()
	query := `SELECT key, source, thread_id, kind, repo, number, title, reason, state,
	                 actor, web_url, api_url, updated_at, unread, attention, done
	          FROM items` + where + ` ORDER BY updated_at DESC`
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []model.Item
	for rows.Next() {
		var it model.Item
		var source, kind string
		var unread, attention, done int
		if err := rows.Scan(&it.Key, &source, &it.ThreadID, &kind, &it.Repo, &it.Number,
			&it.Title, &it.Reason, &it.State, &it.Actor, &it.WebURL, &it.APIURL,
			&it.UpdatedAt, &unread, &attention, &done); err != nil {
			return nil, fmt.Errorf("scan item: %w", err)
		}
		it.Source = model.Source(source)
		it.Kind = model.Kind(kind)
		it.Unread = unread != 0
		it.Attention = attention != 0
		it.Done = done != 0
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate items: %w", err)
	}
	return items, nil
}

// Count returns how many items match, without loading them. Filter.Limit is
// deliberately ignored: a count answers "how many are there", and `list`
// applies the limit.
func (s *Store) Count(ctx context.Context, f Filter) (int, error) {
	where, args := f.where()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count items: %w", err)
	}
	return n, nil
}

// Baseline is a source's conditional-request state plus whether its quiet
// baseline has been established (section 5: a failed fetch must never mark
// the baseline as initialised).
type Baseline struct {
	Source        model.Source
	InitialisedAt time.Time // zero = never fetched successfully
	ETag          string
	LastModified  string
	PollInterval  time.Duration // GitHub's X-Poll-Interval
}

// Initialised reports whether the quiet baseline exists.
func (b Baseline) Initialised() bool { return !b.InitialisedAt.IsZero() }

// GetItem returns one item by its stable key.
func (s *Store) GetItem(ctx context.Context, key string) (model.Item, error) {
	var (
		it           model.Item
		unread       int
		attention    int
		source, kind string
		threadID     sql.NullString
		number       sql.NullInt64
		reason       sql.NullString
		state        sql.NullString
		actor        sql.NullString
		webURL       sql.NullString
		apiURL       sql.NullString
	)
	var done int
	err := s.db.QueryRowContext(ctx, `SELECT
		key, source, thread_id, kind, repo, number, title, reason, state, actor,
		web_url, api_url, updated_at, unread, attention, done
		FROM items WHERE key = ?`, key).Scan(
		&it.Key, &source, &threadID, &kind, &it.Repo, &number, &it.Title, &reason, &state, &actor,
		&webURL, &apiURL, &it.UpdatedAt, &unread, &attention, &done,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Item{}, fmt.Errorf("get item %s: %w", key, errNotFound)
		}
		return model.Item{}, fmt.Errorf("get item %s: %w", key, err)
	}
	it.Source = model.Source(source)
	it.ThreadID = threadID.String
	it.Kind = model.Kind(kind)
	it.Number = int(number.Int64)
	it.Reason = reason.String
	it.State = state.String
	it.Actor = actor.String
	it.WebURL = webURL.String
	it.APIURL = apiURL.String
	it.Unread = unread != 0
	it.Attention = attention != 0
	it.Done = done != 0
	return it, nil
}

// GetSnapshot returns the saved state snapshot for a key, or ("", false) when
// none exists. Snapshots are JSON-encoded transition state (see transitions).
func (s *Store) GetSnapshot(ctx context.Context, key string) (string, bool, error) {
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT state FROM state_snapshots WHERE key = ?`, key).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get snapshot %s: %w", key, err)
	}
	return state, true, nil
}

// ListSnapshotKeys returns all snapshot keys with the given prefix.
func (s *Store) ListSnapshotKeys(ctx context.Context, prefix string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM state_snapshots WHERE key LIKE ?`, prefix+"%")
	if err != nil {
		return nil, fmt.Errorf("list snapshot keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan snapshot key: %w", err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// SetSnapshot stores a JSON-encoded transition snapshot.
func (s *Store) SetSnapshot(ctx context.Context, key, state string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO state_snapshots (key, state, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at
`, key, state, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("set snapshot %s: %w", key, err)
	}
	return nil
}

// GetBaseline reads a source's baseline; a missing row is a zero baseline,
// not an error.
func (s *Store) GetBaseline(ctx context.Context, source model.Source) (Baseline, error) {
	var initialised sql.NullTime
	var etag, lastModified string
	var pollInterval int64
	err := s.db.QueryRowContext(ctx,
		`SELECT initialised_at, etag, last_modified, poll_interval FROM baselines WHERE source = ?`,
		string(source),
	).Scan(&initialised, &etag, &lastModified, &pollInterval)
	if errors.Is(err, sql.ErrNoRows) {
		return Baseline{Source: source}, nil
	}
	if err != nil {
		return Baseline{}, fmt.Errorf("read baseline for %s: %w", source, err)
	}
	b := Baseline{
		Source:       source,
		ETag:         etag,
		LastModified: lastModified,
		PollInterval: time.Duration(pollInterval) * time.Second,
	}
	if initialised.Valid {
		b.InitialisedAt = initialised.Time
	}
	return b, nil
}

// SetBaseline writes a source's baseline.
func (s *Store) SetBaseline(ctx context.Context, b Baseline) error {
	if b.PollInterval < time.Second {
		b.PollInterval = 60 * time.Second // GitHub's own default
	}
	var initialised any
	if !b.InitialisedAt.IsZero() {
		initialised = b.InitialisedAt
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO baselines(source, initialised_at, etag, last_modified, poll_interval)
		VALUES(?,?,?,?,?)
		ON CONFLICT(source) DO UPDATE SET
			initialised_at = excluded.initialised_at,
			etag           = excluded.etag,
			last_modified  = excluded.last_modified,
			poll_interval  = excluded.poll_interval`,
		string(b.Source), initialised, b.ETag, b.LastModified, int64(b.PollInterval/time.Second),
	); err != nil {
		return fmt.Errorf("write baseline for %s: %w", b.Source, err)
	}
	return nil
}

// Snooze hides an item until the given time.
func (s *Store) Snooze(ctx context.Context, key string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET snoozed_until = ? WHERE key = ?`, until.UTC(), key)
	if err != nil {
		return fmt.Errorf("snooze %s: %w", key, err)
	}
	return nil
}

// ClearSnooze makes a snoozed item visible again. It is used after a
// "Snooze over" notification has been sent so the expiry only fires once.
func (s *Store) ClearSnooze(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET snoozed_until = NULL WHERE key = ?`, key)
	if err != nil {
		return fmt.Errorf("clear snooze %s: %w", key, err)
	}
	return nil
}

// ExpiredSnoozes returns items whose snooze has elapsed. The caller should
// notify the user and then ClearSnooze each one so the expiry fires once.
func (s *Store) ExpiredSnoozes(ctx context.Context, now time.Time) ([]model.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, source, thread_id, kind, repo, number, title, reason, state,
	                 actor, web_url, api_url, updated_at, unread, attention, done
	          FROM items
	          WHERE snoozed_until IS NOT NULL AND snoozed_until <= ?
	          ORDER BY snoozed_until ASC`, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("list expired snoozes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []model.Item
	for rows.Next() {
		var it model.Item
		var source, kind string
		var unread, attention, done int
		if err := rows.Scan(&it.Key, &source, &it.ThreadID, &kind, &it.Repo, &it.Number,
			&it.Title, &it.Reason, &it.State, &it.Actor, &it.WebURL, &it.APIURL,
			&it.UpdatedAt, &unread, &attention, &done); err != nil {
			return nil, fmt.Errorf("scan expired snooze: %w", err)
		}
		it.Source = model.Source(source)
		it.Kind = model.Kind(kind)
		it.Unread = unread != 0
		it.Attention = attention != 0
		it.Done = done != 0
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expired snoozes: %w", err)
	}
	return items, nil
}

// NextSnooze returns the earliest snoozed_until time still in the future
// relative to now. ok is false when nothing is snoozed.
func (s *Store) NextSnooze(ctx context.Context, now time.Time) (time.Time, bool, error) {
	var t sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT snoozed_until FROM items WHERE snoozed_until IS NOT NULL AND snoozed_until > ? ORDER BY snoozed_until ASC LIMIT 1`, now.UTC()).Scan(&t)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, fmt.Errorf("next snooze: %w", err)
	}
	if !t.Valid {
		return time.Time{}, false, nil
	}
	return t.Time, true, nil
}

// SetAttention marks or clears the attention flag for a key.
func (s *Store) SetAttention(ctx context.Context, key string, on bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET attention = ? WHERE key = ?`, boolToInt(on), key)
	if err != nil {
		return fmt.Errorf("set attention %s: %w", key, err)
	}
	return nil
}

// MarkRead flips an item's unread flag (used by `gitts read` and by the
// notification "Mark read" action).
func (s *Store) MarkRead(ctx context.Context, key string, unread bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE items SET unread = ? WHERE key = ?`, boolToInt(unread), key)
	if err != nil {
		return fmt.Errorf("mark read %s: %w", key, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("mark read %s: %w", key, errNotFound)
	}
	return nil
}

// MarkDone flips an item's local done flag. Done is local state only (GitHub
// has no such concept), used by the notification "Done" action and `gitts done`.
func (s *Store) MarkDone(ctx context.Context, key string, done bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE items SET done = ? WHERE key = ?`, boolToInt(done), key)
	if err != nil {
		return fmt.Errorf("mark done %s: %w", key, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("mark done %s: %w", key, errNotFound)
	}
	return nil
}

// boolToInt renders a bool for SQLite's integer columns.
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullTime passes a sql.NullTime through as a nullable value.
func nullTime(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time
}
