// Package testutil holds test helpers shared across packages.
package testutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// FakeQbit imitates just enough of the qBittorrent Web API for tests.
type FakeQbit struct {
	*httptest.Server
	mu         sync.Mutex
	sid        string
	logins     int
	Login204   bool     // answer a successful login with 204 No Content (set before use)
	SeenAuth   []string // the Authorization header of every authenticated call
	APIKey     string   // when set, "Authorization: Bearer <APIKey>" is accepted instead of a session
	Categories map[string]struct{}
	Added      []string // category of each /torrents/add
	LastAdd    string   // the "urls" field of the last add
}

// NewFakeQbit starts a fake with user "admin" / password "secret".
func NewFakeQbit() *FakeQbit {
	f := &FakeQbit{sid: "real-sid-1", Categories: map[string]struct{}{"holyarrs": {}, "other": {}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("username") != "admin" || r.FormValue("password") != "secret" {
			_, _ = w.Write([]byte("Fails."))
			return
		}
		f.mu.Lock()
		f.logins++
		sid := f.sid
		f.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/"})
		if f.Login204 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte("Ok."))
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			want := f.sid
			key := f.APIKey
			f.SeenAuth = append(f.SeenAuth, r.Header.Get("Authorization"))
			f.mu.Unlock()
			if key != "" && r.Header.Get("Authorization") == "Bearer "+key {
				h(w, r)
				return
			}
			if c, err := r.Cookie("SID"); err != nil || c.Value != want {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/v2/app/version", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v5.0.0"))
	}))
	mux.HandleFunc("/api/v2/torrents/categories", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		m := map[string]map[string]string{}
		for k := range f.Categories {
			m[k] = map[string]string{"name": k, "savePath": ""}
		}
		_ = json.NewEncoder(w).Encode(m)
	}))
	mux.HandleFunc("/api/v2/torrents/createCategory", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.Categories[r.FormValue("category")] = struct{}{}
		f.mu.Unlock()
	}))
	mux.HandleFunc("/api/v2/torrents/info", auth(func(w http.ResponseWriter, r *http.Request) {
		all := []map[string]any{
			{"hash": "abc", "name": "Movie.2024.1080p", "category": "holyarrs", "state": "downloading", "progress": 0.5, "size": 1000, "save_path": "/data/torrents", "content_path": "/data/torrents/Movie.2024.1080p"},
			{"hash": "def", "name": "Some.Linux.ISO", "category": "other", "state": "uploading", "progress": 1.0, "size": 2000},
			{"hash": "ghi", "name": "Sub.Category.Item", "category": "holyarrs/sub", "state": "downloading", "progress": 0.1, "size": 3000},
		}
		out := []map[string]any{}
		for _, t := range all {
			// like qBittorrent, the filter also matches sub-categories
			if c := r.URL.Query().Get("category"); c == "" || t["category"] == c || strings.HasPrefix(t["category"].(string), c+"/") {
				out = append(out, t)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	mux.HandleFunc("/api/v2/torrents/add", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		f.mu.Lock()
		f.Added = append(f.Added, r.FormValue("category"))
		f.LastAdd = r.FormValue("urls")
		f.mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	}))
	f.Server = httptest.NewServer(mux)
	return f
}

// ExpireSession invalidates the real client's session so the next call gets 403.
func (f *FakeQbit) ExpireSession(newSID string) {
	f.mu.Lock()
	f.sid = newSID
	f.mu.Unlock()
}

// LoginCount returns how many times a client logged in.
func (f *FakeQbit) LoginCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins
}

// AddedCategories returns the category of every /torrents/add received.
func (f *FakeQbit) AddedCategories() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Added...)
}

// LastAddURLs returns the "urls" field of the most recent add.
func (f *FakeQbit) LastAddURLs() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.LastAdd
}

// HasCategory reports whether the fake has the category.
func (f *FakeQbit) HasCategory(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.Categories[name]
	return ok
}

// Authorizations returns the Authorization header of every call that reached an
// authenticated endpoint.
func (f *FakeQbit) Authorizations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.SeenAuth...)
}
