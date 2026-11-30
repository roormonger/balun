package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	sabfront "balun/internal/front/sab"
	"balun/internal/store"
	"balun/internal/web"
)

// fakeArr imitates the parts of the Sonarr/Radarr v3 API used to add a download client.
type fakeArr struct {
	*httptest.Server
	mu     sync.Mutex
	Bodies []map[string]any
	Tested int
	// Existing is what GET /downloadclient lists: what the app already has.
	Existing []any
}

func newFakeArr(t *testing.T, key, categoryField string) *fakeArr {
	f := &fakeArr{}
	field := func(n string, v any) map[string]any { return map[string]any{"name": n, "value": v} }
	schema := func(impl string) map[string]any {
		return map[string]any{"implementation": impl, "fields": []any{
			field("host", ""), field("port", 0), field("useSsl", false), field("urlBase", ""),
			field("username", ""), field("password", ""), field("apiKey", ""), field(categoryField, ""),
		}}
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/api/v3/system/status":
			_, _ = w.Write([]byte(`{"appName":"x","version":"4.0.1"}`))
		case r.URL.Path == "/api/v3/downloadclient/schema":
			_ = json.NewEncoder(w).Encode([]any{schema("QBittorrent"), schema("Sabnzbd")})
		case r.URL.Path == "/api/v3/downloadclient/test":
			f.Tested++
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/v3/downloadclient" && r.Method == http.MethodGet:
			list := f.Existing
			if list == nil {
				list = []any{}
			}
			_ = json.NewEncoder(w).Encode(list)
		case strings.HasPrefix(r.URL.Path, "/api/v3/downloadclient") && r.Method != http.MethodGet:
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.Bodies = append(f.Bodies, in)
			in["id"] = 7 + len(f.Bodies)
			if r.Method == http.MethodPost {
				f.Existing = append(f.Existing, in)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(in)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func fieldsOf(d map[string]any) map[string]any {
	got := map[string]any{}
	for _, fl := range d["fields"].([]any) {
		m := fl.(map[string]any)
		got[m["name"].(string)] = m["value"]
	}
	return got
}

func TestConnectedSonarrAndInstall(t *testing.T) {
	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	f := newFakeArr(t, "sonarrkey", "tvCategory")

	// a wrong key is refused by the test, and nothing is saved by it
	_, rep := call(t, "POST", api+"/apps/sonarr/test", map[string]string{"url": f.URL, "apiKey": "bad"})
	if rep["connected"] == true || !strings.Contains(rep["error"].(string), "refused") {
		t.Fatalf("bad key: %v", rep)
	}
	if code, _ := call(t, "PUT", api+"/apps/sonarr/new", map[string]string{"url": f.URL, "apiKey": ""}); code != 400 {
		t.Fatal("saving without a key must fail")
	}
	if len(cfg.Get().Sonarrs) != 0 {
		t.Fatal("nothing may be saved by a failed save")
	}
	code, out := call(t, "PUT", api+"/apps/sonarr/new", map[string]string{"url": f.URL + "/", "apiKey": "sonarrkey"})
	if code != 200 || out["connected"] != true || out["version"] != "4.0.1" || out["id"] != "sonarr" || out["name"] != "Sonarr" || len(cfg.Get().Sonarrs) != 1 || cfg.Get().Sonarrs[0].URL != f.URL {
		t.Fatalf("save: %d %v", code, out)
	}
	if strings.Contains(out["_raw"].(string), "sonarrkey") {
		t.Fatal("the key must not be sent back")
	}
	// the list has the saved Sonarr, and HolyArrs, which is always offered
	_, list := call(t, "GET", api+"/apps", nil)
	if apps := list["apps"].([]any); len(apps) != 2 || apps[0].(map[string]any)["kind"] != "sonarr" || apps[1].(map[string]any)["configured"] != false {
		t.Fatalf("apps: %v", list)
	}

	// the qBittorrent client needs a user name and password first
	form := map[string]any{"kind": "qbit", "url": "http://balun:8081", "category": "tv", "apply": true}
	if code, out = call(t, "POST", api+"/apps/sonarr/sonarr/downloader", form); code != 400 || !strings.Contains(out["_raw"].(string), "user name and password") {
		t.Fatalf("no emulated credentials: %d %v", code, out["_raw"])
	}
	call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "arr", "password": "secret-pass"})
	form["apply"] = false
	code, out = call(t, "POST", api+"/apps/sonarr/sonarr/downloader", form)
	if code != 200 || out["action"] != "create" || out["applied"] != false || len(f.Bodies) != 0 {
		t.Fatalf("preview: %d %v", code, out)
	}
	form["apply"] = true
	code, out = call(t, "POST", api+"/apps/sonarr/sonarr/downloader", form)
	if code != 200 || out["applied"] != true || out["testOk"] != true {
		t.Fatalf("apply: %d %v", code, out)
	}
	if strings.Contains(out["_raw"].(string), "secret-pass") {
		t.Fatal("the password must not be shown")
	}
	if len(f.Bodies) != 1 || f.Tested != 1 {
		t.Fatalf("sent %d, tested %d", len(f.Bodies), f.Tested)
	}
	got := fieldsOf(f.Bodies[0])
	if got["host"] != "balun" || got["port"] != float64(8081) || got["username"] != "arr" || got["password"] != "secret-pass" || got["tvCategory"] != "tv" || got["urlBase"] != "" {
		t.Fatalf("form: %v", got)
	}

	// a new password for the emulated qBittorrent goes out to the Sonarr it is installed in
	code, out = call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "arr", "password": "new-secret-pass"})
	pushed, _ := out["pushed"].([]any)
	if code != 200 || len(pushed) != 1 || pushed[0].(map[string]any)["ok"] != true || len(f.Bodies) != 2 {
		t.Fatalf("push: %d %v bodies %d", code, out["_raw"], len(f.Bodies))
	}
	if got := fieldsOf(f.Bodies[1]); got["password"] != "new-secret-pass" || got["tvCategory"] != "tv" || got["host"] != "balun" {
		t.Fatalf("pushed form: %v", got)
	}

	// removing the connection forgets the key
	if code, out = call(t, "DELETE", api+"/apps/sonarr/sonarr", nil); code != 200 || len(cfg.Get().Sonarrs) != 0 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if code, _ = call(t, "DELETE", api+"/apps/sonarr/sonarr", nil); code != 404 {
		t.Fatal("deleting twice")
	}
	// the removed app is forgotten: saving the credentials again pushes to nobody
	if _, out = call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "arr", "password": "newer-pass-1"}); out["pushed"] != nil {
		t.Fatalf("pushed to a removed app: %v", out["_raw"])
	}
	if code, _ = call(t, "PUT", api+"/apps/nope/new", map[string]string{"url": f.URL, "apiKey": "x"}); code != 404 {
		t.Fatal("unknown app")
	}
}

func TestSeveralSonarrsAndRadarrs(t *testing.T) {
	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	hd, uhd, movies := newFakeArr(t, "k-hd", "tvCategory"), newFakeArr(t, "k-4k", "tvCategory"), newFakeArr(t, "k-movies", "movieCategory")

	save := func(kind, name, url, key string) map[string]any {
		t.Helper()
		code, out := call(t, "PUT", api+"/apps/"+kind+"/new", map[string]string{"name": name, "url": url, "apiKey": key})
		if code != 200 {
			t.Fatalf("save %s: %d %v", name, code, out["_raw"])
		}
		return out
	}
	a := save("sonarr", "Sonarr HD", hd.URL, "k-hd")
	b := save("sonarr", "Sonarr 4K", uhd.URL, "k-4k")
	c := save("radarr", "", movies.URL, "k-movies")
	if a["id"] != "sonarr-hd" || b["id"] != "sonarr-4k" || c["id"] != "radarr" || c["name"] != "Radarr" || len(cfg.Get().Sonarrs) != 2 || len(cfg.Get().Radarrs) != 1 {
		t.Fatalf("ids: %v %v %v", a["id"], b["id"], c["id"])
	}
	if code, out := call(t, "PUT", api+"/apps/sonarr/new", map[string]string{"name": "sonarr hd", "url": uhd.URL, "apiKey": "k-4k"}); code != 400 || !strings.Contains(out["error"].(string), "already called") {
		t.Fatalf("duplicate name: %d %v", code, out["_raw"])
	}

	// every one is listed and answers
	_, list := call(t, "GET", api+"/apps", nil)
	apps := list["apps"].([]any)
	if len(apps) != 4 {
		t.Fatalf("apps: %v", list["_raw"])
	}
	for _, x := range apps[:3] {
		if m := x.(map[string]any); m["connected"] != true {
			t.Fatalf("%v is not connected: %v", m["name"], m)
		}
	}

	// changing one (blank key kept) leaves the other
	if code, out := call(t, "PUT", api+"/apps/sonarr/sonarr-4k", map[string]string{"name": "Sonarr UHD", "url": uhd.URL, "apiKey": ""}); code != 200 || out["id"] != "sonarr-4k" || out["name"] != "Sonarr UHD" {
		t.Fatalf("rename: %d %v", code, out["_raw"])
	}
	if s := cfg.Get().Sonarrs; s[0].Name != "Sonarr HD" || s[0].APIKey != "k-hd" || s[1].APIKey != "k-4k" {
		t.Fatalf("sonarrs: %+v", s)
	}
	// the saved key is only used at its own address
	if code, _ := call(t, "POST", api+"/apps/sonarr/test", map[string]string{"id": "sonarr-hd", "url": uhd.URL, "apiKey": ""}); code != 400 {
		t.Fatal("a saved key must not go to another host")
	}
	if _, rep := call(t, "POST", api+"/apps/sonarr/test", map[string]string{"id": "sonarr-hd", "url": hd.URL, "apiKey": ""}); rep["connected"] != true {
		t.Fatalf("test with the saved key: %v", rep)
	}

	// removing one keeps the rest
	call(t, "DELETE", api+"/apps/sonarr/sonarr-hd", nil)
	if s := cfg.Get().Sonarrs; len(s) != 1 || s[0].ID != "sonarr-4k" || len(cfg.Get().Radarrs) != 1 {
		t.Fatalf("after delete: %+v", s)
	}
}

func TestInstallEachDownloadClientIntoTheApp(t *testing.T) {
	srv, _, fake := setup(t)
	api := srv.URL + "/api"
	f := newFakeArr(t, "sonarrkey", "tvCategory")
	call(t, "PUT", api+"/apps/sonarr/new", map[string]string{"url": f.URL, "apiKey": "sonarrkey"})
	call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "arr", "password": "secret-pass"})
	for _, name := range []string{"Seedbox", "Home"} {
		if code, out := call(t, "PUT", api+"/clients/qbit/new", map[string]string{"name": name, "url": fake.URL, "username": "admin", "password": "secret"}); code != 200 {
			t.Fatalf("add %s: %d %v", name, code, out["_raw"])
		}
	}
	install := func(clientID string) map[string]any {
		t.Helper()
		code, out := call(t, "POST", api+"/apps/sonarr/sonarr/downloader", map[string]any{"kind": "qbit", "clientId": clientID, "url": "http://balun:8081", "category": "tv", "apply": true})
		if code != 200 || out["applied"] != true {
			t.Fatalf("install %s: %d %v", clientID, code, out["_raw"])
		}
		return out
	}
	install("seedbox")
	install("home")
	if len(f.Bodies) != 2 {
		t.Fatalf("each client is its own download client in the app, got %d", len(f.Bodies))
	}
	for i, want := range []struct{ name, base string }{{"Balun (Seedbox)", "seedbox"}, {"Balun (Home)", "home"}} {
		if f.Bodies[i]["name"] != want.name || fieldsOf(f.Bodies[i])["urlBase"] != want.base {
			t.Fatalf("download client %d: %v %v", i, f.Bodies[i]["name"], fieldsOf(f.Bodies[i]))
		}
	}
	// installing the same one again updates it, and does not touch the other
	if out := install("home"); out["action"] != "update" {
		t.Fatalf("again: %v", out["action"])
	}
	if code, out := call(t, "POST", api+"/apps/sonarr/sonarr/downloader", map[string]any{"kind": "qbit", "clientId": "gone", "url": "http://balun:8081", "category": "tv"}); code != 400 {
		t.Fatalf("unknown client: %d %v", code, out["_raw"])
	}
}

func TestSeveralDownloadClients(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	save := func(name string) (int, map[string]any) {
		return call(t, "PUT", api+"/clients/qbit/new", map[string]string{"name": name, "url": fake.URL, "username": "admin", "password": "secret"})
	}
	_, one := save("")
	_, two := save("Seedbox")
	if one["savedId"] != "qbittorrent" || two["savedId"] != "seedbox" || len(two["clients"].([]any)) != 2 {
		t.Fatalf("ids: %v %v", one["savedId"], two["savedId"])
	}
	if code, out := save("SEEDBOX"); code != 400 || !strings.Contains(out["error"].(string), "already called") {
		t.Fatalf("duplicate name: %d %v", code, out["_raw"])
	}
	for _, c := range two["clients"].([]any) {
		m := c.(map[string]any)
		if m["connected"] != true || m["enabled"] != true || m["minVersion"] == "" || m["base"] != "/"+m["id"].(string) {
			t.Fatalf("client: %v", m)
		}
	}

	// disabling one keeps its settings and does not touch the other
	_, out := call(t, "PUT", api+"/clients/qbit/seedbox/enabled", map[string]bool{"enabled": false})
	var seed, home map[string]any
	for _, c := range out["clients"].([]any) {
		if m := c.(map[string]any); m["id"] == "seedbox" {
			seed = m
		} else {
			home = m
		}
	}
	if seed["enabled"] != false || seed["connected"] != false || home["connected"] != true || cfg.Get().Qbits[1].URL == "" {
		t.Fatalf("disabled: %v / %v", seed, home)
	}
	_, out = call(t, "PUT", api+"/clients/qbit/seedbox/enabled", map[string]bool{"enabled": true})
	if len(out["clients"].([]any)) != 2 || out["clients"].([]any)[1].(map[string]any)["connected"] != true {
		t.Fatal("enabled again")
	}

	// removing one forgets only it
	_, out = call(t, "DELETE", api+"/clients/qbit/qbittorrent", nil)
	if cs := out["clients"].([]any); len(cs) != 1 || cs[0].(map[string]any)["id"] != "seedbox" || len(cfg.Get().Qbits) != 1 {
		t.Fatalf("removed: %v", out["_raw"])
	}
	for _, bad := range []struct{ method, path string }{{"DELETE", "/clients/other/x"}, {"DELETE", "/clients/qbit/nope"}, {"PUT", "/clients/qbit/nope/enabled"}, {"PUT", "/clients/sab/nope"}} {
		if code, _ := call(t, bad.method, api+bad.path, map[string]any{}); code != 404 {
			t.Fatalf("%s %s: %d", bad.method, bad.path, code)
		}
	}
}

// A request for /<id>/... goes to that download client; the others go to the first enabled one.
func TestFrontDoorRoutesByClientID(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	one, two := newQbitFake(t, "v5.0.0"), newQbitFake(t, "v4.9.9")
	cfg, _ := config.Load(st)
	cfg.Update(func(s *config.Settings) {
		s.PutQbit(config.Qbit{Name: "One", URL: one.URL, Username: "admin", Password: "secret"})
		s.PutQbit(config.Qbit{Name: "Two", URL: two.URL, Username: "admin", Password: "secret"})
		s.Emulated = config.EmulatedQbit{Username: "arr", Password: "pw"}
	})
	srv := httptest.NewServer(web.Backend(front.New(cfg, backend.NewProvider(cfg), st), sabfront.New(cfg, sabbackend.NewProvider(cfg), st)))
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	get := func(path string) (int, string) {
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	resp, _ := c.PostForm(srv.URL+"/api/v2/auth/login", url.Values{"username": {"arr"}, "password": {"pw"}})
	resp.Body.Close()
	for path, want := range map[string]string{"/api/v2/app/version": "v5.0.0", "/one/api/v2/app/version": "v5.0.0", "/two/api/v2/app/version": "v4.9.9"} {
		if code, body := get(path); code != 200 || body != want {
			t.Fatalf("%s: %d %q, want %q", path, code, body, want)
		}
	}
	if code, _ := get("/three/api/v2/app/version"); code != 404 {
		t.Fatalf("unknown client id: %d", code)
	}
	// the first one disabled: requests without an id go to the next
	cfg.Update(func(s *config.Settings) { s.Qbits[0].Disabled = true })
	if code, body := get("/api/v2/app/version"); code != 200 || body != "v4.9.9" {
		t.Fatalf("default after disabling the first: %d %q", code, body)
	}
	if code, _ := get("/one/api/v2/app/version"); code != http.StatusServiceUnavailable {
		t.Fatalf("a disabled client by id: %d", code)
	}
}

// newQbitFake is a qBittorrent that accepts admin/secret and reports the given version.
func newQbitFake(t *testing.T, version string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte(version))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	return s
}
