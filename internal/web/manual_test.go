package web_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"holytranscode/internal/ffmpeg"
	"holytranscode/internal/testutil"
)

func TestFolderPicker(t *testing.T) {
	srv, _, _ := setup(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Zeta"), 0o755)
	os.MkdirAll(filepath.Join(root, "alpha"), 0o755)
	os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	for _, f := range []string{"b.mkv", "A.MP4", "notes.txt", "cover.jpg", ".secret.mkv"} {
		os.WriteFile(filepath.Join(root, f), []byte("12345"), 0o644)
	}

	code, out := call(t, "GET", srv.URL+"/api/fs/list?path="+root, nil)
	if code != 200 || out["path"] != filepath.Clean(root) {
		t.Fatalf("list: %d %v", code, out["_raw"])
	}
	var names []string
	for _, e := range out["entries"].([]any) {
		m := e.(map[string]any)
		names = append(names, m["name"].(string))
	}
	if strings.Join(names, ",") != "alpha,Zeta,A.MP4,b.mkv" {
		t.Fatalf("only folders and videos, folders first, hidden ones left out: %v", names)
	}
	if out["parent"] != filepath.Dir(filepath.Clean(root)) {
		t.Fatalf("parent: %v", out["parent"])
	}
	first := out["entries"].([]any)[2].(map[string]any)
	if first["size"] != float64(5) || first["isDir"] != false {
		t.Fatalf("file entry: %v", first)
	}

	if code, _ = call(t, "GET", srv.URL+"/api/fs/list?path="+filepath.Join(root, "nope"), nil); code != 404 {
		t.Fatalf("missing folder: %d", code)
	}
	// the top level lists something to start from
	code, out = call(t, "GET", srv.URL+"/api/fs/list", nil)
	if code != 200 || out["entries"] == nil {
		t.Fatalf("top level: %d %v", code, out["_raw"])
	}
}

func TestManualJobsThroughTheAPI(t *testing.T) {
	tools := ffmpeg.FromEnv()
	if c := tools.Capabilities(); c.Error != "" {
		t.Skipf("ffmpeg is not available here: %s", c.Error)
	}
	testutil.RequireEncoders(t, tools.FFmpeg)
	t.Setenv("ENCODER", "software") // no GPU needed

	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	root := t.TempDir()
	eng := cfg.Engine()
	eng.WorkDir = filepath.ToSlash(filepath.Join(root, "work"))
	if err := cfg.SetEngine(eng); err != nil {
		t.Skipf("temp dir is not an absolute path on this OS: %v", err)
	}
	p, err := cfg.SaveProfile(newProfile("Movies", "movies", "/o/m"))
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "Pack")
	testutil.MakeSampleVideo(t, tools.FFmpeg, filepath.Join(tree, "CD1"), "Pack.Part1.x264-G.mkv")
	out := filepath.ToSlash(filepath.Join(root, "out"))

	// validation is reported as 400 with a message
	for name, body := range map[string]map[string]any{
		"no profile":        {"paths": []string{tree}, "mode": "output", "outDir": out},
		"no mode":           {"paths": []string{tree}, "profileId": p.ID},
		"replace unchecked": {"paths": []string{tree}, "profileId": p.ID, "mode": "replace"},
	} {
		code, o := call(t, "POST", api+"/manual/jobs", body)
		if code != 400 || o["error"] == nil {
			t.Fatalf("%s: %d %v", name, code, o["_raw"])
		}
	}

	// scan previews, enqueue queues
	code, scan := call(t, "POST", api+"/manual/scan", map[string]any{"paths": []string{tree}, "profileId": p.ID})
	if code != 200 || len(scan["files"].([]any)) != 1 || scan["totalBytes"].(float64) == 0 {
		t.Fatalf("scan: %d %v", code, scan["_raw"])
	}
	code, q := call(t, "POST", api+"/manual/jobs", map[string]any{"paths": []string{tree}, "profileId": p.ID, "mode": "output", "outDir": out})
	if code != 200 || q["queued"] != float64(1) {
		t.Fatalf("enqueue: %d %v", code, q["_raw"])
	}

	var job map[string]any
	for i := 0; i < 600; i++ {
		_, l := call(t, "GET", api+"/manual/jobs", nil)
		if jobs := l["jobs"].([]any); len(jobs) == 1 {
			job = jobs[0].(map[string]any)
			if s := job["status"]; s != "queued" && s != "running" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if job["status"] != "done" || job["progress"] != float64(1) || job["profileName"] != "Movies" {
		t.Fatalf("job: %v", job)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "Pack", "CD1", "Pack.Part1.x265-G.mkv")); err != nil {
		t.Fatalf("the result is not where the folder structure says: %v", err)
	}

	// the job's log is served, and tells the whole story
	id0 := int64(job["id"].(float64))
	code, lg := call(t, "GET", api+"/manual/jobs/"+itoa(id0)+"/log", nil)
	if code != 200 || !strings.Contains(lg["_raw"].(string), "ffmpeg finished") || !strings.Contains(lg["_raw"].(string), "passed:") {
		t.Fatalf("log: %d %v", code, lg["_raw"])
	}
	if code, _ := call(t, "GET", api+"/manual/jobs/99999/log", nil); code != 404 {
		t.Fatalf("log of a missing job: %d", code)
	}

	// finished jobs can be removed and cleared
	id := int64(job["id"].(float64))
	_, l := call(t, "GET", api+"/manual/jobs", nil)
	if l["limit"] != float64(cfg.Engine().Queue.Concurrency) {
		t.Fatalf("limit: %v", l["limit"])
	}
	if code, _ := call(t, "POST", api+"/manual/jobs/"+itoa(id)+"/cancel", nil); code != 400 {
		t.Fatalf("cancelling a finished job: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/manual/jobs/"+itoa(id), nil); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/manual/jobs/"+itoa(id), nil); code != 404 {
		t.Fatalf("remove twice: %d", code)
	}
	if code, _ := call(t, "POST", api+"/manual/clear", nil); code != 200 {
		t.Fatalf("clear: %d", code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
