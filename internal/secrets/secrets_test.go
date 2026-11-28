package secrets_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"holytranscode/internal/secrets"
)

func TestSealAndOpen(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	b, err := secrets.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b.Source != secrets.FromFile {
		t.Fatalf("source: %q", b.Source)
	}
	s1, s2 := b.Seal("hunter2"), b.Seal("hunter2")
	if !secrets.IsSealed(s1) || strings.Contains(s1, "hunter2") {
		t.Fatalf("sealed value: %q", s1)
	}
	if s1 == s2 {
		t.Fatal("two seals of the same text must differ (random nonce)")
	}
	for _, s := range []string{s1, s2} {
		if got, err := b.Open(s); err != nil || got != "hunter2" {
			t.Fatalf("open: %q %v", got, err)
		}
	}
	// empty stays empty; plaintext from before encryption passes through
	if b.Seal("") != "" {
		t.Fatal("empty must stay empty")
	}
	if got, err := b.Open("plain-old-value"); err != nil || got != "plain-old-value" {
		t.Fatalf("plaintext passthrough: %q %v", got, err)
	}
	// a damaged value is refused, not returned garbled
	if _, err := b.Open(s1[:len(s1)-4] + "AAAA"); err != secrets.ErrCannotOpen {
		t.Fatalf("tampered: %v", err)
	}
	if _, err := b.Open("enc:v1:!!!"); err != secrets.ErrCannotOpen {
		t.Fatalf("garbage: %v", err)
	}
}

func TestKeyFileIsCreatedOnceAndReused(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	dir := t.TempDir()
	a, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sealed := a.Seal("value")
	st, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatalf("key file: %v", err)
	}
	if runtimeUnix() && st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", st.Mode().Perm())
	}
	b, err := secrets.Open(dir) // a second start reads the same key
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b.Open(sealed); err != nil || got != "value" {
		t.Fatalf("after a restart: %q %v", got, err)
	}
	// a damaged key file is an error, never a silent new key (that would lock the data)
	os.WriteFile(filepath.Join(dir, "secret.key"), []byte("not a key"), 0o600)
	if _, err := secrets.Open(dir); err == nil {
		t.Fatal("a damaged key file was accepted")
	}
}

func TestKeyFromEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SECRET_KEY", "a long passphrase from the compose file")
	a, err := secrets.Open(dir)
	if err != nil || a.Source != secrets.FromEnv {
		t.Fatalf("%v %v", err, a)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); err == nil {
		t.Fatal("no key file is needed when SECRET_KEY is set")
	}
	sealed := a.Seal("value")

	// the same passphrase opens it; a different one cannot
	b, _ := secrets.Open(dir)
	if got, err := b.Open(sealed); err != nil || got != "value" {
		t.Fatalf("same key: %q %v", got, err)
	}
	t.Setenv("SECRET_KEY", "another passphrase")
	c, _ := secrets.Open(dir)
	if _, err := c.Open(sealed); err != secrets.ErrCannotOpen {
		t.Fatalf("different key: %v", err)
	}
	// 64 hex characters are used as the raw key
	t.Setenv("SECRET_KEY", strings.Repeat("ab", 32))
	if d, err := secrets.Open(dir); err != nil || d.Seal("x") == "" {
		t.Fatalf("hex key: %v", err)
	}
}

func TestCreatedFlagAndMovingTheKeyToTheEnvironment(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	dir := t.TempDir()
	first, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created || first.KeyFile != filepath.Join(dir, "secret.key") {
		t.Fatalf("a first start generates a key: %+v", first)
	}
	second, _ := secrets.Open(dir)
	if second.Created {
		t.Fatal("a second start reuses the key file")
	}
	sealed := first.Seal("qbit-password")
	hexKey := first.KeyHex()
	if len(hexKey) != 64 {
		t.Fatalf("key text: %q", hexKey)
	}

	// the user later puts the shown key into SECRET_KEY and may delete the file: nothing is lost
	t.Setenv("SECRET_KEY", hexKey)
	moved, err := secrets.Open(t.TempDir()) // a different, empty data folder: no key file at all
	if err != nil || moved.Source != secrets.FromEnv {
		t.Fatalf("env key: %v", err)
	}
	if got, err := moved.Open(sealed); err != nil || got != "qbit-password" {
		t.Fatalf("credentials after moving the key to the environment: %q %v", got, err)
	}
	if moved.Created || moved.KeyFile != "" {
		t.Fatalf("an environment key has no file: %+v", moved)
	}
}
