package manual_test

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"context"

	"balun/internal/config"
	"balun/internal/ffmpeg"
	"balun/internal/manual"
	"balun/internal/store"
	"balun/internal/testutil"
)

type env struct {
	m     *manual.Manager
	st    *store.Store
	cfg   *config.Service
	tools *ffmpeg.Tools
	root  string
	prof  config.Profile
}

func setup(t *testing.T, startManager bool) *env {
	t.Helper()
	tools := ffmpeg.FromEnv()
	if c := tools.Capabilities(); c.Error != "" {
		t.Skipf("ffmpeg is not available here: %s", c.Error)
	}
	testutil.RequireEncoders(t, tools.FFmpeg)
	t.Setenv("ENCODER", "software") // no GPU needed

	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Engine()
	e.WorkDir = filepath.ToSlash(filepath.Join(root, "work"))
	e.Queue.Concurrency = 1
	if err := cfg.SetEngine(e); err != nil {
		t.Skipf("temp dir is not an absolute path on this OS: %v", err)
	}
	p := config.DefaultProfile()
	p.Name, p.Category, p.Paths.OutputDir = "Movies", "movies", filepath.ToSlash(filepath.Join(root, "profile-out"))
	saved, err := cfg.SaveProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := manual.New(cfg, st, tools)
	if startManager {
		ctx, cancel := context.WithCancel(context.Background())
		if err := m.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cancel(); m.Stop() })
	}
	return &env{m: m, st: st, cfg: cfg, tools: tools, root: root, prof: saved}
}

func (e *env) waitIdle(t *testing.T) []manual.Job {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		jobs, err := e.m.List()
		if err != nil {
			t.Fatal(err)
		}
		busy := false
		for _, j := range jobs {
			if j.Status == store.JobQueued || j.Status == store.JobRunning {
				busy = true
			}
		}
		if !busy {
			return jobs
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("jobs did not finish in time")
	return nil
}

func TestScanFindsVideosRecursivelyAndSkipsSamples(t *testing.T) {
	e := setup(t, false)
	tree := filepath.Join(e.root, "pick")
	os.MkdirAll(filepath.Join(tree, "a", "b"), 0o755)
	for _, f := range []string{"one.mkv", "a/two.MP4", "a/b/three.avi", "a/notes.txt", "a/b/cover.jpg", "a/sample-clip.mkv", ".balun-x.partial.mkv"} {
		os.WriteFile(filepath.Join(tree, filepath.FromSlash(f)), []byte("x"), 0o644)
	}
	res, err := e.m.Scan([]string{tree}, e.prof.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 {
		t.Fatalf("files: %+v", res.Files)
	}
	var rels []string
	for _, f := range res.Files {
		rels = append(rels, f.RelDir)
	}
	sort.Strings(rels)
	if strings.Join(rels, ",") != "pick,pick/a,pick/a/b" {
		t.Fatalf("relative folders keep the picked folder's name: %v", rels)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != "looks like a sample" {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
	// a single file must be a type the profile processes
	if _, err := e.m.Scan([]string{filepath.Join(tree, "a", "notes.txt")}, e.prof.ID); err == nil {
		t.Fatal("a text file was accepted")
	}
	if _, err := e.m.Scan([]string{filepath.Join(tree, "missing")}, e.prof.ID); err == nil {
		t.Fatal("a missing path was accepted")
	}
	if _, err := e.m.Scan([]string{tree}, "nope"); err == nil {
		t.Fatal("an unknown profile was accepted")
	}
}

func TestEnqueueValidation(t *testing.T) {
	e := setup(t, false)
	src := testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(e.root, "in"), "A.x264-G.mkv")
	out := filepath.ToSlash(filepath.Join(e.root, "out"))
	for name, req := range map[string]manual.EnqueueRequest{
		"no profile":                   {Paths: []string{src}, Mode: manual.ModeOutput, OutDir: out},
		"no paths":                     {ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: out},
		"no mode":                      {Paths: []string{src}, ProfileID: e.prof.ID},
		"no output dir":                {Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeOutput},
		"relative output":              {Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: "out"},
		"replace without confirmation": {Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeReplace},
	} {
		if _, err := e.m.Enqueue(req); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if jobs, _ := e.m.List(); len(jobs) != 0 {
		t.Fatalf("rejected requests queued jobs: %+v", jobs)
	}
}

func TestOutputModeMirrorsFolderStructure(t *testing.T) {
	e := setup(t, true)
	tree := filepath.Join(e.root, "Show")
	testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(tree, "Season 1"), "Show.S01E01.1080p.x264-GRP.mkv")
	testutil.MakeSampleVideo(t, e.tools.FFmpeg, tree, "Show.Special.x264-GRP.mkv")
	out := filepath.Join(e.root, "out")

	res, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{tree}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: filepath.ToSlash(out)})
	if err != nil || res.Queued != 2 {
		t.Fatalf("enqueue: %+v %v", res, err)
	}
	jobs := e.waitIdle(t)
	for _, j := range jobs {
		if j.Status != store.JobDone {
			t.Fatalf("job %d: %s %s", j.ID, j.Status, j.Note)
		}
		if j.Progress != 1 || j.OutSize == 0 || j.OutSize >= j.SrcSize || len(j.PlanText) < 2 {
			t.Fatalf("job details: %+v", j)
		}
	}
	// the dashboard totals count both files
	totals, err := e.st.Stats()
	if err != nil || totals[store.StatFiles] != 2 || totals[store.StatBytesSaved] <= 0 {
		t.Fatalf("totals after two jobs: %v %v", totals, err)
	}
	for _, want := range []string{
		filepath.Join(out, "Show", "Season 1", "Show.S01E01.1080p.H.265-GRP.mkv"),
		filepath.Join(out, "Show", "Show.Special.H.265-GRP.mkv"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("missing output %s", want)
		}
	}
	// every job has its processing flow in its log
	for _, j := range jobs {
		ev, err := e.m.Log(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		stages := map[string]bool{}
		var all strings.Builder
		for _, x := range ev {
			stages[x.Stage] = true
			all.WriteString(x.Message + "\n")
			if x.Level == store.LevelError {
				t.Fatalf("job %d logged an error: %+v", j.ID, x)
			}
		}
		for _, want := range []string{"queue", "probe", "plan", "encode", "verify", "publish", "result"} {
			if !stages[want] {
				t.Fatalf("job %d: no %q line in its log:\n%s", j.ID, want, all.String())
			}
		}
		for _, want := range []string{"queued from", "h264 640x360", "stereo AAC 192 kbps", "ffmpeg -hide_banner", "libx265", "passed:", "saving the result to", "done"} {
			if !strings.Contains(all.String(), want) {
				t.Fatalf("job %d: its log lacks %q:\n%s", j.ID, want, all.String())
			}
		}
	}

	// originals are untouched, and no work folders are left behind
	if _, err := os.Stat(filepath.Join(tree, "Season 1", "Show.S01E01.1080p.x264-GRP.mkv")); err != nil {
		t.Fatal("the original was touched")
	}
	if left, _ := os.ReadDir(filepath.Join(e.root, "work")); len(left) != 0 {
		t.Fatalf("work folders left behind: %v", left)
	}

	// doing it again: nothing is overwritten, the files are skipped
	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{tree}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: filepath.ToSlash(out)}); err != nil {
		t.Fatal(err)
	}
	jobs = e.waitIdle(t)
	skipped := 0
	for _, j := range jobs[2:] {
		if j.Status == store.JobSkipped && strings.Contains(j.Note, "already exists") {
			skipped++
		}
	}
	if skipped != 2 {
		t.Fatalf("second run: %+v", jobs[2:])
	}

	// the totals survive clearing the finished jobs, and skipped jobs add nothing
	if _, err := e.m.ClearFinished(); err != nil {
		t.Fatal(err)
	}
	if totals, err := e.st.Stats(); err != nil || totals[store.StatFiles] != 2 {
		t.Fatalf("totals after clearing: %v %v", totals, err)
	}
}

func TestReplaceModeReplacesTheOriginal(t *testing.T) {
	e := setup(t, true)
	dir := filepath.Join(e.root, "lib")
	src := testutil.MakeSampleVideo(t, e.tools.FFmpeg, dir, "Movie.2024.1080p.x264-GRP.mkv")
	before, _ := os.Stat(src)

	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeReplace, ConfirmReplace: true}); err != nil {
		t.Fatal(err)
	}
	jobs := e.waitIdle(t)
	if jobs[0].Status != store.JobDone {
		t.Fatalf("job: %s %s", jobs[0].Status, jobs[0].Note)
	}
	if _, err := os.Stat(src); err == nil {
		t.Fatal("the original is still there")
	}
	newPath := filepath.Join(dir, "Movie.2024.1080p.H.265-GRP.mkv")
	after, err := os.Stat(newPath)
	if err != nil || after.Size() >= before.Size() {
		t.Fatalf("replacement: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("the folder should hold just the new file: %v", entries)
	}
}

func TestFailuresCancelRetryAndLimit(t *testing.T) {
	e := setup(t, true)
	dir := filepath.Join(e.root, "in")
	os.MkdirAll(dir, 0o755)
	junk := filepath.Join(dir, "junk.mkv")
	os.WriteFile(junk, []byte("this is not a video"), 0o644)
	out := filepath.ToSlash(filepath.Join(e.root, "out"))

	// a broken file fails with a message, and can be retried or removed
	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{junk}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: out}); err != nil {
		t.Fatal(err)
	}
	jobs := e.waitIdle(t)
	if jobs[0].Status != store.JobFailed || jobs[0].Note == "" {
		t.Fatalf("junk: %+v", jobs[0])
	}
	if ev, _ := e.m.Log(jobs[0].ID); len(ev) < 3 || ev[len(ev)-1].Level != store.LevelError || ev[len(ev)-1].Stage != "result" {
		t.Fatalf("a failed job's log ends with the error: %+v", ev)
	}
	if len(jobs[0].PlanText) != 0 {
		t.Fatalf("a file that could not be read has no plan: %v", jobs[0].PlanText)
	}
	junkID := jobs[0].ID
	if err := e.m.Retry(jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if jobs = e.waitIdle(t); jobs[0].Status != store.JobFailed {
		t.Fatalf("retry of junk: %+v", jobs[0])
	}
	if ev, _ := e.m.Log(junkID); !strings.Contains(joinMessages(ev), "queued again (retry)") {
		t.Fatalf("the retry is in the log: %+v", ev)
	}
	if err := e.m.Remove(jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if jobs, _ = e.m.List(); len(jobs) != 0 {
		t.Fatalf("remove: %+v", jobs)
	}
	if ev, _ := e.st.ListJobEvents("manual-" + strconv.FormatInt(junkID, 10)); len(ev) != 0 {
		t.Fatalf("removing a job removes its log: %+v", ev)
	}
	if _, err := e.m.Log(junkID); err == nil {
		t.Fatal("the log of a removed job should not be found")
	}

	// with a limit of 1, two good files run one after the other; a queued one can be cancelled
	a := testutil.MakeSampleVideo(t, e.tools.FFmpeg, dir, "A.x264-G.mkv")
	b := testutil.MakeSampleVideo(t, e.tools.FFmpeg, dir, "B.x264-G.mkv")
	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{a, b}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: out}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		running := 0
		jobs, _ = e.m.List()
		for _, j := range jobs {
			if j.Status == store.JobRunning {
				running++
			}
		}
		if running > 1 {
			t.Fatalf("%d jobs running with a limit of 1", running)
		}
		time.Sleep(10 * time.Millisecond)
	}
	jobs, _ = e.m.List()
	var queued *manual.Job
	for i := range jobs {
		if jobs[i].Status == store.JobQueued {
			queued = &jobs[i]
		}
	}
	if queued != nil { // (the first may already be done on a very fast machine)
		if err := e.m.Cancel(queued.ID); err != nil {
			t.Fatal(err)
		}
	}
	jobs = e.waitIdle(t)
	if queued != nil {
		for _, j := range jobs {
			if j.ID == queued.ID && j.Status != store.JobCancelled {
				t.Fatalf("cancelled job: %+v", j)
			}
		}
	}
	// finished jobs can be cleared in one go
	if n, err := e.m.ClearFinished(); err != nil || n == 0 {
		t.Fatalf("clear: %d %v", n, err)
	}
}

func joinMessages(ev []store.JobEvent) string {
	var b strings.Builder
	for _, x := range ev {
		b.WriteString(x.Message + "\n")
	}
	return b.String()
}

func TestQueueSurvivesARestart(t *testing.T) {
	e := setup(t, false)
	src := testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(e.root, "in"), "Restart.x264-G.mkv")
	out := filepath.ToSlash(filepath.Join(e.root, "out"))
	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: out}); err != nil {
		t.Fatal(err)
	}
	// pretend the app died while the job was running
	jobs, _ := e.st.ListManualJobs()
	jobs[0].Status, jobs[0].Started = store.JobRunning, time.Now().UnixMilli()
	e.st.UpdateManualJob(jobs[0])

	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); e.m.Stop() }()
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.waitIdle(t); got[0].Status != store.JobDone {
		t.Fatalf("after the restart: %+v", got[0])
	}
}

// A finished download is queued with its profile's output folder, and its files end up in a
// folder named after the download.
func TestEnqueueAutoForAFinishedDownload(t *testing.T) {
	e := setup(t, true)
	pack := filepath.Join(e.root, "dl", "Show.S01.1080p.WEB.x264-GRP")
	testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(pack, "Extras"), "Show.S01E01.1080p.WEB.x264-GRP.mkv")
	single := testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(e.root, "dl"), "Movie.2024.1080p.WEB.x264-GRP.mkv")

	res, err := e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: pack, ClientKind: "qbit", ClientID: "q", ItemID: "hash1", ItemName: "Show.S01", Category: "movies"})
	if err != nil || res.Queued != 1 {
		t.Fatalf("pack: %+v %v", res, err)
	}
	if res, err = e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: single, ClientKind: "sab", ClientID: "s", ItemID: "nzo1", ItemName: "Movie", Category: "movies"}); err != nil || res.Queued != 1 {
		t.Fatalf("single file: %+v %v", res, err)
	}
	// a download with no video in it queues nothing, and is not an error
	empty := filepath.Join(e.root, "dl", "Album")
	os.MkdirAll(empty, 0o755)
	os.WriteFile(filepath.Join(empty, "a.flac"), []byte("x"), 0o644)
	if res, err = e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: empty, ItemID: "x"}); err != nil || res.Queued != 0 {
		t.Fatalf("no video: %+v %v", res, err)
	}
	if _, err = e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: filepath.Join(e.root, "gone"), ItemID: "y"}); err == nil {
		t.Fatal("a missing folder must be an error, so it is tried again")
	}

	jobs := e.waitIdle(t)
	if len(jobs) != 2 {
		t.Fatalf("jobs: %d", len(jobs))
	}
	out := e.prof.Paths.OutputDir
	wantFiles := []string{
		filepath.Join(out, "Show.S01.1080p.WEB.x264-GRP", "Extras", "Show.S01E01.1080p.WEB.H.265-GRP.mkv"),
		filepath.Join(out, "Movie.2024.1080p.WEB.x264-GRP", "Movie.2024.1080p.WEB.H.265-GRP.mkv"),
	}
	for _, j := range jobs {
		if j.Status != store.JobDone || j.Origin != store.OriginAuto || j.ItemID == "" || j.OutDir != out || j.Category != "movies" {
			t.Fatalf("job: %+v", j.ManualJob)
		}
	}
	for _, f := range wantFiles {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing result %s", f)
		}
	}

	// every file of the download has its result: the folder and files are noted for the connected app
	it := e.m.Item("qbit", "q", "hash1")
	if !it.Published || it.Active || it.Top != "Show.S01.1080p.WEB.x264-GRP" || it.OutDir != out || len(it.Files) != 1 ||
		it.Files[0] != "Show.S01.1080p.WEB.x264-GRP/Extras/Show.S01E01.1080p.WEB.H.265-GRP.mkv" {
		t.Fatalf("item: %+v", it)
	}
	// still there when the jobs are cleared
	if _, err := e.m.ClearFinished(); err != nil {
		t.Fatal(err)
	}
	if it := e.m.Item("qbit", "q", "hash1"); !it.Published || !it.Known {
		t.Fatalf("after clearing: %+v", it)
	}
	// the connected app removes it: its folder goes, the other download's stays
	published, err := e.m.RemoveDownload("qbit", "q", "hash1")
	if err != nil || !published {
		t.Fatalf("remove: %v %v", published, err)
	}
	if _, err := os.Stat(filepath.Join(out, "Show.S01.1080p.WEB.x264-GRP")); err == nil {
		t.Error("the results of the removed download are still there")
	}
	if _, err := os.Stat(wantFiles[1]); err != nil {
		t.Error("another download's results must stay")
	}
}

// External subtitle files next to a video: embedded in the result, or copied beside it.
func TestExternalSubtitlesAreEmbeddedOrKept(t *testing.T) {
	e := setup(t, true)
	dir := filepath.Join(e.root, "lib")
	src := testutil.MakeSampleVideo(t, e.tools.FFmpeg, dir, "Movie.2024.1080p.x264-GRP.mkv")
	srt := "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	os.WriteFile(filepath.Join(dir, "Movie.2024.1080p.x264-GRP.en.srt"), []byte(srt), 0o644)
	os.WriteFile(filepath.Join(dir, "Movie.2024.1080p.x264-GRP.eng.forced.srt"), []byte(srt), 0o644)
	os.WriteFile(filepath.Join(dir, "Movie.2024.1080p.x264-GRP.fr.srt"), []byte(srt), 0o644) // not a wanted language
	srcInfo, err := e.tools.Probe(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	embedded := len(srcInfo.Subtitles())

	run := func(mode, out string) string {
		t.Helper()
		p := e.prof
		p.Subtitles.External = mode
		if _, err := e.cfg.SaveProfile(p); err != nil {
			t.Fatal(err)
		}
		if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: filepath.ToSlash(out)}); err != nil {
			t.Fatal(err)
		}
		jobs := e.waitIdle(t)
		if last := jobs[len(jobs)-1]; last.Status != store.JobDone {
			t.Fatalf("%s: %s %s", mode, last.Status, last.Note)
		}
		return filepath.Join(out, "Movie.2024.1080p.H.265-GRP.mkv")
	}

	// embed: the forced one becomes a track (the plain English one is skipped: the video has English
	// subtitles already), and no files are left beside the result
	out := filepath.Join(e.root, "out-embed")
	result := run("embed", out)
	oi, err := e.tools.Probe(context.Background(), result)
	if err != nil {
		t.Fatal(err)
	}
	subs := oi.Subtitles()
	if len(subs) != embedded+1 || subs[len(subs)-1].Lang != "eng" || !subs[len(subs)-1].Forced {
		t.Fatalf("embedded: %d tracks (source had %d): %+v", len(subs), embedded, subs)
	}
	if entries, _ := os.ReadDir(filepath.Dir(result)); len(entries) != 1 {
		t.Fatalf("only the result should be there: %v", entries)
	}

	// keep: the files are copied beside the result, named after it
	out2 := filepath.Join(e.root, "out-keep")
	result = run("keep", out2)
	var names []string
	entries, _ := os.ReadDir(filepath.Dir(result))
	for _, en := range entries {
		names = append(names, en.Name())
	}
	sort.Strings(names)
	want := []string{"Movie.2024.1080p.H.265-GRP.eng.forced.srt", "Movie.2024.1080p.H.265-GRP.eng.srt", "Movie.2024.1080p.H.265-GRP.mkv"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("kept: %v", names)
	}
	if oi, _ := e.tools.Probe(context.Background(), result); len(oi.Subtitles()) != embedded {
		t.Fatalf("keep must not embed: %d tracks", len(oi.Subtitles()))
	}
}

func TestStartSweepsWhatAKilledRunLeftBehind(t *testing.T) {
	e := setup(t, false)
	work := filepath.Join(e.root, "work", "manual-7")
	other := filepath.Join(e.root, "work", "keep-me")
	out := filepath.Join(e.root, "profile-out", "Show")
	for _, d := range []string{work, other, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	partial := filepath.Join(out, ".balun-Show.S01E01.mkv.partial")
	real := filepath.Join(out, "Show.S01E01.mkv")
	for _, f := range []string{filepath.Join(work, "x.mkv"), partial, real} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); e.m.Stop() })
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatal("the working folder of an interrupted job must be removed")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("folders that are not a job's must stay")
	}
	for i := 0; i < 100; i++ { // the output folders are swept in the background
		if _, err := os.Stat(partial); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatal("a half-copied result must be removed")
	}
	if _, err := os.Stat(real); err != nil {
		t.Fatal("a finished result must stay")
	}
}

// The original is the result of a file the profile skipped, and of a failed one when the profile lets
// the original through: it is put in the output folder, so the download is complete there. A failure
// the profile holds is not.
func TestOriginalsGoToTheOutputFolder(t *testing.T) {
	e := setup(t, true)
	out := e.prof.Paths.OutputDir
	dl := filepath.Join(e.root, "dl")

	// transcode a sample once; its result is already in the wanted codec, so the profile skips it
	first := testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(dl, "First.2024.1080p.WEB.x264-GRP"), "First.2024.1080p.WEB.x264-GRP.mkv")
	if res, err := e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: filepath.Dir(first), ClientKind: "qbit", ClientID: "q", ItemID: "first", ItemName: "First", Category: "movies"}); err != nil || res.Queued != 1 {
		t.Fatalf("first: %+v %v", res, err)
	}
	var hevc string
	for _, j := range e.waitIdle(t) {
		if j.Status != store.JobDone {
			t.Fatalf("first job: %+v", j.ManualJob)
		}
		hevc = j.OutPath
	}
	skipDir := filepath.Join(dl, "Skip.2024")
	if err := os.MkdirAll(skipDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(hevc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skipDir, "Skip.2024.mkv"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if res, err := e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: skipDir, ClientKind: "qbit", ClientID: "q", ItemID: "skip", ItemName: "Skip", Category: "movies"}); err != nil || res.Queued != 1 {
		t.Fatalf("skip: %+v %v", res, err)
	}
	e.waitIdle(t)
	it := e.m.Item("qbit", "q", "skip")
	want := "Skip.2024/Skip.2024.mkv"
	if !it.Published || it.Top != "Skip.2024" || len(it.Files) != 1 || it.Files[0] != want {
		t.Fatalf("a skipped file's original is the result: %+v", it)
	}
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(want))); err != nil {
		t.Fatalf("the original is not in the output folder: %v", err)
	}

	// a failed file with fail_open (the default): the original is passed on as the result
	open := filepath.Join(dl, "Broken.Open")
	os.MkdirAll(open, 0o755)
	os.WriteFile(filepath.Join(open, "Broken.Open.mkv"), []byte("not a video"), 0o644)
	if _, err := e.m.EnqueueAuto(manual.AutoRequest{Profile: e.prof, Path: open, ClientKind: "qbit", ClientID: "q", ItemID: "open", ItemName: "Open", Category: "movies"}); err != nil {
		t.Fatal(err)
	}
	e.waitIdle(t)
	it = e.m.Item("qbit", "q", "open")
	if !it.Failed || !it.Published || len(it.Files) != 1 || it.Files[0] != "Broken.Open/Broken.Open.mkv" {
		t.Fatalf("fail_open: %+v", it)
	}
	if _, err := os.Stat(filepath.Join(out, "Broken.Open", "Broken.Open.mkv")); err != nil {
		t.Fatalf("fail_open: the original is not in the output folder: %v", err)
	}

	// a failed file the profile holds: nothing is published, and nothing is put in the output folder
	closed := filepath.Join(dl, "Broken.Closed")
	os.MkdirAll(closed, 0o755)
	os.WriteFile(filepath.Join(closed, "Broken.Closed.mkv"), []byte("not a video"), 0o644)
	p := e.prof
	p.OnFailure = "fail_closed"
	if _, err := e.m.EnqueueAuto(manual.AutoRequest{Profile: p, Path: closed, ClientKind: "qbit", ClientID: "q", ItemID: "closed", ItemName: "Closed", Category: "movies"}); err != nil {
		t.Fatal(err)
	}
	e.waitIdle(t)
	if it = e.m.Item("qbit", "q", "closed"); !it.Failed || it.Published {
		t.Fatalf("fail_closed: %+v", it)
	}
	if _, err := os.Stat(filepath.Join(out, "Broken.Closed")); err == nil {
		t.Error("fail_closed: a held download must not get its original put in the output folder")
	}
}

// What the result holds is recorded when the job finishes, so it is still known after the result has
// been moved away (an app imports it into its library).
func TestMediaOfResultIsKeptAfterItMoves(t *testing.T) {
	e := setup(t, true)
	src := testutil.MakeSampleVideo(t, e.tools.FFmpeg, filepath.Join(e.root, "lib"), "Movie.2024.1080p.x264-GRP.mkv")
	out := filepath.Join(e.root, "out")
	if _, err := e.m.Enqueue(manual.EnqueueRequest{Paths: []string{src}, ProfileID: e.prof.ID, Mode: manual.ModeOutput, OutDir: filepath.ToSlash(out)}); err != nil {
		t.Fatal(err)
	}
	jobs := e.waitIdle(t)
	j := jobs[len(jobs)-1]
	if j.Status != store.JobDone {
		t.Fatalf("%s %s", j.Status, j.Note)
	}
	if err := os.Remove(j.OutPath); err != nil { // the result is gone from where it was published
		t.Fatal(err)
	}
	md, err := e.m.Media(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if md.After == nil || md.After.VideoCodec == "" || md.After.Size != j.OutSize {
		t.Fatalf("the result's details were not kept: %+v", md.After)
	}
	if md.Before == nil || md.Before.VideoCodec == "" {
		t.Fatalf("the original's details were not kept: %+v", md.Before)
	}
}
