package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Handled says whether a download was already looked at by the watcher.
func (s *Store) Handled(kind, clientID, itemID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM handled WHERE client_kind=? AND client_id=? AND item_id=?`, kind, clientID, itemID).Scan(&n)
	return n > 0, err
}

// MarkHandled remembers downloads, so they are never looked at again.
func (s *Store) MarkHandled(kind, clientID string, itemIDs ...string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, id := range itemIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO handled(client_kind, client_id, item_id, ts) VALUES(?,?,?,?)`, kind, clientID, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FirstWatch records that a category of a download client is being watched, and reports whether
// this is the first time (so the downloads already finished in it are to be left alone).
func (s *Store) FirstWatch(kind, clientID, category string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO watched(client_kind, client_id, category, ts) VALUES(?,?,?,?)`,
		kind, clientID, category, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Published is the result of a download whose transcode finished.
type Published struct {
	OutDir string   // the output folder the results are in (as this app sees it)
	Top    string   // the folder of the download inside it
	Files  []string // the result files, relative to OutDir, with forward slashes
}

// SetPublished records the results of a download.
func (s *Store) SetPublished(kind, clientID, itemID string, p Published) error {
	files, _ := json.Marshal(p.Files)
	if err := s.MarkHandled(kind, clientID, itemID); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE handled SET published=1, out_dir=?, top=?, files=?, published_ts=? WHERE client_kind=? AND client_id=? AND item_id=?`,
		p.OutDir, p.Top, string(files), time.Now().UnixMilli(), kind, clientID, itemID)
	return err
}

// GetPublished returns the results of a download, if its transcode finished.
func (s *Store) GetPublished(kind, clientID, itemID string) (Published, bool, error) {
	var p Published
	var files string
	var published int
	err := s.db.QueryRow(`SELECT published, out_dir, top, files FROM handled WHERE client_kind=? AND client_id=? AND item_id=?`,
		kind, clientID, itemID).Scan(&published, &p.OutDir, &p.Top, &files)
	if errors.Is(err, sql.ErrNoRows) || published == 0 {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	_ = json.Unmarshal([]byte(files), &p.Files)
	return p, true, nil
}

// Hide marks a download as removed by the connected app: it is no longer reported.
func (s *Store) Hide(kind, clientID, itemID string) error {
	if err := s.MarkHandled(kind, clientID, itemID); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE handled SET hidden=1 WHERE client_kind=? AND client_id=? AND item_id=?`, kind, clientID, itemID)
	return err
}

// Hidden says whether the connected app removed a download.
func (s *Store) Hidden(kind, clientID, itemID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM handled WHERE client_kind=? AND client_id=? AND item_id=? AND hidden=1`, kind, clientID, itemID).Scan(&n)
	return n > 0, err
}

// PublishedDownload is a download with finished results, and when they were published (zero when
// that was not noted).
type PublishedDownload struct {
	Kind, ClientID, ItemID string
	At                     time.Time
	Published
}

// ListPublished returns every download whose transcode finished.
func (s *Store) ListPublished() ([]PublishedDownload, error) {
	rows, err := s.db.Query(`SELECT client_kind, client_id, item_id, published_ts, out_dir, top, files FROM handled WHERE published=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PublishedDownload
	for rows.Next() {
		var d PublishedDownload
		var ts int64
		var files string
		if err := rows.Scan(&d.Kind, &d.ClientID, &d.ItemID, &ts, &d.OutDir, &d.Top, &files); err != nil {
			return nil, err
		}
		if ts > 0 {
			d.At = time.UnixMilli(ts)
		}
		_ = json.Unmarshal([]byte(files), &d.Files)
		out = append(out, d)
	}
	return out, rows.Err()
}
