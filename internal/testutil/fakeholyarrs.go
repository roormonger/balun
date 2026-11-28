package testutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// HolyArrsKey is the API key the fake HolyArrs accepts.
const HolyArrsKey = "holyarrs-api-key-1234"

// FakeHolyArrs imitates the parts of the HolyArrs API this app reads. With a URL base of
// "/holyarrs" it answers only under that prefix, like a HolyArrs behind a reverse proxy.
type FakeHolyArrs struct {
	*httptest.Server
	mu           sync.Mutex
	ForbidRoutes map[string]bool // routes (without /api/v1) that answer 403, like a key without that scope
	keys         []string        // the X-Api-Key of every call
	paths        []string
}

// NewFakeHolyArrs starts a fake. base is "" or a URL base such as "/holyarrs".
func NewFakeHolyArrs(base string) *FakeHolyArrs {
	f := &FakeHolyArrs{ForbidRoutes: map[string]bool{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		if base != "" {
			if !strings.HasPrefix(path, base) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error": "not found"}`))
				return
			}
			path = strings.TrimPrefix(path, base)
		}
		f.mu.Lock()
		f.keys = append(f.keys, r.Header.Get("X-Api-Key"))
		f.paths = append(f.paths, r.URL.String())
		forbid := f.ForbidRoutes[strings.TrimPrefix(path, "/api/v1")]
		f.mu.Unlock()

		if !strings.HasPrefix(path, "/api/v1/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error": "not found"}`))
			return
		}
		if r.Header.Get("X-Api-Key") != HolyArrsKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error": "invalid API key"}`))
			return
		}
		if forbid {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error": "this key cannot do that"}`))
			return
		}
		switch strings.TrimPrefix(path, "/api/v1") {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "version": "1.2.3"})
		case "/downloads", "/imports", "/events":
			_, _ = w.Write([]byte(`[]`))
		case "/settings/downloaders", "/settings/import-folders":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error": "no such route"}`))
		}
	}))
	return f
}

// Keys returns the X-Api-Key header of every call received.
func (f *FakeHolyArrs) Keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

// URLs returns the full request URL (path and query) of every call received.
func (f *FakeHolyArrs) URLs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}
