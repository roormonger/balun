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

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	sabfront "balun/internal/front/sab"
	"balun/internal/store"
	"balun/internal/testutil"
	"balun/internal/web"
)

// Both emulated clients answer on the one backend port, with no path added.
func TestBothClientsOnTheBackendPort(t *testing.T) {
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
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: fq.URL, Username: "admin", Password: "secret"}}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "pw"}
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: fs.URL, APIKey: testutil.SabKey}}
		s.EmulatedSab = config.EmulatedSab{APIKey: "holy-sab-key"}
	})
	qp, sp := backend.NewProvider(cfg), sabbackend.NewProvider(cfg)
	srv := httptest.NewServer(web.Backend(front.New(cfg, qp, st), sabfront.New(cfg, sp, st)))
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

	// qBittorrent, with its login session
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if code, _ := get(c, "/api/v2/app/version"); code != http.StatusForbidden {
		t.Fatalf("not logged in must be refused, got %d", code)
	}
	resp, err := c.PostForm(srv.URL+"/api/v2/auth/login", url.Values{"username": {"holy"}, "password": {"pw"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if code, body := get(c, "/api/v2/app/version"); code != 200 || body != "v5.0.0" {
		t.Fatalf("version %d %q (the real client's)", code, body)
	}
	if code, body := get(c, "/api/v2/torrents/info"); code != 200 || !strings.Contains(body, "Movie.2024.1080p") {
		t.Fatalf("torrents %d %q", code, body)
	}

	// SABnzbd, at /api and under its usual /sabnzbd base
	for _, base := range []string{"", "/sabnzbd"} {
		if code, body := get(http.DefaultClient, base+"/api?mode=version&output=json"); code != 200 || !strings.Contains(body, "4.3.2") {
			t.Fatalf("%q version: %d %q", base, code, body)
		}
		if code, body := get(http.DefaultClient, base+"/api?mode=get_cats&output=json&apikey=holy-sab-key"); code != 200 || !strings.Contains(body, "movies") {
			t.Fatalf("%q categories: %d %q", base, code, body)
		}
		if code, _ := get(http.DefaultClient, base+"/api?mode=queue&output=json&apikey=wrong"); code != http.StatusForbidden {
			t.Fatalf("%q: a wrong key must be refused, got %d", base, code)
		}
	}

	// each door logs under its own source, and anything else is a plain 404
	for _, src := range []string{front.Source, sabfront.Source} {
		if eps, err := st.EndpointSummaries(src); err != nil || len(eps) == 0 {
			t.Fatalf("%s log: %v %v", src, eps, err)
		}
	}
	if code, _ := get(http.DefaultClient, "/settings"); code != 404 {
		t.Fatalf("the backend port has no GUI: %d", code)
	}
}
