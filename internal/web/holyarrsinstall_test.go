package web_test

import (
	"strings"
	"testing"

	"balun/internal/testutil"
)

func TestInstallDownloaderInHolyArrs(t *testing.T) {
	srv, _, _ := setup(t)
	api := srv.URL + "/api"
	f := testutil.NewFakeHolyArrs("")
	defer f.Close()

	form := map[string]any{"kind": "sab", "url": "http://balun:8080/sab", "category": "tv", "apply": true}

	// no HolyArrs connection yet
	if code, out := call(t, "POST", api+"/holyarrs/downloader", form); code != 400 || !strings.Contains(out["_raw"].(string), "connect to HolyArrs first") {
		t.Fatalf("no connection: %d %v", code, out["_raw"])
	}
	if code, _ := call(t, "PUT", api+"/holyarrs", map[string]string{"url": f.URL, "apiKey": testutil.HolyArrsKey}); code != 200 {
		t.Fatal("save the connection")
	}
	// no credentials for HolyArrs yet
	if code, out := call(t, "POST", api+"/holyarrs/downloader", form); code != 400 || !strings.Contains(out["_raw"].(string), "API key for the connected apps") {
		t.Fatalf("no emulated key: %d %v", code, out["_raw"])
	}
	call(t, "PUT", api+"/clients/emulated-sab", map[string]string{"apiKey": "sabkey123"})
	call(t, "PUT", api+"/clients/emulated", map[string]string{"apiKey": "qbtkey456"})

	// bad address / category
	for _, bad := range []map[string]any{
		{"kind": "sab", "url": "balun:8080", "category": "tv"},
		{"kind": "sab", "url": "http://u:p@host:1/sab", "category": "tv"},
		{"kind": "sab", "url": "http://host:1/sab", "category": ""},
		{"kind": "sab", "url": "http://host:1/sab", "category": "a/b"},
		{"kind": "nzbget", "url": "http://host:1", "category": "tv"},
	} {
		if code, _ := call(t, "POST", api+"/holyarrs/downloader", bad); code != 400 {
			t.Fatalf("%v: %d", bad, code)
		}
	}

	// a preview sends nothing
	form["apply"] = false
	code, out := call(t, "POST", api+"/holyarrs/downloader", form)
	if code != 200 || out["action"] != "create" || out["applied"] != false || len(f.Bodies) != 0 {
		t.Fatalf("preview: %d %v bodies=%d", code, out["_raw"], len(f.Bodies))
	}
	if strings.Contains(out["_raw"].(string), "sabkey123") {
		t.Fatal("the preview must not show the secret")
	}

	// apply creates, with the secret in the request to HolyArrs only
	form["apply"] = true
	code, out = call(t, "POST", api+"/holyarrs/downloader", form)
	if code != 200 || out["action"] != "create" || out["applied"] != true || out["testOk"] != true || len(f.Bodies) != 1 {
		t.Fatalf("create: %d %v", code, out["_raw"])
	}
	if strings.Contains(out["_raw"].(string), "sabkey123") {
		t.Fatal("the answer must not carry the secret")
	}
	// the connection test is given the downloader's definition, not an empty body
	if len(f.Tested) != 1 || f.Tested[0]["name"] != "Balun (SABnzbd)" || f.Tested[0]["kind"] != "sabnzbd" {
		t.Fatalf("test body: %v", f.Tested)
	}
	b := f.Bodies[0]
	if b["kind"] != "sabnzbd" || b["secret"] != "sabkey123" || b["category"] != "tv" || b["url"] != "http://balun:8080/sab" ||
		b["clear_finished"] != true || b["writable"] != true || b["own_only"] != true || b["allow_local_network"] != true {
		t.Fatalf("body: %v", b)
	}

	// a second apply updates the same downloader (a new category), and creates no duplicate
	form["category"] = "tv-hd"
	code, out = call(t, "POST", api+"/holyarrs/downloader", form)
	if code != 200 || out["action"] != "update" || len(f.Downloaders) != 1 || f.Downloaders[0]["category"] != "tv-hd" {
		t.Fatalf("update: %d %v downloaders=%v", code, out["_raw"], f.Downloaders)
	}

	// new credentials for the emulated client go out to where it is installed, with the rest as sent before
	before := len(f.Bodies)
	code, out = call(t, "PUT", api+"/clients/emulated-sab", map[string]string{"apiKey": "sabkey-new-1"})
	pushed, _ := out["pushed"].([]any)
	if code != 200 || len(pushed) != 1 || pushed[0].(map[string]any)["ok"] != true || len(f.Bodies) != before+1 {
		t.Fatalf("push: %d %v bodies %d", code, out["_raw"], len(f.Bodies)-before)
	}
	if last := f.Bodies[len(f.Bodies)-1]; last["secret"] != "sabkey-new-1" || last["category"] != "tv-hd" || last["kind"] != "sabnzbd" {
		t.Fatalf("pushed body: %v", last)
	}
	// a client that was never installed has nothing to push to
	if code, out = call(t, "PUT", api+"/clients/emulated", map[string]string{"apiKey": "qbtkey456"}); code != 200 || out["pushed"] != nil {
		t.Fatalf("nothing installed yet for qBittorrent: %d %v", code, out["_raw"])
	}

	// qBittorrent: the API key, no user name, and Remove after seeding on
	code, out = call(t, "POST", api+"/holyarrs/downloader", map[string]any{"kind": "qbit", "url": "http://balun:8080/qbit", "category": "movies", "apply": true})
	if code != 200 || out["action"] != "create" || len(f.Downloaders) != 2 {
		t.Fatalf("qbit: %d %v", code, out["_raw"])
	}
	q := f.Bodies[len(f.Bodies)-1]
	seed, _ := q["after_seeding"].(map[string]any)
	if q["kind"] != "qbittorrent" || q["secret"] != "qbtkey456" || q["username"] != "" || seed["remove"] != true || seed["delete_files"] != false {
		t.Fatalf("qbit body: %v", q)
	}

	// the folder pair, name and priority are sent as given; without a pair the map is empty
	if pm, ok := q["path_map"].([]any); !ok || len(pm) != 0 {
		t.Fatalf("no pair: %v", q["path_map"])
	}
	code, out = call(t, "POST", api+"/holyarrs/downloader", map[string]any{"kind": "qbit", "url": "http://balun:8080/qbit", "category": "movies", "apply": true,
		"name": "Balun transcoder", "priority": 5, "theirPath": "/transcoded/", "ourPath": "/downloads"})
	if code != 200 || out["action"] != "update" || len(f.Downloaders) != 2 {
		t.Fatalf("named: %d %v", code, out["_raw"])
	}
	n := f.Bodies[len(f.Bodies)-1]
	pm, _ := n["path_map"].([]any)
	pair, _ := pm[0].(map[string]any)
	if n["name"] != "Balun transcoder" || n["priority"] != float64(5) || len(pm) != 1 || pair["theirs"] != "/transcoded" || pair["ours"] != "/downloads" {
		t.Fatalf("named body: %v", n)
	}
	if code, _ = call(t, "POST", api+"/holyarrs/downloader", map[string]any{"kind": "qbit", "url": "http://balun:8080/qbit", "category": "movies", "theirPath": "/transcoded"}); code != 400 {
		t.Fatalf("half a pair: %d", code)
	}

	// HolyArrs refusing the key is explained in plain words
	f.ForbidRoutes["/downloaders"] = true
	if code, out = call(t, "POST", api+"/holyarrs/downloader", form); code != 502 || !strings.Contains(out["_raw"].(string), "listing downloaders") {
		t.Fatalf("forbidden: %d %v", code, out["_raw"])
	}
}
