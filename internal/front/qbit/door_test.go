package qbit_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	"balun/internal/store"
	"balun/internal/testutil"
)

type env struct {
	fake *testutil.FakeQbit
	door *httptest.Server
	st   *store.Store
	hc   *http.Client
	cfg  *config.Service
}

func setup(t *testing.T) *env {
	t.Helper()
	fake := testutil.NewFakeQbit()
	t.Cleanup(fake.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Update(func(s *config.Settings) {
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: fake.URL, Username: "admin", Password: "secret"}}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "pw"}
	}); err != nil {
		t.Fatal(err)
	}
	door := httptest.NewServer(front.New(cfg, backend.NewProvider(cfg), st))
	t.Cleanup(door.Close)
	jar, _ := cookiejar.New(nil)
	return &env{fake: fake, door: door, st: st, hc: &http.Client{Jar: jar}, cfg: cfg}
}

func (e *env) login(t *testing.T, user, pass string) string {
	t.Helper()
	resp, err := e.hc.PostForm(e.door.URL+"/api/v2/auth/login", url.Values{"username": {user}, "password": {pass}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func (e *env) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := e.hc.Get(e.door.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestLoginAndPassthrough(t *testing.T) {
	e := setup(t)

	if code, _ := e.get(t, "/api/v2/app/version"); code != http.StatusForbidden {
		t.Fatalf("unauthenticated request: got %d, want 403", code)
	}
	if got := e.login(t, "holy", "wrong"); got != "Fails." {
		t.Fatalf("bad login: got %q", got)
	}
	if got := e.login(t, "admin", "secret"); got != "Fails." { // the real client's creds must not work on the door
		t.Fatalf("real creds accepted on the emulated door: %q", got)
	}
	if got := e.login(t, "holy", "pw"); got != "Ok." {
		t.Fatalf("good login: got %q", got)
	}
	code, body := e.get(t, "/api/v2/app/version")
	if code != 200 || body != "v5.0.0" {
		t.Fatalf("version: %d %q", code, body)
	}
	code, body = e.get(t, "/api/v2/torrents/info")
	if code != 200 || !strings.Contains(body, "Movie.2024.1080p") {
		t.Fatalf("torrents/info: %d %q", code, body)
	}
}

func TestRealClientLoginAnswering204(t *testing.T) {
	fake := testutil.NewFakeQbit()
	fake.Login204 = true
	defer fake.Close()
	cl, err := backend.New(fake.URL, "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	v, err := cl.Version(context.Background())
	if err != nil || v != "v5.0.0" {
		t.Fatalf("204 login should work: %q %v", v, err)
	}
	bad, _ := backend.New(fake.URL, "admin", "wrong")
	if _, err := bad.Version(context.Background()); err == nil {
		t.Fatal("wrong password must still fail")
	}
}

func TestRealSessionNeverLeaks(t *testing.T) {
	e := setup(t)
	e.login(t, "holy", "pw")
	resp, err := e.hc.Get(e.door.URL + "/api/v2/app/version")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Header.Values("Set-Cookie") {
		if strings.Contains(c, "real-sid") {
			t.Fatalf("real client's SID leaked to the manager: %s", c)
		}
	}
}

func TestReloginWhenRealSessionExpires(t *testing.T) {
	e := setup(t)
	e.login(t, "holy", "pw")
	e.get(t, "/api/v2/app/version")
	before := e.fake.LoginCount()
	e.fake.ExpireSession("real-sid-2")
	code, body := e.get(t, "/api/v2/app/version")
	if code != 200 || body != "v5.0.0" {
		t.Fatalf("after expiry: %d %q", code, body)
	}
	if e.fake.LoginCount() != before+1 {
		t.Fatalf("expected exactly one re-login, logins %d -> %d", before, e.fake.LoginCount())
	}
}

func TestMultipartAddIsForwardedAndLoggedWithoutSecrets(t *testing.T) {
	e := setup(t)
	e.login(t, "holy", "pw")

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("urls", "magnet:?xt=urn:btih:abc&tr=http://tracker/announce?passkey=SECRETKEY")
	_ = mw.WriteField("category", "holyarrs")
	_ = mw.Close()
	resp, err := e.hc.Post(e.door.URL+"/api/v2/torrents/add", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if got := e.fake.AddedCategories(); len(got) != 1 || got[0] != "holyarrs" {
		t.Fatalf("real client did not receive the add: %v", got)
	}
	if !strings.Contains(e.fake.LastAddURLs(), "SECRETKEY") {
		t.Fatalf("the real client must receive the full URL, got %q", e.fake.LastAddURLs())
	}

	logs, err := e.st.ListRequests(50)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logs {
		if strings.Contains(l.Detail, "SECRETKEY") || strings.Contains(l.Query, "SECRETKEY") {
			t.Fatalf("tracker passkey in request log: %+v", l)
		}
		if l.Path == "/api/v2/auth/login" && strings.Contains(l.Detail, "pw") {
			t.Fatalf("password in request log: %+v", l)
		}
		if l.Path == "/api/v2/torrents/add" && !strings.Contains(l.Detail, "category=holyarrs") {
			t.Fatalf("add detail missing category: %q", l.Detail)
		}
	}
	sums, _ := e.st.EndpointSummaries(front.Source)
	if len(sums) == 0 {
		t.Fatal("no endpoint summaries recorded")
	}
}

func TestLoginRefusedUntilCredentialsSet(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	cfg, _ := config.Load(st)
	door := httptest.NewServer(front.New(cfg, backend.NewProvider(cfg), st))
	defer door.Close()
	resp, err := http.PostForm(door.URL+"/api/v2/auth/login", url.Values{"username": {""}, "password": {""}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "Fails." {
		t.Fatalf("empty credentials must not log in, got %q", b)
	}
}
