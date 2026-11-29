// Package report decides what the emulated download clients tell Sonarr and Radarr about a
// download while its transcode is pending or running: a progress bar that holds the real
// download in the first part and the transcode in the rest, and no completion until the
// transcode is finished.
package report

import (
	"strings"
	"sync"

	"balun/internal/config"
	"balun/internal/store"
)

// Item is what the job queue knows about the jobs of one download.
type Item struct {
	Known    bool    // at least one job was queued for it
	Active   bool    // a job is waiting or running
	Failed   bool    // a job failed
	Progress float64 // 0..1, the size-weighted mean of its jobs
}

// Jobs looks up the jobs of a download (the job manager).
type Jobs interface {
	Item(kind, clientID, itemID string) Item
}

// Mode is what to report for a download.
type Mode int

const (
	// Pass reports the real client's own state and numbers.
	Pass Mode = iota
	// Downloading reports a download that is still coming in, on the first part of the bar.
	Downloading
	// Processing reports a finished download whose transcode is not done: not complete yet.
	Processing
	// Failed reports a download whose transcode failed, when the engine is set to hold those.
	Failed
)

// Decision is what to tell the connected app about one download.
type Decision struct {
	Mode     Mode
	Progress float64 // 0..1, for Downloading and Processing
}

// Reporter makes the decisions.
type Reporter struct {
	cfg  *config.Service
	st   *store.Store
	jobs Jobs

	mu  sync.Mutex
	max map[string]float64
}

// New creates a reporter.
func New(cfg *config.Service, st *store.Store, jobs Jobs) *Reporter {
	return &Reporter{cfg: cfg, st: st, jobs: jobs, max: map[string]float64{}}
}

// On says whether anything is reported differently from the real client: only when automatic
// processing is switched on.
func (r *Reporter) On() bool { return r.cfg.Engine().AutoProcess }

// Watches says whether a category belongs to a profile (for SABnzbd, its usenet category).
func (r *Reporter) Watches(category string, sab bool) bool {
	if category == "" {
		return false
	}
	for _, p := range r.cfg.Profiles() {
		c := p.Category
		if sab {
			c = p.SabCategory
		}
		if c == category {
			return true
		}
	}
	return false
}

// forward only: a reported progress never goes down.
func (r *Reporter) monotonic(key string, p float64) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if m := r.max[key]; m > p {
		return m
	}
	r.max[key] = p
	return p
}

// Decide says what to report for one download of a watched category. realDone is whether the real
// client has all the data; realProgress is its own progress (0..1).
func (r *Reporter) Decide(kind, clientID, itemID, category string, realProgress float64, realDone bool) Decision {
	if !r.On() || !r.Watches(category, kind == "sab") {
		return Decision{Mode: Pass}
	}
	eng := r.cfg.Engine()
	share := eng.Progress.DownloadShare
	key := kind + "|" + clientID + "|" + itemID
	if !realDone {
		return Decision{Mode: Downloading, Progress: r.monotonic(key, clamp(realProgress)*share)}
	}
	it := r.jobs.Item(kind, clientID, itemID)
	if !it.Known {
		// Finished, but the watcher has not looked at it yet: not complete for the app either.
		if handled, err := r.st.Handled(kind, clientID, itemID); err == nil && !handled {
			return Decision{Mode: Processing, Progress: r.monotonic(key, share)}
		}
		return Decision{Mode: Pass}
	}
	switch {
	case it.Active:
		p := share + clamp(it.Progress)*(1-share)
		if p > 0.999 {
			p = 0.999
		}
		return Decision{Mode: Processing, Progress: r.monotonic(key, p)}
	case it.Failed && eng.Queue.FailurePolicy == "fail_closed":
		return Decision{Mode: Failed}
	}
	return Decision{Mode: Pass}
}

// QbitDone says whether a torrent has all its data and is in a state where the files can be read:
// seeding in any form ("uploading", "stalledUP", "pausedUP", ...), but not being checked, moved
// or broken.
func QbitDone(state string, progress float64) bool {
	if progress < 1 {
		return false
	}
	for _, bad := range []string{"checking", "moving", "missing", "error", "allocating", "unknown"} {
		if strings.HasPrefix(state, bad) {
			return false
		}
	}
	return true
}

func clamp(f float64) float64 {
	switch {
	case f < 0:
		return 0
	case f > 1:
		return 1
	}
	return f
}
