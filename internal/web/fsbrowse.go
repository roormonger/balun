package web

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Video file types the picker shows, besides whatever the profiles process.
var pickerExts = []string{"mkv", "mp4", "m4v", "avi", "ts", "m2ts", "mov", "wmv", "mpg", "mpeg", "webm", "flv"}

type fsEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

type fsListing struct {
	Path    string    `json:"path"`   // "" is the top: the drives on Windows, "/" elsewhere is shown as its contents
	Parent  string    `json:"parent"` // where "up" goes; empty at the top
	Entries []fsEntry `json:"entries"`
}

func (s *Server) pickerExtensions() map[string]bool {
	m := map[string]bool{}
	for _, e := range pickerExts {
		m[e] = true
	}
	for _, p := range s.cfg.Profiles() {
		for _, e := range p.Files.Extensions {
			m[e] = true
		}
	}
	return m
}

// listFolder lists one folder for the file picker: sub-folders and video files only,
// folders first. It only reads names and sizes.
func (s *Server) listFolder(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	out := fsListing{Entries: []fsEntry{}}

	if path == "" {
		if runtime.GOOS == "windows" {
			for c := 'A'; c <= 'Z'; c++ {
				root := string(c) + `:\`
				if _, err := os.Stat(root); err == nil {
					out.Entries = append(out.Entries, fsEntry{Name: root, Path: root, IsDir: true})
				}
			}
			writeJSON(w, http.StatusOK, out)
			return
		}
		path = "/"
	}
	path = filepath.Clean(path)
	out.Path = path

	if parent := filepath.Dir(path); parent != path {
		out.Parent = parent
	} else if runtime.GOOS == "windows" {
		out.Parent = "" // a drive root goes back to the drive list
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			writeErr(w, http.StatusNotFound, "that folder does not exist")
		case os.IsPermission(err):
			writeErr(w, http.StatusForbidden, "this app is not allowed to read that folder")
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	exts := s.pickerExtensions()
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(path, name)
		isDir := e.IsDir()
		if !isDir && e.Type()&fs.ModeSymlink != 0 { // follow links to folders
			if st, err := os.Stat(full); err == nil && st.IsDir() {
				isDir = true
			}
		}
		fe := fsEntry{Name: name, Path: full, IsDir: isDir}
		if !isDir {
			if !exts[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))] {
				continue
			}
			if info, err := e.Info(); err == nil {
				fe.Size = info.Size()
			}
		}
		out.Entries = append(out.Entries, fe)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	writeJSON(w, http.StatusOK, out)
}
