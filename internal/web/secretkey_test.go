package web_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"balun/internal/config"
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

func TestRevealAllStoredKeysAndPasswords(t *testing.T) {
	srv, cfg, _ := setup(t)
	b := newBrowser(t, srv.URL)
	cfg.Update(func(s *config.Settings) {
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: "http://127.0.0.1:1", Username: "admin", Password: "qbit-password-xyz", APIKey: "qbt_key_xyz"}}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "emu-password-xyz", APIKey: "emu-key-xyz"}
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: "http://127.0.0.1:1", APIKey: "sab-key-xyz"}}
		s.EmulatedSab = config.EmulatedSab{APIKey: "emu-sab-key-xyz"}
		s.HolyArrs = config.HolyArrs{URL: "http://127.0.0.1:1", APIKey: "holyarrs-key-xyz"}
	})

	// with no GUI password the keys are never shown
	if code, o, _ := b.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "x"}); code != 403 || !strings.Contains(o["error"].(string), "set a GUI password first") {
		t.Fatalf("no GUI password: %d %v", code, o["_raw"])
	}

	b.call("PUT", "/api/auth/password", map[string]string{"password": "correct horse"})
	if code, o, _ := b.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "wrong"}); code != 403 || o["error"] != "wrong password" {
		t.Fatalf("wrong password: %d %v", code, o["_raw"])
	}
	code, o, hdr := b.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "correct horse"})
	if code != 200 || !strings.Contains(hdr.Get("Cache-Control"), "no-store") {
		t.Fatalf("reveal: %d %v", code, o["_raw"])
	}
	for field, want := range map[string]string{
		"emulatedPassword": "emu-password-xyz", "emulatedApiKey": "emu-key-xyz", "emulatedSabApiKey": "emu-sab-key-xyz", "holyarrsApiKey": "holyarrs-key-xyz",
	} {
		if o[field] != want {
			t.Errorf("%s = %v, want %q", field, o[field], want)
		}
	}
	q := o["qbit"].(map[string]any)["qbittorrent"].(map[string]any)
	if q["password"] != "qbit-password-xyz" || q["apiKey"] != "qbt_key_xyz" || o["sab"].(map[string]any)["sab"] != "sab-key-xyz" {
		t.Errorf("per-client keys: %v", o["_raw"])
	}
	if key, _, _ := cfg.SecretKey(); o["encryptionKey"] != key || key == "" {
		t.Fatalf("the key-file encryption key is included: %v", o["encryptionKey"])
	}

	// not for a browser that is not signed in, and not without re-typing the password
	stranger := newBrowser(t, srv.URL)
	if code, _, _ := stranger.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "correct horse"}); code != 401 {
		t.Fatalf("a stranger: %d", code)
	}
	// and the values are in no other response
	for _, p := range []string{"/api/clients", "/api/health", "/api/holyarrs", "/api/profiles", "/api/secrets", "/api/requests"} {
		_, r, _ := b.call("GET", p, nil)
		for _, secret := range []string{"qbit-password-xyz", "qbt_key_xyz", "emu-password-xyz", "emu-key-xyz", "sab-key-xyz", "holyarrs-key-xyz"} {
			if strings.Contains(r["_raw"].(string), secret) {
				t.Fatalf("%s leaks %q", p, secret)
			}
		}
	}
}

func TestRevealAllWorksWithAnEnvironmentPasswordAndIsRateLimited(t *testing.T) {
	t.Setenv("GUI_PASSWORD", "from-compose-file")
	srv, cfg, _ := setup(t)
	cfg.Update(func(s *config.Settings) {
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: "http://127.0.0.1:1", APIKey: "sab-key-xyz"}}
	})
	b := newBrowser(t, srv.URL)
	b.call("POST", "/api/auth/login", map[string]string{"password": "from-compose-file"})

	for i := 0; i < 5; i++ {
		if code, _, _ := b.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "wrong"}); code != 403 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	// guessing the password through this route is slowed down like signing in is
	if code, _, hdr := b.call("POST", "/api/secrets/reveal-all", map[string]string{"password": "from-compose-file"}); code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("lockout: %d", code)
	}
}
