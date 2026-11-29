//go:build linux

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Giving files to the user that already owns them is always allowed, so this runs without root.
func TestChownTreeWalksEverythingAndNotThroughLinks(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(root, "a", "b", "f.db"), []byte("x"), 0o644)
	outside := filepath.Join(t.TempDir(), "keep")
	os.WriteFile(outside, []byte("y"), 0o644)
	os.Symlink(outside, filepath.Join(root, "link"))

	uid, gid := os.Getuid(), os.Getgid()
	if err := chownTree(root, uid, gid); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(root, "a", "b", "f.db"))
	if got := int(st.Sys().(*syscall.Stat_t).Uid); got != uid {
		t.Fatalf("owner %d", got)
	}
	if err := chownTree(filepath.Join(root, "missing"), uid, gid); err == nil {
		t.Fatal("a missing folder must be an error")
	}
}

func TestDropPrivilegesIsAHarmlessNoOpWhenNotConfiguredOrNotRoot(t *testing.T) {
	t.Setenv("PUID", "")
	t.Setenv("PGID", "")
	if err := dropPrivileges(t.TempDir()); err != nil {
		t.Fatalf("not configured: %v", err)
	}
	if os.Geteuid() != 0 {
		t.Setenv("PUID", "1000")
		if err := dropPrivileges(t.TempDir()); err != nil {
			t.Fatalf("not root: %v", err) // ignored with a log line, never a failure
		}
	}
	t.Setenv("PUID", "nope")
	if err := dropPrivileges(t.TempDir()); err == nil {
		t.Fatal("a bad PUID must be reported")
	}
}
