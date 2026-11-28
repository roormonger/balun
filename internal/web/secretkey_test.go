package web_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShowingTheEncryptionKey(t *testing.T) {
	srv, cfg, _ := setup(t)
	b := newBrowser(t, srv.URL)

	key, file, ok := cfg.SecretKey()
	if !ok || len(key) != 64 || filepath.Base(file) != "secret.key" {
		t.Fatalf("test setup: %q %q %v", key, file, ok)
	}
	onDisk, _ := os.ReadFile(file)
	if strings.TrimSpace(string(onDisk)) != key {
		t.Fatal("the key file and the key in use differ")
	}

	// the status says where the key lives, and that it cannot be shown without a GUI password
	_, st, _ := b.call("GET", "/api/secrets", nil)
	if st["source"] != "file" || st["canReveal"] != false || st["keyFile"] != file {
		t.Fatalf("status: %v", st["_raw"])
	}
	if code, o, _ := b.call("POST", "/api/secrets/reveal", map[string]string{"password": "x"}); code != 403 || !strings.Contains(o["error"].(string), "set a GUI password first") {
		t.Fatalf("no GUI password: %d %v", code, o["_raw"])
	}
	if strings.Contains(st["_raw"].(string), key) {
		t.Fatal("the key is in the status")
	}

	// with a GUI password it needs that password again, even when signed in
	b.call("PUT", "/api/auth/password", map[string]string{"password": "correct horse"})
	if _, st, _ = b.call("GET", "/api/secrets", nil); st["canReveal"] != true {
		t.Fatalf("status with a password: %v", st["_raw"])
	}
	if code, o, _ := b.call("POST", "/api/secrets/reveal", map[string]string{"password": "wrong"}); code != 403 || o["error"] != "wrong password" {
		t.Fatalf("wrong password: %d %v", code, o["_raw"])
	}
	code, o, hdr := b.call("POST", "/api/secrets/reveal", map[string]string{"password": "correct horse"})
	if code != 200 || o["key"] != key || o["line"] != "SECRET_KEY="+key || !strings.Contains(hdr.Get("Cache-Control"), "no-store") {
		t.Fatalf("reveal: %d %v (%q)", code, o["_raw"], hdr.Get("Cache-Control"))
	}
	// never to a browser that is not signed in
	stranger := newBrowser(t, srv.URL)
	if code, _, _ := stranger.call("POST", "/api/secrets/reveal", map[string]string{"password": "correct horse"}); code != 401 {
		t.Fatalf("a stranger: %d", code)
	}
	// and the key is not in anything else the app serves
	for _, p := range []string{"/api/health", "/api/clients", "/api/profiles", "/api/secrets", "/api/auth/status"} {
		if _, o, _ := b.call("GET", p, nil); strings.Contains(o["_raw"].(string), key) {
			t.Fatalf("%s leaks the encryption key", p)
		}
	}
}

func TestShowingTheKeyDoesNotApplyWhenItComesFromTheEnvironment(t *testing.T) {
	t.Setenv("SECRET_KEY", "a passphrase from the compose file")
	srv, _, _ := setup(t)
	b := newBrowser(t, srv.URL)
	b.call("PUT", "/api/auth/password", map[string]string{"password": "correct horse"})
	if _, st, _ := b.call("GET", "/api/secrets", nil); st["source"] != "env" || st["canReveal"] != false {
		t.Fatalf("status: %v", st["_raw"])
	}
	if code, o, _ := b.call("POST", "/api/secrets/reveal", map[string]string{"password": "correct horse"}); code != 400 || !strings.Contains(o["error"].(string), "SECRET_KEY") {
		t.Fatalf("reveal: %d %v", code, o["_raw"])
	}
}
