package holyarrs_test

import (
	"context"
	"strings"
	"testing"

	"holytranscode/internal/holyarrs"
	"holytranscode/internal/testutil"
)

func TestNormalizeAndHost(t *testing.T) {
	for in, want := range map[string]string{
		" http://h:6262/ ":               "http://h:6262",
		"http://h:6262/api/v1":           "http://h:6262",
		"http://h:6262/holyarrs/":        "http://h:6262/holyarrs",
		"http://h:6262/holyarrs/api/v1/": "http://h:6262/holyarrs",
	} {
		if got := holyarrs.Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if holyarrs.Host("HTTP://Server:6262/x") != "server:6262" {
		t.Fatal("host")
	}
	if _, err := holyarrs.New("", "k"); err != holyarrs.ErrNotConfigured {
		t.Fatalf("empty: %v", err)
	}
	if _, err := holyarrs.New("ftp://h", "k"); err == nil {
		t.Fatal("non-http accepted")
	}
}

func TestCheckReportsEachRoute(t *testing.T) {
	f := testutil.NewFakeHolyArrs("")
	defer f.Close()
	c, _ := holyarrs.New(f.URL+"/", testutil.HolyArrsKey)
	rep := c.Check(context.Background())
	if !rep.Connected || rep.Version != "1.2.3" || rep.Error != "" || len(rep.Probes) != 5 {
		t.Fatalf("report: %+v", rep)
	}
	for _, p := range rep.Probes {
		if !p.OK {
			t.Fatalf("probe %+v", p)
		}
	}
	// the key travels in the header only, never in an address
	for i, k := range f.Keys() {
		if k != testutil.HolyArrsKey {
			t.Fatalf("call %d sent key %q", i, k)
		}
	}
	for _, u := range f.URLs() {
		if strings.Contains(u, testutil.HolyArrsKey) || strings.Contains(strings.ToLower(u), "key") {
			t.Fatalf("the key is in an address: %s", u)
		}
	}
}

func TestCheckExplainsProblems(t *testing.T) {
	f := testutil.NewFakeHolyArrs("")
	defer f.Close()

	// wrong key
	c, _ := holyarrs.New(f.URL, "wrong")
	if rep := c.Check(context.Background()); rep.Connected || !strings.Contains(rep.Error, "refused the API key") || len(rep.Probes) != 0 {
		t.Fatalf("wrong key: %+v", rep)
	}

	// a key that may read some routes but not others (a narrow scope)
	f.ForbidRoutes["/settings/downloaders"] = true
	f.ForbidRoutes["/settings/import-folders"] = true
	c, _ = holyarrs.New(f.URL, testutil.HolyArrsKey)
	rep := c.Check(context.Background())
	if !rep.Connected {
		t.Fatalf("%+v", rep)
	}
	ok := map[string]bool{}
	for _, p := range rep.Probes {
		ok[p.Name] = p.OK
		if !p.OK && (p.Status != 403 || !strings.Contains(p.Detail, "not allowed")) {
			t.Fatalf("a forbidden route is explained: %+v", p)
		}
	}
	if !ok["Downloads"] || !ok["Imports"] || ok["Downloader settings"] || ok["Import folders"] {
		t.Fatalf("per-route results: %v", ok)
	}

	// nothing listens
	dead, _ := holyarrs.New("http://127.0.0.1:1", testutil.HolyArrsKey)
	if rep := dead.Check(context.Background()); rep.Connected || !strings.Contains(rep.Error, "cannot reach HolyArrs") {
		t.Fatalf("unreachable: %+v", rep)
	}
}

func TestURLBaseIsHonouredAndMissingBaseIsExplained(t *testing.T) {
	f := testutil.NewFakeHolyArrs("/holyarrs")
	defer f.Close()
	with, _ := holyarrs.New(f.URL+"/holyarrs", testutil.HolyArrsKey)
	if rep := with.Ping(context.Background()); !rep.Connected {
		t.Fatalf("with the base: %+v", rep)
	}
	// pasting the full API address works too
	full, _ := holyarrs.New(f.URL+"/holyarrs/api/v1", testutil.HolyArrsKey)
	if rep := full.Ping(context.Background()); !rep.Connected {
		t.Fatalf("with /api/v1 pasted: %+v", rep)
	}
	without, _ := holyarrs.New(f.URL, testutil.HolyArrsKey)
	if rep := without.Ping(context.Background()); rep.Connected || !strings.Contains(rep.Error, "URL base") {
		t.Fatalf("without the base: %+v", rep)
	}
}

func TestKeyNeverAppearsInErrors(t *testing.T) {
	c, _ := holyarrs.New("http://127.0.0.1:1", "super-secret-key-value")
	rep := c.Ping(context.Background())
	if rep.Connected || strings.Contains(rep.Error, "super-secret-key-value") {
		t.Fatalf("error: %q", rep.Error)
	}
}
