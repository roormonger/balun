package fsutil_test

import (
	"os"
	"path/filepath"
	"testing"

	"holytranscode/internal/fsutil"
)

func TestPrepareCreatesAndProvesWritable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	d := fsutil.Prepare(dir)
	if !d.Exists || !d.IsDir || !d.Writable || d.Error != "" {
		t.Fatalf("unexpected: %+v", d)
	}
	if d.FreeBytes <= 0 {
		t.Fatalf("free space not reported: %d", d.FreeBytes)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("the probe file was not cleaned up")
	}
}

func TestStatDoesNotCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	d := fsutil.Stat(dir)
	if d.Exists || d.Error == "" {
		t.Fatalf("expected a missing folder: %+v", d)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("Stat must not create the folder")
	}
}

func TestSameFilesystem(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	os.MkdirAll(a, 0o755)
	os.MkdirAll(b, 0o755)
	same, err := fsutil.SameFilesystem(a, b)
	if err != nil || !same {
		t.Fatalf("sibling folders must be on the same filesystem: %v %v", same, err)
	}
}
