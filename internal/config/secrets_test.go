package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"holytranscode/internal/config"
	"holytranscode/internal/secrets"
	"holytranscode/internal/store"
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
		s.Qbit = config.Qbit{URL: "http://q:8080", Username: "admin", Password: "qbit-password-xyz", APIKey: "qbt_apikey_xyz"}
		s.Emulated = config.EmulatedQbit{Username: "holy", Password: "emu-password-xyz", APIKey: "emu-key-xyz"}
		s.Sab = config.Sab{URL: "http://s:8080", APIKey: "sab-key-xyz"}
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
	if got := cfg.Get(); got.Qbit.Password != "qbit-password-xyz" || got.Sab.APIKey != "sab-key-xyz" {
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
	if got.Qbit.Password != "qbit-password-xyz" || got.Qbit.APIKey != "qbt_apikey_xyz" || got.Emulated.APIKey != "emu-key-xyz" ||
		got.Sab.APIKey != "sab-key-xyz" || got.EmulatedSab.APIKey != "emu-sab-key-xyz" || got.HolyArrs.APIKey != "holyarrs-key-xyz" || cfg2.SecretsError() != "" {
		t.Fatalf("after a restart: %+v (%s)", got, cfg2.SecretsError())
	}
}

func TestPlainTextFromBeforeEncryptionIsEncryptedOnLoad(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	plain, _ := config.Load(st) // no encryption yet, like an older install
	plain.Update(func(s *config.Settings) {
		s.Qbit = config.Qbit{URL: "http://q", Username: "u", Password: "old-plain-password"}
		s.Sab = config.Sab{URL: "http://s", APIKey: "old-plain-sab-key"}
	})
	if !strings.Contains(rawClients(t, st), "old-plain-password") {
		t.Fatal("test setup: expected plain text")
	}

	box := boxFor(t, "key one")
	cfg, err := config.LoadWithSecrets(st, box)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Get().Qbit.Password != "old-plain-password" || cfg.Get().Sab.APIKey != "old-plain-sab-key" {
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
		s.Qbit = config.Qbit{URL: "http://q", Username: "u", Password: "qbit-secret"}
		s.Sab = config.Sab{URL: "http://s", APIKey: "sab-secret"}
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
	if g := cfg2.Get(); g.Qbit.Password != "" || g.Sab.APIKey != "" || g.Qbit.URL != "http://q" {
		t.Fatalf("undecryptable fields are empty, the rest is kept: %+v", g)
	}
	if e := cfg2.SecretsError(); !strings.Contains(e, "2 saved credentials") {
		t.Fatalf("error: %q", e)
	}

	// editing something else must not destroy what the old key could still open
	if err := cfg2.Update(func(s *config.Settings) { s.Qbit.URL = "http://q2" }); err != nil {
		t.Fatal(err)
	}
	// entering one credential again clears just that part of the problem
	cfg2.Update(func(s *config.Settings) { s.Qbit.Password = "typed-again" })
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
	if g.Sab.APIKey != "sab-secret" || g.Qbit.URL != "http://q2" || g.Qbit.Password != "" || !strings.Contains(cfg3.SecretsError(), "1 saved credential ") {
		t.Fatalf("recovery: %+v (%s)", g, cfg3.SecretsError())
	}
}
