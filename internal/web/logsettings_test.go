package web_test

import (
	"fmt"
	"testing"
	"time"

	"holytranscode/internal/store"
)

func TestLogSettingsAndPurging(t *testing.T) {
	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	st := testStores[srv.URL]

	code, out := call(t, "GET", api+"/logs/settings", nil)
	if code != 200 || out["settings"].(map[string]any)["maxItems"] != float64(500) || out["settings"].(map[string]any)["maxAgeDays"] != float64(0) {
		t.Fatalf("defaults: %d %v", code, out["_raw"])
	}
	if out["stats"].(map[string]any)["jobs"] != float64(0) {
		t.Fatalf("stats: %v", out["stats"])
	}

	// four finished jobs' logs, at increasing ages
	now := time.Now().UnixMilli()
	for i, ageDays := range []int64{9, 6, 3, 1} {
		key := fmt.Sprintf("manual-%d", 101+i)
		st.AddJobEvent(key, store.LevelInfo, "queue", "queued")
		st.AddJobEvent(key, store.LevelInfo, "result", "done")
		st.SetEventTimesForTest(key, now-ageDays*86400_000)
	}
	_, out = call(t, "GET", api+"/logs/settings", nil)
	if s := out["stats"].(map[string]any); s["jobs"] != float64(4) || s["lines"] != float64(8) {
		t.Fatalf("stats: %v", s)
	}

	// keep only the newest 3: the oldest log goes, right away
	code, out = call(t, "PUT", api+"/logs/settings", map[string]int{"maxItems": 3, "maxAgeDays": 0})
	if code != 200 || out["purged"] != float64(1) || out["stats"].(map[string]any)["jobs"] != float64(3) {
		t.Fatalf("keep 3: %d %v", code, out["_raw"])
	}
	if ev, _ := st.ListJobEvents("manual-101"); len(ev) != 0 {
		t.Fatal("the oldest log should have been deleted first")
	}
	if ev, _ := st.ListJobEvents("manual-104"); len(ev) != 2 {
		t.Fatal("the newest log must stay")
	}

	// logs older than 4 days go (manual-102 is 6 days old), whatever the count says
	code, out = call(t, "PUT", api+"/logs/settings", map[string]int{"maxItems": 0, "maxAgeDays": 4})
	if code != 200 || out["purged"] != float64(1) || out["stats"].(map[string]any)["jobs"] != float64(2) {
		t.Fatalf("older than 4 days: %d %v", code, out["_raw"])
	}

	// both off: nothing is ever purged, and the purge button does nothing
	call(t, "PUT", api+"/logs/settings", map[string]int{"maxItems": 0, "maxAgeDays": 0})
	if _, out = call(t, "POST", api+"/logs/purge", nil); out["purged"] != float64(0) {
		t.Fatalf("no rules: %v", out["_raw"])
	}

	// the purge button applies the saved rules
	call(t, "PUT", api+"/logs/settings", map[string]int{"maxItems": 1, "maxAgeDays": 0})
	if stats, _ := st.JobEventStats(); stats.Jobs != 1 {
		t.Fatalf("keep 1: %+v", stats)
	}

	// invalid values are refused with a message
	for _, bad := range []map[string]int{{"maxItems": -1}, {"maxAgeDays": 99999}} {
		if code, o := call(t, "PUT", api+"/logs/settings", bad); code != 400 || o["error"] == nil {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	if cfg.Logs().MaxItems != 1 {
		t.Fatal("a rejected save changed the settings")
	}
}
