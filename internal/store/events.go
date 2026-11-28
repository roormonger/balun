package store

import "time"

// Event levels.
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// maxEventsPerJob keeps one runaway job from filling the database.
const maxEventsPerJob = 500

// JobEvent is one line of a job's processing log.
type JobEvent struct {
	ID      int64  `json:"id"`
	TS      int64  `json:"ts"` // unix milliseconds
	Level   string `json:"level"`
	Stage   string `json:"stage"` // queue | probe | plan | encode | verify | publish | ...
	Message string `json:"message"`
}

// AddJobEvent appends a line to the log of the job with this key (for example "manual-12").
func (s *Store) AddJobEvent(key, level, stage, msg string) error {
	if _, err := s.db.Exec(`INSERT INTO job_events(job_key, ts, level, stage, message) VALUES(?,?,?,?,?)`,
		key, time.Now().UnixMilli(), level, stage, msg); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM job_events WHERE job_key=?1 AND id <=
		(SELECT id FROM job_events WHERE job_key=?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`, key, maxEventsPerJob)
	return err
}

// ListJobEvents returns a job's log, oldest line first.
func (s *Store) ListJobEvents(key string) ([]JobEvent, error) {
	rows, err := s.db.Query(`SELECT id, ts, level, stage, message FROM job_events WHERE job_key=? ORDER BY id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobEvent{}
	for rows.Next() {
		var e JobEvent
		if err := rows.Scan(&e.ID, &e.TS, &e.Level, &e.Stage, &e.Message); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteJobEvents removes a job's log.
func (s *Store) DeleteJobEvents(key string) error {
	_, err := s.db.Exec(`DELETE FROM job_events WHERE job_key=?`, key)
	return err
}

// EventStats says how much log is stored.
type EventStats struct {
	Jobs  int `json:"jobs"`  // how many jobs have a log
	Lines int `json:"lines"` // how many lines in all
}

// JobEventStats counts the stored job logs.
func (s *Store) JobEventStats() (EventStats, error) {
	var st EventStats
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT job_key), COUNT(*) FROM job_events`).Scan(&st.Jobs, &st.Lines)
	return st, err
}

// PurgeJobEvents deletes whole job logs, oldest first. A log is "old" by the time of its
// last line. keepNewest > 0 keeps only that many of the newest logs; a non-zero cutoff
// also deletes every log whose last line is older than it. Logs whose key is in protect
// (jobs still waiting or running) are never deleted. It returns how many logs went.
func (s *Store) PurgeJobEvents(keepNewest int, cutoff time.Time, protect map[string]bool) (int, error) {
	rows, err := s.db.Query(`SELECT job_key, MAX(ts) FROM job_events GROUP BY job_key ORDER BY MAX(ts) DESC, job_key DESC`)
	if err != nil {
		return 0, err
	}
	var doomed []string
	rank := 0
	for rows.Next() {
		var key string
		var last int64
		if err := rows.Scan(&key, &last); err != nil {
			rows.Close()
			return 0, err
		}
		rank++
		if protect[key] {
			continue
		}
		if (keepNewest > 0 && rank > keepNewest) || (!cutoff.IsZero() && last < cutoff.UnixMilli()) {
			doomed = append(doomed, key)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, key := range doomed {
		if err := s.DeleteJobEvents(key); err != nil {
			return 0, err
		}
	}
	return len(doomed), nil
}

// SetEventTimesForTest moves every line of a job's log to the given time. Tests use it to
// make a log look old.
func (s *Store) SetEventTimesForTest(key string, ts int64) {
	_, _ = s.db.Exec(`UPDATE job_events SET ts=? WHERE job_key=?`, ts, key)
}
