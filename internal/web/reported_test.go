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
	off := newProfile("Movies", "holyarrs", "/out")
	off.Disabled = true // off until the test turns it on
	saved, err := cfg.SaveProfile(off)
	if err != nil {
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

	// switched off: the profile follows nothing, so its category's downloads are not listed
	if _, out := call(t, "GET", api+"/jobs", nil); len(out["jobs"].([]any)) != 0 {
		t.Fatalf("off: %v", out["_raw"])
	}

	// switched on: the real download fills the first 90% of the bar
	if _, err := cfg.SetProfileEnabled(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	j := first()
	if r, _ := j["reported"].(float64); math.Abs(r-0.45) > 1e-9 || j["progress"] != 0.5 || j["reportedState"] != "downloading" {
		t.Fatalf("on: %v", j)
	}
}
