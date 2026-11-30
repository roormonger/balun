package web_test

import "testing"

func TestJobsAtOnceHasItsOwnRoute(t *testing.T) {
	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	if code, out := call(t, "GET", api+"/queue", nil); code != 200 || out["limit"] != float64(2) {
		t.Fatalf("default: %d %v", code, out["_raw"])
	}
	if code, out := call(t, "PUT", api+"/queue", map[string]int{"limit": 4}); code != 200 || out["limit"] != float64(4) || cfg.Engine().Queue.Concurrency != 4 {
		t.Fatalf("set: %d %v", code, out["_raw"])
	}
	if code, _ := call(t, "PUT", api+"/queue", map[string]int{"limit": 0}); code != 400 {
		t.Fatalf("zero: %d", code)
	}
	if code, _ := call(t, "PUT", api+"/queue", map[string]int{"limit": 9}); code != 400 {
		t.Fatalf("too many: %d", code)
	}
	// the progress split still goes through the engine, and the working folder cannot be changed that way
	eng := cfg.Engine()
	eng.WorkDir = "/elsewhere"
	eng.Progress.DownloadShare = 0.8
	before := cfg.Engine().WorkDir
	if code, _ := call(t, "PUT", api+"/engine", eng); code != 200 || cfg.Engine().WorkDir != before || cfg.Engine().Progress.DownloadShare != 0.8 {
		t.Fatalf("engine: work dir %q", cfg.Engine().WorkDir)
	}
}
