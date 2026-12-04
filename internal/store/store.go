// Package store wraps the SQLite database used for settings and the request log.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// Store is the SQLite-backed persistence layer.
type Store struct {
	db *sql.DB
}

// migrations run in order; the index+1 is stored in PRAGMA user_version.
var migrations = []string{
	`CREATE TABLE settings (
		section TEXT PRIMARY KEY,
		json    TEXT NOT NULL
	);
	CREATE TABLE requests (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		ts     INTEGER NOT NULL,
		source TEXT NOT NULL,
		method TEXT NOT NULL,
		path   TEXT NOT NULL,
		query  TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		ms     INTEGER NOT NULL DEFAULT 0,
		note   TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX requests_path ON requests(method, path);`,
	`CREATE TABLE manual_jobs (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		batch        TEXT NOT NULL,
		src_path     TEXT NOT NULL,
		rel_dir      TEXT NOT NULL DEFAULT '',
		profile_name TEXT NOT NULL,
		profile_json TEXT NOT NULL,
		mode         TEXT NOT NULL,
		out_dir      TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL,
		note         TEXT NOT NULL DEFAULT '',
		plan         TEXT NOT NULL DEFAULT '',
		out_path     TEXT NOT NULL DEFAULT '',
		src_size     INTEGER NOT NULL DEFAULT 0,
		out_size     INTEGER NOT NULL DEFAULT 0,
		created      INTEGER NOT NULL,
		started      INTEGER NOT NULL DEFAULT 0,
		finished     INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX manual_jobs_status ON manual_jobs(status);`,
	`CREATE TABLE job_events (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		job_key TEXT NOT NULL,
		ts      INTEGER NOT NULL,
		level   TEXT NOT NULL,
		stage   TEXT NOT NULL,
		message TEXT NOT NULL
	);
	CREATE INDEX job_events_key ON job_events(job_key, id);`,
	`CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		created    INTEGER NOT NULL,
		expires    INTEGER NOT NULL
	);`,
	// Totals for the dashboard. They are kept apart from the jobs, so clearing finished jobs does not
	// reset them.
	`CREATE TABLE stats (
		name  TEXT PRIMARY KEY,
		value INTEGER NOT NULL
	);
	ALTER TABLE manual_jobs ADD COLUMN audio_removed INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE manual_jobs ADD COLUMN subs_removed INTEGER NOT NULL DEFAULT 0;`,
	// Jobs started by the app itself, for a finished download. "handled" remembers every download
	// already looked at, so clearing finished jobs does not make one run again; "watched" marks
	// the categories that were looked at once, whose downloads that were finished by then are left alone.
	`ALTER TABLE manual_jobs ADD COLUMN origin TEXT NOT NULL DEFAULT 'manual';
	ALTER TABLE manual_jobs ADD COLUMN client_kind TEXT NOT NULL DEFAULT '';
	ALTER TABLE manual_jobs ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE manual_jobs ADD COLUMN item_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE manual_jobs ADD COLUMN item_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE manual_jobs ADD COLUMN category TEXT NOT NULL DEFAULT '';
	CREATE TABLE handled (
		client_kind TEXT NOT NULL,
		client_id   TEXT NOT NULL,
		item_id     TEXT NOT NULL,
		ts          INTEGER NOT NULL,
		PRIMARY KEY (client_kind, client_id, item_id)
	);
	CREATE TABLE watched (
		client_kind TEXT NOT NULL,
		client_id   TEXT NOT NULL,
		category    TEXT NOT NULL,
		ts          INTEGER NOT NULL,
		PRIMARY KEY (client_kind, client_id, category)
	);`,
	// What a download's transcode produced, kept with the download (not with its jobs, which can be
	// cleared), and whether the connected app has removed it.
	`ALTER TABLE handled ADD COLUMN published INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE handled ADD COLUMN out_dir TEXT NOT NULL DEFAULT '';
	ALTER TABLE handled ADD COLUMN top TEXT NOT NULL DEFAULT '';
	ALTER TABLE handled ADD COLUMN files TEXT NOT NULL DEFAULT '';
	ALTER TABLE handled ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;`,
	// What the Sonarr or Radarr that sent a download says about it (JSON, "" when unknown).
	`ALTER TABLE manual_jobs ADD COLUMN arr TEXT NOT NULL DEFAULT '';`,
	// What the source and the result of a job hold (JSON, "" when not recorded).
	`ALTER TABLE manual_jobs ADD COLUMN media TEXT NOT NULL DEFAULT '';`,
	// When the results were published (0: before this was noted).
	`ALTER TABLE handled ADD COLUMN published_ts INTEGER NOT NULL DEFAULT 0;`,
}

// Open opens (creating if needed) the database at path and applies migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// A single connection keeps SQLite simple and avoids "database is locked".
	db.SetMaxOpenConns(1)
	for _, p := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// GetJSON loads a settings section into v. It reports whether the section existed.
func (s *Store) GetJSON(section string, v any) (bool, error) {
	var raw string
	err := s.db.QueryRow("SELECT json FROM settings WHERE section=?", section).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), v)
}

// SetJSON stores v as the settings section.
func (s *Store) SetJSON(section string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(section, json) VALUES(?, ?)
		ON CONFLICT(section) DO UPDATE SET json=excluded.json`, section, string(b))
	return err
}

// RequestLog is one logged request.
type RequestLog struct {
	ID     int64     `json:"id"`
	TS     time.Time `json:"ts"`
	Source string    `json:"source"` // e.g. "qbit-front"
	Method string    `json:"method"`
	Path   string    `json:"path"`
	Query  string    `json:"query"`
	Status int       `json:"status"`
	MS     int64     `json:"ms"`
	Note   string    `json:"note"`   // "passthrough", "emulated", ...
	Detail string    `json:"detail"` // sanitized summary of the request body
}

const maxRequestRows = 5000

// AddRequest records a request and trims the table to the most recent rows.
func (s *Store) AddRequest(r RequestLog) error {
	if r.TS.IsZero() {
		r.TS = time.Now()
	}
	res, err := s.db.Exec(`INSERT INTO requests(ts, source, method, path, query, status, ms, note, detail)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		r.TS.UnixMilli(), r.Source, r.Method, r.Path, r.Query, r.Status, r.MS, r.Note, r.Detail)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id > maxRequestRows {
		_, _ = s.db.Exec("DELETE FROM requests WHERE id <= ?", id-maxRequestRows)
	}
	return nil
}

// ListRequests returns the most recent requests, newest first.
func (s *Store) ListRequests(limit int) ([]RequestLog, error) { return s.ListRequestsFor("", limit) }

// ListRequestsFor lists the newest requests of one source (every source when it is empty).
func (s *Store) ListRequestsFor(source string, limit int) ([]RequestLog, error) {
	rows, err := s.db.Query(`SELECT id, ts, source, method, path, query, status, ms, note, detail
		FROM requests WHERE (?1 = '' OR source = ?1) ORDER BY id DESC LIMIT ?2`, source, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RequestLog
	for rows.Next() {
		var r RequestLog
		var ts int64
		if err := rows.Scan(&r.ID, &ts, &r.Source, &r.Method, &r.Path, &r.Query, &r.Status, &r.MS, &r.Note, &r.Detail); err != nil {
			return nil, err
		}
		r.TS = time.UnixMilli(ts)
		out = append(out, r)
	}
	return out, rows.Err()
}

// EndpointSummary is one distinct method+path seen on the front door.
type EndpointSummary struct {
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Count     int       `json:"count"`
	LastSeen  time.Time `json:"lastSeen"`
	MinStatus int       `json:"minStatus"`
	MaxStatus int       `json:"maxStatus"`
	Note      string    `json:"note"`
}

// EndpointSummaries lists every distinct endpoint the managers have called.
// This is how we discover which parts of the qBittorrent API need real emulation.
func (s *Store) EndpointSummaries(source string) ([]EndpointSummary, error) {
	rows, err := s.db.Query(`SELECT method, path, COUNT(*), MAX(ts), MIN(status), MAX(status), MAX(note)
		FROM requests WHERE source=? GROUP BY method, path ORDER BY COUNT(*) DESC`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EndpointSummary
	for rows.Next() {
		var e EndpointSummary
		var ts int64
		if err := rows.Scan(&e.Method, &e.Path, &e.Count, &ts, &e.MinStatus, &e.MaxStatus, &e.Note); err != nil {
			return nil, err
		}
		e.LastSeen = time.UnixMilli(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}
