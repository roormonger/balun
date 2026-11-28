package web_test

import (
	"strings"
	"testing"

	"holytranscode/internal/testutil"
)

func TestHolyArrsConnection(t *testing.T) {
	srv, cfg, _ := setup(t)
	api := srv.URL + "/api"
	f := testutil.NewFakeHolyArrs("")
	defer f.Close()

	// not configured: nothing is checked, and Health has no row for it
	_, out := call(t, "GET", api+"/holyarrs", nil)
	if out["configured"] != false || out["connected"] != false {
		t.Fatalf("unconfigured: %v", out["_raw"])
	}
	if _, h := call(t, "GET", api+"/health", nil); strings.Contains(h["_raw"].(string), "HolyArrs API") {
		t.Fatal("an unused optional connection must not show up in Health")
	}

	// a wrong key is reported by the test (and nothing is saved)
	code, rep := call(t, "POST", api+"/holyarrs/test", map[string]string{"url": f.URL, "apiKey": "wrong"})
	if code != 200 || rep["connected"] != false || !strings.Contains(rep["error"].(string), "refused the API key") || cfg.Get().HolyArrs.URL != "" {
		t.Fatalf("wrong key: %d %v", code, rep["_raw"])
	}
	// the right key lists what it may read
	code, rep = call(t, "POST", api+"/holyarrs/test", map[string]string{"url": f.URL + "/", "apiKey": testutil.HolyArrsKey})
	if code != 200 || rep["connected"] != true || rep["version"] != "1.2.3" || len(rep["probes"].([]any)) != 5 || cfg.Get().HolyArrs.URL != "" {
		t.Fatalf("good test: %d %v", code, rep["_raw"])
	}

	// saving needs a key; then the view says connected, without ever returning the key
	if code, _ = call(t, "PUT", api+"/holyarrs", map[string]string{"url": f.URL, "apiKey": ""}); code != 400 {
		t.Fatalf("saving without a key: %d", code)
	}
	code, out = call(t, "PUT", api+"/holyarrs", map[string]string{"url": f.URL + "/api/v1", "apiKey": testutil.HolyArrsKey})
	if code != 200 || out["connected"] != true || out["hasKey"] != true || out["version"] != "1.2.3" || cfg.Get().HolyArrs.URL != f.URL {
		t.Fatalf("save: %d %v (saved %q)", code, out["_raw"], cfg.Get().HolyArrs.URL)
	}
	for _, p := range []string{"/holyarrs", "/health", "/clients", "/jobs", "/profiles", "/requests"} {
		if _, o := call(t, "GET", api+p, nil); strings.Contains(o["_raw"].(string), testutil.HolyArrsKey) {
			t.Fatalf("%s leaks the HolyArrs API key", p)
		}
	}
	if _, h := call(t, "GET", api+"/health", nil); !strings.Contains(h["_raw"].(string), `"name":"HolyArrs API"`) || !strings.Contains(h["_raw"].(string), "connected, version 1.2.3") {
		t.Fatalf("health: %v", h["_raw"])
	}

	// a blank key keeps the saved one for the same host...
	if code, out = call(t, "PUT", api+"/holyarrs", map[string]string{"url": f.URL, "apiKey": ""}); code != 200 || cfg.Get().HolyArrs.APIKey != testutil.HolyArrsKey || out["connected"] != true {
		t.Fatalf("blank key, same host: %d %v", code, out["_raw"])
	}
	if code, rep = call(t, "POST", api+"/holyarrs/test", map[string]string{"url": f.URL, "apiKey": ""}); code != 200 || rep["connected"] != true {
		t.Fatalf("test with the saved key: %d %v", code, rep["_raw"])
	}
	// ...but never for another host: the key must be typed again
	other := testutil.NewFakeHolyArrs("")
	defer other.Close()
	for _, path := range []string{"/holyarrs", "/holyarrs/test"} {
		method := "PUT"
		if path == "/holyarrs/test" {
			method = "POST"
		}
		if code, o := call(t, method, api+path, map[string]string{"url": other.URL, "apiKey": ""}); code != 400 || !strings.Contains(o["error"].(string), "type the API key again") {
			t.Fatalf("%s %s: %d %v", method, path, code, o["_raw"])
		}
	}
	if n := len(other.Keys()); n != 0 {
		t.Fatalf("the saved key was sent to another host (%d calls)", n)
	}

	// an address that is not http(s) is refused
	if code, _ = call(t, "PUT", api+"/holyarrs", map[string]string{"url": "ftp://x", "apiKey": "k"}); code != 400 {
		t.Fatalf("bad address: %d", code)
	}

	// an empty address removes the connection and the key
	if code, out = call(t, "PUT", api+"/holyarrs", map[string]string{"url": "", "apiKey": ""}); code != 200 || out["configured"] != false || cfg.Get().HolyArrs.APIKey != "" || cfg.Get().HolyArrs.URL != "" {
		t.Fatalf("remove: %d %v", code, out["_raw"])
	}
}

func TestHolyArrsUnderAURLBase(t *testing.T) {
	srv, _, _ := setup(t)
	api := srv.URL + "/api"
	f := testutil.NewFakeHolyArrs("/holyarrs")
	defer f.Close()

	_, rep := call(t, "POST", api+"/holyarrs/test", map[string]string{"url": f.URL, "apiKey": testutil.HolyArrsKey})
	if rep["connected"] != false || !strings.Contains(rep["error"].(string), "URL base") {
		t.Fatalf("without the base: %v", rep["_raw"])
	}
	_, rep = call(t, "POST", api+"/holyarrs/test", map[string]string{"url": f.URL + "/holyarrs", "apiKey": testutil.HolyArrsKey})
	if rep["connected"] != true {
		t.Fatalf("with the base: %v", rep["_raw"])
	}
}
