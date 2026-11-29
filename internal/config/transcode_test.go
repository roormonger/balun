package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/store"
)

func open(t *testing.T) (*config.Service, *store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, st, path
}

func profile(name, category, out string) config.Profile {
	p := config.DefaultProfile()
	p.Name, p.Category, p.Paths.OutputDir = name, category, out
	return p
}

func TestDefaultsAreValid(t *testing.T) {
	p := config.DefaultProfile()
	p.Name, p.Category = "x", "y"
	if err := p.Validate(); err != nil {
		t.Fatalf("default profile must validate once named: %v", err)
	}
	e := config.DefaultEngine()
	if err := e.Validate(); err != nil {
		t.Fatalf("default engine must validate: %v", err)
	}
}

func TestProfilesPersistAndOrder(t *testing.T) {
	cfg, st, path := open(t)
	if len(cfg.Profiles()) != 0 {
		t.Fatal("a fresh install has no profiles")
	}
	m, err := cfg.SaveProfile(profile("Movies", "movies", "/transcoded/movies"))
	if err != nil || m.ID == "" {
		t.Fatalf("add: %v %+v", err, m)
	}
	if _, err := cfg.SaveProfile(profile("Shows", "tv", "/transcoded/tv")); err != nil {
		t.Fatal(err)
	}
	// edit keeps the id and the position
	m.Video.Quality = 25
	if _, err := cfg.SaveProfile(m); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st2, _ := store.Open(path)
	defer st2.Close()
	cfg2, _ := config.Load(st2)
	ps := cfg2.Profiles()
	if len(ps) != 2 || ps[0].Name != "Movies" || ps[0].Video.Quality != 25 || ps[1].Name != "Shows" || ps[0].ID != m.ID {
		t.Fatalf("not persisted: %+v", ps)
	}
	if p, ok := cfg2.ProfileForCategory("tv"); !ok || p.Name != "Shows" {
		t.Fatalf("lookup by category: %+v %v", p, ok)
	}
	if _, ok := cfg2.ProfileForCategory("music"); ok {
		t.Fatal("unknown category matched a profile")
	}
}

func TestProfileRules(t *testing.T) {
	cfg, _, _ := open(t)
	a, _ := cfg.SaveProfile(profile("Movies", "movies", "/transcoded/movies"))

	cases := map[string]config.Profile{
		"same name":     profile("movies", "other", "/o"),
		"same category": profile("Other", "movies", "/o"),
		"no name":       profile(" ", "c", "/o"),
		"no category":   profile("N", "", "/o"),
		"relative out":  profile("N", "c", "out"),
		"output=work":   profile("N", "c", config.DefaultEngine().WorkDir),
	}
	bad := profile("N", "c", "/o")
	bad.Video.Quality = 99
	cases["bad qp"] = bad
	for name, p := range cases {
		if _, err := cfg.SaveProfile(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// editing a profile may keep its own name and category
	a.Video.Quality = 24
	if _, err := cfg.SaveProfile(a); err != nil {
		t.Fatalf("re-saving the same profile: %v", err)
	}
	// an unknown id is not silently created
	ghost := profile("Ghost", "ghost", "/o")
	ghost.ID = "nope"
	if _, err := cfg.SaveProfile(ghost); err == nil {
		t.Fatal("unknown id accepted")
	}
	if len(cfg.Profiles()) != 1 {
		t.Fatalf("rejected saves changed the list: %+v", cfg.Profiles())
	}
}

func TestDeleteProfile(t *testing.T) {
	cfg, _, _ := open(t)
	a, _ := cfg.SaveProfile(profile("Movies", "movies", "/o/m"))
	if err := cfg.DeleteProfile(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := cfg.DeleteProfile(a.ID); err == nil {
		t.Fatal("deleting twice should say it is gone")
	}
	// the category is free again
	if _, err := cfg.SaveProfile(profile("Again", "movies", "/o/m")); err != nil {
		t.Fatal(err)
	}
}

func TestEngineRules(t *testing.T) {
	cfg, _, _ := open(t)
	cfg.SaveProfile(profile("Movies", "movies", "/o/m"))
	e := cfg.Engine()
	e.Queue.Concurrency = 4
	if err := cfg.SetEngine(e); err != nil || cfg.Engine().Queue.Concurrency != 4 {
		t.Fatalf("save: %v", err)
	}
	e.WorkDir = "/o/m/"
	if err := cfg.SetEngine(e); err == nil || !strings.Contains(err.Error(), "Movies") {
		t.Fatalf("work folder equal to a profile output must be refused naming it: %v", err)
	}
	e = cfg.Engine()
	e.Queue.Concurrency = 0
	if cfg.SetEngine(e) == nil {
		t.Fatal("bad concurrency accepted")
	}
}

func TestReturnedProfilesAreCopies(t *testing.T) {
	cfg, _, _ := open(t)
	cfg.SaveProfile(profile("Movies", "movies", "/o/m"))
	a := cfg.Profiles()
	a[0].Files.Extensions[0] = "hacked"
	a[0].Name = "hacked"
	b := cfg.Profiles()
	if b[0].Files.Extensions[0] == "hacked" || b[0].Name == "hacked" {
		t.Fatal("mutating a returned copy changed the service's profiles")
	}
}

// An install made before profiles existed had one global policy and one category.
func TestMigrationFromSinglePolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(path)
	defer st.Close()
	st.SetJSON("clients", map[string]any{"qbit": map[string]any{"url": "http://q", "category": "holyarrs"}})
	st.SetJSON("transcode", map[string]any{
		"paths":    map[string]any{"outputDir": "/out", "workDir": "/scratch", "reportedOutputDir": "/media/out"},
		"video":    map[string]any{"qp": 30},
		"progress": map[string]any{"downloadShare": 0.8},
		"queue":    map[string]any{"concurrency": 3, "failurePolicy": "fail_closed"},
	})
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	ps := cfg.Profiles()
	if len(ps) != 1 || ps[0].Name != "Default" || ps[0].Category != "holyarrs" || ps[0].Video.Quality != 30 ||
		ps[0].Video.Preset != "p5" || ps[0].Paths.OutputDir != "/out" || ps[0].Paths.ReportedOutputDir != "/media/out" {
		t.Fatalf("profile: %+v", ps)
	}
	e := cfg.Engine()
	if e.WorkDir != "/scratch" || e.Queue.Concurrency != 3 || e.Queue.FailurePolicy != "fail_closed" || e.Progress.DownloadShare != 0.8 {
		t.Fatalf("engine: %+v", e)
	}
	if q := cfg.Get().Qbits; len(q) != 1 || q[0].URL != "http://q" || q[0].ID != "qbittorrent" {
		t.Fatal("client settings lost")
	}

	// the migration is stored: deleting the profile must not bring it back on restart
	if err := cfg.DeleteProfile(ps[0].ID); err != nil {
		t.Fatal(err)
	}
	cfg2, _ := config.Load(st)
	if len(cfg2.Profiles()) != 0 {
		t.Fatal("migration ran again")
	}
}

func TestMigrationWithoutCategoryMakesNoProfile(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	st.SetJSON("transcode", map[string]any{"video": map[string]any{"qp": 30}})
	cfg, _ := config.Load(st)
	if len(cfg.Profiles()) != 0 {
		t.Fatalf("a policy with no category cannot become a profile: %+v", cfg.Profiles())
	}
}

func TestProfileCategoriesPerClient(t *testing.T) {
	cfg, _, _ := open(t)

	// a usenet-only profile is fine
	u := profile("Usenet movies", "", "/o/u")
	u.SabCategory = "movies-nzb"
	if _, err := cfg.SaveProfile(u); err != nil {
		t.Fatalf("usenet-only profile: %v", err)
	}
	// both categories on one profile is fine too
	b := profile("Shows", "tv", "/o/s")
	b.SabCategory = "tv-nzb"
	if _, err := cfg.SaveProfile(b); err != nil {
		t.Fatalf("both categories: %v", err)
	}
	// but neither is not
	if _, err := cfg.SaveProfile(profile("None", "", "/o/n")); err == nil {
		t.Fatal("a profile without any category was accepted")
	}
	// the usenet category is unique too, and an empty one never counts as a clash
	d := profile("Dup", "other", "/o/d")
	d.SabCategory = "movies-nzb"
	if _, err := cfg.SaveProfile(d); err == nil || !strings.Contains(err.Error(), "Usenet movies") {
		t.Fatalf("duplicate usenet category: %v", err)
	}
	e := profile("NoSab", "another", "/o/e") // empty SabCategory, like "Usenet movies" has an empty Category
	if _, err := cfg.SaveProfile(e); err != nil {
		t.Fatalf("empty categories must not clash: %v", err)
	}

	if p, ok := cfg.ProfileForSabCategory("tv-nzb"); !ok || p.Name != "Shows" {
		t.Fatalf("lookup by usenet category: %+v %v", p, ok)
	}
	if _, ok := cfg.ProfileForSabCategory(""); ok {
		t.Fatal("an empty category matched a profile")
	}
	if _, ok := cfg.ProfileForCategory(""); ok {
		t.Fatal("an empty category matched a profile")
	}
}

func TestLogSettings(t *testing.T) {
	cfg, st, path := open(t)
	if l := cfg.Logs(); l.MaxItems != 500 || l.MaxAgeDays != 0 {
		t.Fatalf("defaults: %+v", l)
	}
	if err := cfg.SetLogs(config.Logs{MaxItems: 100, MaxAgeDays: 30}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []config.Logs{{MaxItems: -1}, {MaxItems: 100001}, {MaxAgeDays: -5}, {MaxAgeDays: 4000}} {
		if cfg.SetLogs(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	// 0 means "no limit" for either rule
	if err := cfg.SetLogs(config.Logs{}); err != nil {
		t.Fatalf("both off: %v", err)
	}
	cfg.SetLogs(config.Logs{MaxItems: 100, MaxAgeDays: 30})
	st.Close()

	st2, _ := store.Open(path)
	defer st2.Close()
	cfg2, _ := config.Load(st2)
	if l := cfg2.Logs(); l.MaxItems != 100 || l.MaxAgeDays != 30 {
		t.Fatalf("not persisted: %+v", l)
	}
}
