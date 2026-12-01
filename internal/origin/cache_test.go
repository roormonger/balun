package origin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiskCacheKeepsAndPrunes(t *testing.T) {
	c := &diskCache{dir: t.TempDir()}
	if _, _, ok := c.get("a", ".poster"); ok {
		t.Fatal("empty cache answered")
	}
	c.put("a", ".poster", []byte("img"), "image/jpeg")
	c.put("b", ".text", []byte("a summary"), "")
	if b, ct, ok := c.get("a", ".poster"); !ok || string(b) != "img" || ct != "image/jpeg" {
		t.Fatalf("poster = %q %q %v", b, ct, ok)
	}
	if b, _, ok := c.get("b", ".text"); !ok || string(b) != "a summary" {
		t.Fatalf("text = %q %v", b, ok)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(c.path("b", ".text"), old, old); err != nil {
		t.Fatal(err)
	}
	if n := c.prune(24 * time.Hour); n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if _, err := os.Stat(c.path("a", ".poster")); err != nil {
		t.Fatalf("recent entry was pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.dir, "x")); err == nil {
		t.Fatal("unexpected file")
	}
}
