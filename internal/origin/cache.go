package origin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A small cache on disk for what the connected apps say about a title (its poster and summary), so
// the Dashboard does not ask them again after a restart or for every episode of the same show.
// An entry is "<hash>.poster" (the content type on the first line, then the picture) or "<hash>.text".
type diskCache struct {
	dir    string
	mu     sync.Mutex
	flight map[string]*call // fetches under way, so one title is fetched once however many ask
}

type call struct {
	done chan struct{}
	data []byte
	ct   string
	err  error
}

func (c *diskCache) path(key, ext string) string {
	h := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(h[:16])+ext)
}

// get reads an entry; a hit counts as use, which keeps it from being pruned.
func (c *diskCache) get(key, ext string) (data []byte, ct string, ok bool) {
	if c == nil || c.dir == "" {
		return nil, "", false
	}
	p := c.path(key, ext)
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		return nil, "", false
	}
	if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
		now := time.Now()
		_ = os.Chtimes(p, now, now)
	}
	if ext == ".poster" {
		head, rest, found := strings.Cut(string(b), "\n")
		if !found {
			return nil, "", false
		}
		return []byte(rest), head, true
	}
	return b, "", true
}

func (c *diskCache) put(key, ext string, data []byte, ct string) {
	if c == nil || c.dir == "" || len(data) == 0 {
		return
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return
	}
	out := data
	if ext == ".poster" {
		out = append([]byte(strings.ReplaceAll(ct, "\n", " ")+"\n"), data...)
	}
	p := c.path(key, ext)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, out, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// do runs fetch once for a key however many callers ask at the same time.
func (c *diskCache) do(key string, fetch func() ([]byte, string, error)) ([]byte, string, error) {
	c.mu.Lock()
	if c.flight == nil {
		c.flight = map[string]*call{}
	}
	if f, ok := c.flight[key]; ok {
		c.mu.Unlock()
		<-f.done
		return f.data, f.ct, f.err
	}
	f := &call{done: make(chan struct{})}
	c.flight[key] = f
	c.mu.Unlock()
	f.data, f.ct, f.err = fetch()
	c.mu.Lock()
	delete(c.flight, key)
	c.mu.Unlock()
	close(f.done)
	return f.data, f.ct, f.err
}

// prune deletes the entries not used for maxAge and returns how many went.
func (c *diskCache) prune(maxAge time.Duration) int {
	if c == nil || c.dir == "" {
		return 0
	}
	files, err := os.ReadDir(c.dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, f := range files {
		info, err := f.Info()
		if err != nil || f.IsDir() || time.Since(info.ModTime()) < maxAge {
			continue
		}
		if os.Remove(filepath.Join(c.dir, f.Name())) == nil {
			n++
		}
	}
	return n
}

// SetCache keeps posters and summaries in dir, and prunes the ones unused for the time maxAge gives
// now and then until ctx ends.
func (r *Resolver) SetCache(ctx context.Context, dir string, maxAge func() time.Duration) {
	r.disk = &diskCache{dir: dir}
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			r.PruneCache(maxAge())
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// PruneCache deletes the cached posters and summaries not used for maxAge. It returns how many.
func (r *Resolver) PruneCache(maxAge time.Duration) int { return r.disk.prune(maxAge) }
