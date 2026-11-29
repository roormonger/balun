package qbit_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	"balun/internal/report"
	"balun/internal/store"
)

type jobs map[string]report.Item

func (j jobs) Item(kind, clientID, itemID string) report.Item { return j[itemID] }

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
