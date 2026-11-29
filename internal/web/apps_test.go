package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeArr imitates the parts of the Sonarr/Radarr v3 API used to add a download client.
type fakeArr struct {
	*httptest.Server
	mu     sync.Mutex
	Bodies []map[string]any
	Tested int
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
			_, _ = w.Write([]byte(`[]`))
		case strings.HasPrefix(r.URL.Path, "/api/v3/downloadclient") && r.Method != http.MethodGet:
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.Bodies = append(f.Bodies, in)
			in["id"] = 7
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(in)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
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
	if code, _ := call(t, "PUT", api+"/apps/sonarr", map[string]string{"url": f.URL, "apiKey": ""}); code != 400 {
		t.Fatal("saving without a key must fail")
	}
	code, out := call(t, "PUT", api+"/apps/sonarr", map[string]string{"url": f.URL + "/", "apiKey": "sonarrkey"})
	if code != 200 || out["connected"] != true || out["version"] != "4.0.1" || cfg.Get().Sonarr.URL != f.URL {
		t.Fatalf("save: %d %v", code, out)
	}
	if strings.Contains(out["_raw"].(string), "sonarrkey") {
		t.Fatal("the key must not be sent back")
	}
	_, list := call(t, "GET", api+"/apps", nil)
	if apps := list["apps"].([]any); len(apps) != 3 {
		t.Fatalf("apps: %v", list)
	}

	// the qBittorrent client needs a user name and password first
	form := map[string]any{"kind": "qbit", "url": "http://balun:8081", "category": "tv", "apply": true}
	if code, out = call(t, "POST", api+"/apps/sonarr/downloader", form); code != 400 || !strings.Contains(out["_raw"].(string), "user name and password") {
		t.Fatalf("no emulated credentials: %d %v", code, out["_raw"])
	}
	call(t, "PUT", api+"/clients/emulated", map[string]string{"username": "arr", "password": "secret-pass"})
	form["apply"] = false
	code, out = call(t, "POST", api+"/apps/sonarr/downloader", form)
	if code != 200 || out["action"] != "create" || out["applied"] != false || len(f.Bodies) != 0 {
		t.Fatalf("preview: %d %v", code, out)
	}
	form["apply"] = true
	code, out = call(t, "POST", api+"/apps/sonarr/downloader", form)
	if code != 200 || out["applied"] != true || out["testOk"] != true {
		t.Fatalf("apply: %d %v", code, out)
	}
	if strings.Contains(out["_raw"].(string), "secret-pass") {
		t.Fatal("the password must not be shown")
	}
	if len(f.Bodies) != 1 || f.Tested != 1 {
		t.Fatalf("sent %d, tested %d", len(f.Bodies), f.Tested)
	}
	got := map[string]any{}
	for _, fl := range f.Bodies[0]["fields"].([]any) {
		m := fl.(map[string]any)
		got[m["name"].(string)] = m["value"]
	}
	if got["host"] != "balun" || got["port"] != float64(8081) || got["username"] != "arr" || got["password"] != "secret-pass" || got["tvCategory"] != "tv" {
		t.Fatalf("form: %v", got)
	}

	// removing the connection forgets the key
	if code, out = call(t, "DELETE", api+"/apps/sonarr", nil); code != 200 || out["configured"] != false || cfg.Get().Sonarr.APIKey != "" {
		t.Fatalf("delete: %d %v", code, out)
	}
	if code, _ = call(t, "GET", api+"/apps/nope", nil); code != 404 {
		t.Fatal("unknown app")
	}
}

func TestDisableAndRemoveDownloadClient(t *testing.T) {
	srv, cfg, fake := setup(t)
	api := srv.URL + "/api"
	if code, _ := call(t, "PUT", api+"/clients/qbit", map[string]string{"url": fake.URL, "username": "admin", "password": "secret"}); code != 200 {
		t.Fatal("save qbit")
	}
	_, out := call(t, "GET", api+"/clients", nil)
	q := out["qbit"].(map[string]any)
	if q["enabled"] != true || q["connected"] != true || q["minVersion"] == "" {
		t.Fatalf("enabled and connected: %v", q)
	}
	_, out = call(t, "PUT", api+"/clients/qbit/enabled", map[string]bool{"enabled": false})
	q = out["qbit"].(map[string]any)
	if q["enabled"] != false || q["connected"] != false || cfg.Get().Qbit.URL == "" {
		t.Fatalf("disabled keeps the settings but stops using them: %v", q)
	}
	_, out = call(t, "PUT", api+"/clients/qbit/enabled", map[string]bool{"enabled": true})
	if out["qbit"].(map[string]any)["connected"] != true {
		t.Fatal("enabled again")
	}
	_, out = call(t, "DELETE", api+"/clients/qbit", nil)
	if out["qbit"].(map[string]any)["url"] != "" || cfg.Get().Qbit.URL != "" {
		t.Fatalf("removed: %v", out["qbit"])
	}
	if code, _ := call(t, "DELETE", api+"/clients/other", nil); code != 404 {
		t.Fatal("unknown client")
	}
}
