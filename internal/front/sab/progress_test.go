package sab_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	backend "balun/internal/backend/sab"
	"balun/internal/config"
	front "balun/internal/front/sab"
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
		switch r.URL.Query().Get("mode") {
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"noofslots":2,"noofslots_total":2,"slots":[
				{"nzo_id":"dl","filename":"Downloading","cat":"tv-usenet","status":"Downloading","percentage":"50","mb":"1000.00","mbleft":"500.00","timeleft":"0:10:00"},
				{"nzo_id":"other","filename":"Other","cat":"movies","status":"Downloading","percentage":"50","mb":"1000.00","mbleft":"500.00"}]}}`))
		case "history":
			_, _ = w.Write([]byte(`{"history":{"noofslots":4,"slots":[
				{"nzo_id":"enc","name":"Transcoding","category":"tv-usenet","status":"Completed","bytes":1048576000,"storage":"/dl/enc"},
				{"nzo_id":"done","name":"Finished","category":"tv-usenet","status":"Completed","bytes":1000,"storage":"/dl/done"},
				{"nzo_id":"bad","name":"Broken transcode","category":"tv-usenet","status":"Completed","bytes":1000,"storage":"/dl/bad"},
				{"nzo_id":"other2","name":"Other","category":"movies","status":"Completed","bytes":1000,"storage":"/dl/o"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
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
		s.PutSab(config.Sab{URL: real.URL, APIKey: "real"})
		s.EmulatedSab = config.EmulatedSab{APIKey: holyKey}
	})
	p := config.DefaultProfile()
	p.Name, p.SabCategory, p.Mode, p.OnFailure = "TV", "tv-usenet", config.ModeAuto, "fail_closed"
	cfg.SaveProfile(p)

	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, jobs{
		"enc":  {Known: true, Active: true, Progress: 0.5},
		"done": {Known: true, Progress: 1},
		"bad":  {Known: true, Failed: true, Progress: 1},
	}))
	srv := httptest.NewServer(door)
	defer srv.Close()

	get := func(mode string) map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api?output=json&apikey=" + holyKey + "&mode=" + mode)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("not JSON: %s", raw)
		}
		return m
	}
	byID := func(slots []any, key string) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, s := range slots {
			m := s.(map[string]any)
			out[m[key].(string)] = m
		}
		return out
	}

	q := get("queue")["queue"].(map[string]any)
	slots := byID(q["slots"].([]any), "nzo_id")
	if len(slots) != 3 || q["noofslots"] != float64(3) {
		t.Fatalf("the queue has the two downloads and the one being transcoded: %v", q)
	}
	if s := slots["dl"]; s["percentage"] != "45" || s["mbleft"] != "550.00" || s["timeleft"] != "0:10:00" {
		t.Fatalf("a download: %v", s)
	}
	// 1000 MB, the transcode half done: 90% + half of the last 10%
	if s := slots["enc"]; s["percentage"] != "95" || s["status"] != "Downloading" || s["mb"] != "1000.00" || s["mbleft"] != "50.00" || s["cat"] != "tv-usenet" {
		t.Fatalf("being transcoded: %v", s)
	}
	if s := slots["other"]; s["percentage"] != "50" {
		t.Fatalf("other category untouched: %v", s)
	}

	h := get("history")["history"].(map[string]any)
	hist := byID(h["slots"].([]any), "nzo_id")
	if _, there := hist["enc"]; there || len(hist) != 3 || h["noofslots"] != float64(3) {
		t.Fatalf("what is being transcoded is not in the history yet: %v", h)
	}
	if hist["done"]["status"] != "Completed" || hist["other2"]["status"] != "Completed" {
		t.Fatalf("finished ones stay: %v", hist)
	}
	if hist["bad"]["status"] != "Failed" || hist["bad"]["fail_message"] == "" {
		t.Fatalf("a failed transcode is held: %v", hist["bad"])
	}
}

func TestFinishedTranscodeIsReportedWithItsFolderAndRemovalIsPassedOn(t *testing.T) {
	var mu sync.Mutex
	var deletes []string
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("name") == "delete":
			mu.Lock()
			deletes = append(deletes, q.Get("mode")+":"+q.Get("value")+":"+q.Get("del_files"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":true}`))
		case q.Get("mode") == "history":
			_, _ = w.Write([]byte(`{"history":{"noofslots":3,"slots":[
				{"nzo_id":"pub","name":"Show","category":"tv-usenet","status":"Completed","storage":"/dl/Show","path":"/dl/Show"},
				{"nzo_id":"plain","name":"Plain","category":"tv-usenet","status":"Completed","storage":"/dl/Plain"},
				{"nzo_id":"gone","name":"Removed","category":"tv-usenet","status":"Completed","storage":"/dl/Gone"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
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
		s.PutSab(config.Sab{URL: real.URL, APIKey: "real"})
		s.EmulatedSab = config.EmulatedSab{APIKey: holyKey}
	})
	p := config.DefaultProfile()
	p.Name, p.SabCategory, p.Mode = "TV", "tv-usenet", config.ModeAuto
	p.Paths.OutputDir, p.Paths.ReportedOutputDir = "/transcoded", "/data/transcoded"
	cfg.SaveProfile(p)
	st.MarkHandled("sab", "sab", "plain")
	st.Hide("sab", "sab", "gone")

	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, jobs{
		"pub": {Known: true, Progress: 1, Published: true, OutDir: "/transcoded", Top: "Show", Files: []string{"Show/Show.mkv"}},
	}))
	srv := httptest.NewServer(door)
	defer srv.Close()
	call := func(query string) map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api?output=json&apikey=" + holyKey + "&" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("not JSON: %s", raw)
		}
		return m
	}

	h := call("mode=history")["history"].(map[string]any)
	slots := map[string]map[string]any{}
	for _, s := range h["slots"].([]any) {
		m := s.(map[string]any)
		slots[m["nzo_id"].(string)] = m
	}
	if len(slots) != 2 || h["noofslots"] != float64(2) {
		t.Fatalf("what the app removed is not listed: %v", h)
	}
	if s := slots["pub"]; s["status"] != "Completed" || s["storage"] != "/data/transcoded/Show" || s["path"] != "/data/transcoded/Show" {
		t.Fatalf("finished transcode: %v", s)
	}
	if s := slots["plain"]; s["storage"] != "/dl/Plain" {
		t.Fatalf("a download with nothing to report differently: %v", s)
	}

	// removing what was imported goes on to SABnzbd too (a finished NZB has nothing to seed), and the
	// app's results are gone from the listing either way
	call("mode=history&name=delete&del_files=1&value=pub")
	call("mode=history&name=delete&del_files=1&value=pub,plain")
	mu.Lock()
	defer mu.Unlock()
	if len(deletes) != 2 || deletes[0] != "history:pub:1" || deletes[1] != "history:pub,plain:1" {
		t.Fatalf("what the real SABnzbd was asked to delete: %v", deletes)
	}

	// The connected app clears a finished job without its files (del_files=0). When the download
	// is one this app made results for, the files go too: the imported copy is the result.
	// A request that also names a download this app did nothing for is left as it was asked.
	mu.Unlock()
	call("mode=history&name=delete&del_files=0&value=pub")
	call("mode=history&name=delete&del_files=0&value=plain")
	call("mode=history&name=delete&del_files=0&value=pub,plain")
	call("mode=queue&name=delete&del_files=0&value=pub")
	mu.Lock()
	want := []string{"history:pub:1", "history:pub,plain:1", "history:pub:1", "history:plain:0", "history:pub,plain:0", "queue:pub:0"}
	if len(deletes) != len(want) {
		t.Fatalf("what the real SABnzbd was asked to delete: %v", deletes)
	}
	for i := range want {
		if deletes[i] != want[i] {
			t.Fatalf("delete %d: got %q, want %q (all: %v)", i, deletes[i], want[i], deletes)
		}
	}
}

// A download that is being transcoded must never be missing from both the queue and the history:
// the connected app takes that as "removed outside" and forgets it.
func TestTranscodingDownloadIsNeverMissingFromQueueAndHistory(t *testing.T) {
	var mu sync.Mutex
	listingFails := false
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		failing := listingFails
		mu.Unlock()
		q := r.URL.Query()
		if failing && q.Get("limit") == "500" { // how Balun lists a category
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		switch q.Get("mode") {
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"noofslots":0,"noofslots_total":0,"slots":[]}}`))
		case "history":
			_, _ = w.Write([]byte(`{"history":{"noofslots":1,"slots":[
				{"nzo_id":"enc","name":"Transcoding","category":"tv-usenet","status":"Completed","bytes":1048576000,"storage":"/dl/enc"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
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
		s.PutSab(config.Sab{URL: real.URL, APIKey: "real"})
		s.EmulatedSab = config.EmulatedSab{APIKey: holyKey}
	})
	p := config.DefaultProfile()
	p.Name, p.SabCategory, p.Mode = "TV", "tv-usenet", config.ModeAuto
	cfg.SaveProfile(p)

	state := jobs{"enc": {Known: true, Active: true, Progress: 0.9}}
	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, state))
	srv := httptest.NewServer(door)
	defer srv.Close()

	count := func(mode, key string) int {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api?output=json&apikey=" + holyKey + "&mode=" + mode)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("not JSON: %s", raw)
		}
		return len(m[key]["slots"].([]any))
	}
	if count("queue", "queue") != 1 || count("history", "history") != 0 {
		t.Fatal("being transcoded: in the queue, not in the history")
	}

	// SABnzbd cannot be listed for a moment: it stays in the queue.
	mu.Lock()
	listingFails = true
	mu.Unlock()
	if count("queue", "queue") != 1 {
		t.Fatal("a download being transcoded dropped out of the queue when the listing failed")
	}
	mu.Lock()
	listingFails = false
	mu.Unlock()

	// The transcode ends between the app's history request and its queue request.
	if count("history", "history") != 0 {
		t.Fatal("still being transcoded")
	}
	state["enc"] = report.Item{Known: true, Published: true, OutDir: "/out", Top: "enc", Progress: 1}
	if count("queue", "queue") != 1 {
		t.Fatal("a download that just finished its transcode was in neither the queue nor the history")
	}
	if count("history", "history") != 1 {
		t.Fatal("a finished transcode is in the history")
	}
}

// A transcode that finishes does not move SABnzbd's history counter, so an app that asks only for
// changes would never be told about the finished download.
func TestHistoryIsReadInFullWhateverCounterTheAppHolds(t *testing.T) {
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("last_history_update") == "7" {
			_, _ = w.Write([]byte(`{"history":false}`))
			return
		}
		_, _ = w.Write([]byte(`{"history":{"noofslots":1,"last_history_update":7,"slots":[
			{"nzo_id":"enc","name":"Show","category":"tv-usenet","status":"Completed","storage":"/dl/Show"}]}}`))
	}))
	defer real.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, _ := config.Load(st)
	cfg.Update(func(s *config.Settings) {
		s.PutSab(config.Sab{URL: real.URL, APIKey: "real"})
		s.EmulatedSab = config.EmulatedSab{APIKey: holyKey}
	})
	p := config.DefaultProfile()
	p.Name, p.SabCategory, p.Mode = "TV", "tv-usenet", config.ModeAuto
	cfg.SaveProfile(p)

	state := jobs{"enc": {Known: true, Active: true, Progress: 0.5}}
	door := front.New(cfg, backend.NewProvider(cfg), st)
	door.SetReporter(report.New(cfg, st, state))
	srv := httptest.NewServer(door)
	defer srv.Close()

	history := func(query string) string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api?output=json&mode=history&apikey=" + holyKey + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return string(raw)
	}
	if h := history(""); strings.Contains(h, `"enc"`) {
		t.Fatalf("being transcoded: %s", h)
	}
	state["enc"] = report.Item{Known: true, Progress: 1, Published: true, OutDir: "/transcoded", Top: "Show"}
	if h := history("&last_history_update=7"); !strings.Contains(h, `"/transcoded/Show"`) {
		t.Fatalf("finished since the app last asked: %s", h)
	}
}
