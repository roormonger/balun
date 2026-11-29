package manual

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// sweepWork removes what a job left behind when the app was killed (a crash, or docker stopping
// it without waiting): the working folders of jobs, which all start over, and half-copied
// results beside the finished ones. A clean stop removes its own folders.
func (m *Manager) sweepWork() {
	if work := m.cfg.Engine().WorkDir; work != "" {
		entries, _ := os.ReadDir(work)
		n := 0
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "manual-") {
				if os.RemoveAll(filepath.Join(work, e.Name())) == nil {
					n++
				}
			}
		}
		if n > 0 {
			log.Printf("removed %d working folder(s) left by jobs that were interrupted", n)
		}
	}
	// Output folders can be big: look in the background.
	dirs := map[string]bool{}
	for _, p := range m.cfg.Profiles() {
		if p.Paths.OutputDir != "" {
			dirs[filepath.Clean(p.Paths.OutputDir)] = true
		}
	}
	go func() {
		n := 0
		for d := range dirs {
			_ = filepath.WalkDir(d, func(path string, e fs.DirEntry, err error) error {
				if err == nil && !e.IsDir() && strings.HasPrefix(e.Name(), ".balun-") && strings.HasSuffix(e.Name(), ".partial") {
					if os.Remove(path) == nil {
						n++
					}
				}
				return nil
			})
		}
		if n > 0 {
			log.Printf("removed %d half-copied result file(s) left by an interrupted job", n)
		}
	}()
}
