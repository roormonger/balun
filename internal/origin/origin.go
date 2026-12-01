// Package origin tells which connected app sent a download and what it is for, so the Dashboard
// can show the title's poster. A download is found by its id (the torrent hash or the SABnzbd job
// id), which every app keeps. HolyArrs is asked first (one list covers all its downloads); if it
// does not know the download, each connected Sonarr and Radarr is asked. The poster is then
// fetched from the app that sent it.
package origin

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"balun/internal/arr"
	"balun/internal/config"
	"balun/internal/holyarrs"
)

// Origin is what the app that sent a download says about it.
type Origin struct {
	App         string   `json:"app"` // holyarrs | sonarr | radarr
	AppID       string   `json:"appId"`
	AppName     string   `json:"appName"`
	MediaID     int      `json:"mediaId"` // the show or movie in that app
	Kind        string   `json:"kind,omitempty"`
	Title       string   `json:"title"`
	Year        int      `json:"year,omitempty"`
	Season      int      `json:"season,omitempty"`
	Episodes    []string `json:"episodes,omitempty"` // "S01E02 Name"
	Release     string   `json:"release,omitempty"`  // the release that was grabbed
	Source      string   `json:"source,omitempty"`   // the indexer
	RequestedBy string   `json:"requestedBy,omitempty"`
}

const (
	refreshAfter = 10 * time.Second // how old HolyArrs' list may be before it is read again
	retryAfter   = 3 * time.Second  // how soon it is read again when a download is not in it
	missFor      = time.Minute      // how long a download no app knows is left alone
	maxKept      = 2000
	logEvery     = 10 * time.Minute
)

// Resolver finds the origin of downloads and fetches posters. Answers are remembered.
type Resolver struct {
	cfg *config.Service

	mu       sync.Mutex
	holy     map[string]*Origin // HolyArrs' downloads, by lowercase id
	holyRead time.Time
	found    map[string]*Origin   // downloads a Sonarr or Radarr claimed
	missed   map[string]time.Time // when no Sonarr or Radarr claimed one
	posters  map[int]string       // HolyArrs title id -> where it serves the poster
	logged   map[string]time.Time

	overviews map[string]string // app/appId/mediaId -> summary
	disk      *diskCache        // posters and summaries kept across restarts (nil: not kept)
}

// NewResolver builds a resolver that reads the connected apps from cfg.
func NewResolver(cfg *config.Service) *Resolver {
	return &Resolver{cfg: cfg, found: map[string]*Origin{}, missed: map[string]time.Time{}, posters: map[int]string{}, logged: map[string]time.Time{}, overviews: map[string]string{}}
}

// Find returns the origin of a download, or nil when no connected app knows it.
func (r *Resolver) Find(ctx context.Context, downloadID string) *Origin {
	if downloadID == "" {
		return nil
	}
	if o := r.findHolyArrs(ctx, strings.ToLower(downloadID)); o != nil {
		return o
	}
	return r.findArr(ctx, downloadID)
}

func (r *Resolver) findHolyArrs(ctx context.Context, key string) *Origin {
	r.mu.Lock()
	age := time.Since(r.holyRead)
	o, ok := r.holy[key]
	r.mu.Unlock()
	if ok && age < refreshAfter || !ok && age < retryAfter {
		return o
	}
	h := r.cfg.Get().HolyArrs
	if h.URL == "" || h.APIKey == "" {
		return o
	}
	c, err := holyarrs.New(h.URL, h.APIKey)
	if err != nil {
		return o
	}
	list, err := c.Origins(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.holyRead = time.Now() // also after a failure: do not hammer a HolyArrs that is down
	if err != nil {
		r.problem("HolyArrs", err)
		return r.holy[key]
	}
	r.holy = make(map[string]*Origin, len(list))
	for id, h := range list {
		r.holy[id] = &Origin{App: "holyarrs", AppID: "holyarrs", AppName: "HolyArrs", MediaID: h.TitleID, Kind: h.Kind,
			Title: h.Title, Year: h.Year, Season: h.Season, Episodes: h.Episodes, Release: h.Release, Source: h.Source, RequestedBy: h.RequestedBy}
	}
	return r.holy[key]
}

func (r *Resolver) findArr(ctx context.Context, downloadID string) *Origin {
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
	for _, kind := range []arr.Kind{arr.Sonarr, arr.Radarr} {
		for _, a := range settings.Apps(string(kind)) {
			c, err := arr.New(kind, a.URL, a.APIKey)
			if err != nil || a.APIKey == "" {
				continue
			}
			ao, err := c.Lookup(ctx, downloadID)
			if err != nil {
				failed = true
				r.mu.Lock()
				r.problem(a.Name, err)
				r.mu.Unlock()
				continue
			}
			if ao == nil {
				continue
			}
			o := &Origin{App: string(kind), AppID: a.ID, AppName: a.Name, MediaID: ao.MediaID, Title: ao.Title, Year: ao.Year,
				Season: ao.Season, Episodes: ao.Episodes, Release: ao.Release, Source: ao.Indexer}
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

// Poster returns the poster of a show or movie from the app that sent the download. A poster is
// fetched once and kept on disk.
func (r *Resolver) Poster(ctx context.Context, app, appID string, mediaID int) ([]byte, string, error) {
	key := "poster/" + app + "/" + appID + "/" + strconv.Itoa(mediaID)
	if b, ct, ok := r.disk.get(key, ".poster"); ok {
		return b, ct, nil
	}
	return r.disk.do(key, func() ([]byte, string, error) {
		b, ct, err := r.fetchPoster(ctx, app, appID, mediaID)
		if err == nil {
			r.disk.put(key, ".poster", b, ct)
		}
		return b, ct, err
	})
}

func (r *Resolver) fetchPoster(ctx context.Context, app, appID string, mediaID int) ([]byte, string, error) {
	switch app {
	case "holyarrs":
		h := r.cfg.Get().HolyArrs
		c, err := holyarrs.New(h.URL, h.APIKey)
		if err != nil {
			return nil, "", errors.New("HolyArrs is not connected")
		}
		r.mu.Lock()
		path, ok := r.posters[mediaID]
		r.mu.Unlock()
		if !ok {
			if path, err = c.PosterPath(ctx, mediaID); err != nil {
				return nil, "", err
			}
			r.mu.Lock()
			if len(r.posters) > 5000 {
				r.posters = map[int]string{}
			}
			r.posters[mediaID] = path
			r.mu.Unlock()
		}
		return c.Image(ctx, path)
	case "sonarr", "radarr":
		a, ok := r.cfg.Get().AppByID(app, appID)
		if !ok {
			return nil, "", errors.New("no such app")
		}
		c, err := arr.New(arr.Kind(app), a.URL, a.APIKey)
		if err != nil {
			return nil, "", err
		}
		return c.Poster(ctx, mediaID)
	}
	return nil, "", errors.New("no such app")
}

// Overview returns the summary of a show or movie from the app that sent the download.
func (r *Resolver) Overview(ctx context.Context, app, appID string, mediaID int) (string, error) {
	key := app + "/" + appID + "/" + strconv.Itoa(mediaID)
	r.mu.Lock()
	s, ok := r.overviews[key]
	r.mu.Unlock()
	if ok {
		return s, nil
	}
	if b, _, ok := r.disk.get("overview/"+key, ".text"); ok {
		r.mu.Lock()
		r.overviews[key] = string(b)
		r.mu.Unlock()
		return string(b), nil
	}
	var err error
	switch app {
	case "holyarrs":
		h := r.cfg.Get().HolyArrs
		var c *holyarrs.Client
		if c, err = holyarrs.New(h.URL, h.APIKey); err != nil {
			return "", errors.New("HolyArrs is not connected")
		}
		s, err = c.Overview(ctx, mediaID)
	case "sonarr", "radarr":
		a, found := r.cfg.Get().AppByID(app, appID)
		if !found {
			return "", errors.New("no such app")
		}
		var c *arr.Client
		if c, err = arr.New(arr.Kind(app), a.URL, a.APIKey); err != nil {
			return "", err
		}
		s, err = c.Overview(ctx, mediaID)
	default:
		return "", errors.New("no such app")
	}
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if len(r.overviews) > 5000 {
		r.overviews = map[string]string{}
	}
	r.overviews[key] = s
	r.mu.Unlock()
	r.disk.put("overview/"+key, ".text", []byte(s), "")
	return s, nil
}

// problem logs that an app could not be asked, at most once every ten minutes per app. The caller
// holds the lock.
func (r *Resolver) problem(app string, err error) {
	if t, ok := r.logged[app]; ok && time.Since(t) < logEvery {
		return
	}
	r.logged[app] = time.Now()
	log.Printf("origin: could not ask %s about a download: %v", app, err)
}
