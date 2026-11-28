package pipeline

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	oldCodecRe = regexp.MustCompile(`(?i)\b(x264|h\.?264|avc|xvid|divx|mpeg-?2)\b`)
	newCodecRe = regexp.MustCompile(`(?i)\b(x265|h\.?265|hevc)\b`)
	groupRe    = regexp.MustCompile(`-[A-Za-z0-9]+$`)
)

// OutputName returns the output file name for a source file: the video codec token in
// the name becomes x265 (or x265 is added before the release group tag), and the
// extension becomes .mkv.
func OutputName(srcPath string) string {
	base := filepath.Base(srcPath)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	switch {
	case oldCodecRe.MatchString(name):
		name = oldCodecRe.ReplaceAllString(name, "x265")
	case newCodecRe.MatchString(name):
		// already says HEVC
	case groupRe.MatchString(name):
		loc := groupRe.FindStringIndex(name)
		name = name[:loc[0]] + ".x265" + name[loc[0]:]
	default:
		name += ".x265"
	}
	return name + ".mkv"
}
