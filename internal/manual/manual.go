// Package manual runs one-off jobs queued by hand: a file or a whole folder, a profile,
// and where the result goes (an output folder that mirrors the source's folder structure,
// or replacing the original). They share the job limit with automated jobs, and
// automated jobs get priority when a slot frees up (see package sched).
package manual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"balun/internal/config"
	"balun/internal/ffmpeg"
	"balun/internal/fsutil"
	"balun/internal/pathmap"
	"balun/internal/pipeline"
	"balun/internal/report"
	"balun/internal/sched"
	"balun/internal/store"
)

// Output modes.
const (
	ModeOutput  = "output"  // write results into an output folder, keeping the folder structure
	ModeReplace = "replace" // replace the original files
)

const (
	maxFiles       = 5000
	sampleMaxBytes = 100 << 20
)

// Manager owns the manual queue.
type Manager struct {
	cfg   *config.Service
	st    *store.Store
	tools *ffmpeg.Tools
	pool  *sched.Pool
	opt   pipeline.Options

	mu        sync.Mutex
	live      map[int64]liveState
	cancelled map[int64]bool
	jobDirs   map[int64]string
}

type liveState struct {
	Progress float64
	Stage    string
	Headline string // what the encode is doing, in one line
}

// New creates a manager. Set ENCODER=software to encode with libx265 on a machine without
// an NVIDIA GPU (development only), and HWDECODE=off to skip CUDA decoding.
func New(cfg *config.Service, st *store.Store, tools *ffmpeg.Tools) *Manager {
	opt := pipeline.Options{Encoder: pipeline.EncoderNVENC, HWDecode: os.Getenv("HWDECODE") != "off"}
	if os.Getenv("ENCODER") == "software" {
		opt.Encoder = pipeline.EncoderSoftware
	}
	m := &Manager{cfg: cfg, st: st, tools: tools, opt: opt,
		live: map[int64]liveState{}, cancelled: map[int64]bool{}, jobDirs: map[int64]string{}}
	m.pool = sched.New(func() int { return cfg.Engine().Queue.Concurrency })
	return m
}

// Pool exposes the shared pool, so automated jobs can use the same limit.
func (m *Manager) Pool() *sched.Pool { return m.pool }

// Start loads the saved queue (a job that was running when the app stopped starts over)
// and begins running jobs.
func (m *Manager) Start(ctx context.Context) error {
	jobs, err := m.st.ListManualJobs()
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Status == store.JobRunning {
			j.Status, j.Started = store.JobQueued, 0
			if err := m.st.UpdateManualJob(j); err != nil {
				return err
			}
			m.logf(j.ID, store.LevelWarn, "queue", "the app stopped while this job was running; it starts over")
		}
	}
	m.sweepWork() // before any job starts: the folders it removes are not in use
	m.pool.Start(ctx)
	go m.purgeLoop(ctx)
	for _, j := range jobs {
		if j.Status == store.JobRunning || j.Status == store.JobQueued {
			m.submit(j.ID, j.Origin)
		}
	}
	return nil
}

// Stop stops running jobs (they start over next time) and waits for them.
func (m *Manager) Stop() { m.pool.Stop() }

// Kick makes the queue look for work, for example after the job limit was raised.
func (m *Manager) Kick() { m.pool.Kick() }

// PurgeLogs applies the log settings now: the logs of jobs beyond the newest N, and of
// jobs older than the age limit, are deleted (oldest first). Jobs still waiting or running
// keep their log. It returns how many job logs were deleted.
func (m *Manager) PurgeLogs() (int, error) {
	l := m.cfg.Logs()
	if l.MaxItems <= 0 && l.MaxAgeDays <= 0 {
		return 0, nil
	}
	jobs, err := m.st.ListManualJobs()
	if err != nil {
		return 0, err
	}
	protect := map[string]bool{}
	for _, j := range jobs {
		if j.Status == store.JobQueued || j.Status == store.JobRunning {
			protect[taskID(j.ID)] = true
		}
	}
	var cutoff time.Time
	if l.MaxAgeDays > 0 {
		cutoff = time.Now().AddDate(0, 0, -l.MaxAgeDays)
	}
	return m.st.PurgeJobEvents(l.MaxItems, cutoff, protect)
}

// purgeLoop applies the log settings at start-up and then every hour (jobs also trigger
// it when they finish).
func (m *Manager) purgeLoop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := m.PurgeLogs(); err != nil {
			log.Printf("log purge: %v", err)
		} else if n > 0 {
			log.Printf("log purge: removed the logs of %d old jobs", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func taskID(id int64) string { return "manual-" + strconv.FormatInt(id, 10) }

// logf adds a line to a job's processing log.
func (m *Manager) logf(id int64, level, stage, format string, args ...any) {
	_ = m.st.AddJobEvent(taskID(id), level, stage, fmt.Sprintf(format, args...))
}

// Log returns a job's processing log, oldest line first.
func (m *Manager) Log(id int64) ([]store.JobEvent, error) {
	if _, err := m.st.GetManualJob(id); err != nil {
		return nil, err
	}
	return m.st.ListJobEvents(taskID(id))
}

// submit puts a job in the queue. Jobs the app started itself go before the ones picked by hand.
func (m *Manager) submit(id int64, origin string) {
	prio := sched.PriorityManual
	if origin == store.OriginAuto {
		prio = sched.PriorityAuto
	}
	m.pool.Submit(sched.Task{ID: taskID(id), Priority: prio, Run: func(ctx context.Context) { m.run(ctx, id) }})
}

// ---- finding files -----------------------------------------------------

// File is a video file found by a scan.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	RelDir string `json:"relDir"`
}

// Skipped is a file that will not be queued, with the reason.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// ScanResult is what picking some paths would queue.
type ScanResult struct {
	Files      []File    `json:"files"`
	Skipped    []Skipped `json:"skipped"`
	TotalBytes int64     `json:"totalBytes"`
}

func hasExt(path string, exts []string) bool {
	e := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	for _, x := range exts {
		if x == e {
			return true
		}
	}
	return false
}

// collect lists the video files under the picked paths: a file is taken as it is (its
// type must be one the profile processes), a folder is searched recursively.
func collect(paths []string, p config.Profile) (ScanResult, error) {
	res := ScanResult{Files: []File{}, Skipped: []Skipped{}}
	seen := map[string]bool{}
	add := func(path string, size int64, relDir string) error {
		if seen[path] {
			return nil
		}
		seen[path] = true
		if len(res.Files) >= maxFiles {
			return fmt.Errorf("that is more than %d video files: pick a smaller folder", maxFiles)
		}
		res.Files = append(res.Files, File{Path: path, Size: size, RelDir: relDir})
		res.TotalBytes += size
		return nil
	}
	for _, raw := range paths {
		path := filepath.Clean(strings.TrimSpace(raw))
		if path == "" || path == "." {
			continue
		}
		st, err := os.Stat(path)
		if err != nil {
			return res, fmt.Errorf("cannot read %s: %s", path, humanErr(err))
		}
		if !st.IsDir() {
			if !hasExt(path, p.Files.Extensions) {
				return res, fmt.Errorf("%s is not a file type this profile processes (%s)", filepath.Base(path), strings.Join(p.Files.Extensions, ", "))
			}
			if err := add(path, st.Size(), ""); err != nil {
				return res, err
			}
			continue
		}
		top := filepath.Base(path)
		err = filepath.WalkDir(path, func(fp string, d fs.DirEntry, err error) error {
			if err != nil {
				res.Skipped = append(res.Skipped, Skipped{Path: fp, Reason: humanErr(err)})
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			if d.IsDir() || strings.HasPrefix(name, ".balun-") || !hasExt(fp, p.Files.Extensions) {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			if strings.Contains(strings.ToLower(name), "sample") && info.Size() < sampleMaxBytes {
				res.Skipped = append(res.Skipped, Skipped{Path: fp, Reason: "looks like a sample"})
				return nil
			}
			rel, _ := filepath.Rel(path, filepath.Dir(fp))
			if rel == "." {
				rel = ""
			}
			return add(fp, info.Size(), filepath.ToSlash(filepath.Join(top, rel)))
		})
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

func humanErr(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "not found"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	}
	return err.Error()
}

// Scan previews what would be queued for the picked paths and profile.
func (m *Manager) Scan(paths []string, profileID string) (ScanResult, error) {
	p, ok := m.cfg.Profile(profileID)
	if !ok {
		return ScanResult{}, errors.New("choose a profile")
	}
	if len(paths) == 0 {
		return ScanResult{}, errors.New("choose at least one file or folder")
	}
	return collect(paths, p)
}

// ---- queueing ----------------------------------------------------------

// EnqueueRequest is what the Dashboard sends.
type EnqueueRequest struct {
	Paths          []string `json:"paths"`
	ProfileID      string   `json:"profileId"`
	Mode           string   `json:"mode"`
	OutDir         string   `json:"outDir"`
	ConfirmReplace bool     `json:"confirmReplace"`
}

// EnqueueResult says what was queued.
type EnqueueResult struct {
	Queued  int       `json:"queued"`
	Skipped []Skipped `json:"skipped"`
}

// Enqueue queues one job per video file found under the picked paths.
func (m *Manager) Enqueue(req EnqueueRequest) (EnqueueResult, error) {
	var res EnqueueResult
	p, ok := m.cfg.Profile(req.ProfileID)
	if !ok {
		return res, errors.New("choose a profile")
	}
	if len(req.Paths) == 0 {
		return res, errors.New("choose at least one file or folder")
	}
	req.OutDir = strings.TrimSpace(req.OutDir)
	switch req.Mode {
	case ModeOutput:
		if req.OutDir == "" {
			return res, errors.New("choose an output folder")
		}
		if !pathmap.IsAbs(req.OutDir) {
			return res, errors.New("the output folder must be an absolute path (starting with /)")
		}
		if d := fsutil.Prepare(req.OutDir); !d.Writable {
			return res, fmt.Errorf("the output folder cannot be used: %s", d.Error)
		}
	case ModeReplace:
		if !req.ConfirmReplace {
			return res, errors.New("confirm that the original files may be replaced")
		}
		req.OutDir = ""
	default:
		return res, errors.New("choose where the results go")
	}

	scan, err := collect(req.Paths, p)
	if err != nil {
		return res, err
	}
	res.Skipped = scan.Skipped
	if len(scan.Files) == 0 {
		return res, errors.New("no video files found there")
	}

	active := map[string]bool{}
	existing, err := m.st.ListManualJobs()
	if err != nil {
		return res, err
	}
	for _, j := range existing {
		if j.Status == store.JobQueued || j.Status == store.JobRunning {
			active[j.SrcPath] = true
		}
	}

	snap, _ := json.Marshal(p)
	batch := strconv.FormatInt(time.Now().UnixNano(), 36)
	for _, f := range scan.Files {
		if active[f.Path] {
			res.Skipped = append(res.Skipped, Skipped{Path: f.Path, Reason: "already queued"})
			continue
		}
		j := store.ManualJob{Batch: batch, SrcPath: f.Path, RelDir: f.RelDir, ProfileName: p.Name, ProfileJSON: string(snap),
			Mode: req.Mode, OutDir: req.OutDir, SrcSize: f.Size}
		if err := m.st.AddManualJob(&j); err != nil {
			return res, err
		}
		where := "the result goes to " + destination(j, p.Video)
		if j.Mode == ModeReplace {
			where = "the original will be replaced by " + destination(j, p.Video)
		}
		m.logf(j.ID, store.LevelInfo, "queue", "queued from %s with the %q profile; %s", f.Path, p.Name, where)
		m.submit(j.ID, j.Origin)
		res.Queued++
	}
	return res, nil
}

// AutoRequest is a finished download to process.
type AutoRequest struct {
	Profile    config.Profile
	Path       string // where the download's files are, as this app sees them
	ClientKind string // qbit | sab
	ClientID   string
	ItemID     string // torrent hash or SABnzbd job id
	ItemName   string
	Category   string
	Arr        string // what the Sonarr or Radarr that sent it says, as JSON ("" if unknown)
}

// EnqueueAuto queues one job per video file of a finished download, with the profile's output
// folder as the destination. The results of a download go in a folder of their own: the
// download's folder name, or for a single file its name without the extension.
func (m *Manager) EnqueueAuto(req AutoRequest) (EnqueueResult, error) {
	var res EnqueueResult
	p := req.Profile
	outDir := strings.TrimSpace(p.Paths.OutputDir)
	if !pathmap.IsAbs(outDir) {
		return res, fmt.Errorf("the output folder of the %q profile must be an absolute path (starting with /)", p.Name)
	}
	if d := fsutil.Prepare(outDir); !d.Writable {
		return res, fmt.Errorf("the output folder of the %q profile cannot be used: %s", p.Name, d.Error)
	}
	scan, err := collect([]string{req.Path}, p)
	if err != nil {
		return res, err
	}
	res.Skipped = scan.Skipped
	if len(scan.Files) == 0 {
		return res, nil
	}
	active := map[string]bool{}
	existing, err := m.st.ListManualJobs()
	if err != nil {
		return res, err
	}
	for _, j := range existing {
		if j.Status == store.JobQueued || j.Status == store.JobRunning {
			active[j.SrcPath] = true
		}
	}
	snap, _ := json.Marshal(p)
	batch := strconv.FormatInt(time.Now().UnixNano(), 36)
	for _, f := range scan.Files {
		if active[f.Path] {
			res.Skipped = append(res.Skipped, Skipped{Path: f.Path, Reason: "already queued"})
			continue
		}
		rel := f.RelDir
		if rel == "" {
			base := filepath.Base(f.Path)
			rel = strings.TrimSuffix(base, filepath.Ext(base))
		}
		j := store.ManualJob{Batch: batch, SrcPath: f.Path, RelDir: rel, ProfileName: p.Name, ProfileJSON: string(snap),
			Mode: ModeOutput, OutDir: outDir, SrcSize: f.Size,
			Origin: store.OriginAuto, ClientKind: req.ClientKind, ClientID: req.ClientID, ItemID: req.ItemID, ItemName: req.ItemName, Category: req.Category, Arr: req.Arr}
		if err := m.st.AddManualJob(&j); err != nil {
			return res, err
		}
		m.logf(j.ID, store.LevelInfo, "queue", "queued automatically: %q finished downloading (category %q); the %q profile applies and the result goes to %s",
			req.ItemName, req.Category, p.Name, destination(j, p.Video))
		m.submit(j.ID, j.Origin)
		res.Queued++
	}
	return res, nil
}

// ---- running one job ---------------------------------------------------

func (m *Manager) setLive(id int64, f float64, stage string) {
	m.mu.Lock()
	l := m.live[id]
	m.live[id] = liveState{Progress: f, Stage: stage, Headline: l.Headline}
	m.mu.Unlock()
}

func (m *Manager) setHeadline(id int64, headline string) {
	m.mu.Lock()
	l := m.live[id]
	l.Headline = headline
	m.live[id] = l
	m.mu.Unlock()
}

// destination returns where a job's result goes.
func destination(j store.ManualJob, v config.Video) string {
	name := pipeline.OutputName(j.SrcPath, v)
	if j.Mode == ModeReplace {
		return filepath.Join(filepath.Dir(j.SrcPath), name)
	}
	return filepath.Join(j.OutDir, filepath.FromSlash(j.RelDir), name)
}

func (m *Manager) finish(j store.ManualJob, status, note string) {
	j.Status, j.Note, j.Finished = status, note, time.Now().UnixMilli()
	level := store.LevelInfo
	switch status {
	case store.JobFailed:
		level = store.LevelError
	case store.JobCancelled:
		level = store.LevelWarn
	}
	msg := status
	if note != "" {
		msg += ": " + note
	}
	if j.Started > 0 {
		msg += fmt.Sprintf(" (took %s)", (time.Duration(j.Finished-j.Started) * time.Millisecond).Round(time.Second))
	}
	m.logf(j.ID, level, "result", "%s", msg)
	log.Printf("manual job %d (%s): %s", j.ID, filepath.Base(j.SrcPath), msg)
	defer func() { _, _ = m.PurgeLogs() }() // after the job is saved as finished
	if err := m.st.UpdateManualJob(j); err != nil {
		fmt.Fprintf(os.Stderr, "manual job %d: could not save its result: %v\n", j.ID, err)
	}
	m.recordPublished(j)
	m.mu.Lock()
	delete(m.live, j.ID)
	delete(m.cancelled, j.ID)
	delete(m.jobDirs, j.ID)
	m.mu.Unlock()
}

func (m *Manager) run(ctx context.Context, id int64) {
	j, err := m.st.GetManualJob(id)
	if err != nil || j.Status != store.JobQueued {
		return // removed or cancelled while waiting
	}
	var prof config.Profile
	if err := json.Unmarshal([]byte(j.ProfileJSON), &prof); err != nil {
		m.finish(j, store.JobFailed, "the saved profile settings could not be read")
		return
	}

	prof.Upgrade()
	dest := destination(j, prof.Video)
	if dest != j.SrcPath {
		if _, err := os.Stat(dest); err == nil {
			if j.Mode == ModeOutput {
				m.finish(j, store.JobSkipped, skippedExisting)
			} else {
				m.finish(j, store.JobFailed, "a file named "+filepath.Base(dest)+" already exists next to the original")
			}
			return
		}
	}

	j.Status, j.Started, j.Note = store.JobRunning, time.Now().UnixMilli(), ""
	if err := m.st.UpdateManualJob(j); err != nil {
		return
	}
	m.setLive(id, 0, "starting")

	workDir := m.cfg.Engine().WorkDir
	jobDir := filepath.Join(workDir, "manual-"+strconv.FormatInt(id, 10))
	m.logf(id, store.LevelInfo, "queue", "started after waiting %s; working in %s",
		(time.Duration(j.Started-j.Created) * time.Millisecond).Round(time.Second), jobDir)
	m.mu.Lock()
	m.jobDirs[id] = jobDir
	m.mu.Unlock()

	res, err := pipeline.Process(ctx, m.tools, pipeline.Request{
		Src: j.SrcPath, JobDir: jobDir, Profile: prof, Opt: m.opt,
		OnProgress: func(f float64, stage string) { m.setLive(id, f, stage) },
		OnHeadline: func(h string) { m.setHeadline(id, h) },
		Log:        func(level, stage, msg string) { m.logf(id, level, stage, "%s", msg) },
	})
	if res.OutName != "" || res.Skipped { // a plan was made (the probe did not fail)
		if lines, err := json.Marshal(res.Plan.Describe()); err == nil {
			j.Plan = string(lines)
		}
	}
	j.SrcSize = res.SrcSize
	j.AudioRemoved, j.SubsRemoved = res.AudioRemoved, res.SubsRemoved

	switch {
	case ctx.Err() != nil:
		m.mu.Lock()
		byUser := m.cancelled[id]
		m.mu.Unlock()
		if byUser {
			m.finish(j, store.JobCancelled, "cancelled")
		} else { // the app is stopping: leave the job as running, it starts over next time
			m.logf(id, store.LevelWarn, "queue", "the app is stopping; this job starts over next time")
			m.mu.Lock()
			delete(m.live, id)
			m.mu.Unlock()
		}
		_ = os.RemoveAll(jobDir)
	case err != nil:
		m.finish(j, store.JobFailed, err.Error())
	case res.Skipped:
		note := pipeline.SkipText(res.SkipReason)
		if res.SkipNote != "" {
			note = res.SkipNote
		}
		m.finish(j, store.JobSkipped, note)
	default:
		defer os.RemoveAll(jobDir)
		m.setLive(id, 1, "publishing")
		m.logf(id, store.LevelInfo, "publish", "saving the result to %s", dest)
		if err := moveFile(res.TempPath, dest); err != nil {
			m.finish(j, store.JobFailed, "the result could not be saved: "+err.Error())
			return
		}
		j.OutPath, j.OutSize = dest, res.OutSize
		m.recordMedia(id, res.SrcInfo, res.SrcSize, res.OutInfo, res.OutSize)
		m.publishExternalSubs(id, j, dest, res.ExternalKeep)
		note := ""
		if j.Mode == ModeReplace && dest != j.SrcPath {
			if err := os.Remove(j.SrcPath); err != nil {
				note = "the result was saved, but the original could not be deleted: " + err.Error()
			} else {
				m.logf(id, store.LevelInfo, "publish", "deleted the original %s", j.SrcPath)
			}
		} else if j.Mode == ModeReplace {
			m.logf(id, store.LevelInfo, "publish", "the new file replaced the original in place")
		}
		m.finish(j, store.JobDone, note)
		if err := m.st.AddStats(map[string]int64{
			store.StatFiles: 1, store.StatBytesSaved: res.SrcSize - res.OutSize,
			store.StatAudioRemoved: int64(res.AudioRemoved), store.StatSubsRemoved: int64(res.SubsRemoved),
			store.StatTorrents: b2i(j.ClientKind == "qbit"), store.StatNZBs: b2i(j.ClientKind == "sab"),
			store.StatMovies: b2i(TitleKind(j.Arr) == "movie"), store.StatShows: b2i(TitleKind(j.Arr) == "show"),
		}); err != nil {
			log.Printf("manual job %d: could not add to the totals: %v", id, err)
		}
	}
}

// moveFile puts src at dst. It renames when it can; across drives it copies to a hidden
// partial file next to dst first, so a half-written file never has the real name.
func moveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(dst), ".balun-"+filepath.Base(dst)+".partial")
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}

// ---- listing and control -----------------------------------------------

// Job is a manual job as the GUI shows it.
type Job struct {
	store.ManualJob
	Progress float64  `json:"progress"` // 0..1
	Stage    string   `json:"stage"`
	PlanText []string `json:"plan"`
	// Headline says, in one line, what the running job's encode is doing.
	Headline string `json:"headline"`
}

// List returns every manual job, oldest first, with live progress for running ones.
func (m *Manager) List() ([]Job, error) {
	rows, err := m.st.ListManualJobs()
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(rows))
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		j := Job{ManualJob: r, PlanText: []string{}}
		switch r.Status {
		case store.JobRunning:
			if l, ok := m.live[r.ID]; ok {
				j.Progress, j.Stage = l.Progress, l.Stage
				j.Headline = l.Headline
			}
		case store.JobDone:
			j.Progress = 1
		}
		if r.Plan != "" {
			_ = json.Unmarshal([]byte(r.Plan), &j.PlanText)
		}
		out = append(out, j)
	}
	return out, nil
}

// Item sums up the jobs made for one download, for the progress reported to the connected apps.
func (m *Manager) Item(kind, clientID, itemID string) report.Item {
	jobs, err := m.st.ListAutoJobs(kind, clientID, itemID)
	if err != nil {
		return report.Item{}
	}
	if len(jobs) == 0 { // the jobs were cleared; what they made is still there
		if pub, ok, err := m.st.GetPublished(kind, clientID, itemID); err == nil && ok {
			return report.Item{Known: true, Progress: 1, Published: true, OutDir: pub.OutDir, Top: pub.Top, Files: pub.Files}
		}
		return report.Item{}
	}
	it := report.Item{Known: true}
	if pub, ok, err := m.st.GetPublished(kind, clientID, itemID); err == nil && ok {
		it.Published, it.OutDir, it.Top, it.Files = true, pub.OutDir, pub.Top, pub.Files
	}
	var weighted, total float64
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range jobs {
		p := 0.0
		switch j.Status {
		case store.JobQueued:
			it.Active = true
		case store.JobRunning:
			it.Active = true
			p = m.live[j.ID].Progress
		case store.JobFailed:
			it.Failed = true
			p = 1
		default: // done, skipped, cancelled: nothing more to wait for
			p = 1
		}
		w := float64(j.SrcSize)
		if w <= 0 {
			w = 1
		}
		weighted += p * w
		total += w
	}
	if total > 0 {
		it.Progress = weighted / total
	}
	return it
}

// publishExternalSubs puts the external subtitle files of a source beside its result, named after
// it. When the originals are being replaced they are moved, so they keep matching their video.
func (m *Manager) publishExternalSubs(id int64, j store.ManualJob, dest string, subs []pipeline.ExternalSub) {
	if len(subs) == 0 {
		return
	}
	stem := strings.TrimSuffix(filepath.Base(dest), filepath.Ext(dest))
	names := pipeline.SidecarNames(stem, subs)
	put := func(src, dst string) error {
		if j.Mode == ModeReplace {
			return moveFile(src, dst)
		}
		return copyFile(src, dst)
	}
	for i, s := range subs {
		target := filepath.Join(filepath.Dir(dest), names[i])
		if err := put(s.Path, target); err != nil {
			m.logf(id, store.LevelWarn, "publish", "could not save the external subtitle %s: %v", filepath.Base(s.Path), err)
			continue
		}
		if s.Companion != "" {
			if err := put(s.Companion, strings.TrimSuffix(target, filepath.Ext(target))+".idx"); err != nil {
				m.logf(id, store.LevelWarn, "publish", "could not save %s: %v", filepath.Base(s.Companion), err)
			}
		}
		m.logf(id, store.LevelInfo, "publish", "external subtitle %s saved as %s", filepath.Base(s.Path), names[i])
	}
}

// copyFile copies src to dst through a hidden partial file, so a half-written file never has the
// real name.
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := filepath.Join(filepath.Dir(dst), ".balun-"+filepath.Base(dst)+".partial")
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// topOf is the folder of a download inside the output folder: the first part of a job's folder.
func topOf(relDir string) string {
	top, _, _ := strings.Cut(filepath.ToSlash(relDir), "/")
	return top
}

const skippedExisting = "the output file already exists"

// resultOf is the result file of a job that has one: a finished job's, the file that was
// already there when the job was skipped for that reason, or the original put in the output folder
// when the original is what the download is imported with (see usesOriginal).
func (m *Manager) resultOf(j store.ManualJob) (string, bool) {
	switch {
	case j.Status == store.JobDone && j.OutPath != "":
		return j.OutPath, true
	case j.Status == store.JobSkipped && j.Note == skippedExisting:
		var prof config.Profile
		if json.Unmarshal([]byte(j.ProfileJSON), &prof) == nil {
			prof.Upgrade()
			p := destination(j, prof.Video)
			if _, err := os.Stat(p); err == nil {
				return p, true
			}
		}
	case usesOriginal(j):
		dst := filepath.Join(j.OutDir, filepath.FromSlash(j.RelDir), filepath.Base(j.SrcPath))
		if err := linkOrCopy(j.SrcPath, dst); err != nil {
			m.logf(j.ID, store.LevelWarn, "publish", "could not put the original in the output folder: %v", err)
			return "", false
		}
		return dst, true
	}
	return "", false
}

// usesOriginal says whether the original file is this job's result: the profile skipped the file
// (it needs no work), or the transcode failed and the profile lets the original through. The
// original is then put in the output folder, so the connected app finds every file of the download
// in the one place it was told about.
func usesOriginal(j store.ManualJob) bool {
	switch j.Status {
	case store.JobSkipped:
		return j.Note != skippedExisting
	case store.JobFailed:
		var prof config.Profile
		if json.Unmarshal([]byte(j.ProfileJSON), &prof) != nil {
			return false
		}
		prof.Upgrade()
		return prof.OnFailure != "fail_closed"
	}
	return false
}

// linkOrCopy puts src at dst as a hardlink, or as a copy when a link cannot be made (another
// drive or a read-only mount). A file already at dst is left as it is.
func linkOrCopy(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	return copyFile(src, dst)
}

// recordPublished notes, once every file of an automatic job's download has its result, where the
// results are, so the connected apps can be pointed at them (even after the jobs are cleared).
func (m *Manager) recordPublished(j store.ManualJob) {
	if j.Origin != store.OriginAuto || (j.Status != store.JobDone && j.Status != store.JobSkipped && j.Status != store.JobFailed) {
		return
	}
	jobs, err := m.st.ListAutoJobs(j.ClientKind, j.ClientID, j.ItemID)
	if err != nil || len(jobs) == 0 {
		return
	}
	pub := store.Published{OutDir: j.OutDir, Top: topOf(j.RelDir)}
	for _, x := range jobs {
		path, ok := m.resultOf(x)
		if !ok {
			return // a file has no result (failed and held, cancelled, or still to do)
		}
		rel, err := filepath.Rel(x.OutDir, path)
		if err != nil {
			return
		}
		pub.Files = append(pub.Files, filepath.ToSlash(rel))
		// the subtitle files saved beside it are part of the result too
		stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + "."
		if entries, err := os.ReadDir(filepath.Dir(path)); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), stem) && pipeline.IsSubtitleFile(e.Name()) {
					if r, err := filepath.Rel(x.OutDir, filepath.Join(filepath.Dir(path), e.Name())); err == nil {
						pub.Files = append(pub.Files, filepath.ToSlash(r))
					}
				}
			}
		}
	}
	if err := m.st.SetPublished(j.ClientKind, j.ClientID, j.ItemID, pub); err != nil {
		log.Printf("manual job %d: could not note where the results are: %v", j.ID, err)
	}
}

// RemoveDownload stops the jobs of a download and deletes the folder of its results. It says whether the
// download had finished results.
func (m *Manager) RemoveDownload(kind, clientID, itemID string) (bool, error) {
	jobs, err := m.st.ListAutoJobs(kind, clientID, itemID)
	if err != nil {
		return false, err
	}
	for _, j := range jobs {
		if j.Status == store.JobQueued || j.Status == store.JobRunning {
			_ = m.Cancel(j.ID)
		}
	}
	folders := map[string]bool{}
	for _, j := range jobs {
		if top := topOf(j.RelDir); top != "" && j.OutDir != "" {
			folders[filepath.Join(j.OutDir, top)] = true
		}
	}
	pub, published, err := m.st.GetPublished(kind, clientID, itemID)
	if err != nil {
		return false, err
	}
	if published && pub.OutDir != "" && pub.Top != "" {
		folders[filepath.Join(pub.OutDir, pub.Top)] = true
	}
	var firstErr error
	for dir := range folders {
		if err := os.RemoveAll(dir); err != nil {
			// Say why a result folder is left behind (a file in use, no permission on the share).
			if len(jobs) > 0 {
				m.logf(jobs[0].ID, store.LevelWarn, "remove", "could not delete %s: %v", dir, err)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return published, firstErr
}

// Cancel stops a queued or running job.
func (m *Manager) Cancel(id int64) error {
	j, err := m.st.GetManualJob(id)
	if err != nil {
		return err
	}
	switch j.Status {
	case store.JobQueued:
		m.pool.Cancel(taskID(id))
		m.finish(j, store.JobCancelled, "cancelled while waiting")
	case store.JobRunning:
		m.logf(id, store.LevelWarn, "queue", "cancel requested")
		m.mu.Lock()
		m.cancelled[id] = true
		m.mu.Unlock()
		m.pool.Cancel(taskID(id))
	default:
		return errors.New("that job has already finished")
	}
	return nil
}

// Retry queues a failed or cancelled job again.
func (m *Manager) Retry(id int64) error {
	j, err := m.st.GetManualJob(id)
	if err != nil {
		return err
	}
	if j.Status != store.JobFailed && j.Status != store.JobCancelled {
		return errors.New("only failed or cancelled jobs can be retried")
	}
	j.Status, j.Note, j.Started, j.Finished = store.JobQueued, "", 0, 0
	if err := m.st.UpdateManualJob(j); err != nil {
		return err
	}
	m.logf(id, store.LevelInfo, "queue", "queued again (retry)")
	m.submit(id, j.Origin)
	return nil
}

// Remove deletes a job that is not running (a queued one is cancelled first).
func (m *Manager) Remove(id int64) error {
	j, err := m.st.GetManualJob(id)
	if err != nil {
		return err
	}
	switch j.Status {
	case store.JobRunning:
		return errors.New("cancel the job first, then remove it")
	case store.JobQueued:
		m.pool.Cancel(taskID(id))
	}
	_ = m.st.DeleteJobEvents(taskID(id))
	return m.st.DeleteManualJob(id)
}

// ClearFinished removes every job that is no longer queued or running.
func (m *Manager) ClearFinished() (int64, error) {
	jobs, err := m.st.ListManualJobs()
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		if j.Status != store.JobQueued && j.Status != store.JobRunning {
			_ = m.st.DeleteJobEvents(taskID(j.ID))
		}
	}
	return m.st.DeleteFinishedManualJobs()
}

// Media is what a finished job's original and result hold, for the dashboard. A side that could not
// be read (the original is gone, or the file is not there any more) is nil.
type Media struct {
	Before *ffmpeg.Summary `json:"before"`
	After  *ffmpeg.Summary `json:"after"`
}

func (m *Manager) recordMedia(id int64, src *ffmpeg.Info, srcSize int64, out *ffmpeg.Info, outSize int64) {
	var md Media
	if src != nil {
		md.Before = src.Summarize(srcSize)
	}
	if out != nil {
		md.After = out.Summarize(outSize)
	}
	if b, err := json.Marshal(md); err == nil {
		if err := m.st.SetManualMedia(id, string(b)); err != nil {
			log.Printf("manual job %d: could not keep the media details: %v", id, err)
		}
	}
}

// Media returns what a finished job's original and result hold. A job from before this was recorded is
// probed now, from whatever of the two files still exists, and what was read is kept.
func (m *Manager) Media(ctx context.Context, id int64) (*Media, error) {
	j, err := m.st.GetManualJob(id)
	if err != nil {
		return nil, err
	}
	stored, err := m.st.ManualMedia(id)
	if err != nil {
		return nil, err
	}
	var md Media
	if stored != "" && json.Unmarshal([]byte(stored), &md) == nil && (md.Before != nil || md.After != nil) {
		return &md, nil
	}
	if j.Status != store.JobDone {
		return &md, nil
	}
	read := func(path string) *ffmpeg.Summary {
		if path == "" {
			return nil
		}
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			return nil
		}
		info, err := m.tools.Probe(ctx, path)
		if err != nil {
			return nil
		}
		return info.Summarize(st.Size())
	}
	md.After = read(j.OutPath)
	if j.SrcPath != j.OutPath { // an original that was replaced in place is gone
		md.Before = read(j.SrcPath)
	}
	if md.Before != nil || md.After != nil {
		if b, err := json.Marshal(md); err == nil {
			_ = m.st.SetManualMedia(id, string(b))
		}
	}
	return &md, nil
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// TitleKind says whether what an app reported about a job (its Arr JSON) is a "movie" or a "show"
// ("" when unknown).
func TitleKind(arrJSON string) string {
	var o struct {
		App  string `json:"app"`
		Kind string `json:"kind"`
	}
	if arrJSON == "" || json.Unmarshal([]byte(arrJSON), &o) != nil {
		return ""
	}
	switch {
	case o.Kind == "movie" || o.App == "radarr":
		return "movie"
	case o.Kind == "show" || o.App == "sonarr":
		return "show"
	}
	return ""
}
