package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/secrets"
	"balun/internal/store"
	"balun/internal/testutil"
	"balun/internal/web"
)

// testStores gives tests the database behind a test server, to seed it directly.
var testStores = map[string]*store.Store{}

func setup(t *testing.T) (*httptest.Server, *config.Service, *testutil.FakeQbit) {
	t.Helper()
	srv, cfg, fake, _ := setupBoth(t)
	return srv, cfg, fake
}

func setupBoth(t *testing.T) (*httptest.Server, *config.Service, *testutil.FakeQbit, *testutil.FakeSab) {
	t.Helper()
	fake := testutil.NewFakeQbit()
	t.Cleanup(fake.Close)
	fsab := testutil.NewFakeSab()
	t.Cleanup(fsab.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, set := os.LookupEnv("SECRET_KEY"); !set {
		t.Setenv("SECRET_KEY", "") // use a key file in the temp folder unless a test sets SECRET_KEY
	}
	box, err := secrets.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.LoadWithSecrets(st, box)
	gui, err := web.New(cfg, st, backend.NewProvider(cfg), sabbackend.NewProvider(cfg), ":8081")
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	if err := gui.Start(runCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopRun(); gui.Close() })
	srv := httptest.NewServer(gui.Handler())
	t.Cleanup(srv.Close)
	testStores[srv.URL] = st
	return srv, cfg, fake, fsab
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

func qbitView(m map[string]any) map[string]any { return clientOf(m, "qbit") }

// clientOf returns the first saved download client of a kind from a clients view (nil if none).
func clientOf(m map[string]any, kind string) map[string]any {
	for _, c := range m["clients"].([]any) {
		if cv := c.(map[string]any); cv["kind"] == kind {
			return cv
		}
	}
	return nil
}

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
	if code == 200 || len(cfg.Get().Qbits) != 0 {
		t.Fatalf("bad test accepted or saved (code %d)", code)
	}
	code, out := call(t, "POST", api+"/clients/qbit/test", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	if code != 200 || out["version"] != "v5.0.0" {
		t.Fatalf("good test: %d %v", code, out)
	}
	if len(cfg.Get().Qbits) != 0 {
		t.Fatal("test must not save")
	}

	code, out = call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL + "/", "username": "admin", "password": "secret"})
	if code != 200 || len(cfg.Get().Qbits) != 1 || cfg.Get().Qbits[0].URL != fake.URL || cfg.Get().Qbits[0].Password != "secret" || out["savedId"] != "qbittorrent" {
		t.Fatalf("save: %d %+v", code, cfg.Get().Qbits)
	}
	if q := qbitView(out); q["connected"] != true {
		t.Fatalf("view after save: %v", q)
	}

	// re-saving with a blank password and the same URL keeps the password
	call(t, "PUT", api+"/clients/qbit/qbittorrent", map[string]string{"url": fake.URL, "username": "admin", "password": ""})
	if cfg.Get().Qbits[0].Password != "secret" {
		t.Fatalf("blank password wiped state: %+v", cfg.Get().Qbits)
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
	if category != "" {
		p.Mode = config.ModeAuto
	}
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

	call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	_, out = call(t, "GET", api+"/profiles", nil)
	if out["connected"] != true || len(out["categories"].([]any)) != 2 {
		t.Fatalf("connected view: %v", out["_raw"])
	}
	if d := out["defaultProfile"].(map[string]any)["video"].(map[string]any); d["quality"] != float64(22) || d["preset"] != "p5" {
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

	// one category, one profile that is on: the second is saved off, says why, and cannot be turned on
	if code, out = call(t, "POST", api+"/profiles", newProfile("Again", "holyarrs", "/o/x")); code != 200 {
		t.Fatalf("duplicate category: %d %v", code, out["error"])
	}
	again := cfg.Profiles()[len(cfg.Profiles())-1]
	if !again.Disabled || !strings.Contains(out["_raw"].(string), "already watches the torrent category") {
		t.Fatalf("a conflicting profile must be off and say why: %v", out["_raw"])
	}
	if code, out = call(t, "PUT", api+"/profiles/"+again.ID+"/enabled", map[string]bool{"enabled": true}); code != 400 || !strings.Contains(out["error"].(string), "Movies") {
		t.Fatalf("turning it on: %d %v", code, out["error"])
	}
	if code, _ = call(t, "DELETE", api+"/profiles/"+again.ID, nil); code != 200 {
		t.Fatal("remove the extra profile")
	}

	// edit
	saved.Video.Quality = 24
	if code, out = call(t, "PUT", api+"/profiles/"+saved.ID, saved); code != 200 || cfg.Profiles()[0].Video.Quality != 24 {
		t.Fatalf("edit: %d %v", code, out["error"])
	}
	if code, _ = call(t, "PUT", api+"/profiles/nope", saved); code != 404 {
		t.Fatalf("editing a missing profile: %d", code)
	}

	// invalid values are refused with a message, and nothing changes
	bad := []func(*config.Profile){
		func(c *config.Profile) { c.Video.Quality = 99 },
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
	if cfg.Profiles()[0].Video.Quality != 24 {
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

func TestSabSetupProfilesJobsAndHealth(t *testing.T) {
	srv, cfg, _, fsab := setupBoth(t)
	api := srv.URL + "/api"

	// a wrong key is reported in SABnzbd's own words and nothing is saved
	code, out := call(t, "POST", api+"/clients/sab/test", map[string]string{"url": fsab.URL, "apiKey": "wrong"})
	if code == 200 || !strings.Contains(out["error"].(string), "API Key Incorrect") || len(cfg.Get().Sabs) != 0 {
		t.Fatalf("bad key: %d %v", code, out["error"])
	}
	if code, out = call(t, "POST", api+"/clients/sab/test", map[string]string{"url": fsab.URL, "apiKey": testutil.SabKey}); code != 200 || out["version"] != "4.3.2" {
		t.Fatalf("good test: %d %v", code, out)
	}
	if code, _ = call(t, "PUT", api+"/clients/sab/new", map[string]string{"url": fsab.URL, "apiKey": ""}); code != 400 {
		t.Fatalf("saving without a key must be refused, got %d", code)
	}
	code, out = call(t, "PUT", api+"/clients/sab/new", map[string]string{"url": fsab.URL + "/", "apiKey": testutil.SabKey})
	if code != 200 || len(cfg.Get().Sabs) != 1 || cfg.Get().Sabs[0].URL != fsab.URL || cfg.Get().Sabs[0].APIKey != testutil.SabKey {
		t.Fatalf("save: %d %+v", code, cfg.Get().Sabs)
	}
	sv := clientOf(out, "sab")
	if sv["connected"] != true || sv["version"] != "4.3.2" || sv["hasKey"] != true {
		t.Fatalf("sab view: %v", sv)
	}
	// a blank key keeps the saved one
	call(t, "PUT", api+"/clients/sab/sab", map[string]string{"url": fsab.URL, "apiKey": ""})
	if cfg.Get().Sabs[0].APIKey != testutil.SabKey {
		t.Fatal("blank key wiped the saved one")
	}

	// the key HolyArrs uses: validated, and blank keeps the saved one
	for _, bad := range []string{"", "short", "has space in it", "a&b=c-longenough"} {
		if code, _ = call(t, "PUT", api+"/clients/emulated-sab", map[string]string{"apiKey": bad}); code != 400 {
			t.Fatalf("key %q accepted (%d)", bad, code)
		}
	}
	if code, _ = call(t, "PUT", api+"/clients/emulated-sab", map[string]string{"apiKey": "holy-key-1234"}); code != 200 || cfg.Get().EmulatedSab.APIKey != "holy-key-1234" {
		t.Fatalf("emulated key: %d", code)
	}
	call(t, "PUT", api+"/clients/emulated-sab", map[string]string{"apiKey": ""})
	if cfg.Get().EmulatedSab.APIKey != "holy-key-1234" {
		t.Fatal("blank key wiped the emulated key")
	}
	if _, out = call(t, "GET", api+"/clients", nil); out["setupDone"] != false {
		t.Fatal("setup is not done without a profile")
	}

	// profiles with a usenet category are checked against SABnzbd's own list
	_, out = call(t, "GET", api+"/profiles", nil)
	if out["sabConnected"] != true || len(out["sabCategories"].([]any)) != 2 {
		t.Fatalf("sab categories (the * catch-all is left out): %v", out["_raw"])
	}
	mk := func(name, cat string) config.Profile {
		p := newProfile(name, "", "/o/"+name)
		p.SabCategory, p.Mode = cat, config.ModeAuto
		return p
	}
	code, out = call(t, "POST", api+"/profiles", mk("Nope", "typo"))
	if code != 400 || !strings.Contains(out["error"].(string), "Config > Categories") {
		t.Fatalf("unknown usenet category: %d %v", code, out["error"])
	}
	if code, out = call(t, "POST", api+"/profiles", mk("Usenet", "tv")); code != 200 {
		t.Fatalf("add usenet profile: %d %v", code, out["error"])
	}
	// a copy or an import has no category yet: it is saved, and does nothing until one is chosen
	if code, out = call(t, "POST", api+"/profiles", newProfile("None", "", "/o/none")); code != 200 {
		t.Fatalf("a profile without any category: %d %v", code, out["error"])
	}
	if _, out = call(t, "GET", api+"/clients", nil); out["setupDone"] != true {
		t.Fatalf("setup is done with SABnzbd, its key and a profile: %v", out["_raw"])
	}

	// jobs: the queue entry of that category, labelled with its client and profile
	_, out = call(t, "GET", api+"/jobs", nil)
	jobs := out["jobs"].([]any)
	if out["configured"] != true || len(jobs) != 1 {
		t.Fatalf("jobs: %v", out["_raw"])
	}
	j := jobs[0].(map[string]any)
	if j["client"] != "sab" || j["name"] != "Show.S01E01.1080p" || j["profile"] != "Usenet" || j["progress"] != 0.42 {
		t.Fatalf("job: %v", j)
	}

	// health has the SABnzbd rows
	_, out = call(t, "GET", api+"/health", nil)
	raw := out["_raw"].(string)
	for _, want := range []string{"Real SABnzbd", "Emulated SABnzbd", "Profile “Usenet” (usenet)"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("health lacks %q: %s", want, raw)
		}
	}

	// no API key ever leaves in a response
	for _, p := range []string{"/clients", "/jobs", "/health", "/profiles", "/requests"} {
		_, o := call(t, "GET", api+p, nil)
		if r := o["_raw"].(string); strings.Contains(r, testutil.SabKey) || strings.Contains(r, "holy-key-1234") {
			t.Fatalf("%s leaks an API key: %s", p, r)
		}
	}
}

func TestSabPathMappingAndCheck(t *testing.T) {
	srv, cfg, _, fsab := setupBoth(t)
	api := srv.URL + "/api"
	root := t.TempDir()
	call(t, "PUT", api+"/clients/sab/new", map[string]string{"url": fsab.URL, "apiKey": testutil.SabKey})
	p := newProfile("Usenet movies", "", filepath.ToSlash(filepath.Join(root, "out")))
	p.SabCategory, p.Mode = "movies", config.ModeAuto
	eng := cfg.Engine()
	eng.WorkDir = filepath.ToSlash(filepath.Join(root, "work"))
	if err := cfg.SetEngine(eng); err != nil {
		t.Skipf("temp dir is not an absolute path on this OS: %v", err)
	}
	if code, out := call(t, "POST", api+"/profiles", p); code != 200 {
		t.Fatalf("add: %d %v", code, out["error"])
	}
	prof := func(rep map[string]any) map[string]any { return rep["profiles"].([]any)[0].(map[string]any) }

	// unmapped: the finished download's folder is not found, and the message says why
	_, rep := call(t, "POST", api+"/paths/check", nil)
	s0 := prof(rep)["samples"].([]any)[0].(map[string]any)
	if s0["source"] != "SABnzbd" || s0["exists"] != false || !strings.Contains(s0["error"].(string), "no mapping rule matched") {
		t.Fatalf("unmapped sample: %v", s0)
	}

	// map SABnzbd's /downloads to a real folder holding the job's folder
	dl := filepath.Join(root, "downloads")
	os.MkdirAll(filepath.Join(dl, "complete", "movies", "Movie.2024.1080p"), 0o755)
	code, view := call(t, "PUT", api+"/clients/sab/sab/pathmap", map[string]any{"rules": []map[string]string{{"client": "/downloads/", "app": filepath.ToSlash(dl)}}})
	if code != 200 || len(clientOf(view, "sab")["pathMap"].([]any)) != 1 {
		t.Fatalf("save sab mapping: %d %v", code, view["_raw"])
	}
	if cfg.Get().Sabs[0].PathMap[0].Client != "/downloads" {
		t.Fatalf("not normalised: %+v", cfg.Get().Sabs[0].PathMap)
	}
	_, rep = call(t, "POST", api+"/paths/check", nil)
	s0 = prof(rep)["samples"].([]any)[0].(map[string]any)
	if s0["exists"] != true || s0["mapped"] != true {
		t.Fatalf("mapped sample should resolve: %v", s0)
	}
	if m := rep["mappings"].([]any)[0].(map[string]any); m["source"] != "SABnzbd" {
		t.Fatalf("mapping source: %v", m)
	}
	if code, _ = call(t, "PUT", api+"/clients/other/x/pathmap", map[string]any{"rules": []map[string]string{}}); code != 404 {
		t.Fatalf("unknown client accepted: %d", code)
	}
}

func TestRequestLogCanBeFilteredBySource(t *testing.T) {
	srv, _, _ := setup(t)
	_, out := call(t, "GET", srv.URL+"/api/requests?source=sab", nil)
	if out["requests"] == nil || len(out["requests"].([]any)) != 0 {
		t.Fatalf("sab log: %v", out["_raw"])
	}
}
