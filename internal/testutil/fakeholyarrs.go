package testutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	// Downloaders are the downloaders this fake holds (as the API shows them, secret masked);
	// Bodies are the raw bodies received by POST and PUT /downloaders, newest last.
	Downloaders []map[string]any
	Bodies      []map[string]any
	// Tested are the bodies received by POST /downloaders/{id}/test.
	Tested []map[string]any
	nextID int64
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
			if f.downloaders(w, r, strings.TrimPrefix(path, "/api/v1")) {
				return
			}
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

// downloaders answers the /downloaders routes (list, add, change, test) and says whether it did.
func (f *FakeHolyArrs) downloaders(w http.ResponseWriter, r *http.Request, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case path == "/downloaders" && r.Method == http.MethodGet:
		list := f.Downloaders
		if list == nil {
			list = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"downloaders": list})
	case path == "/downloaders" && r.Method == http.MethodPost:
		var in map[string]any
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error": "bad body"}`))
			return true
		}
		f.Bodies = append(f.Bodies, in)
		f.nextID++
		d := mask(in)
		d["id"] = f.nextID
		f.Downloaders = append(f.Downloaders, d)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(d)
	case strings.HasPrefix(path, "/downloaders/") && strings.HasSuffix(path, "/test") && r.Method == http.MethodPost:
		// like HolyArrs: the body is the downloader's definition, and one without a name is refused
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if name, _ := in["name"].(string); name == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error": "give the Downloader a name of 1 to 80 characters"}`))
			return true
		}
		f.Tested = append(f.Tested, in)
		_, _ = w.Write([]byte(`{"ok": true, "message": "connected"}`))
	case strings.HasPrefix(path, "/downloaders/") && r.Method == http.MethodPut:
		var in map[string]any
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error": "bad body"}`))
			return true
		}
		f.Bodies = append(f.Bodies, in)
		id := strings.TrimPrefix(path, "/downloaders/")
		for i, d := range f.Downloaders {
			if strings.TrimSpace(fmtID(d["id"])) == id {
				nd := mask(in)
				nd["id"] = d["id"]
				f.Downloaders[i] = nd
				_ = json.NewEncoder(w).Encode(nd)
				return true
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error": "no such Downloader"}`))
	default:
		return false
	}
	return true
}

func mask(in map[string]any) map[string]any {
	d := map[string]any{}
	for k, v := range in {
		d[k] = v
	}
	delete(d, "secret")
	d["secret"] = "********"
	d["health"] = map[string]any{"state": "ok"}
	return d
}

func fmtID(v any) string {
	switch n := v.(type) {
	case int64:
		return strconv.FormatInt(n, 10)
	case float64:
		return strconv.FormatInt(int64(n), 10)
	}
	return ""
}
