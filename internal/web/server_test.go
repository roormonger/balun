package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	backend "holytranscode/internal/backend/qbit"
	"holytranscode/internal/config"
	"holytranscode/internal/store"
	"holytranscode/internal/testutil"
	"holytranscode/internal/web"
)

func setup(t *testing.T) (*httptest.Server, *config.Service, *testutil.FakeQbit) {
	t.Helper()
	fake := testutil.NewFakeQbit()
	t.Cleanup(fake.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := config.Load(st)
	gui, err := web.New(cfg, st, backend.NewProvider(cfg), ":8081")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gui.Handler())
	t.Cleanup(srv.Close)
	return srv, cfg, fake
}

// call sends a JSON request and returns the status and decoded body.
func call(t *testing.T, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	out["_raw"] = string(raw)
	return resp.StatusCode, out
}

func qbitView(m map[string]any) map[string]any { return m["qbit"].(map[string]any) }

func TestReadEndpointsWorkUnconfigured(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{"/api/jobs", "/api/clients", "/api/requests", "/api/health", "/api/transcode"} {
		code, _ := call(t, "GET", srv.URL+p, nil)
		if code != 200 {
			t.Fatalf("%s: %d", p, code)
		}
	}
	if code, _ := call(t, "GET", srv.URL+"/api/nope", nil); code != 404 {
		t.Fatalf("unknown API path: %d, want 404", code)
	}
}

func TestSPAFallbackWhenNotBuilt(t *testing.T) {
	srv, _, _ := setup(t)
	resp, err := http.Get(srv.URL + "/settings/clients")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// With no frontend build embedded, the server explains instead of crashing.
	if resp.StatusCode != http.StatusServiceUnavailable && resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestSetupFlowPicksCategoryFromRealList(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"

	// a failed test must not save anything
	code, _ := call(t, "POST", api+"/clients/qbit/test", map[string]string{"url": fake.URL, "username": "admin", "password": "nope"})
	if code == 200 || cfg.Get().Qbit.URL != "" {
		t.Fatalf("bad test accepted or saved (code %d)", code)
	}
	code, out := call(t, "POST", api+"/clients/qbit/test", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	if code != 200 || out["version"] != "v5.0.0" {
		t.Fatalf("good test: %d %v", code, out)
	}
	if cfg.Get().Qbit.URL != "" {
		t.Fatal("test must not save")
	}

	code, out = call(t, "PUT", api+"/clients/qbit", map[string]string{"url": fake.URL + "/", "username": "admin", "password": "secret"})
	if code != 200 || cfg.Get().Qbit.URL != fake.URL || cfg.Get().Qbit.Password != "secret" {
		t.Fatalf("save: %d %+v", code, cfg.Get().Qbit)
	}
	if q := qbitView(out); q["connected"] != true || len(q["categories"].([]any)) != 2 {
		t.Fatalf("view after save: %v", q)
	}

	// a category that does not exist in qBittorrent must be refused
	if code, _ = call(t, "PUT", api+"/clients/category", map[string]string{"category": "typo"}); code != 400 || cfg.Get().Qbit.Category != "" {
		t.Fatalf("accepted a category not in qBittorrent (code %d)", code)
	}
	if code, _ = call(t, "PUT", api+"/clients/category", map[string]string{"category": "holyarrs"}); code != 200 || cfg.Get().Qbit.Category != "holyarrs" {
		t.Fatalf("valid category not saved (code %d)", code)
	}

	// re-saving with a blank password and the same URL keeps the password and the category
	call(t, "PUT", api+"/clients/qbit", map[string]string{"url": fake.URL, "username": "admin", "password": ""})
	if cfg.Get().Qbit.Password != "secret" || cfg.Get().Qbit.Category != "holyarrs" {
		t.Fatalf("blank password or unchanged URL wiped state: %+v", cfg.Get().Qbit)
	}

	call(t, "POST", api+"/clients/category", map[string]string{"name": "brandnew"})
	if cfg.Get().Qbit.Category != "brandnew" || !fake.HasCategory("brandnew") {
		t.Fatal("create did not create and select the category")
	}

	if code, _ = call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "holy", "password": ""}); code != 400 {
		t.Fatalf("empty password must be refused, got %d", code)
	}
	call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "holy", "password": "pw"})
	if cfg.Get().Emulated.Password != "pw" {
		t.Fatal("emulated creds not saved")
	}

	// no response may ever contain a password
	for _, p := range []string{"/clients", "/jobs", "/health", "/requests"} {
		_, out := call(t, "GET", api+p, nil)
		raw := out["_raw"].(string)
		if strings.Contains(raw, "secret") || strings.Contains(raw, `"pw"`) {
			t.Fatalf("%s leaks a password: %s", p, raw)
		}
	}
	_, out = call(t, "GET", api+"/clients", nil)
	if out["setupDone"] != true {
		t.Fatalf("expected setupDone: %v", out)
	}

	cfg.Update(func(s *config.Settings) { s.Qbit.Category = "holyarrs" })
	_, out = call(t, "GET", api+"/jobs", nil)
	ts := out["jobs"].([]any)
	if len(ts) != 1 || ts[0].(map[string]any)["name"] != "Movie.2024.1080p" {
		t.Fatalf("only the chosen category (exactly) should be listed: %v", out["_raw"])
	}

	// with no category chosen, nothing is tracked or listed
	cfg.Update(func(s *config.Settings) { s.Qbit.Category = "" })
	_, out = call(t, "GET", api+"/jobs", nil)
	if len(out["jobs"].([]any)) != 0 || out["configured"] != true {
		t.Fatalf("no category selected should list nothing: %v", out["_raw"])
	}
}

func TestCrossOriginWriteRefused(t *testing.T) {
	srv, _, _ := setup(t)
	req, _ := http.NewRequest("PUT", srv.URL+"/api/clients/emulated", strings.NewReader(`{"username":"x","password":"y"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d, want 403", resp.StatusCode)
	}
}

func TestTranscodeSettings(t *testing.T) {
	srv, cfg, _ := setup(t)
	url := srv.URL + "/api/transcode"

	code, out := call(t, "GET", url, nil)
	if code != 200 {
		t.Fatalf("get: %d", code)
	}
	settings := out["settings"].(map[string]any)
	if v := settings["video"].(map[string]any); v["qp"] != float64(22) || v["preset"] != "p5" {
		t.Fatalf("defaults wrong: %v", v)
	}
	if out["defaults"] == nil {
		t.Fatal("defaults missing")
	}

	// save a modified copy (extensions with dots / upper case get normalised)
	cur := cfg.Transcode()
	cur.Video.QP = 24
	cur.Files.Extensions = []string{".MKV", " mp4 ", "mp4"}
	cur.Languages.Keep = []string{"ENG", "jpn", "und"}
	code, out = call(t, "PUT", url, cur)
	if code != 200 {
		t.Fatalf("put: %d %v", code, out["error"])
	}
	got := cfg.Transcode()
	if got.Video.QP != 24 || len(got.Files.Extensions) != 2 || got.Files.Extensions[0] != "mkv" || got.Languages.Keep[0] != "eng" {
		t.Fatalf("not saved/normalised: %+v", got)
	}

	// invalid values are refused with a message, and nothing changes
	bad := []func(*config.Transcode){
		func(c *config.Transcode) { c.Video.QP = 99 },
		func(c *config.Transcode) { c.Video.Preset = "fast" },
		func(c *config.Transcode) { c.Languages.Keep = []string{"english"} },
		func(c *config.Transcode) { c.Files.Extensions = []string{} },
		func(c *config.Transcode) { c.Queue.Concurrency = 0 },
		func(c *config.Transcode) { c.Progress.DownloadShare = 1.2 },
		func(c *config.Transcode) { c.Paths.WorkDir = c.Paths.OutputDir },
		func(c *config.Transcode) { c.Queue.FailurePolicy = "yolo" },
	}
	for i, mutate := range bad {
		c := cfg.Transcode()
		mutate(&c)
		code, out := call(t, "PUT", url, c)
		if code != 400 || out["error"] == nil || out["error"] == "" {
			t.Fatalf("case %d: expected 400 with a message, got %d %v", i, code, out)
		}
	}
	if cfg.Transcode().Video.QP != 24 {
		t.Fatal("a rejected save changed the stored settings")
	}
}
