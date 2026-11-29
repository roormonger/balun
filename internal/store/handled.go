package store

import "time"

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
