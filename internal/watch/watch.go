// Package watch notices downloads that finish in a profile's category and queues them for
// processing, so nothing has to be picked by hand.
package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/manual"
	"balun/internal/origin"
	"balun/internal/pathmap"
	"balun/internal/report"
	"balun/internal/store"
)

// Enqueuer queues the files of a finished download (the job manager).
type Enqueuer interface {
	EnqueueAuto(manual.AutoRequest) (manual.EnqueueResult, error)
}

// Watcher polls the download clients.
type Watcher struct {
	cfg *config.Service
	st  *store.Store
	enq Enqueuer
	q   *backend.Provider
	sab *sabbackend.Provider

	// Interval is how often the clients are asked.
	Interval time.Duration
	// Origins tells which connected app sent a download and what it is for.
	Origins *origin.Resolver

	mu      sync.Mutex
	lastErr map[string]time.Time // when a problem with a download was last logged
	waiting map[string]time.Time // when a download no app knew was first seen (see unclaimed)
}

// claimWait is how long a finished download that no connected app knows is waited for before it is
// left alone: an app that sent it may be slow to list it, or briefly unreachable.
const claimWait = 10 * time.Minute

// unclaimed says whether a download is to be left alone because only downloads a connected app
// sent are processed and no app knows this one. It keeps waiting (false) for claimWait first.
func (w *Watcher) unclaimed(key string, found bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if found {
		delete(w.waiting, key)
		return false
	}
	since, ok := w.waiting[key]
	if !ok {
		w.waiting[key] = time.Now()
		return false
	}
	if time.Since(since) < claimWait {
		return false
	}
	delete(w.waiting, key)
	return true
}

// New creates a watcher.
func New(cfg *config.Service, st *store.Store, enq Enqueuer, q *backend.Provider, sab *sabbackend.Provider) *Watcher {
	return &Watcher{cfg: cfg, st: st, enq: enq, q: q, sab: sab, Interval: 5 * time.Second, Origins: origin.NewResolver(cfg), lastErr: map[string]time.Time{}, waiting: map[string]time.Time{}}
}

// Start polls until ctx is cancelled.
func (w *Watcher) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(w.Interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				w.Poll(ctx)
			}
		}
	}()
}

// profilesBy returns the profile to use for each category that has one. Two profiles with the
// same category: the first wins.
func profilesBy(profiles []config.Profile, sab bool) map[string]config.Profile {
	out := map[string]config.Profile{}
	for _, p := range profiles {
		c := p.Category
		if sab {
			c = p.SabCategory
		}
		if c == "" {
			continue
		}
		if _, dup := out[c]; !dup {
			out[c] = p
		}
	}
	return out
}

// Poll looks once at every download client, for the categories of the automatic profiles that are on.
func (w *Watcher) Poll(ctx context.Context) {
	profiles := w.cfg.ActiveProfiles()
	settings := w.cfg.Get()

	qp := profilesBy(profiles, false)
	for _, nc := range w.q.All() {
		q, _ := settings.QbitByID(nc.ID)
		for cat, prof := range qp {
			if ctx.Err() != nil {
				return
			}
			ts, err := nc.Client.TorrentsInCategory(ctx, cat)
			if err != nil {
				w.problem("list:qbit:"+nc.ID+":"+cat, "could not read the %q category of %s: %v", cat, nc.Name, err)
				continue
			}
			items := make([]item, 0, len(ts))
			for _, t := range ts {
				content := t.ContentPath
				if content == "" && t.SavePath != "" {
					content = strings.TrimRight(t.SavePath, `/\`) + "/" + t.Name
				}
				items = append(items, item{id: t.Hash, name: t.Name, path: content, done: torrentDone(t)})
			}
			w.handle(ctx, "qbit", nc.ID, nc.Name, cat, prof, q.PathMap, items)
		}
	}

	sp := profilesBy(profiles, true)
	for _, nc := range w.sab.All() {
		sb, _ := settings.SabByID(nc.ID)
		for cat, prof := range sp {
			if ctx.Err() != nil {
				return
			}
			js, err := nc.Client.JobsInCategory(ctx, cat)
			if err != nil {
				w.problem("list:sab:"+nc.ID+":"+cat, "could not read the %q category of %s: %v", cat, nc.Name, err)
				continue
			}
			items := make([]item, 0, len(js))
			for _, j := range js {
				items = append(items, item{id: j.ID, name: j.Name, path: j.Storage, done: j.Done && j.Storage != ""})
			}
			w.handle(ctx, "sab", nc.ID, nc.Name, cat, prof, sb.PathMap, items)
		}
	}
}

// torrentDone says whether a torrent has all its data and can be read.
func torrentDone(t backend.Torrent) bool { return report.QbitDone(t.State, t.Progress) }

// item is a download as the watcher sees it, whichever client it is in.
type item struct {
	id, name, path string
	done           bool
}

// handle queues the finished downloads of one category that were not looked at before. The first
// time a category is watched, the downloads already finished in it are left alone: turning this
// on must not start transcoding a whole library.
func (w *Watcher) handle(ctx context.Context, kind, clientID, clientName, cat string, prof config.Profile, rules []pathmap.Rule, items []item) {
	first, err := w.st.FirstWatch(kind, clientID, cat)
	if err != nil {
		w.problem("db", "could not save what was watched: %v", err)
		return
	}
	for _, it := range items {
		if !it.done {
			continue
		}
		if seen, err := w.st.Handled(kind, clientID, it.id); err != nil || seen {
			continue
		}
		if first {
			if err := w.st.MarkHandled(kind, clientID, it.id); err != nil {
				w.problem("db", "could not save what was watched: %v", err)
			}
			continue
		}
		appPath, _ := pathmap.Map(rules, it.path)
		key := fmt.Sprintf("item:%s:%s:%s", kind, clientID, it.id)
		arrJSON := w.origin(ctx, it.id)
		if w.cfg.Engine().OnlyArrDownloads {
			claimed := arrJSON != ""
			if w.unclaimed(key, claimed) {
				log.Printf("watch: %q in %s finished; no connected app sent it, so it is left alone", it.name, clientName)
				if err := w.st.MarkHandled(kind, clientID, it.id); err != nil {
					w.problem("db", "could not save what was watched: %v", err)
				}
				continue
			}
			if !claimed {
				continue // still waiting for an app to claim it
			}
		}
		res, err := w.enq.EnqueueAuto(manual.AutoRequest{
			Profile: prof, Path: appPath, ClientKind: kind, ClientID: clientID,
			ItemID: it.id, ItemName: it.name, Category: cat, Arr: arrJSON,
		})
		if err != nil {
			hint := ""
			if appPath == it.path {
				hint = " (if " + clientName + " sees this folder under another path, add a folder mapping in Settings)"
			}
			w.problem(key, "%q in %s finished, but it could not be queued: %v%s", it.name, clientName, err, hint)
			continue
		}
		if res.Queued == 0 {
			log.Printf("watch: %q in %s finished; it has no video files to process", it.name, clientName)
		} else {
			log.Printf("watch: %q in %s finished; %d file(s) queued", it.name, clientName, res.Queued)
		}
		if err := w.st.MarkHandled(kind, clientID, it.id); err != nil {
			w.problem("db", "could not save what was watched: %v", err)
		}
	}
}

// origin asks the connected apps which of them sent a download, by its id, and returns what that
// app says about it as JSON ("" if none knows it). No category per app is needed for this.
func (w *Watcher) origin(ctx context.Context, downloadID string) string {
	o := w.Origins.Find(ctx, downloadID)
	if o == nil {
		return ""
	}
	b, _ := json.Marshal(o)
	return string(b)
}

// problem logs something that went wrong, at most once every ten minutes for the same thing.
func (w *Watcher) problem(key, format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.lastErr[key]; ok && time.Since(t) < 10*time.Minute {
		return
	}
	w.lastErr[key] = time.Now()
	log.Printf("watch: "+format, args...)
}
