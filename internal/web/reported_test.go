package web_test

import (
	"math"
	"testing"
)

// The Dashboard's download list shows what Sonarr and Radarr are told next to the real progress.
func TestJobsShowTheReportedProgress(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	if _, err := cfg.SaveProfile(newProfile("Movies", "holyarrs", "/out")); err != nil {
		t.Fatal(err)
	}
	first := func() map[string]any {
		t.Helper()
		_, out := call(t, "GET", api+"/jobs", nil)
		jobs := out["jobs"].([]any)
		if len(jobs) != 1 {
			t.Fatalf("jobs: %v", out["_raw"])
		}
		return jobs[0].(map[string]any)
	}

	// switched off: the apps get the real one
	if j := first(); j["progress"] != 0.5 || j["reported"] != nil || j["reportedState"] != "passthrough" {
		t.Fatalf("off: %v", j)
	}

	// switched on: the real download fills the first 90% of the bar
	e := cfg.Engine()
	e.AutoProcess = true
	if err := cfg.SetEngine(e); err != nil {
		t.Fatal(err)
	}
	j := first()
	if r, _ := j["reported"].(float64); math.Abs(r-0.45) > 1e-9 || j["progress"] != 0.5 || j["reportedState"] != "downloading" {
		t.Fatalf("on: %v", j)
	}
}
