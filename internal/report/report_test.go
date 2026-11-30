package report_test

import (
	"math"
	"path/filepath"
	"testing"

	"balun/internal/config"
	"balun/internal/report"
	"balun/internal/store"
)

type fakeJobs map[string]report.Item

func (f fakeJobs) Item(kind, clientID, itemID string) report.Item { return f[itemID] }

func (f fakeJobs) RemoveDownload(kind, clientID, itemID string) (bool, error) {
	return f[itemID].Published, nil
}

func setup(t *testing.T, jobs fakeJobs) (*report.Reporter, *store.Store, *config.Service) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	p := config.DefaultProfile()
	p.Name, p.Category, p.SabCategory, p.Mode = "TV", "tv", "tv-usenet", config.ModeAuto // the default share is 90%
	if _, err := cfg.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	return report.New(cfg, st, jobs), st, cfg
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestTheDownloadFillsTheFirstPartOfTheBar(t *testing.T) {
	r, _, _ := setup(t, fakeJobs{})
	d := r.Decide("qbit", "q", "a", "tv", 0.5, false)
	if d.Mode != report.Downloading || !near(d.Progress, 0.45) {
		t.Fatalf("half downloaded: %+v", d)
	}
}

func TestTheTranscodeFillsTheRestAndCompletionWaitsForIt(t *testing.T) {
	jobs := fakeJobs{}
	r, st, _ := setup(t, jobs)

	// finished, but the watcher has not looked yet: held at the end of the download part
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Processing || !near(d.Progress, 0.9) {
		t.Fatalf("not yet seen by the watcher: %+v", d)
	}
	// the transcode is half done
	jobs["a"] = report.Item{Known: true, Active: true, Progress: 0.5}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Processing || !near(d.Progress, 0.95) {
		t.Fatalf("half transcoded: %+v", d)
	}
	// never more than 99.9% until it is finished
	jobs["a"] = report.Item{Known: true, Active: true, Progress: 1}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Progress > 0.999 {
		t.Fatalf("complete before it is: %+v", d)
	}
	// a progress that was reported is never taken back
	jobs["a"] = report.Item{Known: true, Active: true, Progress: 0.1}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Progress < 0.999 {
		t.Fatalf("went backwards: %+v", d)
	}
	// finished: the real client's own state
	jobs["a"] = report.Item{Known: true, Progress: 1}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Pass {
		t.Fatalf("done: %+v", d)
	}
	// handled by the watcher with nothing to process (no video): also the real state
	st.MarkHandled("qbit", "q", "novideo")
	if d := r.Decide("qbit", "q", "novideo", "tv", 1, true); d.Mode != report.Pass {
		t.Fatalf("handled without jobs: %+v", d)
	}
}

func TestFailureIsHeldOnlyWhenTheProfileSaysSo(t *testing.T) {
	jobs := fakeJobs{"a": {Known: true, Failed: true, Progress: 1}}
	r, _, cfg := setup(t, jobs)
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Pass {
		t.Fatalf("fail open imports the original: %+v", d)
	}
	p := cfg.Profiles()[0]
	p.OnFailure = "fail_closed"
	if _, err := cfg.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Failed {
		t.Fatalf("fail closed: %+v", d)
	}
}

func TestNothingChangesForOtherCategoriesOrWhenSwitchedOff(t *testing.T) {
	r, _, cfg := setup(t, fakeJobs{})
	if d := r.Decide("qbit", "q", "x", "movies", 0.5, false); d.Mode != report.Pass {
		t.Fatalf("a category without a profile: %+v", d)
	}
	if d := r.Decide("sab", "s", "x", "tv", 0.5, false); d.Mode != report.Pass {
		t.Fatalf("the usenet category is a different one: %+v", d)
	}
	if d := r.Decide("sab", "s", "x", "tv-usenet", 0.5, false); d.Mode != report.Downloading {
		t.Fatalf("the usenet category: %+v", d)
	}
	if _, err := cfg.SetProfileEnabled(cfg.Profiles()[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if d := r.Decide("qbit", "q", "x", "tv", 0.5, false); d.Mode != report.Pass {
		t.Fatalf("switched off: %+v", d)
	}
}

func TestQbitDone(t *testing.T) {
	for state, want := range map[string]bool{"uploading": true, "stalledUP": true, "stoppedUP": true, "checkingUP": false, "moving": false, "error": false, "missingFiles": false} {
		if got := report.QbitDone(state, 1); got != want {
			t.Errorf("%s: %v", state, got)
		}
	}
	if report.QbitDone("uploading", 0.99) {
		t.Error("not all the data yet")
	}
}

func TestAFinishedTranscodeIsReportedWithItsResultFolder(t *testing.T) {
	pub := report.Item{Known: true, Progress: 1, Published: true, OutDir: "/transcoded", Top: "Show.S01", Files: []string{"Show.S01/Show.S01E01.mkv"}}
	jobs := fakeJobs{"a": pub}
	r, st, cfg := setup(t, jobs)

	d := r.Decide("qbit", "q", "a", "tv", 1, true)
	if d.Mode != report.Published || d.SaveDir != "/transcoded" || d.ContentDir != "/transcoded/Show.S01" || len(d.Files) != 1 || d.Root() != "/transcoded" {
		t.Fatalf("published: %+v", d)
	}

	// the folder as Sonarr or Radarr sees it, when the profile says it differs
	p := cfg.Profiles()[0]
	p.Paths.ReportedOutputDir = "/data/transcoded/"
	if _, err := cfg.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.SaveDir != "/data/transcoded" || d.ContentDir != "/data/transcoded/Show.S01" {
		t.Fatalf("reported folder: %+v", d)
	}
	// a request that does not say the category finds the same profile by its output folder
	p.Paths.OutputDir = "/transcoded"
	cfg.SaveProfile(p)
	if d, ok := r.Results("qbit", "q", "a"); !ok || d.SaveDir != "/data/transcoded" {
		t.Fatalf("results: %+v %v", d, ok)
	}

	// removing it: the real download is left alone, and it is not reported again
	if !r.Remove("qbit", "q", "a") {
		t.Fatal("removing results that were imported must leave the real download alone")
	}
	if d := r.Decide("qbit", "q", "a", "tv", 1, true); d.Mode != report.Hide {
		t.Fatalf("after removal: %+v", d)
	}
	if _, ok := r.Results("qbit", "q", "a"); ok {
		t.Fatal("no results for a removed download")
	}
	_ = st

	// usenet: the results are removed the same way, but the delete goes on to SABnzbd
	jobs["s"] = report.Item{Known: true, Progress: 1, Published: true, OutDir: "/transcoded", Top: "Show.S01", Files: []string{"Show.S01/a.mkv"}}
	if r.Remove("sab", "s", "s") {
		t.Fatal("a finished NZB has nothing to seed: the delete must reach SABnzbd")
	}
	if d := r.Decide("sab", "s", "s", "tv-usenet", 1, true); d.Mode != report.Hide {
		t.Fatalf("its results are still hidden once removed: %+v", d)
	}

	// something the app never made results for goes to the real client
	if r.Remove("qbit", "q", "unknown") {
		t.Fatal("an unknown download is the real client's to delete")
	}
	jobs["b"] = report.Item{Known: true, Active: true}
	if r.Remove("qbit", "q", "b") {
		t.Fatal("a download still being transcoded: stop the jobs, but the real one is deleted too")
	}
}
