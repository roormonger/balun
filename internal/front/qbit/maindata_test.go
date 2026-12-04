package qbit_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	"balun/internal/report"
	"balun/internal/store"
)

// Some apps (HolyArrs) follow torrents through the change feed instead of the list. The feed
// must say what the list says, also when only the transcode has moved on.
func TestChangeFeedSaysWhatTheListSays(t *testing.T) {
	var mu sync.Mutex
	rid, listFails := 0, false
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		const torrent = `"name":"Show.S01","category":"tv","state":"stalledUP","progress":1,"size":1000,"amount_left":0,"save_path":"/downloads/torrents","content_path":"/downloads/torrents/Show.S01","root_path":"/downloads/torrents/Show.S01"`
		const other = `"name":"Other","category":"movies","state":"stalledUP","progress":1,"size":10,"save_path":"/downloads/torrents"`
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v5.2.0"))
		case "/api/v2/torrents/info":
			if listFails {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`[{"hash":"a",` + torrent + `},{"hash":"b",` + other + `}]`))
		case "/api/v2/sync/maindata":
			rid++
			if r.URL.Query().Get("rid") == "0" {
				_, _ = w.Write([]byte(`{"rid":1,"full_update":true,"torrents":{"a":{` + torrent + `},"b":{` + other + `}},"server_state":{"dl_info_speed":5}}`))
				return
			}
			_, _ = w.Write([]byte(`{"rid":2}`)) // nothing changed in qBittorrent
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
	p.Name, p.Category, p.Mode = "TV", "tv", config.ModeAuto
	p.Paths.OutputDir, p.Paths.ReportedOutputDir = filepath.ToSlash(t.TempDir()), "/transcoded"
	cfg.SaveProfile(p)

	items := jobs{"a": {Known: true, Active: true, Progress: 0.5}}
	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, items))
	srv := httptest.NewServer(door)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, _ := c.PostForm(srv.URL+"/api/v2/auth/login", url.Values{"username": {"arr"}, "password": {"pw"}})
	resp.Body.Close()

	type feed struct {
		Rid      int                       `json:"rid"`
		Full     bool                      `json:"full_update"`
		Torrents map[string]map[string]any `json:"torrents"`
		Removed  []string                  `json:"torrents_removed"`
		Server   map[string]any            `json:"server_state"`
	}
	get := func(rid string) (int, feed) {
		t.Helper()
		resp, err := c.Get(srv.URL + "/api/v2/sync/maindata?rid=" + rid)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var f feed
		if resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, f
	}

	_, f := get("0")
	if a := f.Torrents["a"]; !f.Full || f.Rid != 1 || a["state"] != "downloading" || a["progress"].(float64) >= 1 || f.Server["dl_info_speed"] == nil {
		t.Fatalf("a full update while transcoding: %+v", f)
	}
	if b := f.Torrents["b"]; b["state"] != "stalledUP" || b["save_path"] != "/downloads/torrents" {
		t.Fatalf("a category without a profile is untouched: %v", b)
	}

	// the transcode finishes; nothing changes in qBittorrent
	items["a"] = report.Item{Known: true, Progress: 1, Published: true, OutDir: p.Paths.OutputDir, Top: "Show.S01", Files: []string{"Show.S01/e1.mkv"}}
	_, f = get("1")
	a := f.Torrents["a"]
	if a["state"] != "stoppedUP" || a["save_path"] != "/transcoded" || a["content_path"] != "/transcoded/Show.S01" || a["root_path"] != "/transcoded/Show.S01" {
		t.Fatalf("an update after the transcode: %v", a)
	}
	if a["category"] != "tv" || a["name"] != "Show.S01" || a["progress"].(float64) != 1 {
		t.Fatalf("the entry can be read by itself: %v", a)
	}
	if _, ok := f.Torrents["b"]; ok {
		t.Fatalf("an unchanged torrent of another category is not added: %+v", f)
	}

	// the app removed the results: the torrent is gone for it
	if err := st.Hide("qbit", "qbittorrent", "a"); err != nil {
		t.Fatal(err)
	}
	_, f = get("0")
	if _, ok := f.Torrents["a"]; ok || len(f.Removed) != 1 || f.Removed[0] != "a" {
		t.Fatalf("a removed download: %+v", f)
	}

	// without the list the feed cannot be rewritten, and the real one is not sent on
	mu.Lock()
	listFails = true
	mu.Unlock()
	if code, _ := get("2"); code != http.StatusBadGateway {
		t.Fatalf("no list: HTTP %d", code)
	}
}
