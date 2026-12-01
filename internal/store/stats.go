package store

// The names of the dashboard totals.
const (
	StatFiles        = "files"         // files processed
	StatBytesSaved   = "bytes_saved"   // source size minus result size, summed (negative when results are larger)
	StatAudioRemoved = "audio_removed" // audio tracks left out of results
	StatSubsRemoved  = "subs_removed"  // subtitle tracks left out of results
	StatMovies       = "movies"        // files that were a movie
	StatShows        = "shows"         // files that were a TV episode
	StatTorrents     = "torrents"      // files that came from a torrent client
	StatNZBs         = "nzbs"          // files that came from a Usenet client
)

// AddStats adds to the named totals, all or none.
func (s *Store) AddStats(delta map[string]int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for name, d := range delta {
		if _, err := tx.Exec(`INSERT INTO stats(name, value) VALUES(?, ?)
			ON CONFLICT(name) DO UPDATE SET value = value + excluded.value`, name, d); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Stats returns every total (a total never added to is missing, which reads as zero).
func (s *Store) Stats() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT name, value FROM stats`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var v int64
		if err := rows.Scan(&name, &v); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, rows.Err()
}
