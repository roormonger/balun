package web_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathMappingAndCheck(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	root := t.TempDir()

	// real client setup, so the check can use its jobs as samples
	call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})

	// the "downloads" mount as this app sees it, containing the job's folder
	dl := filepath.Join(root, "downloads")
	os.MkdirAll(filepath.Join(dl, "Movie.2024.1080p"), 0o755)
	out, work := filepath.Join(root, "out"), filepath.Join(root, "work")
	eng := cfg.Engine()
	eng.WorkDir = filepath.ToSlash(work)
	if err := cfg.SetEngine(eng); err != nil {
		t.Skipf("temp dir is not an absolute path on this OS: %v", err)
	}
	if _, err := cfg.SaveProfile(newProfile("Movies", "holyarrs", filepath.ToSlash(out))); err != nil {
		t.Fatal(err)
	}
	prof := func(rep map[string]any) map[string]any { return rep["profiles"].([]any)[0].(map[string]any) }

	// bad mapping rows are refused and not saved
	if code, _ := call(t, "PUT", api+"/clients/qbit/qbittorrent/pathmap", map[string]any{"rules": []map[string]string{{"client": "relative", "app": "/x"}}}); code != 400 {
		t.Fatalf("relative path accepted: %d", code)
	}

	// without a mapping the sample is not found, and the message says why
	_, rep := call(t, "POST", api+"/paths/check", nil)
	s0 := prof(rep)["samples"].([]any)[0].(map[string]any)
	if s0["exists"] != false || !strings.Contains(s0["error"].(string), "no mapping rule matched") {
		t.Fatalf("unmapped sample: %v", s0)
	}

	// map /data/torrents -> our downloads mount
	code, view := call(t, "PUT", api+"/clients/qbit/qbittorrent/pathmap", map[string]any{"rules": []map[string]string{{"client": "/data/torrents/", "app": filepath.ToSlash(dl)}}})
	if code != 200 || len(qbitView(view)["pathMap"].([]any)) != 1 {
		t.Fatalf("save mapping: %d %v", code, view)
	}
	if got := cfg.Get().Qbits[0].PathMap[0].Client; got != "/data/torrents" {
		t.Fatalf("mapping not normalised: %q", got)
	}
	_, rep = call(t, "POST", api+"/paths/check", nil)
	s0 = prof(rep)["samples"].([]any)[0].(map[string]any)
	if s0["exists"] != true || s0["mapped"] != true {
		t.Fatalf("mapped sample should resolve: %v", s0)
	}

	// output/work folders do not exist yet: reported, not created
	if prof(rep)["output"].(map[string]any)["exists"] != false {
		t.Fatalf("check must not create folders by default: %v", rep["output"])
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("folder was created without being asked")
	}
	// on request they are created, proven writable, and the publish mode is decided
	_, rep = call(t, "POST", api+"/paths/check", map[string]bool{"create": true})
	o, wk := prof(rep)["output"].(map[string]any), rep["work"].(map[string]any)
	if o["writable"] != true || wk["writable"] != true || prof(rep)["publishMode"] != "rename" {
		t.Fatalf("after create: %v", rep)
	}
}
