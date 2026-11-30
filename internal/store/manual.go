package store

import (
	"database/sql"
	"errors"
	"time"
)

// Manual job states.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobDone      = "done"
	JobSkipped   = "skipped"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// Where a job came from.
const (
	OriginManual = "manual"
	OriginAuto   = "auto"
)

// ManualJob is one file queued by hand from the Dashboard.
type ManualJob struct {
	ID          int64  `json:"id"`
	Batch       string `json:"batch"`   // jobs queued together share one
	SrcPath     string `json:"srcPath"` // the file to process
	RelDir      string `json:"relDir"`  // folder structure kept under the output folder
	ProfileName string `json:"profileName"`
	ProfileJSON string `json:"-"`    // snapshot of the profile when the job was queued
	Mode        string `json:"mode"` // output | replace
	OutDir      string `json:"outDir"`
	Status      string `json:"status"`
	Note        string `json:"note"` // why it was skipped or failed
	Plan        string `json:"-"`    // JSON list of plan description lines
	OutPath     string `json:"outPath"`
	SrcSize     int64  `json:"srcSize"`
	OutSize     int64  `json:"outSize"`
	// Tracks the result no longer has.
	AudioRemoved int `json:"audioRemoved"`
	SubsRemoved  int `json:"subsRemoved"`
	// Origin is "manual" (picked by hand) or "auto" (a finished download the app noticed). An
	// automatic job also says which download client and download it came from.
	Origin     string `json:"origin"`
	ClientKind string `json:"clientKind"` // qbit | sab
	ClientID   string `json:"clientId"`
	ItemID     string `json:"itemId"` // torrent hash or SABnzbd job id
	ItemName   string `json:"itemName"`
	Category   string `json:"category"`
	// Arr is what the Sonarr or Radarr that sent the download says about it, as JSON ("" if unknown).
	Arr      string `json:"arr"`
	Created  int64  `json:"created"` // unix milliseconds
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
}

const manualCols = `id, batch, src_path, rel_dir, profile_name, profile_json, mode, out_dir, status, note, plan,
	out_path, src_size, out_size, created, started, finished, audio_removed, subs_removed,
	origin, client_kind, client_id, item_id, item_name, category, arr`

func scanManual(sc interface{ Scan(...any) error }) (ManualJob, error) {
	var j ManualJob
	err := sc.Scan(&j.ID, &j.Batch, &j.SrcPath, &j.RelDir, &j.ProfileName, &j.ProfileJSON, &j.Mode, &j.OutDir, &j.Status,
		&j.Note, &j.Plan, &j.OutPath, &j.SrcSize, &j.OutSize, &j.Created, &j.Started, &j.Finished, &j.AudioRemoved, &j.SubsRemoved,
		&j.Origin, &j.ClientKind, &j.ClientID, &j.ItemID, &j.ItemName, &j.Category, &j.Arr)
	return j, err
}

// AddManualJob stores a new job (status queued) and sets its ID.
func (s *Store) AddManualJob(j *ManualJob) error {
	if j.Created == 0 {
		j.Created = time.Now().UnixMilli()
	}
	if j.Status == "" {
		j.Status = JobQueued
	}
	if j.Origin == "" {
		j.Origin = OriginManual
	}
	res, err := s.db.Exec(`INSERT INTO manual_jobs(batch, src_path, rel_dir, profile_name, profile_json, mode, out_dir, status,
		note, plan, out_path, src_size, out_size, created, started, finished, audio_removed, subs_removed,
		origin, client_kind, client_id, item_id, item_name, category, arr) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.Batch, j.SrcPath, j.RelDir, j.ProfileName, j.ProfileJSON, j.Mode, j.OutDir, j.Status,
		j.Note, j.Plan, j.OutPath, j.SrcSize, j.OutSize, j.Created, j.Started, j.Finished, j.AudioRemoved, j.SubsRemoved,
		j.Origin, j.ClientKind, j.ClientID, j.ItemID, j.ItemName, j.Category, j.Arr)
	if err != nil {
		return err
	}
	j.ID, err = res.LastInsertId()
	return err
}

// UpdateManualJob saves the changeable fields of a job.
func (s *Store) UpdateManualJob(j ManualJob) error {
	_, err := s.db.Exec(`UPDATE manual_jobs SET status=?, note=?, plan=?, out_path=?, src_size=?, out_size=?, started=?, finished=?,
		audio_removed=?, subs_removed=? WHERE id=?`, j.Status, j.Note, j.Plan, j.OutPath, j.SrcSize, j.OutSize, j.Started, j.Finished,
		j.AudioRemoved, j.SubsRemoved, j.ID)
	return err
}

// ErrNoJob means a manual job does not exist.
var ErrNoJob = errors.New("that job no longer exists")

// GetManualJob loads one job.
func (s *Store) GetManualJob(id int64) (ManualJob, error) {
	j, err := scanManual(s.db.QueryRow(`SELECT `+manualCols+` FROM manual_jobs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNoJob
	}
	return j, err
}

// ListManualJobs returns every job, oldest first.
func (s *Store) ListManualJobs() ([]ManualJob, error) {
	rows, err := s.db.Query(`SELECT ` + manualCols + ` FROM manual_jobs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ManualJob
	for rows.Next() {
		j, err := scanManual(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// DeleteManualJob removes one job.
func (s *Store) DeleteManualJob(id int64) error {
	_, err := s.db.Exec(`DELETE FROM manual_jobs WHERE id=?`, id)
	return err
}

// SetManualArr saves what the app that sent a download says about it, for a job queued before it knew.
func (s *Store) SetManualArr(id int64, arr string) error {
	_, err := s.db.Exec(`UPDATE manual_jobs SET arr=? WHERE id=?`, arr, id)
	return err
}

// ManualMedia returns what was recorded about the files of a job (JSON, "" when nothing was).
func (s *Store) ManualMedia(id int64) (string, error) {
	var m string
	err := s.db.QueryRow(`SELECT media FROM manual_jobs WHERE id=?`, id).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoJob
	}
	return m, err
}

// SetManualMedia records what the source and the result of a job hold.
func (s *Store) SetManualMedia(id int64, media string) error {
	_, err := s.db.Exec(`UPDATE manual_jobs SET media=? WHERE id=?`, media, id)
	return err
}

// DeleteFinishedManualJobs removes every job that is no longer queued or running and
// returns how many were removed.
func (s *Store) DeleteFinishedManualJobs() (int64, error) {
	res, err := s.db.Exec(`DELETE FROM manual_jobs WHERE status NOT IN (?, ?)`, JobQueued, JobRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListAutoJobs returns the jobs made for one download of a download client.
func (s *Store) ListAutoJobs(kind, clientID, itemID string) ([]ManualJob, error) {
	rows, err := s.db.Query(`SELECT `+manualCols+` FROM manual_jobs WHERE origin=? AND client_kind=? AND client_id=? AND item_id=? ORDER BY id`,
		OriginAuto, kind, clientID, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ManualJob
	for rows.Next() {
		j, err := scanManual(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
