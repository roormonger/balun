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
	for _, p := range []string{"/api/jobs", "/api/clients", "/api/requests", "/api/health", "/api/profiles"} {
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

func TestSetupFlow(t *testing.T) {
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
	if q := qbitView(out); q["connected"] != true {
		t.Fatalf("view after save: %v", q)
	}

	// re-saving with a blank password and the same URL keeps the password
	call(t, "PUT", api+"/clients/qbit", map[string]string{"url": fake.URL, "username": "admin", "password": ""})
	if cfg.Get().Qbit.Password != "secret" {
		t.Fatalf("blank password wiped state: %+v", cfg.Get().Qbit)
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
	if out["setupDone"] != false {
		t.Fatalf("setup is not done without a profile: %v", out)
	}

	// still no profile: nothing is tracked or listed
	_, out = call(t, "GET", api+"/jobs", nil)
	if len(out["jobs"].([]any)) != 0 || out["configured"] != true || out["profiles"] != float64(0) {
		t.Fatalf("no profile should list nothing: %v", out["_raw"])
	}

	// a profile on category holyarrs lists exactly that category's jobs, tagged with the profile
	if _, err := cfg.SaveProfile(newProfile("Movies", "holyarrs", "/transcoded/movies")); err != nil {
		t.Fatal(err)
	}
	if _, out = call(t, "GET", api+"/clients", nil); out["setupDone"] != true {
		t.Fatalf("expected setupDone with a profile: %v", out)
	}
	_, out = call(t, "GET", api+"/jobs", nil)
	ts := out["jobs"].([]any)
	if len(ts) != 1 || ts[0].(map[string]any)["name"] != "Movie.2024.1080p" || ts[0].(map[string]any)["profile"] != "Movies" {
		t.Fatalf("only the profile's category (exactly) should be listed: %v", out["_raw"])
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

func newProfile(name, category, out string) config.Profile {
	p := config.DefaultProfile()
	p.Name, p.Category, p.Paths.OutputDir = name, category, out
	return p
}

func TestProfilesAPI(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"

	// before qBittorrent is connected, a category cannot be chosen
	code, out := call(t, "GET", api+"/profiles", nil)
	if code != 200 || out["connected"] != false || out["categoriesError"] == nil {
		t.Fatalf("unconnected view: %d %v", code, out["_raw"])
	}
	if code, _ = call(t, "POST", api+"/profiles", newProfile("Movies", "holyarrs", "/o/m")); code != 400 {
		t.Fatalf("a profile without a connected client must be refused, got %d", code)
	}

	call(t, "PUT", api+"/clients/qbit", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	_, out = call(t, "GET", api+"/profiles", nil)
	if out["connected"] != true || len(out["categories"].([]any)) != 2 {
		t.Fatalf("connected view: %v", out["_raw"])
	}
	if d := out["defaultProfile"].(map[string]any)["video"].(map[string]any); d["qp"] != float64(22) || d["preset"] != "p5" {
		t.Fatalf("defaults wrong: %v", d)
	}

	// a category that does not exist in qBittorrent is refused; a real one is accepted
	if code, _ = call(t, "POST", api+"/profiles", newProfile("Movies", "typo", "/o/m")); code != 400 || len(cfg.Profiles()) != 0 {
		t.Fatalf("accepted a category that is not in qBittorrent (code %d)", code)
	}
	p := newProfile("Movies", "holyarrs", "/o/m")
	p.Files.Extensions = []string{".MKV", " mp4 ", "mp4"} // normalised on save
	code, out = call(t, "POST", api+"/profiles", p)
	if code != 200 || len(cfg.Profiles()) != 1 {
		t.Fatalf("add: %d %v", code, out["error"])
	}
	saved := cfg.Profiles()[0]
	if saved.ID == "" || len(saved.Files.Extensions) != 2 || saved.Files.Extensions[0] != "mkv" {
		t.Fatalf("not saved/normalised: %+v", saved)
	}

	// one category, one profile
	if code, out = call(t, "POST", api+"/profiles", newProfile("Again", "holyarrs", "/o/x")); code != 400 || !strings.Contains(out["error"].(string), "Movies") {
		t.Fatalf("duplicate category: %d %v", code, out["error"])
	}

	// edit
	saved.Video.QP = 24
	if code, out = call(t, "PUT", api+"/profiles/"+saved.ID, saved); code != 200 || cfg.Profiles()[0].Video.QP != 24 {
		t.Fatalf("edit: %d %v", code, out["error"])
	}
	if code, _ = call(t, "PUT", api+"/profiles/nope", saved); code != 404 {
		t.Fatalf("editing a missing profile: %d", code)
	}

	// invalid values are refused with a message, and nothing changes
	bad := []func(*config.Profile){
		func(c *config.Profile) { c.Video.QP = 99 },
		func(c *config.Profile) { c.Video.Preset = "fast" },
		func(c *config.Profile) { c.Languages.Keep = []string{"english"} },
		func(c *config.Profile) { c.Files.Extensions = []string{} },
		func(c *config.Profile) { c.Name = "" },
		func(c *config.Profile) { c.Paths.OutputDir = "relative" },
		func(c *config.Profile) { c.Paths.OutputDir = cfg.Engine().WorkDir },
	}
	for i, mutate := range bad {
		c := cfg.Profiles()[0]
		mutate(&c)
		code, out := call(t, "PUT", api+"/profiles/"+c.ID, c)
		if code != 400 || out["error"] == nil || out["error"] == "" {
			t.Fatalf("case %d: expected 400 with a message, got %d %v", i, code, out)
		}
	}
	if cfg.Profiles()[0].Video.QP != 24 {
		t.Fatal("a rejected save changed the stored profile")
	}

	// shared settings
	e := cfg.Engine()
	e.Queue.Concurrency = 3
	if code, _ = call(t, "PUT", api+"/engine", e); code != 200 || cfg.Engine().Queue.Concurrency != 3 {
		t.Fatalf("engine save: %d", code)
	}
	e.Queue.Concurrency = 0
	if code, _ = call(t, "PUT", api+"/engine", e); code != 400 {
		t.Fatalf("bad engine accepted: %d", code)
	}

	// creating a category only creates it (nothing is assigned)
	if code, _ = call(t, "POST", api+"/categories", map[string]string{"name": "brandnew"}); code != 200 || !fake.HasCategory("brandnew") {
		t.Fatalf("create category: %d", code)
	}
	if len(cfg.Profiles()) != 1 {
		t.Fatal("creating a category must not create a profile")
	}

	// health reports a profile whose category vanished from qBittorrent
	_, out = call(t, "GET", api+"/health", nil)
	if !strings.Contains(out["_raw"].(string), "Profile “Movies”") {
		t.Fatalf("health lacks the profile row: %v", out["_raw"])
	}

	// delete
	if code, _ = call(t, "DELETE", api+"/profiles/"+saved.ID, nil); code != 200 || len(cfg.Profiles()) != 0 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ = call(t, "DELETE", api+"/profiles/"+saved.ID, nil); code != 404 {
		t.Fatalf("deleting twice: %d", code)
	}
}
