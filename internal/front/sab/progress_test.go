package sab_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	backend "balun/internal/backend/sab"
	"balun/internal/config"
	front "balun/internal/front/sab"
	"balun/internal/report"
	"balun/internal/store"
)

type jobs map[string]report.Item

func (j jobs) Item(kind, clientID, itemID string) report.Item { return j[itemID] }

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
	p.Name, p.SabCategory = "TV", "tv-usenet"
	cfg.SaveProfile(p)
	e := cfg.Engine()
	e.AutoProcess = true
	e.Queue.FailurePolicy = "fail_closed"
	cfg.SetEngine(e)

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
