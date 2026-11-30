// Package report decides what the emulated download clients tell Sonarr and Radarr about a
// download while its transcode is pending or running: a progress bar that holds the real
// download in the first part and the transcode in the rest, and no completion until the
// transcode is finished.
package report

import (
	"path/filepath"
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

	// Published is set when every file of the download has its result: the results are in the
	// folder Top of OutDir (as this app sees it), and Files lists them relative to OutDir.
	Published bool
	OutDir    string
	Top       string
	Files     []string
}

// Jobs looks up and removes the jobs of a download (the job manager).
type Jobs interface {
	Item(kind, clientID, itemID string) Item
	// RemoveDownload stops the jobs of a download and deletes its results. It says whether the download
	// had finished results (which are all there is to remove: the real download stays as it is).
	RemoveDownload(kind, clientID, itemID string) (published bool, err error)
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
	// Published reports a finished transcode: the download is complete, and its files are the results.
	Published
	// Hide leaves out a download that the connected app already removed.
	Hide
)

// Decision is what to tell the connected app about one download.
type Decision struct {
	Mode     Mode
	Progress float64 // 0..1, for Downloading and Processing
	// For Published, as the connected app sees the folders: the output folder, the download's
	// folder in it, and the result files relative to the output folder.
	SaveDir    string
	ContentDir string
	Files      []string
	root       string // the output folder as this app sees it (for sizes)
}

// Root is the output folder the results are in, as this app sees it.
func (d Decision) Root() string { return d.root }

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
// profile is processing automatically.
func (r *Reporter) On() bool { return len(r.cfg.ActiveProfiles()) > 0 }

// Watches says whether a category belongs to a profile (for SABnzbd, its usenet category).
func (r *Reporter) Watches(category string, sab bool) bool {
	if category == "" {
		return false
	}
	for _, p := range r.cfg.ActiveProfiles() {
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
	if hidden, err := r.st.Hidden(kind, clientID, itemID); err == nil && hidden {
		return Decision{Mode: Hide}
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
	case it.Failed && r.failsClosed(category, kind == "sab"):
		return Decision{Mode: Failed}
	case it.Published:
		return r.published(category, kind == "sab", it)
	}
	return Decision{Mode: Pass}
}

// failsClosed says whether the profile that watches this category holds a download whose transcode
// failed (instead of letting the original be imported).
func (r *Reporter) failsClosed(category string, sab bool) bool {
	for _, p := range r.cfg.ActiveProfiles() {
		c := p.Category
		if sab {
			c = p.SabCategory
		}
		if c == category {
			return p.OnFailure == "fail_closed"
		}
	}
	return false
}

// published says where the results are, in the connected app's view: the "as Sonarr or Radarr sees
// it" output folder of the download's profile when it has one, else the folder the results are
// really in. With no category (a request that does not say), the profile is found by its output folder.
func (r *Reporter) published(category string, sab bool, it Item) Decision {
	base := it.OutDir
	for _, p := range r.cfg.Profiles() {
		c := p.Category
		if sab {
			c = p.SabCategory
		}
		match := (category != "" && c == category) || (category == "" && filepath.Clean(p.Paths.OutputDir) == filepath.Clean(it.OutDir))
		if match && p.Paths.ReportedOutputDir != "" {
			base = p.Paths.ReportedOutputDir
			break
		}
	}
	base = strings.TrimRight(strings.ReplaceAll(base, "\\", "/"), "/")
	return Decision{Mode: Published, Progress: 1, SaveDir: base, ContentDir: base + "/" + it.Top, Files: it.Files, root: it.OutDir}
}

// Results says where the finished results of a download are, for a request that asks about a
// download without saying its category. It is false until the transcode is done, and once the
// connected app has removed the download.
func (r *Reporter) Results(kind, clientID, itemID string) (Decision, bool) {
	if !r.On() {
		return Decision{}, false
	}
	if hidden, err := r.st.Hidden(kind, clientID, itemID); err != nil || hidden {
		return Decision{}, false
	}
	it := r.jobs.Item(kind, clientID, itemID)
	if !it.Known || it.Active || !it.Published {
		return Decision{}, false
	}
	return r.published("", kind == "sab", it), true
}

// Remove handles the connected app asking to delete a download. If the download was transcoded,
// its jobs are stopped and its results deleted. For a torrent it then says the real download must be
// left alone (true): the app is removing the results it imported, and the original keeps seeding.
// A usenet download has nothing to seed, so the delete goes on to SABnzbd (false) and the finished
// NZB is cleared there too. For any other download it does only the cleanup and says false, so the
// delete goes on to the real client.
func (r *Reporter) Remove(kind, clientID, itemID string) bool {
	if !r.On() {
		return false
	}
	if !r.jobs.Item(kind, clientID, itemID).Known {
		return false
	}
	published, err := r.jobs.RemoveDownload(kind, clientID, itemID)
	if err != nil {
		return false
	}
	if published {
		_ = r.st.Hide(kind, clientID, itemID)
	}
	return published && kind != "sab"
}

// HasResults says whether this app made results for a download that has finished: the
// download's own files are then not needed any more, because what the connected app imported
// is a separate copy in the output folder.
func (r *Reporter) HasResults(kind, clientID, itemID string) bool {
	if !r.On() {
		return false
	}
	it := r.jobs.Item(kind, clientID, itemID)
	return it.Known && it.Published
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
