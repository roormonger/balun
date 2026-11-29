package store_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"balun/internal/store"
)

func open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestJobEventsKeepOrderPerJobAndAreCapped(t *testing.T) {
	st := open(t)
	st.AddJobEvent("manual-1", store.LevelInfo, "queue", "queued")
	st.AddJobEvent("manual-2", store.LevelInfo, "queue", "other job")
	st.AddJobEvent("manual-1", store.LevelError, "encode", "boom")

	ev, err := st.ListJobEvents("manual-1")
	if err != nil || len(ev) != 2 || ev[0].Message != "queued" || ev[1].Level != store.LevelError || ev[0].TS == 0 {
		t.Fatalf("events: %+v %v", ev, err)
	}
	if none, _ := st.ListJobEvents("manual-9"); none == nil || len(none) != 0 {
		t.Fatalf("an unknown job has an empty (non-nil) log: %v", none)
	}

	// a runaway job keeps only its newest lines, and the other job is untouched
	for i := 0; i < 700; i++ {
		st.AddJobEvent("manual-3", store.LevelInfo, "encode", fmt.Sprintf("line %d", i))
	}
	ev, _ = st.ListJobEvents("manual-3")
	if len(ev) != 500 || ev[len(ev)-1].Message != "line 699" || ev[0].Message != "line 200" {
		t.Fatalf("cap: %d first %q last %q", len(ev), ev[0].Message, ev[len(ev)-1].Message)
	}
	if other, _ := st.ListJobEvents("manual-2"); len(other) != 1 {
		t.Fatal("trimming touched another job")
	}

	st.DeleteJobEvents("manual-1")
	if ev, _ = st.ListJobEvents("manual-1"); len(ev) != 0 {
		t.Fatal("delete did not remove the log")
	}
}

func TestManualJobRoundTrip(t *testing.T) {
	st := open(t)
	j := store.ManualJob{Batch: "b", SrcPath: "/a/b.mkv", ProfileName: "P", ProfileJSON: "{}", Mode: "output", OutDir: "/o"}
	if err := st.AddManualJob(&j); err != nil || j.ID == 0 || j.Status != store.JobQueued {
		t.Fatalf("add: %+v %v", j, err)
	}
	j.Status, j.Note = store.JobFailed, "x"
	if err := st.UpdateManualJob(j); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetManualJob(j.ID)
	if err != nil || got.Status != store.JobFailed || got.Note != "x" || got.SrcPath != "/a/b.mkv" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := st.GetManualJob(999); err != store.ErrNoJob {
		t.Fatalf("missing job: %v", err)
	}
	if n, _ := st.DeleteFinishedManualJobs(); n != 1 {
		t.Fatalf("finished jobs cleared: %d", n)
	}
}

func TestPurgeJobEventsOldestFirstAndProtected(t *testing.T) {
	st := open(t)
	// four jobs; their last lines are at increasing times (written with explicit timestamps)
	for i, key := range []string{"manual-1", "manual-2", "manual-3", "manual-4"} {
		st.AddJobEvent(key, store.LevelInfo, "queue", "queued")
		st.AddJobEvent(key, store.LevelInfo, "result", "done")
		_ = i
	}
	set := func(key string, ts int64) { st.SetEventTimesForTest(key, ts) }
	now := int64(1_000_000_000_000)
	set("manual-1", now-10*86400_000) // 10 days old
	set("manual-2", now-5*86400_000)
	set("manual-3", now-2*86400_000)
	set("manual-4", now-1*86400_000)

	// keep the newest 3: only the oldest (manual-1) goes
	n, err := st.PurgeJobEvents(3, time.Time{}, nil)
	if err != nil || n != 1 {
		t.Fatalf("by count: %d %v", n, err)
	}
	if ev, _ := st.ListJobEvents("manual-1"); len(ev) != 0 {
		t.Fatal("the oldest log should be gone")
	}
	if ev, _ := st.ListJobEvents("manual-2"); len(ev) != 2 {
		t.Fatal("a newer log was removed")
	}

	// by age: older than 3 days. manual-2 is 5 days old but its job is still queued, so it is protected
	n, err = st.PurgeJobEvents(0, time.UnixMilli(now-3*86400_000), map[string]bool{"manual-2": true})
	if err != nil || n != 0 {
		t.Fatalf("protected log purged: %d %v", n, err)
	}
	n, _ = st.PurgeJobEvents(0, time.UnixMilli(now-3*86400_000), nil)
	if n != 1 {
		t.Fatalf("by age: %d", n)
	}
	if ev, _ := st.ListJobEvents("manual-2"); len(ev) != 0 {
		t.Fatal("manual-2 is older than 3 days")
	}

	// both rules off does nothing, and the stats count what is left
	if n, _ = st.PurgeJobEvents(0, time.Time{}, nil); n != 0 {
		t.Fatalf("no rules: %d", n)
	}
	stats, _ := st.JobEventStats()
	if stats.Jobs != 2 || stats.Lines != 4 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestStatsAddUp(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.Stats(); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	s.AddStats(map[string]int64{store.StatFiles: 1, store.StatBytesSaved: 500})
	s.AddStats(map[string]int64{store.StatFiles: 1, store.StatBytesSaved: -100, store.StatSubsRemoved: 41})
	got, _ := s.Stats()
	if got[store.StatFiles] != 2 || got[store.StatBytesSaved] != 400 || got[store.StatSubsRemoved] != 41 || got[store.StatAudioRemoved] != 0 {
		t.Fatalf("totals: %v", got)
	}
}
