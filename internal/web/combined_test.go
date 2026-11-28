package web_test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	backend "holytranscode/internal/backend/qbit"
	sabbackend "holytranscode/internal/backend/sab"
	"holytranscode/internal/config"
	front "holytranscode/internal/front/qbit"
	sabfront "holytranscode/internal/front/sab"
	"holytranscode/internal/store"
	"holytranscode/internal/testutil"
	"holytranscode/internal/web"
)

func TestEverythingOnTheGUIPort(t *testing.T) {
	t.Setenv("GUI_PASSWORD", "gui-secret-pw") // the doors have their own credentials: the GUI password is not theirs
	fq, fs := testutil.NewFakeQbit(), testutil.NewFakeSab()
	defer fq.Close()
	defer fs.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, _ := config.Load(st)
	cfg.Update(func(s *config.Settings) {
		s.Qbit = config.Qbit{URL: fq.URL, Username: "admin", Password: "secret"}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "pw"}
		s.Sab = config.Sab{URL: fs.URL, APIKey: testutil.SabKey}
		s.EmulatedSab = config.EmulatedSab{APIKey: "holy-sab-key"}
	})
	qp, sp := backend.NewProvider(cfg), sabbackend.NewProvider(cfg)
	gui, err := web.New(cfg, st, qp, sp, "off", "off")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(web.Combined(gui.Handler(), front.New(cfg, qp, st), sabfront.New(cfg, sp, st)))
	defer srv.Close()

	get := func(c *http.Client, path string) (int, string) {
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// qBittorrent: at the root and under /qbit, each with its own login session
	for _, base := range []string{"", "/qbit"} {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		if code, _ := get(c, base+"/api/v2/app/version"); code != http.StatusForbidden {
			t.Fatalf("%q: not logged in must be refused, got %d", base, code)
		}
		resp, err := c.PostForm(srv.URL+base+"/api/v2/auth/login", url.Values{"username": {"holy"}, "password": {"pw"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if code, body := get(c, base+"/api/v2/app/version"); code != 200 || body != "v5.0.0" {
			t.Fatalf("%q: version %d %q (the real client's)", base, code, body)
		}
		if code, body := get(c, base+"/api/v2/torrents/info"); code != 200 || !strings.Contains(body, "Movie.2024.1080p") {
			t.Fatalf("%q: torrents %d %q", base, code, body)
		}
	}

	// SABnzbd: under /sab and under its usual /sabnzbd base
	for _, base := range []string{"/sab", "/sabnzbd"} {
		if code, body := get(http.DefaultClient, base+"/api?mode=version&output=json"); code != 200 || !strings.Contains(body, "4.3.2") {
			t.Fatalf("%s version: %d %q", base, code, body)
		}
		if code, body := get(http.DefaultClient, base+"/api?mode=get_cats&output=json&apikey=holy-sab-key"); code != 200 || !strings.Contains(body, "movies") {
			t.Fatalf("%s categories: %d %q", base, code, body)
		}
		if code, _ := get(http.DefaultClient, base+"/api?mode=queue&output=json&apikey=wrong"); code != http.StatusForbidden {
			t.Fatalf("%s: a wrong key must be refused, got %d", base, code)
		}
	}

	// the GUI and its API are untouched, and each door still logs under its own source
	if code, _ := get(http.DefaultClient, "/api/health"); code != http.StatusUnauthorized {
		t.Fatalf("the GUI's API is behind its password even on the shared port: %d", code)
	}
	if code, body := get(http.DefaultClient, "/api/auth/status"); code != 200 || !strings.Contains(body, `"required":true`) {
		t.Fatalf("auth status: %d %q", code, body)
	}
	if code, _ := get(http.DefaultClient, "/settings"); code != 200 && code != http.StatusServiceUnavailable {
		t.Fatalf("gui page: %d", code)
	}
	for _, src := range []string{front.Source, sabfront.Source} {
		if eps, err := st.EndpointSummaries(src); err != nil || len(eps) == 0 {
			t.Fatalf("%s log: %v %v", src, eps, err)
		}
	}
	// unknown paths under a prefix are the door's 404, not the GUI page
	if code, _ := get(http.DefaultClient, "/qbit/something"); code != 404 {
		t.Fatalf("unknown path under /qbit: %d", code)
	}
}
