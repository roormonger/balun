package testutil

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
)

// FakeSab imitates just enough of the SABnzbd API for tests. Its API key is "real-sab-key".
type FakeSab struct {
	*httptest.Server
	mu         sync.Mutex
	Categories []string
	calls      []SabCall
}

// SabCall is one request the fake received.
type SabCall struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
}

// SabKey is the API key the fake accepts.
const SabKey = "real-sab-key"

// NewFakeSab starts a fake SABnzbd.
func NewFakeSab() *FakeSab {
	f := &FakeSab{Categories: []string{"*", "movies", "tv"}}
	h := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, SabCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Body: body})
		cats := append([]string(nil), f.Categories...)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "real_session=1") // must never reach the manager
		q := r.URL.Query()
		mode := q.Get("mode")
		if mode != "version" && q.Get("apikey") != SabKey {
			_, _ = w.Write([]byte(`{"status": false, "error": "API Key Incorrect"}`))
			return
		}
		switch mode {
		case "version":
			_, _ = w.Write([]byte(`{"version": "4.3.2"}`))
		case "get_cats":
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": cats})
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"slots": []map[string]any{
				{"nzo_id": "SABnzbd_nzo_1", "filename": "Show.S01E01.1080p", "status": "Downloading", "percentage": "42", "mb": "1000.00", "cat": "tv"},
				{"nzo_id": "SABnzbd_nzo_2", "filename": "Other.Thing", "status": "Downloading", "percentage": "10", "mb": "500.00", "cat": "other"},
			}}})
		case "history":
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": []map[string]any{
				{"nzo_id": "SABnzbd_nzo_3", "name": "Movie.2024.1080p", "status": "Completed", "bytes": 2147483648, "category": "movies", "storage": "/downloads/complete/movies/Movie.2024.1080p"},
				{"nzo_id": "SABnzbd_nzo_4", "name": "Broken.Release", "status": "Failed", "bytes": 100, "category": "movies"},
				{"nzo_id": "SABnzbd_nzo_5", "name": "Unrelated", "status": "Completed", "bytes": 100, "category": "other"},
			}}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "mode": mode})
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api", h)
	mux.HandleFunc("/sabnzbd/api", h)
	f.Server = httptest.NewServer(mux)
	return f
}

// Calls returns every request received so far.
func (f *FakeSab) Calls() []SabCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SabCall(nil), f.calls...)
}

// LastCall returns the most recent request.
func (f *FakeSab) LastCall() SabCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return SabCall{}
	}
	return f.calls[len(f.calls)-1]
}
