package sab_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	backend "balun/internal/backend/sab"
	"balun/internal/config"
	front "balun/internal/front/sab"
	"balun/internal/store"
	"balun/internal/testutil"
)

const holyKey = "holy-emulated-key"

type env struct {
	fake *testutil.FakeSab
	door *httptest.Server
	st   *store.Store
	cfg  *config.Service
}

func setup(t *testing.T) *env {
	t.Helper()
	fake := testutil.NewFakeSab()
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
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: fake.URL, APIKey: testutil.SabKey}}
		s.EmulatedSab = config.EmulatedSab{APIKey: holyKey}
	}); err != nil {
		t.Fatal(err)
	}
	door := httptest.NewServer(front.New(cfg, backend.NewProvider(cfg), st))
	t.Cleanup(door.Close)
	return &env{fake: fake, door: door, st: st, cfg: cfg}
}

func (e *env) get(t *testing.T, pathAndQuery string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(e.door.URL + pathAndQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestKeyIsRequiredAndSwapped(t *testing.T) {
	e := setup(t)

	// no key and a wrong key are refused in SABnzbd's own words, and never reach the real one
	for _, q := range []string{"/api?mode=queue&output=json", "/api?mode=queue&output=json&apikey=wrong", "/api?mode=queue&apikey=" + testutil.SabKey} {
		code, body, _ := e.get(t, q)
		if code != http.StatusForbidden || !strings.Contains(body, "API Key Incorrect") {
			t.Fatalf("%s: %d %s", q, code, body)
		}
	}
	if n := len(e.fake.Calls()); n != 0 {
		t.Fatalf("refused requests must not be forwarded, got %d calls", n)
	}

	// the right (emulated) key is forwarded with the REAL key swapped in
	code, body, hdr := e.get(t, "/api?mode=get_cats&output=json&apikey="+holyKey)
	if code != 200 || !strings.Contains(body, `"movies"`) {
		t.Fatalf("passthrough: %d %s", code, body)
	}
	last := e.fake.LastCall()
	if last.Query.Get("apikey") != testutil.SabKey || last.Query.Get("mode") != "get_cats" {
		t.Fatalf("real key not swapped in: %v", last.Query)
	}
	if hdr.Get("Set-Cookie") != "" {
		t.Fatal("the real SABnzbd's session cookie leaked to the manager")
	}

	// the usual /sabnzbd base works too
	if code, _, _ := e.get(t, "/sabnzbd/api?mode=version&output=json"); code != 200 {
		t.Fatalf("/sabnzbd/api: %d", code)
	}
	// other paths are not the API
	if code, _, _ := e.get(t, "/something"); code != 404 {
		t.Fatalf("non-API path: %d", code)
	}
}

func TestVersionNeedsNoKeyAndAuthIsEmulated(t *testing.T) {
	e := setup(t)
	code, body, _ := e.get(t, "/api?mode=version&output=json")
	if code != 200 || !strings.Contains(body, "4.3.2") {
		t.Fatalf("version is the real one: %d %s", code, body)
	}
	before := len(e.fake.Calls())
	code, body, _ = e.get(t, "/api?mode=auth&output=json")
	if code != 200 || !strings.Contains(body, "apikey") || len(e.fake.Calls()) != before {
		t.Fatalf("auth must be answered locally: %d %s", code, body)
	}
}

func TestRefusedUntilEmulatedKeyIsSet(t *testing.T) {
	e := setup(t)
	e.cfg.Update(func(s *config.Settings) { s.EmulatedSab.APIKey = "" })
	// an empty key must never match an empty apikey parameter
	for _, q := range []string{"/api?mode=queue", "/api?mode=queue&apikey="} {
		if code, _, _ := e.get(t, q); code != http.StatusForbidden {
			t.Fatalf("%s: %d", q, code)
		}
	}
}

func TestFormEncodedAndMultipartKeysAreSwapped(t *testing.T) {
	e := setup(t)

	// key in a form-encoded body
	form := url.Values{"mode": {"queue"}, "apikey": {holyKey}, "name": {"delete"}}
	resp, err := http.PostForm(e.door.URL+"/api", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	last := e.fake.LastCall()
	if resp.StatusCode != 200 || strings.Contains(string(last.Body), holyKey) || !strings.Contains(string(last.Body), testutil.SabKey) {
		t.Fatalf("form body: %d %q", resp.StatusCode, last.Body)
	}

	// an NZB upload with the key as a multipart field: the file must arrive intact
	nzb := []byte("<nzb>" + strings.Repeat("x", 5000) + "</nzb>")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("mode", "addfile")
	mw.WriteField("apikey", holyKey)
	mw.WriteField("cat", "movies")
	fw, _ := mw.CreateFormFile("nzbfile", "Movie.nzb")
	fw.Write(nzb)
	mw.Close()
	req, _ := http.NewRequest("POST", e.door.URL+"/api", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("multipart add: %d", resp.StatusCode)
	}
	last = e.fake.LastCall()
	if last.Query.Get("apikey") != testutil.SabKey {
		t.Fatalf("query key: %v", last.Query)
	}
	if bytes.Contains(last.Body, []byte(holyKey)) || !bytes.Contains(last.Body, []byte(testutil.SabKey)) || !bytes.Contains(last.Body, nzb) {
		t.Fatalf("multipart body damaged or leaking the manager's key (%d bytes)", len(last.Body))
	}
}

func TestLogNeverContainsSecrets(t *testing.T) {
	e := setup(t)
	e.get(t, "/api?mode=queue&output=json&apikey="+holyKey)
	e.get(t, "/api?mode=addurl&name="+url.QueryEscape("https://indexer.example/getnzb?apikey=INDEXERSECRET")+"&cat=movies&apikey="+holyKey)
	e.get(t, "/api?mode=queue&apikey=wrong-key-attempt")

	reqs, err := e.st.ListRequests(20)
	if err != nil || len(reqs) != 3 {
		t.Fatalf("log rows: %v %d", err, len(reqs))
	}
	for _, r := range reqs {
		all := r.Path + r.Query + r.Note + r.Detail
		for _, secret := range []string{holyKey, testutil.SabKey, "INDEXERSECRET", "wrong-key-attempt"} {
			if strings.Contains(all, secret) {
				t.Fatalf("secret %q in log row %+v", secret, r)
			}
		}
		if r.Source != front.Source {
			t.Fatalf("source: %q", r.Source)
		}
	}
	// the mode is part of the logged path, so the endpoint summary tells the modes apart
	if reqs[1].Path != "/api [mode=addurl]" || reqs[2].Path != "/api [mode=queue]" {
		t.Fatalf("paths: %q %q", reqs[1].Path, reqs[2].Path)
	}
	// the addurl row still tells us what was asked
	if q := reqs[1].Query; !strings.Contains(q, "mode=addurl") || !strings.Contains(q, "cat=movies") || !strings.Contains(q, "name=<") {
		t.Fatalf("addurl log: %q", q)
	}
}

func TestBackendNotConfigured(t *testing.T) {
	e := setup(t)
	e.cfg.Update(func(s *config.Settings) { s.Sabs = nil })
	if code, _, _ := e.get(t, "/api?mode=queue&apikey="+holyKey); code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", code)
	}
}

// If the real SABnzbd is unreachable, the manager and the request log learn that, but never the real key.
func TestBackendDownNeverLeaksTheRealKey(t *testing.T) {
	e := setup(t)
	e.fake.Close() // the real SABnzbd goes away
	code, body, _ := e.get(t, "/api?mode=queue&output=json&apikey="+holyKey)
	if code != http.StatusBadGateway || strings.Contains(body, testutil.SabKey) || strings.Contains(body, holyKey) {
		t.Fatalf("response: %d %q", code, body)
	}
	reqs, _ := e.st.ListRequests(5)
	for _, r := range reqs {
		all := r.Path + r.Query + r.Note + r.Detail
		if strings.Contains(all, testutil.SabKey) || strings.Contains(all, holyKey) {
			t.Fatalf("the log leaks a key: %+v", r)
		}
	}
}

// With several SABnzbds, /<id>/api (and /<id>/sabnzbd/api) reaches that one; plain /api reaches
// the first enabled one.
func TestRoutesToTheClientNamedInThePath(t *testing.T) {
	e := setup(t)
	second := testutil.NewFakeSab()
	t.Cleanup(second.Close)
	second.Categories = []string{"*", "anime"}
	if err := e.cfg.Update(func(s *config.Settings) {
		s.PutSab(config.Sab{Name: "Second", URL: second.URL, APIKey: testutil.SabKey})
	}); err != nil {
		t.Fatal(err)
	}
	cats := "mode=get_cats&output=json&apikey=" + holyKey
	for path, want := range map[string]string{
		"/api?" + cats:                "movies",
		"/sab/api?" + cats:            "movies",
		"/second/api?" + cats:         "anime",
		"/second/sabnzbd/api?" + cats: "anime",
	} {
		if code, body, _ := e.get(t, path); code != 200 || !strings.Contains(body, want) {
			t.Fatalf("%s: %d %s, want %q", path, code, body, want)
		}
	}
	// the key is still checked, an unknown id is not an API path, and a disabled client is unavailable
	if code, _, _ := e.get(t, "/second/api?mode=queue&apikey=wrong"); code != http.StatusForbidden {
		t.Fatalf("wrong key: %d", code)
	}
	if code, _, _ := e.get(t, "/nope/api?"+cats); code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", code)
	}
	e.cfg.Update(func(s *config.Settings) { s.Sabs[0].Disabled = true })
	if code, body, _ := e.get(t, "/api?"+cats); code != 200 || !strings.Contains(body, "anime") {
		t.Fatalf("default after disabling the first: %d %s", code, body)
	}
	if code, _, _ := e.get(t, "/sab/api?"+cats); code != http.StatusServiceUnavailable {
		t.Fatalf("disabled client by id: %d", code)
	}
}
