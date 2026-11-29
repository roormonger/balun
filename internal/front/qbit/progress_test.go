package qbit_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	"balun/internal/report"
	"balun/internal/store"
)

type jobs map[string]report.Item

func (j jobs) Item(kind, clientID, itemID string) report.Item { return j[itemID] }

func (j jobs) RemoveDownload(kind, clientID, itemID string) (bool, error) {
	return j[itemID].Published, nil
}

func TestReportedProgressIncludesTheTranscode(t *testing.T) {
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			_, _ = w.Write([]byte(`[
				{"hash":"dl","name":"Downloading","category":"tv","state":"downloading","progress":0.5,"size":1000,"amount_left":500,"extra_field":42,"dlspeed":900},
				{"hash":"enc","name":"Transcoding","category":"tv","state":"stalledUP","progress":1,"size":1000,"amount_left":0,"completion_on":1700000000},
				{"hash":"done","name":"Finished","category":"tv","state":"uploading","progress":1,"size":1000,"amount_left":0},
				{"hash":"other","name":"Other","category":"movies","state":"downloading","progress":0.5,"size":1000}
			]`))
		default:
			_, _ = w.Write([]byte("real"))
		}
	}))
	defer real.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, _ := config.Load(st)
	cfg.Update(func(s *config.Settings) {
		s.PutQbit(config.Qbit{URL: real.URL, Username: "admin", Password: "secret"})
		s.Emulated = config.EmulatedQbit{Username: "arr", Password: "pw"}
	})
	p := config.DefaultProfile()
	p.Name, p.Category = "TV", "tv"
	cfg.SaveProfile(p)
	e := cfg.Engine()
	e.AutoProcess = true
	cfg.SetEngine(e)
	st.MarkHandled("qbit", "qbittorrent", "done")

	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, jobs{
		"enc":  {Known: true, Active: true, Progress: 0.5},
		"done": {Known: true, Progress: 1},
	}))
	srv := httptest.NewServer(door)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, _ := c.PostForm(srv.URL+"/api/v2/auth/login", url.Values{"username": {"arr"}, "password": {"pw"}})
	resp.Body.Close()

	get := func() map[string]map[string]any {
		t.Helper()
		resp, err := c.Get(srv.URL + "/api/v2/torrents/info")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("not JSON: %s", raw)
		}
		out := map[string]map[string]any{}
		for _, x := range list {
			out[x["hash"].(string)] = x
		}
		return out
	}
	near := func(v any, want float64) bool {
		f, _ := v.(float64)
		return f > want-1e-9 && f < want+1e-9
	}

	got := get()
	if d := got["dl"]; !near(d["progress"], 0.45) || !near(d["amount_left"], 550) || d["state"] != "downloading" || d["extra_field"] != float64(42) {
		t.Fatalf("a download: the first 90%% of the bar, other fields kept: %v", d)
	}
	if d := got["enc"]; !near(d["progress"], 0.95) || d["state"] != "downloading" || !near(d["completion_on"], -1) || !near(d["amount_left"], 50) || !near(d["upspeed"], 0) {
		t.Fatalf("being transcoded: %v", d)
	}
	if d := got["done"]; d["state"] != "uploading" || !near(d["progress"], 1) {
		t.Fatalf("a finished transcode is the real client's own: %v", d)
	}
	if d := got["other"]; !near(d["progress"], 0.5) {
		t.Fatalf("a category without a profile is untouched: %v", d)
	}

	// switched off: everything is the real client's
	e.AutoProcess = false
	cfg.SetEngine(e)
	if d := get()["dl"]; !near(d["progress"], 0.5) {
		t.Fatalf("switched off: %v", d)
	}
}

func TestFinishedTranscodeIsReportedWithItsFilesAndRemovalKeepsTheOriginal(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Show.S01"), 0o755)
	os.WriteFile(filepath.Join(dir, "Show.S01", "Show.S01E01.mkv"), make([]byte, 1234), 0o644)
	version := "v5.0.1"
	var mu sync.Mutex
	var deletes []string
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			mu.Lock()
			defer mu.Unlock()
			_, _ = w.Write([]byte(version))
		case "/api/v2/torrents/info":
			_, _ = w.Write([]byte(`[
				{"hash":"pub","name":"Show.S01","category":"tv","state":"uploading","progress":1,"size":2000,"save_path":"/downloads","content_path":"/downloads/Show.S01"},
				{"hash":"plain","name":"Plain","category":"tv","state":"uploading","progress":1,"size":2000,"save_path":"/downloads","content_path":"/downloads/Plain"}]`))
		case "/api/v2/torrents/files":
			_, _ = w.Write([]byte(`[{"name":"Show.S01/original.mkv","size":2000}]`))
		case "/api/v2/torrents/properties":
			_, _ = w.Write([]byte(`{"save_path":"/downloads","seeding_time":5}`))
		case "/api/v2/torrents/delete":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			deletes = append(deletes, string(b))
			mu.Unlock()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer real.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, _ := config.Load(st)
	cfg.Update(func(s *config.Settings) {
		s.PutQbit(config.Qbit{URL: real.URL, Username: "admin", Password: "secret"})
		s.Emulated = config.EmulatedQbit{Username: "arr", Password: "pw"}
	})
	p := config.DefaultProfile()
	p.Name, p.Category = "TV", "tv"
	p.Paths.OutputDir, p.Paths.ReportedOutputDir = filepath.ToSlash(dir), "/data/transcoded"
	cfg.SaveProfile(p)
	e := cfg.Engine()
	e.AutoProcess = true
	cfg.SetEngine(e)
	st.MarkHandled("qbit", "qbittorrent", "plain")

	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, jobs{
		"pub": {Known: true, Progress: 1, Published: true, OutDir: filepath.ToSlash(dir), Top: "Show.S01", Files: []string{"Show.S01/Show.S01E01.mkv"}},
	}))
	srv := httptest.NewServer(door)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, _ := c.PostForm(srv.URL+"/api/v2/auth/login", url.Values{"username": {"arr"}, "password": {"pw"}})
	resp.Body.Close()
	get := func(path string) []byte {
		t.Helper()
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return b
	}
	torrents := func() map[string]map[string]any {
		var list []map[string]any
		if err := json.Unmarshal(get("/api/v2/torrents/info"), &list); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]any{}
		for _, x := range list {
			out[x["hash"].(string)] = x
		}
		return out
	}

	got := torrents()
	if d := got["pub"]; d["state"] != "stoppedUP" || d["progress"] != float64(1) || d["save_path"] != "/data/transcoded" || d["content_path"] != "/data/transcoded/Show.S01" || d["amount_left"] != float64(0) {
		t.Fatalf("finished transcode: %v", d)
	}
	if d := got["plain"]; d["state"] != "uploading" || d["content_path"] != "/downloads/Plain" {
		t.Fatalf("a download with nothing to report differently: %v", d)
	}
	var files []map[string]any
	if err := json.Unmarshal(get("/api/v2/torrents/files?hash=pub"), &files); err != nil || len(files) != 1 || files[0]["name"] != "Show.S01/Show.S01E01.mkv" || files[0]["size"] != float64(1234) || files[0]["progress"] != float64(1) {
		t.Fatalf("files: %v %v", files, err)
	}
	var other []map[string]any
	if json.Unmarshal(get("/api/v2/torrents/files?hash=plain"), &other); len(other) != 1 || other[0]["name"] != "Show.S01/original.mkv" {
		t.Fatalf("the real file list of a download we did not transcode: %v", other)
	}
	var props map[string]any
	if json.Unmarshal(get("/api/v2/torrents/properties?hash=pub"), &props); props["save_path"] != "/data/transcoded" || props["seeding_time"] != float64(5) {
		t.Fatalf("properties: %v", props)
	}

	// an older qBittorrent calls "stopped" paused
	mu.Lock()
	version = "v4.6.2"
	mu.Unlock()
	door2 := front.New(cfg, backend.NewProvider(cfg), st)
	door2.SetReporter(report.New(cfg, st, jobs{"pub": {Known: true, Progress: 1, Published: true, OutDir: dir, Top: "Show.S01"}}))
	srv2 := httptest.NewServer(door2)
	defer srv2.Close()
	c2 := &http.Client{}
	req, _ := http.NewRequest("POST", srv2.URL+"/api/v2/auth/login", strings.NewReader("username=arr&password=pw"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	lr, _ := c2.Do(req)
	cookies := lr.Cookies()
	lr.Body.Close()
	req, _ = http.NewRequest("GET", srv2.URL+"/api/v2/torrents/info", nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	ir, _ := c2.Do(req)
	var old []map[string]any
	json.NewDecoder(ir.Body).Decode(&old)
	ir.Body.Close()
	if old[0]["state"] != "pausedUP" {
		t.Fatalf("qBittorrent 4: %v", old[0]["state"])
	}

	// the app removes what it imported, and something else along with it: the original is not
	// deleted, the other one is, and the removed one is no longer listed
	del := func(hashes string) {
		resp, err := c.PostForm(srv.URL+"/api/v2/torrents/delete", url.Values{"hashes": {hashes}, "deleteFiles": {"true"}})
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("delete: %v %v", resp, err)
		}
		resp.Body.Close()
	}
	del("pub")
	mu.Lock()
	if len(deletes) != 0 {
		t.Fatalf("the real client was asked to delete the original: %v", deletes)
	}
	mu.Unlock()
	if _, there := torrents()["pub"]; there {
		t.Fatal("a removed download must not be listed again")
	}
	del("plain")
	mu.Lock()
	if len(deletes) != 1 || !strings.Contains(deletes[0], "hashes=plain") {
		t.Fatalf("a download we know nothing about is deleted for real: %v", deletes)
	}
	mu.Unlock()
}
