package store

import (
	"database/sql"
	"errors"
)

// Session is a signed-in browser. Only a hash of its token is stored, so a copy of the
// database cannot be used to sign in.
type Session struct {
	TokenHash string
	Created   int64 // unix milliseconds
	Expires   int64
}

// AddSession stores a session.
func (s *Store) AddSession(tokenHash string, created, expires int64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO sessions(token_hash, created, expires) VALUES(?,?,?)`, tokenHash, created, expires)
	return err
}

// GetSession returns a session if it exists and has not expired at `now` (unix milliseconds).
func (s *Store) GetSession(tokenHash string, now int64) (Session, bool, error) {
	var ss Session
	row := s.db.QueryRow(`SELECT token_hash, created, expires FROM sessions WHERE token_hash=? AND expires>?`, tokenHash, now)
	if err := row.Scan(&ss.TokenHash, &ss.Created, &ss.Expires); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ss, false, nil
		}
		return ss, false, err
	}
	return ss, true, nil
}

// ExtendSession moves a session's expiry.
func (s *Store) ExtendSession(tokenHash string, expires int64) error {
	_, err := s.db.Exec(`UPDATE sessions SET expires=? WHERE token_hash=?`, expires, tokenHash)
	return err
}

// DeleteSession signs one browser out.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// DeleteAllSessions signs every browser out.
func (s *Store) DeleteAllSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions`)
	return err
}

// PurgeExpiredSessions removes sessions that have expired at `now`.
func (s *Store) PurgeExpiredSessions(now int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires<=?`, now)
	return err
}
