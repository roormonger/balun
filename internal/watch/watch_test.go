package watch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/manual"
	"balun/internal/pathmap"
	"balun/internal/store"
)

// fakeClient is a qBittorrent whose torrents the test controls.
type fakeClient struct {
	*httptest.Server
	mu       sync.Mutex
	torrents []map[string]any
}

func newFakeClient(t *testing.T) *fakeClient {
	f := &fakeClient{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(f.torrents)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeClient) set(ts ...map[string]any) {
	f.mu.Lock()
	f.torrents = ts
	f.mu.Unlock()
}

func torrent(hash, state string, progress float64) map[string]any {
	return map[string]any{"hash": hash, "name": "Name." + hash, "category": "tv", "state": state, "progress": progress,
		"save_path": "/data/torrents", "content_path": "/data/torrents/Name." + hash}
}

type fakeEnqueuer struct {
	reqs   []manual.AutoRequest
	result manual.EnqueueResult
	err    error
}

func (e *fakeEnqueuer) EnqueueAuto(r manual.AutoRequest) (manual.EnqueueResult, error) {
	if e.err != nil {
		return manual.EnqueueResult{}, e.err
	}
	e.reqs = append(e.reqs, r)
	return e.result, nil
}

func setup(t *testing.T, fake *fakeClient) (*Watcher, *fakeEnqueuer, *config.Service) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Update(func(s *config.Settings) {
		s.PutQbit(config.Qbit{URL: fake.URL, Username: "admin", Password: "secret", PathMap: []pathmap.Rule{{Client: "/data/torrents", App: "/downloads"}}})
	}); err != nil {
		t.Fatal(err)
	}
	p := config.DefaultProfile()
	p.Name, p.Category, p.Mode, p.Disabled = "TV", "tv", config.ModeAuto, true // off until a test turns it on
	if _, err := cfg.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	enq := &fakeEnqueuer{result: manual.EnqueueResult{Queued: 1}}
	return New(cfg, st, enq, backend.NewProvider(cfg), sabbackend.NewProvider(cfg)), enq, cfg
}

func TestOffByDefault(t *testing.T) {
	fake := newFakeClient(t)
	w, enq, _ := setup(t, fake)
	fake.set(torrent("a", "uploading", 1))
	w.Poll(context.Background())
	w.Poll(context.Background())
	if len(enq.reqs) != 0 {
		t.Fatalf("queued while switched off: %v", enq.reqs)
	}
	// and switching it on later does not count that as the first look
	turnOn(t, w.cfg)
	w.Poll(context.Background())
	if len(enq.reqs) != 0 {
		t.Fatal("the first look after switching on only notes what is already finished")
	}
}

func TestFinishedDownloadsAreQueuedOnceAndOldOnesLeftAlone(t *testing.T) {
	fake := newFakeClient(t)
	w, enq, cfg := setup(t, fake)
	turnOn(t, cfg)
	ctx := context.Background()

	// one was finished before the first look, one is still downloading
	fake.set(torrent("old", "stalledUP", 1), torrent("new", "downloading", 0.4))
	w.Poll(ctx)
	if len(enq.reqs) != 0 {
		t.Fatalf("the old one must be left alone: %v", enq.reqs)
	}

	// still downloading, then checking its data, then finished
	fake.set(torrent("old", "stalledUP", 1), torrent("new", "checkingUP", 1))
	w.Poll(ctx)
	if len(enq.reqs) != 0 {
		t.Fatal("a torrent that is being checked is not finished")
	}
	fake.set(torrent("old", "stalledUP", 1), torrent("new", "uploading", 1))
	w.Poll(ctx)
	w.Poll(ctx)
	if len(enq.reqs) != 1 {
		t.Fatalf("want it queued exactly once, got %d", len(enq.reqs))
	}
	r := enq.reqs[0]
	if r.ItemID != "new" || r.ClientKind != "qbit" || r.Category != "tv" || r.Profile.Name != "TV" || r.Path != "/downloads/Name.new" {
		t.Fatalf("request: %+v", r)
	}
}

func TestAProblemIsRetriedAndNothingToDoIsRemembered(t *testing.T) {
	fake := newFakeClient(t)
	w, enq, cfg := setup(t, fake)
	turnOn(t, cfg)
	ctx := context.Background()
	fake.set()
	w.Poll(ctx) // the first look: nothing yet

	fake.set(torrent("a", "uploading", 1))
	enq.err = errors.New("cannot read the folder")
	w.Poll(ctx)
	enq.err = nil
	w.Poll(ctx)
	if len(enq.reqs) != 1 {
		t.Fatalf("a download that could not be queued must be tried again: %d", len(enq.reqs))
	}

	// no video files in it: handled, and not asked about again
	enq.result = manual.EnqueueResult{}
	fake.set(torrent("a", "uploading", 1), torrent("b", "uploading", 1))
	w.Poll(ctx)
	w.Poll(ctx)
	if len(enq.reqs) != 2 {
		t.Fatalf("b must be looked at once: %d", len(enq.reqs))
	}
}

// turnOn switches every profile on.
func turnOn(t *testing.T, cfg *config.Service) {
	t.Helper()
	for _, p := range cfg.Profiles() {
		if _, err := cfg.SetProfileEnabled(p.ID, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOnlyArrDownloadsLeavesUnclaimedOnesAlone(t *testing.T) {
	fake := newFakeClient(t)
	w, enq, cfg := setup(t, fake)
	turnOn(t, cfg)
	e := cfg.Engine()
	e.OnlyArrDownloads = true
	if err := cfg.SetEngine(e); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	fake.set(torrent("old", "stalledUP", 1))
	w.Poll(ctx) // the first look only notes what is finished
	fake.set(torrent("old", "stalledUP", 1), torrent("stray", "uploading", 1))
	w.Poll(ctx)
	w.Poll(ctx)
	if len(enq.reqs) != 0 {
		t.Fatalf("no app knows it: it waits and is not queued yet: %v", enq.reqs)
	}
	// once the wait is over it is left alone for good
	w.mu.Lock()
	for k := range w.waiting {
		w.waiting[k] = time.Now().Add(-2 * claimWait)
	}
	w.mu.Unlock()
	w.Poll(ctx)
	e.OnlyArrDownloads = false
	if err := cfg.SetEngine(e); err != nil {
		t.Fatal(err)
	}
	w.Poll(ctx)
	if len(enq.reqs) != 0 {
		t.Fatalf("it was given up on, so it stays unprocessed: %v", enq.reqs)
	}
}
