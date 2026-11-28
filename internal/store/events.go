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
