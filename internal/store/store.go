// Package store persists announcements, acknowledgements and settings in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Labels an announcement can carry. They control the card colour on the gate page.
const (
	LabelInfo      = "info"
	LabelImportant = "important"
	LabelUrgent    = "urgent"
)

// ValidLabel reports whether l is one of the known labels.
func ValidLabel(l string) bool {
	return l == LabelInfo || l == LabelImportant || l == LabelUrgent
}

// Announcement is one message shown on the gate page.
type Announcement struct {
	ID        int64
	Title     string
	Body      string // Markdown
	Label     string
	Published bool
	// RequireConfirm makes visitors tick a checkbox on this announcement
	// before the gate lets them through.
	RequireConfirm bool
	StartsAt       *time.Time
	EndsAt         *time.Time
	// Revision increases when an edit requires visitors to acknowledge again.
	// An acknowledgement counts only if its revision is >= this value.
	Revision  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Status values for the admin list.
const (
	StatusDraft     = "draft"
	StatusScheduled = "scheduled"
	StatusLive      = "live"
	StatusExpired   = "expired"
)

// Status returns the announcement's state at time now.
func (a *Announcement) Status(now time.Time) string {
	switch {
	case !a.Published:
		return StatusDraft
	case a.StartsAt != nil && now.Before(*a.StartsAt):
		return StatusScheduled
	case a.EndsAt != nil && !now.Before(*a.EndsAt):
		return StatusExpired
	default:
		return StatusLive
	}
}

// ErrNotFound is returned when an announcement does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS announcements (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	title      TEXT    NOT NULL,
	body       TEXT    NOT NULL,
	label      TEXT    NOT NULL DEFAULT 'info',
	published  INTEGER NOT NULL DEFAULT 0,
	starts_at  INTEGER,
	ends_at    INTEGER,
	revision   INTEGER NOT NULL DEFAULT 1,
	require_confirm INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS acks (
	visitor_id      TEXT    NOT NULL,
	announcement_id INTEGER NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
	revision        INTEGER NOT NULL,
	acked_at        INTEGER NOT NULL,
	PRIMARY KEY (visitor_id, announcement_id)
);
CREATE INDEX IF NOT EXISTS acks_by_announcement ON acks(announcement_id);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Open opens (and creates if needed) the database at path.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer; a single connection avoids SQLITE_BUSY under load.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return &Store{db: db}, nil
}

// migrate upgrades databases created by older versions in place.
func migrate(db *sql.DB) error {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('announcements') WHERE name = 'require_confirm'`).Scan(&n)
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE announcements ADD COLUMN require_confirm INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func toUnix(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Unix()
}

func fromUnix(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0)
	return &t
}

const annColumns = `id, title, body, label, published, require_confirm, starts_at, ends_at, revision, created_at, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanAnnouncement(row scanner) (*Announcement, error) {
	var a Announcement
	var starts, ends sql.NullInt64
	var created, updated int64
	if err := row.Scan(&a.ID, &a.Title, &a.Body, &a.Label, &a.Published, &a.RequireConfirm, &starts, &ends, &a.Revision, &created, &updated); err != nil {
		return nil, err
	}
	a.StartsAt = fromUnix(starts)
	a.EndsAt = fromUnix(ends)
	a.CreatedAt = time.Unix(created, 0)
	a.UpdatedAt = time.Unix(updated, 0)
	return &a, nil
}

func (s *Store) queryAnnouncements(ctx context.Context, q string, args ...any) ([]*Announcement, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Announcement
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// newestFirst orders by when the announcement went (or goes) live.
const newestFirst = ` ORDER BY COALESCE(starts_at, created_at) DESC, id DESC`

// liveClause matches announcements visible at time ?1.
const liveClause = `published = 1 AND (starts_at IS NULL OR starts_at <= ?1) AND (ends_at IS NULL OR ends_at > ?1)`

// ListAnnouncements returns every announcement, newest first.
func (s *Store) ListAnnouncements(ctx context.Context) ([]*Announcement, error) {
	return s.queryAnnouncements(ctx, `SELECT `+annColumns+` FROM announcements`+newestFirst)
}

// LiveAnnouncements returns announcements visible at now, newest first.
func (s *Store) LiveAnnouncements(ctx context.Context, now time.Time) ([]*Announcement, error) {
	return s.queryAnnouncements(ctx, `SELECT `+annColumns+` FROM announcements WHERE `+liveClause+newestFirst, now.Unix())
}

// PendingAnnouncements returns live announcements the visitor has not
// acknowledged at their current revision, newest first. An empty visitorID
// returns every live announcement.
func (s *Store) PendingAnnouncements(ctx context.Context, visitorID string, now time.Time) ([]*Announcement, error) {
	return s.queryAnnouncements(ctx, `SELECT `+annColumns+` FROM announcements a WHERE `+liveClause+`
		AND NOT EXISTS (
			SELECT 1 FROM acks k
			WHERE k.announcement_id = a.id AND k.visitor_id = ?2 AND k.revision >= a.revision
		)`+newestFirst, now.Unix(), visitorID)
}

// GetAnnouncement returns one announcement or ErrNotFound.
func (s *Store) GetAnnouncement(ctx context.Context, id int64) (*Announcement, error) {
	a, err := scanAnnouncement(s.db.QueryRowContext(ctx, `SELECT `+annColumns+` FROM announcements WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// CreateAnnouncement inserts a and sets its ID, Revision and timestamps.
func (s *Store) CreateAnnouncement(ctx context.Context, a *Announcement, now time.Time) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO announcements (title, body, label, published, require_confirm, starts_at, ends_at, revision, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		a.Title, a.Body, a.Label, a.Published, a.RequireConfirm, toUnix(a.StartsAt), toUnix(a.EndsAt), now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	a.ID, err = res.LastInsertId()
	a.Revision = 1
	a.CreatedAt = time.Unix(now.Unix(), 0)
	a.UpdatedAt = a.CreatedAt
	return err
}

// UpdateAnnouncement saves a's editable fields. When reack is true the
// revision is bumped so every visitor has to acknowledge it again.
func (s *Store) UpdateAnnouncement(ctx context.Context, a *Announcement, reack bool, now time.Time) error {
	bump := 0
	if reack {
		bump = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE announcements
		SET title = ?, body = ?, label = ?, published = ?, require_confirm = ?, starts_at = ?, ends_at = ?, revision = revision + ?, updated_at = ?
		WHERE id = ?`,
		a.Title, a.Body, a.Label, a.Published, a.RequireConfirm, toUnix(a.StartsAt), toUnix(a.EndsAt), bump, now.Unix(), a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.db.QueryRowContext(ctx, `SELECT revision FROM announcements WHERE id = ?`, a.ID).Scan(&a.Revision)
}

// DeleteAnnouncement removes an announcement and its acknowledgements.
func (s *Store) DeleteAnnouncement(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM announcements WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Ack is one acknowledgement: the visitor saw this announcement at this revision.
type Ack struct {
	AnnouncementID int64
	Revision       int64
}

// Acknowledge records that visitorID acknowledged each announcement at the
// given revision. Unknown announcement IDs are ignored.
func (s *Store) Acknowledge(ctx context.Context, visitorID string, acks []Ack, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, k := range acks {
		// Only live announcements can be acknowledged, so requests naming
		// drafts or made-up IDs add no rows.
		_, err := tx.ExecContext(ctx, `INSERT INTO acks (visitor_id, announcement_id, revision, acked_at)
			SELECT ?2, id, MIN(?3, revision), ?1 FROM announcements WHERE id = ?4 AND `+liveClause+`
			ON CONFLICT (visitor_id, announcement_id) DO UPDATE
			SET revision = MAX(acks.revision, excluded.revision), acked_at = excluded.acked_at`,
			now.Unix(), visitorID, k.Revision, k.AnnouncementID)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AckCounts returns, per announcement ID, how many visitors have
// acknowledged its current revision.
func (s *Store) AckCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, COUNT(k.visitor_id) FROM announcements a
		LEFT JOIN acks k ON k.announcement_id = a.id AND k.revision >= a.revision
		GROUP BY a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ResetAcks deletes every acknowledgement.
func (s *Store) ResetAcks(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM acks`)
	return err
}

// Setting returns the value for key, or def if unset.
func (s *Store) Setting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return v, err
}

// SetSetting stores value under key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
