// Package cleanup deletes transcoded files from the output folder once they are in the library.
// The app that sent the download is asked what it imported; nothing is deleted on a guess, and
// nothing waits for the app to ask for a delete (for a torrent it may never do so).
package cleanup

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"balun/internal/arr"
	"balun/internal/config"
	"balun/internal/holyarrs"
	"balun/internal/origin"
	"balun/internal/pipeline"
	"balun/internal/store"
)

const (
	every = 2 * time.Minute
	// clockSlack is how far the app's clock may be behind this one for an import to still count
	// as made after the results were published.
	clockSlack = 2 * time.Minute
	logEvery   = 30 * time.Minute
)

// Origins says which connected app sent a download.
type Origins interface {
	Find(ctx context.Context, downloadID string) *origin.Origin
}

// Imported is a file an app says it imported.
type Imported struct {
	App    string
	Source string // the path the app took it from, as the app sees it
	At     time.Time
}

// Cleaner removes imported results.
type Cleaner struct {
	cfg     *config.Service
	st      *store.Store
	origins Origins
	logged  map[string]time.Time
}

// New builds a cleaner.
func New(cfg *config.Service, st *store.Store, origins Origins) *Cleaner {
	return &Cleaner{cfg: cfg, st: st, origins: origins, logged: map[string]time.Time{}}
}

// Start sweeps now and then until ctx ends. Each sweep does nothing while the setting is off.
func (c *Cleaner) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.Sweep(ctx)
			}
		}
	}()
}

// result is one video of a download that is still in the output folder, with its subtitle files.
type result struct {
	rel   string // relative to the output folder, with forward slashes
	subs  []string
	after time.Time // an import made before this was of something else
}

// Sweep deletes the results that were imported.
func (c *Cleaner) Sweep(ctx context.Context) {
	if !c.cfg.Engine().RemoveImported {
		return
	}
	list, err := c.st.ListPublished()
	if err != nil {
		c.problem("database", err)
		return
	}
	var holy []Imported
	asked := false
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		left := c.left(d)
		if len(left) == 0 {
			continue
		}
		jobs, err := c.st.ListAutoJobs(d.Kind, d.ClientID, d.ItemID)
		if err != nil {
			c.problem("database", err)
			continue
		}
		busy := false
		var originals []string
		for _, j := range jobs {
			busy = busy || j.Status == store.JobQueued || j.Status == store.JobRunning
			originals = append(originals, filepath.ToSlash(j.SrcPath))
		}
		if busy {
			continue
		}
		if !asked { // only when there is something to ask about
			holy, asked = c.fromHolyArrs(ctx), true
		}
		imports := append(c.fromArrs(ctx, d.ItemID), holy...)
		for _, r := range left {
			if i, ok := match(r, imports, originals); ok {
				c.remove(d, r, i)
			}
		}
	}
}

// left lists the videos of a download that are still there.
func (c *Cleaner) left(d store.PublishedDownload) []result {
	// without a folder of its own a file's name is all there is to match, which is not enough
	if d.Top == "" || d.OutDir == "" {
		return nil
	}
	var videos, subs []string
	for _, f := range d.Files {
		if !inside(d.OutDir, f) || !strings.Contains(f, "/") {
			continue
		}
		if pipeline.IsSubtitleFile(f) {
			subs = append(subs, f)
		} else {
			videos = append(videos, f)
		}
	}
	var out []result
	for _, v := range videos {
		st, err := os.Stat(filepath.Join(d.OutDir, filepath.FromSlash(v)))
		if err != nil || st.IsDir() {
			continue
		}
		r := result{rel: v, after: d.At}
		if r.after.IsZero() {
			r.after = st.ModTime()
		}
		stem := strings.TrimSuffix(v, filepath.Ext(v)) + "."
		for _, s := range subs {
			if strings.HasPrefix(s, stem) {
				r.subs = append(r.subs, s)
			}
		}
		out = append(out, r)
	}
	return out
}

func inside(dir, rel string) bool {
	r, err := filepath.Rel(dir, filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil && r != "." && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// match finds the import of a result. The app sees the folders under its own names, so the part
// both know is compared: the path inside the output folder.
func match(r result, imports []Imported, originals []string) (Imported, bool) {
	for _, i := range imports {
		src := strings.ReplaceAll(i.Source, `\`, "/")
		if !strings.HasSuffix(src, "/"+r.rel) || i.At.Before(r.after.Add(-clockSlack)) {
			continue
		}
		// A download whose names did not change in the transcode has the same path inside its own
		// folder. An import from a folder named like that one's was of the original, not of this.
		tail := lastParts(src, strings.Count(r.rel, "/")+2)
		original := false
		for _, o := range originals {
			original = original || lastParts(o, strings.Count(r.rel, "/")+2) == tail
		}
		if !original {
			return i, true
		}
	}
	return Imported{}, false
}

func lastParts(p string, n int) string {
	parts := strings.Split(p, "/")
	if len(parts) > n {
		parts = parts[len(parts)-n:]
	}
	return strings.Join(parts, "/")
}

// remove deletes a video, its subtitle files, and the folders that leaves empty.
func (c *Cleaner) remove(d store.PublishedDownload, r result, i Imported) {
	for _, rel := range append([]string{r.rel}, r.subs...) {
		p := filepath.Join(d.OutDir, filepath.FromSlash(rel))
		if err := os.Remove(p); err != nil {
			if !os.IsNotExist(err) {
				c.problem("remove "+p, err)
			}
			continue
		}
		log.Printf("cleanup: deleted %s: %s imported it (from %s)", p, i.App, i.Source)
	}
	top := filepath.Join(d.OutDir, filepath.FromSlash(d.Top))
	for dir := filepath.Dir(filepath.Join(d.OutDir, filepath.FromSlash(r.rel))); inside(d.OutDir, filepath.ToSlash(mustRel(d.OutDir, dir))); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil || dir == top { // a folder that still holds something stays
			return
		}
	}
}

func mustRel(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return "."
	}
	return r
}

func (c *Cleaner) fromHolyArrs(ctx context.Context) []Imported {
	h := c.cfg.Get().HolyArrs
	if h.URL == "" || h.APIKey == "" {
		return nil
	}
	cl, err := holyarrs.New(h.URL, h.APIKey)
	if err != nil {
		c.problem("HolyArrs", err)
		return nil
	}
	list, err := cl.Placed(ctx)
	if err != nil {
		c.problem("HolyArrs", err)
		return nil
	}
	out := make([]Imported, len(list))
	for i, x := range list {
		out[i] = Imported{App: "HolyArrs", Source: x.Source, At: x.At}
	}
	return out
}

// fromArrs asks the Sonarr or Radarr that sent the download, if one did.
func (c *Cleaner) fromArrs(ctx context.Context, downloadID string) []Imported {
	o := c.origins.Find(ctx, downloadID)
	if o == nil || (o.App != string(arr.Sonarr) && o.App != string(arr.Radarr)) {
		return nil
	}
	a, ok := c.cfg.Get().AppByID(o.App, o.AppID)
	if !ok {
		return nil
	}
	cl, err := arr.New(arr.Kind(o.App), a.URL, a.APIKey)
	if err != nil {
		c.problem(a.Name, err)
		return nil
	}
	list, err := cl.Imports(ctx, downloadID)
	if err != nil {
		c.problem(a.Name, err)
		return nil
	}
	out := make([]Imported, len(list))
	for i, x := range list {
		out[i] = Imported{App: a.Name, Source: x.Source, At: x.At}
	}
	return out
}

// problem logs something that went wrong, at most every half hour for the same subject.
func (c *Cleaner) problem(subject string, err error) {
	if t, ok := c.logged[subject]; ok && time.Since(t) < logEvery {
		return
	}
	c.logged[subject] = time.Now()
	log.Printf("cleanup: %s: %v", subject, err)
}
