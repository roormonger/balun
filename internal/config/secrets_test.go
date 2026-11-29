package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/secrets"
	"balun/internal/store"
)

func boxFor(t *testing.T, passphrase string) *secrets.Box {
	t.Helper()
	t.Setenv("SECRET_KEY", passphrase)
	b, err := secrets.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// rawClients is what is really stored in the database.
func rawClients(t *testing.T, st *store.Store) string {
	t.Helper()
	var m map[string]any
	if _, err := st.GetJSON("clients", &m); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.ToLower(fmtJSON(m)), " ", "")
}

func fmtJSON(m map[string]any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, vv := range x {
				b.WriteString(k + "=")
				walk(vv)
				b.WriteString(";")
			}
		case []any:
			for _, vv := range x {
				walk(vv)
				b.WriteString(",")
			}
		case string:
			b.WriteString(x)
		}
	}
	walk(m)
	return b.String()
}

func TestCredentialsAreEncryptedInTheDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(path)
	box := boxFor(t, "key one")
	cfg, err := config.LoadWithSecrets(st, box)
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.Update(func(s *config.Settings) {
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: "http://q:8080", Username: "admin", Password: "qbit-password-xyz", APIKey: "qbt_apikey_xyz"}}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "emu-password-xyz", APIKey: "emu-key-xyz"}
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: "http://s:8080", APIKey: "sab-key-xyz"}}
		s.EmulatedSab = config.EmulatedSab{APIKey: "emu-sab-key-xyz"}
		s.HolyArrs = config.HolyArrs{URL: "http://h:6262", APIKey: "holyarrs-key-xyz"}
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := rawClients(t, st)
	for _, secret := range []string{"qbit-password-xyz", "qbt_apikey_xyz", "emu-password-xyz", "emu-key-xyz", "sab-key-xyz", "emu-sab-key-xyz", "holyarrs-key-xyz"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("%q is stored in plain text: %s", secret, raw)
		}
	}
	// everything that is not a secret stays readable
	if !strings.Contains(raw, "http://q:8080") || !strings.Contains(raw, "admin") {
		t.Fatalf("non-secret fields should be plain: %s", raw)
	}
	// the app itself still sees the real values, also after a restart
	if got := cfg.Get(); got.Qbits[0].Password != "qbit-password-xyz" || got.Sabs[0].APIKey != "sab-key-xyz" {
		t.Fatalf("in memory: %+v", got)
	}
	st.Close()
	st2, _ := store.Open(path)
	defer st2.Close()
	cfg2, err := config.LoadWithSecrets(st2, box)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg2.Get()
	if got.Qbits[0].Password != "qbit-password-xyz" || got.Qbits[0].APIKey != "qbt_apikey_xyz" || got.Emulated.APIKey != "emu-key-xyz" ||
		got.Sabs[0].APIKey != "sab-key-xyz" || got.EmulatedSab.APIKey != "emu-sab-key-xyz" || got.HolyArrs.APIKey != "holyarrs-key-xyz" || cfg2.SecretsError() != "" {
		t.Fatalf("after a restart: %+v (%s)", got, cfg2.SecretsError())
	}
}

func TestPlainTextFromBeforeEncryptionIsEncryptedOnLoad(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	plain, _ := config.Load(st) // no encryption yet, like an older install
	plain.Update(func(s *config.Settings) {
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: "http://q", Username: "u", Password: "old-plain-password"}}
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: "http://s", APIKey: "old-plain-sab-key"}}
	})
	if !strings.Contains(rawClients(t, st), "old-plain-password") {
		t.Fatal("test setup: expected plain text")
	}

	box := boxFor(t, "key one")
	cfg, err := config.LoadWithSecrets(st, box)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Get().Qbits[0].Password != "old-plain-password" || cfg.Get().Sabs[0].APIKey != "old-plain-sab-key" {
		t.Fatalf("values lost in the migration: %+v", cfg.Get())
	}
	if raw := rawClients(t, st); strings.Contains(raw, "old-plain-password") || strings.Contains(raw, "old-plain-sab-key") {
		t.Fatalf("still plain text after the first start with encryption: %s", raw)
	}
}

func TestWrongKeyLeavesFieldsEmptyButKeepsTheSealedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(path)
	boxA := boxFor(t, "key one")
	cfg, _ := config.LoadWithSecrets(st, boxA)
	cfg.Update(func(s *config.Settings) {
		s.Qbits = []config.Qbit{{ID: "qbittorrent", Name: "qBittorrent", URL: "http://q", Username: "u", Password: "qbit-secret"}}
		s.Sabs = []config.Sab{{ID: "sab", Name: "SABnzbd", URL: "http://s", APIKey: "sab-secret"}}
	})
	st.Close()

	// the key changed
	st2, _ := store.Open(path)
	defer st2.Close()
	boxB := boxFor(t, "key two")
	cfg2, err := config.LoadWithSecrets(st2, boxB)
	if err != nil {
		t.Fatalf("a wrong key must not stop the app: %v", err)
	}
	if g := cfg2.Get(); g.Qbits[0].Password != "" || g.Sabs[0].APIKey != "" || g.Qbits[0].URL != "http://q" {
		t.Fatalf("undecryptable fields are empty, the rest is kept: %+v", g)
	}
	if e := cfg2.SecretsError(); !strings.Contains(e, "2 saved credentials") {
		t.Fatalf("error: %q", e)
	}

	// editing something else must not destroy what the old key could still open
	if err := cfg2.Update(func(s *config.Settings) { s.Qbits[0].URL = "http://q2" }); err != nil {
		t.Fatal(err)
	}
	// entering one credential again clears just that part of the problem
	cfg2.Update(func(s *config.Settings) { s.Qbits[0].Password = "typed-again" })
	if e := cfg2.SecretsError(); !strings.Contains(e, "1 saved credential ") {
		t.Fatalf("after entering one again: %q", e)
	}
	st2.Close()

	// back with the old key, the credential that was not re-entered is recovered (the one typed
	// again was saved under the new key, so the old key cannot open that one)
	st3, _ := store.Open(path)
	defer st3.Close()
	cfg3, _ := config.LoadWithSecrets(st3, boxA)
	g := cfg3.Get()
	if g.Sabs[0].APIKey != "sab-secret" || g.Qbits[0].URL != "http://q2" || g.Qbits[0].Password != "" || !strings.Contains(cfg3.SecretsError(), "1 saved credential ") {
		t.Fatalf("recovery: %+v (%s)", g, cfg3.SecretsError())
	}
}

// Older versions saved one qBittorrent, one SABnzbd, one Sonarr and one Radarr. They become the
// first entries of the lists, with their credentials still encrypted and still readable.
func TestSingleClientsFromOlderVersionsBecomeLists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(path)
	defer st.Close()
	box := boxFor(t, "key one")
	st.SetJSON("clients", map[string]any{
		"qbit":   map[string]any{"url": "http://q:8080", "username": "u", "password": box.Seal("old-qbit-pass"), "pathMap": []any{map[string]any{"client": "/d", "app": "/data"}}},
		"sab":    map[string]any{"url": "http://s:8080", "apiKey": box.Seal("old-sab-key")},
		"sonarr": map[string]any{"url": "http://sonarr:8989", "apiKey": box.Seal("old-sonarr-key")},
		"radarr": map[string]any{"url": "", "apiKey": ""}, // never set up: no entry
	})
	cfg, err := config.LoadWithSecrets(st, box)
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Get()
	if len(g.Qbits) != 1 || g.Qbits[0].ID != "qbittorrent" || g.Qbits[0].Name != "qBittorrent" || g.Qbits[0].Password != "old-qbit-pass" || len(g.Qbits[0].PathMap) != 1 {
		t.Fatalf("qbit: %+v", g.Qbits)
	}
	if len(g.Sabs) != 1 || g.Sabs[0].ID != "sab" || g.Sabs[0].APIKey != "old-sab-key" {
		t.Fatalf("sab: %+v", g.Sabs)
	}
	if len(g.Sonarrs) != 1 || g.Sonarrs[0].ID != "sonarr" || g.Sonarrs[0].APIKey != "old-sonarr-key" || len(g.Radarrs) != 0 {
		t.Fatalf("apps: %+v %+v", g.Sonarrs, g.Radarrs)
	}
	var stored map[string]any
	st.GetJSON("clients", &stored)
	if _, old := stored["qbit"]; old || stored["qbits"] == nil || strings.Contains(rawClients(t, st), "old-qbit-pass") {
		t.Fatalf("not stored in the new form: %v", stored)
	}
}

func TestSeveralEntriesOfEachKind(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	cfg, _ := config.LoadWithSecrets(st, boxFor(t, "key one"))
	var a, b, c, d string
	cfg.Update(func(s *config.Settings) {
		a = s.PutQbit(config.Qbit{URL: "http://one", Password: "p1"})
		b = s.PutQbit(config.Qbit{URL: "http://two", Password: "p2"})
		c = s.PutApp("sonarr", config.App{Name: "Sonarr 4K", URL: "http://s4k", APIKey: "k1"})
		d = s.PutApp("sonarr", config.App{Name: "Sonarr 4K", URL: "http://s2", APIKey: "k2"})
	})
	g := cfg.Get()
	if a != "qbittorrent" || b != "qbittorrent-2" || g.Qbits[0].Name != "qBittorrent" || g.Qbits[1].Name != "qBittorrent 2" {
		t.Fatalf("ids and names: %q %q %+v", a, b, g.Qbits)
	}
	if c != "sonarr-4k" || d != "sonarr-4k-2" || len(g.Sonarrs) != 2 {
		t.Fatalf("apps: %q %q", c, d)
	}
	// changing one leaves the other, and a blank name keeps the old one
	cfg.Update(func(s *config.Settings) { s.PutQbit(config.Qbit{ID: a, URL: "http://one-b", Password: "p1b"}) })
	g = cfg.Get()
	if g.Qbits[0].URL != "http://one-b" || g.Qbits[0].Name != "qBittorrent" || g.Qbits[1].Password != "p2" {
		t.Fatalf("update: %+v", g.Qbits)
	}
	cfg.Update(func(s *config.Settings) { s.DeleteQbit(a) })
	if g = cfg.Get(); len(g.Qbits) != 1 || g.Qbits[0].ID != b || g.Qbits[0].Password != "p2" {
		t.Fatalf("delete: %+v", g.Qbits)
	}
	// a copy handed out cannot change the saved settings
	g.Qbits[0].URL = "changed"
	if cfg.Get().Qbits[0].URL == "changed" {
		t.Fatal("Get returned the live list")
	}
}

// Removing an entry removes the encrypted value an old key could not open, and keeps the others.
func TestRemovedEntryDropsItsUnreadableCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(path)
	cfg, _ := config.LoadWithSecrets(st, boxFor(t, "key one"))
	cfg.Update(func(s *config.Settings) {
		s.PutQbit(config.Qbit{URL: "http://one", Password: "p1"})
		s.PutQbit(config.Qbit{URL: "http://two", Password: "p2"})
	})
	st.Close()
	st2, _ := store.Open(path)
	defer st2.Close()
	cfg2, _ := config.LoadWithSecrets(st2, boxFor(t, "key two"))
	if !strings.Contains(cfg2.SecretsError(), "2 saved credentials") {
		t.Fatalf("setup: %q", cfg2.SecretsError())
	}
	cfg2.Update(func(s *config.Settings) { s.DeleteQbit("qbittorrent") })
	if e := cfg2.SecretsError(); !strings.Contains(e, "1 saved credential ") {
		t.Fatalf("one credential is left to enter again: %q", e)
	}
}
