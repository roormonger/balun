//go:build linux

package pipeline

import "os/exec"

// lowPriority runs ffmpeg under nice so playback and downloads on the same machine win.
func lowPriority(name string, args []string) (string, []string) {
	if nice, err := exec.LookPath("nice"); err == nil {
		return nice, append([]string{"-n", "10", name}, args...)
	}
	return name, args
}
