package arr

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"balun/internal/config"
)

// Resolver finds which connected Sonarr or Radarr sent a download, and fetches its poster. What
// it learns is remembered, so asking again for the same download costs nothing.
type Resolver struct {
	cfg *config.Service

	mu     sync.Mutex
	found  map[string]*Origin   // a download an app claimed
	missed map[string]time.Time // when no app claimed it, so it is not asked again for a while
	logged map[string]time.Time
}

// NewResolver builds a resolver that reads the connected apps from cfg.
func NewResolver(cfg *config.Service) *Resolver {
	return &Resolver{cfg: cfg, found: map[string]*Origin{}, missed: map[string]time.Time{}, logged: map[string]time.Time{}}
}

const (
	missFor  = time.Minute
	maxKept  = 2000
	logEvery = 10 * time.Minute
)

// Find returns what the app that sent the download says about it, or nil when no connected app
// claims it (or none is connected).
func (r *Resolver) Find(ctx context.Context, downloadID string) *Origin {
	if downloadID == "" {
		return nil
	}
	r.mu.Lock()
	if o, ok := r.found[downloadID]; ok {
		r.mu.Unlock()
		return o
	}
	if t, ok := r.missed[downloadID]; ok && time.Since(t) < missFor {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	settings := r.cfg.Get()
	failed := false
	for _, kind := range []Kind{Sonarr, Radarr} {
		for _, a := range settings.Apps(string(kind)) {
			c, err := New(kind, a.URL, a.APIKey)
			if err != nil || a.APIKey == "" {
				continue
			}
			o, err := c.Lookup(ctx, downloadID)
			if err != nil {
				failed = true
				r.problem(a.Name, err)
				continue
			}
			if o == nil {
				continue
			}
			o.AppID, o.AppName = a.ID, a.Name
			r.mu.Lock()
			if len(r.found) >= maxKept {
				r.found = map[string]*Origin{}
			}
			r.found[downloadID] = o
			r.mu.Unlock()
			return o
		}
	}
	if !failed { // an app that did not answer is asked again next time
		r.mu.Lock()
		if len(r.missed) >= maxKept {
			r.missed = map[string]time.Time{}
		}
		r.missed[downloadID] = time.Now()
		r.mu.Unlock()
	}
	return nil
}

// Poster returns the poster of a series or movie in one of the connected apps.
func (r *Resolver) Poster(ctx context.Context, kind, appID string, mediaID int) ([]byte, string, error) {
	if kind != string(Sonarr) && kind != string(Radarr) {
		return nil, "", errors.New("no such app")
	}
	a, ok := r.cfg.Get().AppByID(kind, appID)
	if !ok {
		return nil, "", errors.New("no such app")
	}
	c, err := New(Kind(kind), a.URL, a.APIKey)
	if err != nil {
		return nil, "", err
	}
	return c.Poster(ctx, mediaID)
}

// problem logs that an app could not be asked, at most once every ten minutes per app.
func (r *Resolver) problem(app string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.logged[app]; ok && time.Since(t) < logEvery {
		return
	}
	r.logged[app] = time.Now()
	log.Printf("arr: could not ask %s about a download: %v", app, err)
}
