package store_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"holytranscode/internal/store"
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
