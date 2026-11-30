package config_test

import (
	"errors"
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
	if category != "" {
		p.Mode = config.ModeAuto
	}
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
		"same name":    profile("movies", "other", "/o"),
		"no name":      profile(" ", "c", "/o"),
		"relative out": profile("N", "c", "out"),
		"output=work":  profile("N", "c", config.DefaultEngine().WorkDir),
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
	u.SabCategory, u.Mode = "movies-nzb", config.ModeAuto
	if _, err := cfg.SaveProfile(u); err != nil {
		t.Fatalf("usenet-only profile: %v", err)
	}
	// both categories on one profile is fine too
	b := profile("Shows", "tv", "/o/s")
	b.SabCategory, b.Mode = "tv-nzb", config.ModeAuto
	if _, err := cfg.SaveProfile(b); err != nil {
		t.Fatalf("both categories: %v", err)
	}
	// neither is allowed (a copy or an import has none yet), and an empty category never clashes
	if _, err := cfg.SaveProfile(profile("None", "", "/o/n")); err != nil {
		t.Fatalf("a profile without any category: %v", err)
	}
	if _, err := cfg.SaveProfile(profile("None 2", "", "/o/n2")); err != nil {
		t.Fatalf("two profiles without a category: %v", err)
	}
	// the usenet category is unique too, and an empty one never counts as a clash
	d := profile("Dup", "other", "/o/d")
	d.SabCategory, d.Mode = "movies-nzb", config.ModeAuto
	if got, err := cfg.SaveProfile(d); err != nil || !got.Disabled {
		t.Fatalf("a duplicate usenet category is saved, but off: %v %+v", err, got.Disabled)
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

func TestProfileEnabledNeedsCompleteAndNoConflict(t *testing.T) {
	cfg, _, _ := open(t)
	a, err := cfg.SaveProfile(profile("A", "movies", "/o/a"))
	if err != nil || a.Disabled {
		t.Fatalf("a complete profile is saved on: %v %+v", err, a.Disabled)
	}
	// the same category in a second profile: saved, but off, and it says why
	b, err := cfg.SaveProfile(profile("B", "movies", "/o/b"))
	if err != nil || !b.Disabled {
		t.Fatalf("a conflicting profile is saved off: %v %+v", err, b.Disabled)
	}
	if probs := cfg.ProfileProblems(b); len(probs) != 1 || !strings.Contains(probs[0], "“A” already watches the torrent category “movies”") {
		t.Fatalf("problems: %v", probs)
	}
	var nr *config.NotReadyError
	if _, err := cfg.SetProfileEnabled(b.ID, true); !errors.As(err, &nr) {
		t.Fatalf("turning on a conflicting profile: %v", err)
	}
	if got := cfg.ActiveProfiles(); len(got) != 1 || got[0].Name != "A" {
		t.Fatalf("active: %+v", got)
	}
	// once A is off, B can be on, and then A is the one that cannot
	if _, err := cfg.SetProfileEnabled(a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.SetProfileEnabled(b.ID, true); err != nil {
		t.Fatalf("the conflict is gone: %v", err)
	}
	if _, err := cfg.SetProfileEnabled(a.ID, true); !errors.As(err, &nr) {
		t.Fatalf("A must wait for B: %v", err)
	}
	// the other client's category does not clash with a torrent one
	c := profile("C", "", "/o/c")
	c.SabCategory, c.Mode = "movies", config.ModeAuto
	if got, err := cfg.SaveProfile(c); err != nil || got.Disabled {
		t.Fatalf("a usenet category of the same name is another category: %v %+v", err, got.Disabled)
	}
	// an automatic profile needs a category; a manual one needs none and never clashes
	auto := profile("None", "", "/o/n")
	auto.Mode = config.ModeAuto
	if _, err := cfg.SaveProfile(auto); err == nil || !strings.Contains(err.Error(), "needs a download category") {
		t.Fatalf("automatic without a category: %v", err)
	}
	man, err := cfg.SaveProfile(profile("Manual", "", "/o/m"))
	if err != nil || man.Disabled || man.Mode != config.ModeManual {
		t.Fatalf("a manual profile needs no category: %v %+v", err, man)
	}
	if got := cfg.ActiveProfiles(); len(got) != 2 {
		t.Fatalf("a manual profile watches nothing: %+v", got)
	}
	// turning one off is always allowed, and unknown ids are not found
	if _, err := cfg.SetProfileEnabled("nope", false); !errors.Is(err, config.ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

// Profiles saved before they had a type and a failure policy take what the shared settings said.
func TestProfilesSavedBeforeTypeAndFailurePolicyAreUpgraded(t *testing.T) {
	for _, on := range []bool{true, false} {
		_, st, _ := open(t)
		d := config.DefaultProfile()
		d.Name, d.Category, d.Mode, d.OnFailure = "Old", "tv", "", ""
		none := d
		none.Name, none.Category = "NoCategory", ""
		d2 := d
		d2.Name, d2.Category = "Old2", "movies"
		if err := st.SetJSON("profiles", []config.Profile{d, d2, none}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJSON("engine", map[string]any{
			"workDir": "/w", "autoProcess": on, "queue": map[string]any{"concurrency": 2, "failurePolicy": "fail_closed"},
			"progress": map[string]any{"downloadShare": 0.9},
		}); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(st)
		if err != nil {
			t.Fatal(err)
		}
		want := config.ModeManual
		if on {
			want = config.ModeAuto
		}
		got := cfg.Profiles()
		if got[0].Mode != want || got[1].Mode != want || got[0].OnFailure != "fail_closed" {
			t.Fatalf("autoProcess=%v: %q %q %q", on, got[0].Mode, got[1].Mode, got[0].OnFailure)
		}
		if got[2].Mode != config.ModeManual {
			t.Fatalf("without a category it cannot be automatic: %q", got[2].Mode)
		}
		// saved: the next load does not decide again
		if cfg2, _ := config.Load(st); cfg2.Profiles()[0].Mode != want {
			t.Fatal("the upgrade is saved")
		}
	}
}

func TestWorkFolderComesFromTheEnvironment(t *testing.T) {
	t.Setenv("WORK_DIR", "/scratch/work")
	cfg, _, _ := open(t)
	if got := cfg.Engine().WorkDir; got != "/scratch/work" {
		t.Fatalf("work dir: %q", got)
	}
}
