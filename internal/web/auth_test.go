package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"balun/internal/auth"
)

func init() { auth.Iterations = 1000 } // fast hashing for tests

// browser is an HTTP client with its own cookies, like one browser.
type browser struct {
	t  *testing.T
	c  *http.Client
	of string
}

func newBrowser(t *testing.T, base string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, c: &http.Client{Jar: jar}, of: base}
}

func (b *browser) call(method, path string, body any) (int, map[string]any, http.Header) {
	b.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, b.of+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	out["_raw"] = string(raw)
	return resp.StatusCode, out, resp.Header
}

func TestGUIPasswordFlow(t *testing.T) {
	srv, _, _ := setup(t)
	me, other := newBrowser(t, srv.URL), newBrowser(t, srv.URL)

	// no password yet: everything is open, and the status says so
	code, st, _ := me.call("GET", "/api/auth/status", nil)
	if code != 200 || st["required"] != false || st["authenticated"] != true {
		t.Fatalf("status: %d %v", code, st["_raw"])
	}
	if code, _, _ = other.call("GET", "/api/jobs", nil); code != 200 {
		t.Fatalf("an unprotected GUI: %d", code)
	}

	// set a password (short ones are refused); the browser that set it stays signed in
	if code, o, _ := me.call("PUT", "/api/auth/password", map[string]string{"password": "short"}); code != 400 || !strings.Contains(o["error"].(string), "8 characters") {
		t.Fatalf("short: %d %v", code, o["_raw"])
	}
	code, st, hdr := me.call("PUT", "/api/auth/password", map[string]string{"password": "correct horse"})
	if code != 200 || st["required"] != true || st["authenticated"] != true || st["source"] != "db" {
		t.Fatalf("set: %d %v", code, st["_raw"])
	}
	cookie := hdr.Get("Set-Cookie")
	if !strings.Contains(cookie, "ht_session=") || !strings.Contains(cookie, "HttpOnly") {
		t.Fatalf("session cookie: %q", cookie)
	}
	if strings.Contains(cookie, "correct horse") {
		t.Fatal("the password is in the cookie")
	}
	if code, _, _ = me.call("GET", "/api/jobs", nil); code != 200 {
		t.Fatalf("the browser that set the password stays signed in: %d", code)
	}

	// another browser is locked out of the API but can still load the page and ask the status
	for _, p := range []string{"/api/jobs", "/api/clients", "/api/profiles", "/api/fs/list", "/api/manual/jobs", "/api/health", "/api/logs/settings", "/api/holyarrs"} {
		if code, o, _ := other.call("GET", p, nil); code != 401 || o["error"] != "sign in required" {
			t.Fatalf("%s without a session: %d %v", p, code, o["_raw"])
		}
	}
	if code, o, _ := other.call("PUT", "/api/clients/emulated", map[string]string{"username": "x", "password": "y"}); code != 401 {
		t.Fatalf("a write without a session: %d %v", code, o["_raw"])
	}
	if code, st, _ = other.call("GET", "/api/auth/status", nil); code != 200 || st["required"] != true || st["authenticated"] != false {
		t.Fatalf("status for a stranger: %d %v", code, st["_raw"])
	}
	if resp, err := http.Get(srv.URL + "/settings"); err != nil || (resp.StatusCode != 200 && resp.StatusCode != 503) {
		t.Fatalf("the page itself stays public: %v", err)
	}

	// signing in: wrong then right
	if code, o, _ := other.call("POST", "/api/auth/login", map[string]string{"password": "wrong"}); code != 401 || o["error"] != "wrong password" {
		t.Fatalf("wrong password: %d %v", code, o["_raw"])
	}
	if code, st, _ = other.call("POST", "/api/auth/login", map[string]string{"password": "correct horse"}); code != 200 || st["authenticated"] != true {
		t.Fatalf("login: %d %v", code, st["_raw"])
	}
	if code, _, _ = other.call("GET", "/api/jobs", nil); code != 200 {
		t.Fatalf("after login: %d", code)
	}

	// changing it needs the current password and signs the other browsers out
	if code, o, _ := me.call("PUT", "/api/auth/password", map[string]string{"current": "nope", "password": "another password"}); code != 403 {
		t.Fatalf("change with a wrong current password: %d %v", code, o["_raw"])
	}
	if code, _, _ = me.call("PUT", "/api/auth/password", map[string]string{"current": "correct horse", "password": "another password"}); code != 200 {
		t.Fatalf("change: %d", code)
	}
	if code, _, _ = me.call("GET", "/api/jobs", nil); code != 200 {
		t.Fatalf("the browser that changed it stays signed in: %d", code)
	}
	if code, _, _ = other.call("GET", "/api/jobs", nil); code != 401 {
		t.Fatalf("the other browser must be signed out: %d", code)
	}

	// logging out
	if code, _, _ = me.call("POST", "/api/auth/logout", nil); code != 200 {
		t.Fatal(code)
	}
	if code, _, _ = me.call("GET", "/api/jobs", nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}

	// removing the password needs it, and opens the GUI again
	me.call("POST", "/api/auth/login", map[string]string{"password": "another password"})
	if code, _, _ = me.call("POST", "/api/auth/password/remove", map[string]string{"current": "nope"}); code != 403 {
		t.Fatalf("remove with a wrong password: %d", code)
	}
	if code, st, _ = me.call("POST", "/api/auth/password/remove", map[string]string{"current": "another password"}); code != 200 || st["required"] != false {
		t.Fatalf("remove: %d %v", code, st["_raw"])
	}
	if code, _, _ = other.call("GET", "/api/jobs", nil); code != 200 {
		t.Fatalf("open again: %d", code)
	}
}

func TestTooManyWrongPasswordsAreSlowedDown(t *testing.T) {
	srv, _, _ := setup(t)
	b := newBrowser(t, srv.URL)
	b.call("PUT", "/api/auth/password", map[string]string{"password": "correct horse"})
	stranger := newBrowser(t, srv.URL)
	for i := 0; i < 5; i++ {
		if code, _, _ := stranger.call("POST", "/api/auth/login", map[string]string{"password": "wrong"}); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	code, o, hdr := stranger.call("POST", "/api/auth/login", map[string]string{"password": "correct horse"})
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" || !strings.Contains(o["error"].(string), "try again") {
		t.Fatalf("lockout: %d %v %q", code, o["_raw"], hdr.Get("Retry-After"))
	}
}

func TestPasswordFromTheEnvironment(t *testing.T) {
	t.Setenv("GUI_PASSWORD", "from-compose-file")
	srv, _, _ := setup(t)
	b := newBrowser(t, srv.URL)

	if code, st, _ := b.call("GET", "/api/auth/status", nil); code != 200 || st["required"] != true || st["source"] != "env" || st["canChange"] != false {
		t.Fatalf("status: %d %v", code, st["_raw"])
	}
	if code, _, _ := b.call("GET", "/api/jobs", nil); code != 401 {
		t.Fatalf("protected from the start: %d", code)
	}
	if code, _, _ := b.call("POST", "/api/auth/login", map[string]string{"password": "wrong"}); code != 401 {
		t.Fatal(code)
	}
	if code, _, _ := b.call("POST", "/api/auth/login", map[string]string{"password": "from-compose-file"}); code != 200 {
		t.Fatalf("login with the env password: %d", code)
	}
	if code, o, _ := b.call("PUT", "/api/auth/password", map[string]string{"current": "from-compose-file", "password": "something else"}); code != 409 || !strings.Contains(o["error"].(string), "GUI_PASSWORD") {
		t.Fatalf("changing an env password: %d %v", code, o["_raw"])
	}
	if code, _, _ := b.call("POST", "/api/auth/password/remove", map[string]string{"current": "from-compose-file"}); code != 409 {
		t.Fatalf("removing an env password: %d", code)
	}
	// Health shows where it comes from, and never the password
	_, h, _ := b.call("GET", "/api/health", nil)
	if !strings.Contains(h["_raw"].(string), "GUI_PASSWORD environment variable") || strings.Contains(h["_raw"].(string), "from-compose-file") {
		t.Fatalf("health: %v", h["_raw"])
	}
}

func TestHealthWarnsAboutAnOpenGUI(t *testing.T) {
	srv, _, _ := setup(t)
	_, h := call(t, "GET", srv.URL+"/api/health", nil)
	if !strings.Contains(h["_raw"].(string), "GUI password") || !strings.Contains(h["_raw"].(string), "none is set") {
		t.Fatalf("health: %v", h["_raw"])
	}
}

func TestQbittorrentAPIKeyThroughTheAPI(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	fake.APIKey = "qbt_realkey"

	// a wrong key is explained; the right one connects and is stored, with no password
	code, o := call(t, "POST", api+"/clients/qbit/test", map[string]string{"url": fake.URL, "method": "key", "apiKey": "wrong"})
	if code == 200 || !strings.Contains(o["error"].(string), "refused the API key") {
		t.Fatalf("wrong key: %d %v", code, o["_raw"])
	}
	if code, o = call(t, "POST", api+"/clients/qbit/test", map[string]string{"url": fake.URL, "method": "key"}); code != 400 {
		t.Fatalf("no key at all: %d %v", code, o["_raw"])
	}
	code, o = call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL, "method": "key", "apiKey": "qbt_realkey", "username": "ignored", "password": "ignored"})
	q := qbitView(o)
	if code != 200 || q["connected"] != true || q["method"] != "key" || q["hasApiKey"] != true || q["hasPassword"] != false {
		t.Fatalf("save key: %d %v", code, o["_raw"])
	}
	if s := cfg.Get().Qbits[0]; s.APIKey != "qbt_realkey" || s.Username != "" || s.Password != "" {
		t.Fatalf("settings: %+v", s)
	}
	if fake.LoginCount() != 0 {
		t.Fatal("with an API key there is no login")
	}
	if strings.Contains(o["_raw"].(string), "qbt_realkey") {
		t.Fatal("the API key is in the response")
	}

	// a blank key keeps the saved one at the same address, and never at another one
	if code, o = call(t, "PUT", api+"/clients/qbit/qbittorrent", map[string]string{"url": fake.URL, "method": "key"}); code != 200 || cfg.Get().Qbits[0].APIKey != "qbt_realkey" {
		t.Fatalf("keep: %d %v", code, o["_raw"])
	}
	if code, o = call(t, "PUT", api+"/clients/qbit/qbittorrent", map[string]string{"url": "http://192.0.2.1:8080", "method": "key"}); code != 400 || !strings.Contains(o["error"].(string), "type the API key again") {
		t.Fatalf("new host: %d %v", code, o["_raw"])
	}
	// categories work through the key
	if _, o = call(t, "GET", api+"/profiles", nil); o["connected"] != true {
		t.Fatalf("categories through the key: %v", o["_raw"])
	}

	// switching back to a password clears the key
	fake.APIKey = ""
	code, o = call(t, "PUT", api+"/clients/qbit/qbittorrent", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	if code != 200 || qbitView(o)["method"] != "password" || cfg.Get().Qbits[0].APIKey != "" {
		t.Fatalf("back to a password: %d %v", code, o["_raw"])
	}
	// the saved password is not sent to another host either
	if code, o = call(t, "PUT", api+"/clients/qbit/qbittorrent", map[string]string{"url": "http://192.0.2.1:8080", "username": "admin"}); code != 400 || !strings.Contains(o["error"].(string), "type the password again") {
		t.Fatalf("password, new host: %d %v", code, o["_raw"])
	}
}

func TestEmulatedQbittorrentAcceptsAKeyInsteadOfALogin(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	call(t, "PUT", api+"/clients/qbit/new", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"})
	if code, _ := call(t, "PUT", api+"/clients/emulated", map[string]string{}); code != 400 {
		t.Fatalf("nothing set: %d", code)
	}
	if code, _ := call(t, "PUT", api+"/clients/emulated", map[string]string{"apiKey": "short"}); code != 400 {
		t.Fatalf("short key: %d", code)
	}
	if code, _ := call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "holy"}); code != 400 {
		t.Fatalf("username without a password: %d", code)
	}
	code, o := call(t, "PUT", api+"/clients/emulated", map[string]string{"apiKey": "holy-bearer-key-1"})
	if code != 200 || o["emulated"].(map[string]any)["hasApiKey"] != true || cfg.Get().Emulated.APIKey != "holy-bearer-key-1" {
		t.Fatalf("key only: %d %v", code, o["_raw"])
	}
	if strings.Contains(o["_raw"].(string), "holy-bearer-key-1") {
		t.Fatal("the key is in the response")
	}
	// a key alone is enough for HolyArrs to be set up (with a profile)
	cfg.SaveProfile(newProfile("Movies", "holyarrs", "/o/m"))
	if _, o = call(t, "GET", api+"/clients", nil); o["setupDone"] != true {
		t.Fatalf("a key alone should complete the setup: %v", o["_raw"])
	}
	// a username and password can be added later without losing the key
	if code, _ = call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "holy", "password": "pw-long-enough"}); code != 200 || cfg.Get().Emulated.APIKey != "holy-bearer-key-1" || cfg.Get().Emulated.Username != "holy" {
		t.Fatalf("both: %d %+v", code, cfg.Get().Emulated)
	}
}
