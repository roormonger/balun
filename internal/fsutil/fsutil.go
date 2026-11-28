// Package fsutil has small filesystem checks used by the "Check paths" feature.
package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// DirInfo describes a folder as seen by this app.
type DirInfo struct {
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	IsDir     bool   `json:"isDir"`
	Writable  bool   `json:"writable"`
	FreeBytes int64  `json:"freeBytes"`
	Error     string `json:"error,omitempty"`
}

// Stat reports whether path exists and is a folder, without changing anything.
func Stat(path string) DirInfo {
	d := DirInfo{Path: path, FreeBytes: -1}
	st, err := os.Stat(path)
	if err != nil {
		d.Error = friendly(err)
		return d
	}
	d.Exists, d.IsDir = true, st.IsDir()
	if !d.IsDir {
		d.Error = "this is a file, not a folder"
		return d
	}
	if free, err := freeBytes(path); err == nil {
		d.FreeBytes = free
	}
	return d
}

// Prepare creates the folder if needed and proves it is writable by creating and
// removing a probe file. Use it only for folders this app owns (output, working).
func Prepare(path string) DirInfo {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return DirInfo{Path: path, FreeBytes: -1, Error: friendly(err)}
	}
	d := Stat(path)
	if !d.IsDir {
		return d
	}
	probe := filepath.Join(path, fmt.Sprintf(".holytranscode-probe-%d", os.Getpid()))
	f, err := os.Create(probe)
	if err != nil {
		d.Error = "cannot write here: " + friendly(err) + " (is the folder mounted read-only, or owned by another user?" + whoAmI() + " In Docker, set PUID and PGID to a user that may write here.)"
		return d
	}
	f.Close()
	_ = os.Remove(probe)
	d.Writable = true
	return d
}

// SameFilesystem reports whether a and b live on the same filesystem, which decides
// whether publishing a finished file can be an instant rename or needs a copy.
func SameFilesystem(a, b string) (bool, error) { return sameFS(a, b) }

// whoAmI says which user the app runs as (Unix only), for permission errors.
func whoAmI() string {
	if u := os.Geteuid(); u >= 0 {
		return fmt.Sprintf(" This app runs as user %d:%d.", u, os.Getegid())
	}
	return ""
}

func friendly(err error) string {
	switch {
	case os.IsNotExist(err):
		return "folder not found"
	case os.IsPermission(err):
		return "permission denied"
	}
	return err.Error()
}
